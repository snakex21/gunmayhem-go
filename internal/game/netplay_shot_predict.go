package game

// netplay_shot_predict.go: an online guest shows its own shots at once.
//
// Measured before this existed (simulated Internet, the whole guest Game
// against a host Game): the guest saw the muzzle flash and the bullet of its
// own shot only when the host's snapshot of the shot came out of the playout
// buffer, RTT + input queue + playout delay after the press: 8 ticks
// (267 ms) at RTT 150 ms, 15-20 ticks (0.5-0.65 s) with TCP retransmit
// stalls, while the recoil of the same shot (predicted with the player) was
// immediate. That is the "small cooldown, then the shot half a second later".
//
// Now the guest's own-player prediction (netplay_predict.go) hands over the
// shots of every input frame it predicts for the first time - the tick the
// trigger is pressed: the weapon step that fires them is the host's own code
// run on the predicted player. The guest shows those bullets, casings and
// muzzle flashes itself and plays the gun sound. Every effect of a player's
// shot carries the shooter and the shot number (Player.ShotsFired after the
// shot, protocol 30), so when the host's copies arrive they are recognised:
//
//   - the host's bullets, casings and flashes of a shot the guest showed are
//     not drawn (the guest's own copy flies on, already ahead of the delayed
//     world), and the host's gun sound of that shot is not played again;
//   - projectiles whose path the host steers or that carry game state
//     (harpoon rope, portal shot, guided top attack, HIMARS strike) are handed
//     over: the guest's copy gives the immediate feedback and is replaced by
//     the host's as soon as that one is in the playout;
//   - a shot the host did not fire (no ammo, stunned, a different cooldown;
//     the host simulated the frame and its shot count did not reach it) is
//     rejected: its bullets fade out within a few ticks.
//
// Hits, knockback, explosions and kills stay the host's. A guest bullet that
// reaches a target as it is drawn simply ends there (no push); the host's
// result arrives with the next snapshots.

const (
	// netShotRejectFrames: the host has simulated this many input frames
	// past the shot's frame without firing it: rejected. Around a TCP stall
	// the host's cooldown can run a few frames off the guest's (repeated
	// input), so a shot is given ~1/4 s before it is written off.
	netShotRejectFrames = 8
	// netShotRejectTicks: an unconfirmed shot older than this (guest ticks)
	// is rejected whatever the acknowledgement says (stalled link).
	netShotRejectTicks = 90
	// netShotKeepTicks: a record outlives its last effect by this long, so a
	// late host copy of that shot is still recognised.
	netShotKeepTicks = 60
	netShotRecordMax = 64
	// netShotFadeStep: alpha lost per tick by the bullets of a rejected shot.
	netShotFadeStep = 0.34
)

// netPredictShotStep is the weapon state just before one predicted weapon step.
type netPredictShotStep struct {
	weapon, ammo, shots int
}

// netPredictedShot is one shot a predicted step fired.
type netPredictedShot struct {
	no, weapon  int
	sound       bool
	seq         uint32
	deathSerial int
}

// netPredictFX collects the effects of the frames predicted for the first
// time during one prediction.
type netPredictFX struct {
	after   uint32 // frames up to this one were handed out before
	seq     uint32 // frame of the step being collected
	shots   []netPredictedShot
	bullets []Bullet
	shells  []Shell
	flashes []MuzzleFlash
	// Throws (netplay_blast_predict.go).
	throws   []netPredictedThrow
	grenades []Grenade
}

func (fx *netPredictFX) begin(after uint32) {
	fx.after, fx.seq = after, 0
	fx.shots = fx.shots[:0]
	fx.bullets = fx.bullets[:0]
	fx.shells = fx.shells[:0]
	fx.flashes = fx.flashes[:0]
	fx.throws = fx.throws[:0]
	fx.grenades = fx.grenades[:0]
}

// add records one predicted step: the shot (if the step fired) with the
// sound rule of Game.updatePlayerWeapon, and what the weapon step created
// (already tagged by updateWeapon).
func (fx *netPredictFX) add(p *Player, st netPredictShotStep, bullets []Bullet, shells []Shell, flashes []MuzzleFlash) {
	if p.IsDouble {
		return
	}
	for n := st.shots + 1; n <= p.ShotsFired; n++ {
		sound := n == p.ShotsFired
		if spec, ok := developedWeaponSpec(st.weapon); ok && (spec.Projectile == DevelopedProjectileFlame || spec.Projectile == DevelopedProjectileGust) {
			sound = sound && p.ShotsFired%6 == 1
		}
		fx.shots = append(fx.shots, netPredictedShot{no: n, weapon: st.weapon, sound: sound, seq: fx.seq, deathSerial: p.DeathSerial})
	}
	fx.bullets = append(fx.bullets, bullets...)
	fx.shells = append(fx.shells, shells...)
	fx.flashes = append(fx.flashes, flashes...)
}

// netShotRecord is one of the guest's own shots it showed (or heard from the
// host first).
type netShotRecord struct {
	no, weapon  int
	seq         uint32 // input frame that fired it
	born        int64  // guest tick
	deathSerial int
	local       bool // shown and played by the guest itself
	confirmed   bool // the host fired it
	rejected    bool // the host did not fire it
	handover    bool // the host's projectile is shown instead of the guest's
	lastEmit    int64
	authSeen    int64   // last guest tick a host copy was in the playout (0: never)
	boom        netBoom // what the shot set off (rockets, netplay_blast_predict.go)
}

// hides reports that the host's copies of this shot are not drawn: the
// guest drew the shot itself. A rejected shot the host then fired after all
// (late) is drawn from the host; a handed-over projectile too.
func (r *netShotRecord) hides() bool {
	return r.local && !r.handover && !(r.rejected && r.confirmed) && r.boom.verdict != netBoomHost
}

// netShotStats feeds the F6 overlay and the tests.
type netShotStats struct {
	local, confirmed, rejected      int
	soundsLocal, soundsHost, echoes int // echoes: host sounds skipped
	lastConfirmMS, avgConfirmMS     float64
	// Own detonations and throws (netplay_blast_predict.go): shown by the
	// guest, matched with the host's, handed to the host's; their sounds
	// played by the guest, skipped as host echoes, played from the host.
	boomsLocal, boomsMatched, boomsHost                         int
	boomSoundsLocal, boomEchoes, boomSoundsHost                 int
	throwsLocal, throwsConfirmed, throwsRejected, throwsOffPath int
}

// netShotPredictor runs on the guest's game thread only.
type netShotPredictor struct {
	tick    int64
	fx      netPredictFX
	records []netShotRecord
	bullets []Bullet
	shells  []Shell
	flashes []MuzzleFlash
	trails  []InstagibTrailEffect
	arena   Map

	// Own throws and detonations (netplay_blast_predict.go), and the newest
	// snapshot's view of them (own).
	throws     []netThrowRecord
	grenades   []Grenade
	explosions []Explosion
	blasts     []BlastEffect
	sparks     []DynamiteEffect
	fires      []FirePatch
	areas      []AreaEffect
	own        []netOwnFX

	// The newest snapshot's view of the guest's own player.
	baseOK                     bool
	baseShots, baseSerial      int
	baseAck                    uint32
	lastBaseShots              int
	baseThrows, lastBaseThrows int
	// sfxSeq: the newest host sound event looked at (sounds wait in
	// Game.netClientSFXPending until the next Draw).
	sfxSeq uint64

	stats netShotStats
}

func (s *netShotPredictor) record(no int) *netShotRecord {
	for i := range s.records {
		if s.records[i].no == no {
			return &s.records[i]
		}
	}
	return nil
}

// noteBase stores the newest host state of the guest's own player.
func (s *netShotPredictor) noteBase(base *Player, ack uint32, arena Map) {
	s.baseOK = true
	s.baseShots, s.baseSerial, s.baseAck = base.ShotsFired, base.DeathSerial, ack
	s.baseThrows = base.ThrowsMade
	s.arena = arena
}

// clear forgets everything (leaving the match, a new round).
func (s *netShotPredictor) clear() {
	s.records = s.records[:0]
	s.bullets = s.bullets[:0]
	s.shells = s.shells[:0]
	s.flashes = s.flashes[:0]
	s.trails = s.trails[:0]
	s.throws = s.throws[:0]
	s.grenades = s.grenades[:0]
	s.explosions = s.explosions[:0]
	s.blasts = s.blasts[:0]
	s.sparks = s.sparks[:0]
	s.fires = s.fires[:0]
	s.areas = s.areas[:0]
	s.own = s.own[:0]
	s.baseOK = false
	s.lastBaseShots = 0
	s.lastBaseThrows = 0
	s.sfxSeq = 0
}

// updateNetShots runs once per guest gameplay tick after the playout state
// and the own-player prediction: it adds the newly predicted shots, moves
// the guest's own copies, settles the records against the host's state and
// replaces the host's copies of the guest's shots in the lists to draw.
func (g *Game) updateNetShots(id int) {
	s := &g.netShots
	s.tick++
	if s.baseOK && (s.baseShots < s.lastBaseShots || s.baseThrows < s.lastBaseThrows) {
		// The shot count restarted (new round): old numbers mean nothing.
		s.clear()
	}
	if s.baseOK {
		s.lastBaseShots = s.baseShots
		s.lastBaseThrows = s.baseThrows
	}
	g.addPredictedShots(s)
	s.addPredictedThrows()
	s.advance(g, id)
	g.advanceThrows(s)
	s.settleBooms()
	s.settle()
	s.settleThrows()
	g.filterOwnShotEcho(s, id)
	g.filterOwnBoomEcho(s, id)
	s.baseOK = false
	s.fx.begin(s.fx.after)
}

// addPredictedShots turns the shots collected by this tick's prediction
// into records, sounds and effects.
func (g *Game) addPredictedShots(s *netShotPredictor) {
	fx := &s.fx
	for _, shot := range fx.shots {
		if s.baseOK && shot.no <= s.baseShots {
			continue // the host has fired it already: its copy is shown
		}
		if r := s.record(shot.no); r != nil {
			if !r.rejected || r.confirmed {
				continue
			}
			// The host did not fire this number when expected; the shot
			// predicted now is the one it will fire under this number.
			s.dropRecord(shot.no)
		}
		if len(s.records) >= netShotRecordMax {
			s.records = append(s.records[:0], s.records[1:]...)
		}
		s.records = append(s.records, netShotRecord{no: shot.no, weapon: shot.weapon, seq: shot.seq, born: s.tick, deathSerial: shot.deathSerial, local: true, lastEmit: s.tick})
		s.stats.local++
		if shot.sound {
			s.stats.soundsLocal++
			g.playSourceGunSound(shot.weapon)
		}
	}
	live := func(no int) bool {
		r := s.record(no)
		if r == nil || !r.local || r.rejected {
			return false
		}
		r.lastEmit = s.tick
		return true
	}
	for _, b := range fx.bullets {
		if live(b.ShotNo) {
			s.bullets = append(s.bullets, b)
		}
	}
	for _, sh := range fx.shells {
		if live(sh.ShotNo) {
			s.shells = append(s.shells, sh)
		}
	}
	for _, f := range fx.flashes {
		if live(f.ShotNo) {
			s.flashes = append(s.flashes, f)
		}
	}
}

// netShotHandover: projectiles the host steers or that carry game state.
func netShotHandover(b *Bullet) bool {
	switch b.DevelopedProjectile {
	case DevelopedProjectileHarpoon, DevelopedProjectilePortal, DevelopedProjectileTopAttack, DevelopedProjectileStrike:
		return true
	}
	return false
}

// advance moves the guest's own copies one tick, like the host's arena
// step: they end on targets as drawn (copies, so nothing is pushed), and
// the bullets of a rejected shot fade out.
func (s *netShotPredictor) advance(g *Game, id int) {
	if len(s.bullets) > 0 {
		var targets []*Player
		for _, t := range g.hitTargets() {
			if t == nil || (t.ID == id && !t.IsDouble) {
				continue
			}
			cp := *t
			cp.PendingSounds = nil
			targets = append(targets, &cp)
		}
		var portals []Portal
		// A rocket copy that strikes goes off as drawn (netplay_blast_predict.go).
		m := markFXLists(&s.explosions, &s.sparks, &s.blasts, &s.fires, &s.areas)
		updateBullets(s.arena, s.bullets, targets, &s.trails, &s.explosions, &s.blasts, &portals)
		g.noteLocalBooms(s, m)
		for i := range s.bullets {
			b := &s.bullets[i]
			if r := s.record(b.ShotNo); r == nil || r.rejected {
				b.Alpha -= netShotFadeStep
				b.TrailAlpha = min(b.TrailAlpha, b.Alpha)
				if b.Alpha <= 0 {
					b.Dead = true
				}
			}
		}
	}
	updateShells(s.arena, s.shells, nil)
	updateFlashes(s.flashes)
	updateInstagibTrails(s.trails)
	s.bullets = compactBullets(s.bullets)
	s.shells = compactShells(s.shells)
	s.flashes = compactFlashes(s.flashes)
	s.trails = compactInstagibTrails(s.trails)
}

// settle confirms or rejects the shots against the newest host state and
// forgets records nothing refers to any more.
func (s *netShotPredictor) settle() {
	for i := range s.records {
		r := &s.records[i]
		if r.rejected && !r.confirmed && s.baseOK && s.baseShots >= r.no && s.baseSerial == r.deathSerial {
			// Fired after all, later than expected (the host dropped or
			// repeated frames around a stall): the host's copy is drawn
			// from now on, so the faded guest copy goes at once.
			r.confirmed = true
			s.stats.rejected--
			s.stats.confirmed++
			for j := range s.bullets {
				if s.bullets[j].ShotNo == r.no {
					s.bullets[j].Dead = true
				}
			}
			s.bullets = compactBullets(s.bullets)
			continue
		}
		if !r.local || r.confirmed || r.rejected {
			continue
		}
		switch {
		case s.baseOK && s.baseShots >= r.no && s.baseSerial == r.deathSerial:
			r.confirmed = true
			s.stats.confirmed++
			ms := float64(s.tick-r.born) * 1000 / TicksPerSecond
			s.stats.lastConfirmMS = ms
			if s.stats.avgConfirmMS == 0 {
				s.stats.avgConfirmMS = ms
			} else {
				s.stats.avgConfirmMS += (ms - s.stats.avgConfirmMS) / 8
			}
		case s.baseOK && (s.baseSerial != r.deathSerial || (s.baseAck >= r.seq+netShotRejectFrames && s.baseShots < r.no)),
			s.tick-r.born > netShotRejectTicks:
			r.rejected = true
			s.stats.rejected++
		}
	}
	keep := s.records[:0]
	for _, r := range s.records {
		if !s.hasEffects(r.no) && s.tick-r.lastEmit > netShotKeepTicks && s.tick-r.authSeen > 2 && (r.confirmed || r.rejected) {
			continue
		}
		keep = append(keep, r)
	}
	s.records = keep
}

// dropRecord forgets shot no and removes its remaining bullets.
func (s *netShotPredictor) dropRecord(no int) {
	keep := s.records[:0]
	for _, r := range s.records {
		if r.no != no {
			keep = append(keep, r)
		}
	}
	s.records = keep
	for i := range s.bullets {
		if s.bullets[i].ShotNo == no {
			s.bullets[i].Dead = true
		}
	}
	s.bullets = compactBullets(s.bullets)
}

func (s *netShotPredictor) hasEffects(no int) bool {
	if s.hasBoomEffects(FXTag{ShotNo: no}) {
		return true
	}
	for i := range s.bullets {
		if s.bullets[i].ShotNo == no {
			return true
		}
	}
	for i := range s.shells {
		if s.shells[i].ShotNo == no {
			return true
		}
	}
	for i := range s.flashes {
		if s.flashes[i].ShotNo == no {
			return true
		}
	}
	return false
}

// filterOwnShotEcho removes the host's copies of the guest's shots from the
// lists to draw and the sounds to play, and adds the guest's own copies.
func (g *Game) filterOwnShotEcho(s *netShotPredictor, id int) {
	mine := func(shooter, no int) *netShotRecord {
		if shooter != id || no <= 0 {
			return nil
		}
		return s.record(no)
	}
	bullets := g.bullets[:0]
	for _, b := range g.bullets {
		if r := mine(b.ShooterID, b.ShotNo); r != nil {
			r.authSeen = s.tick
			if !r.handover && netShotHandover(&b) && r.local {
				// The host's projectile takes over from the guest's copy.
				r.handover = true
				for i := range s.bullets {
					if s.bullets[i].ShotNo == r.no && netShotHandover(&s.bullets[i]) {
						s.bullets[i].Dead = true
					}
				}
				s.bullets = compactBullets(s.bullets)
			}
			if r.hides() {
				continue
			}
		}
		bullets = append(bullets, b)
	}
	g.bullets = append(bullets, s.bullets...)
	shells := g.shells[:0]
	for _, sh := range g.shells {
		if r := mine(sh.ShooterID, sh.ShotNo); r != nil {
			r.authSeen = s.tick
			if r.hides() {
				continue
			}
		}
		shells = append(shells, sh)
	}
	g.shells = append(shells, s.shells...)
	flashes := g.flashes[:0]
	for _, f := range g.flashes {
		if r := mine(f.ShooterID, f.ShotNo); r != nil {
			r.authSeen = s.tick
			if r.hides() {
				continue
			}
		}
		flashes = append(flashes, f)
	}
	g.flashes = append(flashes, s.flashes...)
	g.instagibTrails = append(g.instagibTrails, s.trails...)

	sfx := g.netClientSFXPending[:0]
	for _, ev := range g.netClientSFXPending {
		if ev.Seq <= s.sfxSeq {
			sfx = append(sfx, ev) // kept on an earlier tick
			continue
		}
		s.sfxSeq = ev.Seq
		if ev.Blast && ev.Shooter == id && (ev.ShotNo > 0 || ev.ThrowNo > 0) {
			if !s.ownBoomSound(ev) {
				continue
			}
			sfx = append(sfx, ev)
			continue
		}
		if ev.Shooter == id && ev.ShotNo > 0 && !ev.Blast {
			if r := s.record(ev.ShotNo); r != nil && r.local {
				s.stats.echoes++
				continue
			}
			// Not shown by the guest (prediction off or behind): the host's
			// sound plays, and the shot is not shown again later.
			s.stats.soundsHost++
			if s.record(ev.ShotNo) == nil {
				if len(s.records) >= netShotRecordMax {
					s.records = append(s.records[:0], s.records[1:]...)
				}
				s.records = append(s.records, netShotRecord{no: ev.ShotNo, born: s.tick, lastEmit: s.tick, confirmed: true})
			}
		}
		sfx = append(sfx, ev)
	}
	g.netClientSFXPending = sfx
}
