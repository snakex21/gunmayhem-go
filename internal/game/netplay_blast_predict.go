package game

import "math"

// netplay_blast_predict.go: an online guest shows what its own rockets and
// throwables set off at once, and its own throws.
//
// Before (protocol 30) the guest's own rocket flew at once (shot
// prediction) but vanished at its target, and the explosion came with the
// host's snapshot a round trip plus the playout delay later (measured:
// 8 ticks, 267 ms, at RTT 150 ms; more around TCP stalls). Thrown
// grenades were the host's only: the throw itself (the grenade leaving
// the hand) showed up just as late.
//
// Now:
//
//   - A predicted rocket copy that strikes terrain or a target hitbox as the
//     guest draws them (netShotPredictor.advance runs the host's bullet code)
//     detonates there: the explosion and blast particles are shown and the
//     explosion sound is played at once.
//   - A throwable released by a predicted step (the host's grenade input
//     code on the predicted player) is shown at once and flies with the
//     host's flight code; when its fuse runs out (or a Molotov breaks) the
//     guest shows the detonation with the host's detonation code (blast,
//     sparks, cloud, fire strip, flash burst) and plays its sound.
//   - Every effect carries FXTag (shooter + shot or throw number). When the
//     host's detonation shows up in the newest snapshot, it is matched with
//     the guest's: within netBoomMatchPx of where the guest showed it, the
//     host's copies are not drawn and its sound is not played again
//     (matched); otherwise, or when the guest has not shown one, the host's
//     is drawn and heard where it happened (host), and the guest's copies
//     of that shot or throw that still fly are removed. A host projectile
//     still alive several frames after the guest's copy went off (no
//     explosion on the host) is drawn from then on. A throwable whose host
//     copy leaves the guest's predicted path (a portal, a longer wind-up
//     around a stall) is handed to the host's at once.
//
// The guest's detonations are cosmetic: knockback, stun, blindness, gas,
// smoke cover, fire damage and kills are the host's alone and reach the
// guest with the snapshots. The guest's own player is not pushed by its
// own predicted explosions (no predicted rocket jump): where a rocket goes
// off depends on the other players, which the guest only knows a playout
// delay late, so a predicted self-push would often be wrong and snap back.

const (
	// netBoomMatchPx: the host's detonation is the one the guest showed
	// when the two are at most this far apart.
	netBoomMatchPx = 48.0
	// netBoomFireMatchPx: Molotov fire strips are compared by their mean
	// position; a strip cut by a platform edge moves it.
	netBoomFireMatchPx = 80.0
	// netBoomLateFrames: input frames the host may run behind the guest's
	// detonation before a host projectile still in flight counts as "the
	// host's did not go off there".
	netBoomLateFrames = 6
	// netThrowMatchPx: a host throwable this far from the guest's copy at
	// the same fuse tick is on another path.
	netThrowMatchPx = 32.0
	netThrowPathMax = throwSimMaxFrames
)

// Detonation reference kinds (netBoom.ref).
const (
	netBoomExplosion = iota
	netBoomArea
	netBoomFire
	netBoomKinds
)

type netBoomVerdict int8

const (
	netBoomOpen    netBoomVerdict = iota // the host's detonation not seen yet
	netBoomMatched                       // host's copies hidden, its sound skipped
	netBoomHost                          // drawn and heard from the host
)

// netBoom is the guest's side of one shot's or throw's detonation.
type netBoom struct {
	local bool  // the guest showed its own detonation
	tick  int64 // guest tick of that detonation
	ref   [netBoomKinds]struct {
		ok   bool
		x, y float64
	}
	verdict netBoomVerdict
	seen    bool // the host's detonation has been in a snapshot
}

// netPredictedThrow is one throw a predicted step released.
type netPredictedThrow struct {
	no, kind    int
	seq         uint32
	deathSerial int
}

// addThrows records the throwables a predicted step released (already
// tagged by updateGrenadeInput).
func (fx *netPredictFX) addThrows(p *Player, before int, grenades []Grenade) {
	if p.IsDouble {
		return
	}
	for n := before + 1; n <= p.ThrowsMade; n++ {
		fx.throws = append(fx.throws, netPredictedThrow{no: n, kind: p.ThrowableType, seq: fx.seq, deathSerial: p.DeathSerial})
	}
	fx.grenades = append(fx.grenades, grenades...)
}

// netThrowRecord is one of the guest's own throws it showed (or saw from
// the host first).
type netThrowRecord struct {
	no          int
	seq         uint32
	born        int64
	deathSerial int
	local       bool
	confirmed   bool
	rejected    bool
	lastEmit    int64
	authSeen    int64
	// path: the guest copy's position after each flight tick (Fuse-1).
	path []grenadePreviewPoint
	boom netBoom
}

// hides reports that the host's copies of this throw (the throwable and
// what it sets off) are not drawn.
func (r *netThrowRecord) hides() bool {
	return r.local && !(r.rejected && r.confirmed) && r.boom.verdict != netBoomHost
}

// netOwnFX is what the newest snapshot holds of the guest's own shots and
// throws: detonations (mean position per tag and kind), projectiles in
// flight and throwables (with their fuse tick).
type netOwnFX struct {
	kind        int // netBoom* kind, or netOwnBullet / netOwnGrenade
	shot, throw int
	x, y        float64
	n           int
	fuse        int
}

const (
	netOwnBullet = netBoomKinds + iota
	netOwnGrenade
)

func addOwnFX(dst []netOwnFX, kind int, tag FXTag, x, y float64, fuse int) []netOwnFX {
	for i := range dst {
		d := &dst[i]
		if d.kind == kind && d.shot == tag.ShotNo && d.throw == tag.ThrowNo {
			d.n++
			d.x += (x - d.x) / float64(d.n)
			d.y += (y - d.y) / float64(d.n)
			return dst
		}
	}
	return append(dst, netOwnFX{kind: kind, shot: tag.ShotNo, throw: tag.ThrowNo, x: x, y: y, n: 1, fuse: fuse})
}

// ownFX collects the newest snapshot's effects of player id's shots and
// throws into dst.
func (s *netplaySession) ownFX(id int, dst []netOwnFX) []netOwnFX {
	dst = dst[:0]
	if s == nil || s.mode != netplayClient || !s.hasState.Load() {
		return dst
	}
	s.stateMu.RLock()
	defer s.stateMu.RUnlock()
	st := &s.state
	for _, e := range st.Explosions {
		if e.FXTag.of(id) && e.Life > 0 {
			dst = addOwnFX(dst, netBoomExplosion, e.FXTag, e.X, e.Y, 0)
		}
	}
	for _, a := range st.AreaEffects {
		if a.FXTag.of(id) && !a.Dead {
			dst = addOwnFX(dst, netBoomArea, a.FXTag, a.X, a.Y, 0)
		}
	}
	for _, f := range st.FirePatches {
		if f.FXTag.of(id) && !f.Dead {
			dst = addOwnFX(dst, netBoomFire, f.FXTag, f.X, f.Y, 0)
		}
	}
	for _, b := range st.Bullets {
		if b.ShooterID == id && b.ShotNo > 0 && !b.Dead {
			dst = addOwnFX(dst, netOwnBullet, FXTag{ShooterID: id, ShotNo: b.ShotNo}, b.X, b.Y, 0)
		}
	}
	for _, g := range st.Grenades {
		if g.FXTag.of(id) && !g.Dead {
			dst = addOwnFX(dst, netOwnGrenade, g.FXTag, g.X, g.Y, g.Fuse)
		}
	}
	return dst
}

func (s *netShotPredictor) throwRecord(no int) *netThrowRecord {
	for i := range s.throws {
		if s.throws[i].no == no {
			return &s.throws[i]
		}
	}
	return nil
}

// boomOf returns the detonation state of a tagged effect of the guest's
// own shot or throw (nil: none recorded), and whether its host copies are
// hidden.
func (s *netShotPredictor) boomOf(tag FXTag) (*netBoom, bool) {
	if tag.ThrowNo > 0 {
		if r := s.throwRecord(tag.ThrowNo); r != nil {
			return &r.boom, r.hides()
		}
		return nil, false
	}
	if r := s.record(tag.ShotNo); r != nil {
		return &r.boom, r.local && !(r.rejected && r.confirmed) && r.boom.verdict != netBoomHost
	}
	return nil, false
}

// addPredictedThrows turns the throws collected by this tick's prediction
// into records and throwable copies.
func (s *netShotPredictor) addPredictedThrows() {
	fx := &s.fx
	for _, th := range fx.throws {
		if s.baseOK && th.no <= s.baseThrows {
			continue // the host has thrown it already: its copy is shown
		}
		if r := s.throwRecord(th.no); r != nil {
			if !r.rejected || r.confirmed {
				continue
			}
			s.dropThrow(th.no)
		}
		if len(s.throws) >= netShotRecordMax {
			s.throws = append(s.throws[:0], s.throws[1:]...)
		}
		s.throws = append(s.throws, netThrowRecord{no: th.no, seq: th.seq, born: s.tick, deathSerial: th.deathSerial, local: true, lastEmit: s.tick})
		s.stats.throwsLocal++
	}
	for _, gr := range fx.grenades {
		if r := s.throwRecord(gr.ThrowNo); r != nil && r.local && !r.rejected && r.boom.verdict == netBoomOpen {
			s.grenades = append(s.grenades, gr)
			r.lastEmit = s.tick
		}
	}
}

// dropThrow forgets throw no and removes its copies.
func (s *netShotPredictor) dropThrow(no int) {
	keep := s.throws[:0]
	for _, r := range s.throws {
		if r.no != no {
			keep = append(keep, r)
		}
	}
	s.throws = keep
	s.dropCopies(FXTag{ThrowNo: no}, true)
}

// dropCopies removes the guest's copies of a shot's or throw's projectile
// and, with lasting, its clouds and fire (they would stand in the wrong
// place); transient effects (explosion, particles) fade out on their own.
func (s *netShotPredictor) dropCopies(tag FXTag, lasting bool) {
	if tag.ShotNo > 0 {
		for i := range s.bullets {
			if s.bullets[i].ShotNo == tag.ShotNo {
				s.bullets[i].Dead = true
			}
		}
		s.bullets = compactBullets(s.bullets)
	}
	if tag.ThrowNo > 0 {
		for i := range s.grenades {
			if s.grenades[i].ThrowNo == tag.ThrowNo {
				s.grenades[i].Dead = true
			}
		}
		s.grenades = compactGrenades(s.grenades)
	}
	if !lasting {
		return
	}
	same := func(t FXTag) bool { return t.ShotNo == tag.ShotNo && t.ThrowNo == tag.ThrowNo }
	for i := range s.areas {
		if same(s.areas[i].FXTag) {
			s.areas[i].Dead = true
		}
	}
	s.areas = compactAreaEffects(s.areas)
	for i := range s.fires {
		if same(s.fires[i].FXTag) {
			s.fires[i].Dead = true
		}
	}
	s.fires = compactFirePatches(s.fires)
}

// advanceThrows moves the guest's throwable copies one tick with the host's
// flight and detonation code (nobody is pushed, stunned or blinded: the
// players list is empty) and ages the detonation effects.
func (g *Game) advanceThrows(s *netShotPredictor) {
	if len(s.grenades) > 0 {
		m := markFXLists(&s.explosions, &s.sparks, &s.blasts, &s.fires, &s.areas)
		updateGrenadesWithAreas(s.arena, s.grenades, nil, &s.explosions, &s.sparks, &s.blasts, &s.fires, &s.areas)
		for i := range s.grenades {
			gr := &s.grenades[i]
			if r := s.throwRecord(gr.ThrowNo); r != nil {
				r.lastEmit = s.tick
				if len(r.path) < netThrowPathMax && gr.Fuse == len(r.path)+1 {
					r.path = append(r.path, grenadePreviewPoint{gr.X, gr.Y})
				}
			}
		}
		g.noteLocalBooms(s, m)
		s.grenades = compactGrenades(s.grenades)
	}
	updateDynamiteEffects(s.sparks)
	updateBlastEffects(s.arena, s.blasts)
	updateFirePatches(s.fires, nil)
	updateAreaEffects(s.areas, nil)
	updateExplosions(s.explosions)
	s.sparks = compactDynamiteEffects(s.sparks)
	s.blasts = compactBlastEffects(s.blasts)
	s.fires = compactFirePatches(s.fires)
	s.areas = compactAreaEffects(s.areas)
	s.explosions = compactExplosions(s.explosions)
}

// noteLocalBooms handles the detonation effects the guest's copies created
// since m: effects of a shot or throw that is rejected or already the
// host's are removed, the others become that shot's or throw's local
// detonation (reference positions per kind), with the host's sounds.
func (g *Game) noteLocalBooms(s *netShotPredictor, m fxListMarks) {
	type acc struct {
		tag FXTag
		sum [netBoomKinds][3]float64 // x, y, n
	}
	var found []acc
	add := func(tag FXTag, kind int, x, y float64) bool {
		b, _ := s.boomOf(tag)
		if b == nil || b.verdict == netBoomHost || !s.liveLocal(tag) {
			return false
		}
		i := 0
		for i < len(found) && found[i].tag != tag {
			i++
		}
		if i == len(found) {
			found = append(found, acc{tag: tag})
		}
		if kind >= 0 {
			found[i].sum[kind][0] += x
			found[i].sum[kind][1] += y
			found[i].sum[kind][2]++
		}
		return true
	}
	booms := false
	for i := m.explosions; i < len(s.explosions); i++ {
		e := &s.explosions[i]
		if !add(e.FXTag, netBoomExplosion, e.X, e.Y) {
			e.Life = 0
		}
	}
	for i := m.blast; i < len(s.blasts); i++ {
		if !add(s.blasts[i].FXTag, -1, 0, 0) {
			s.blasts[i].Dead = true
		} else {
			booms = true
		}
	}
	for i := m.dynamite; i < len(s.sparks); i++ {
		if b, _ := s.boomOf(s.sparks[i].FXTag); b == nil || b.verdict == netBoomHost || !s.liveLocal(s.sparks[i].FXTag) {
			s.sparks[i].Dead = true
		}
	}
	fires := false
	for i := m.fire; i < len(s.fires); i++ {
		f := &s.fires[i]
		if !add(f.FXTag, netBoomFire, f.X, f.Y) {
			f.Dead = true
		} else {
			fires = true
		}
	}
	for i := m.areas; i < len(s.areas); i++ {
		a := &s.areas[i]
		if !add(a.FXTag, netBoomArea, a.X, a.Y) {
			a.Dead = true
		} else {
			g.playAreaEffectSpawnSound(a.Kind)
			s.stats.boomSoundsLocal++
		}
	}
	if fires {
		g.playSourceSFXGain("dev_flame.wav", true, 1.6)
		s.stats.boomSoundsLocal++
	}
	if booms {
		g.playRandomExplosionSound()
		s.stats.boomSoundsLocal++
	}
	for _, f := range found {
		b, _ := s.boomOf(f.tag)
		if b.local {
			continue
		}
		b.local, b.tick = true, s.tick
		for k := range f.sum {
			if n := f.sum[k][2]; n > 0 {
				b.ref[k].ok = true
				b.ref[k].x, b.ref[k].y = f.sum[k][0]/n, f.sum[k][1]/n
			}
		}
		s.stats.boomsLocal++
	}
}

// liveLocal: the guest's own shot or throw that is still its own (not
// rejected).
func (s *netShotPredictor) liveLocal(tag FXTag) bool {
	if tag.ThrowNo > 0 {
		r := s.throwRecord(tag.ThrowNo)
		return r != nil && r.local && !r.rejected
	}
	r := s.record(tag.ShotNo)
	return r != nil && r.local && !r.rejected
}

// settleBooms compares the guest's detonations with the newest snapshot.
func (s *netShotPredictor) settleBooms() {
	if !s.baseOK {
		return
	}
	for _, h := range s.own {
		if h.kind >= netBoomKinds {
			continue
		}
		tag := FXTag{ShotNo: h.shot, ThrowNo: h.throw}
		b, _ := s.boomOf(tag)
		if b == nil {
			continue
		}
		b.seen = true
		if b.verdict != netBoomOpen {
			continue
		}
		limit := netBoomMatchPx
		if h.kind == netBoomFire {
			limit = netBoomFireMatchPx
		}
		if b.local && s.liveLocal(tag) && b.ref[h.kind].ok && math.Hypot(h.x-b.ref[h.kind].x, h.y-b.ref[h.kind].y) <= limit {
			b.verdict = netBoomMatched
			s.stats.boomsMatched++
			continue
		}
		s.hostBoom(tag, b)
	}
	// Projectiles the host still flies after the guest's went off, and
	// throwables off the guest's path.
	for i := range s.records {
		r := &s.records[i]
		b := &r.boom
		if !b.local || b.seen || b.verdict != netBoomOpen {
			continue
		}
		flight := uint32(max(0, b.tick-r.born))
		if s.baseAck >= r.seq+flight+netBoomLateFrames && s.ownHas(netOwnBullet, FXTag{ShotNo: r.no}) {
			s.hostBoom(FXTag{ShotNo: r.no}, b)
		}
	}
	for i := range s.throws {
		r := &s.throws[i]
		b := &r.boom
		if !r.local || r.rejected || b.verdict != netBoomOpen {
			continue
		}
		h, ok := s.ownItem(netOwnGrenade, FXTag{ThrowNo: r.no})
		if !ok {
			continue
		}
		off := h.fuse < 1 || h.fuse > len(r.path)
		if !off {
			p := r.path[h.fuse-1]
			off = math.Hypot(h.x-p.X, h.y-p.Y) > netThrowMatchPx
		}
		if b.local && !b.seen && s.baseAck >= r.seq+uint32(max(0, b.tick-r.born))+netBoomLateFrames {
			off = true // went off on the guest, still flying on the host
		}
		if off && (h.fuse <= len(r.path) || b.local) {
			s.stats.throwsOffPath++
			s.hostBoom(FXTag{ThrowNo: r.no}, b)
		}
	}
}

// hostBoom hands a shot's or throw's detonation to the host: its copies
// are drawn and heard, the guest's still flying ones are removed.
func (s *netShotPredictor) hostBoom(tag FXTag, b *netBoom) {
	b.verdict = netBoomHost
	s.stats.boomsHost++
	s.dropCopies(tag, true)
}

func (s *netShotPredictor) ownItem(kind int, tag FXTag) (netOwnFX, bool) {
	for _, h := range s.own {
		if h.kind == kind && h.shot == tag.ShotNo && h.throw == tag.ThrowNo {
			return h, true
		}
	}
	return netOwnFX{}, false
}

func (s *netShotPredictor) ownHas(kind int, tag FXTag) bool {
	_, ok := s.ownItem(kind, tag)
	return ok
}

// settleThrows confirms or rejects the throws against the newest host
// state and forgets records nothing refers to any more.
func (s *netShotPredictor) settleThrows() {
	for i := range s.throws {
		r := &s.throws[i]
		if r.rejected && !r.confirmed && s.baseOK && s.baseThrows >= r.no && s.baseSerial == r.deathSerial {
			r.confirmed = true // thrown after all: the host's copy is drawn
			s.stats.throwsRejected--
			s.stats.throwsConfirmed++
			s.dropCopies(FXTag{ThrowNo: r.no}, true)
			continue
		}
		if !r.local || r.confirmed || r.rejected {
			continue
		}
		switch {
		case s.baseOK && s.baseThrows >= r.no && s.baseSerial == r.deathSerial:
			r.confirmed = true
			s.stats.throwsConfirmed++
		case s.baseOK && (s.baseSerial != r.deathSerial || (s.baseAck >= r.seq+netShotRejectFrames && s.baseThrows < r.no)),
			s.tick-r.born > netShotRejectTicks:
			r.rejected = true
			s.stats.throwsRejected++
			s.dropCopies(FXTag{ThrowNo: r.no}, true)
		}
	}
	keep := s.throws[:0]
	for _, r := range s.throws {
		if !s.hasThrowEffects(r.no) && s.tick-r.lastEmit > netShotKeepTicks && s.tick-r.authSeen > 2 && (r.confirmed || r.rejected) {
			continue
		}
		keep = append(keep, r)
	}
	s.throws = keep
}

func (s *netShotPredictor) hasThrowEffects(no int) bool {
	for i := range s.grenades {
		if s.grenades[i].ThrowNo == no {
			return true
		}
	}
	return s.hasBoomEffects(FXTag{ThrowNo: no})
}

// hasBoomEffects: the guest still draws detonation effects of tag.
func (s *netShotPredictor) hasBoomEffects(tag FXTag) bool {
	same := func(t FXTag) bool { return t.ShotNo == tag.ShotNo && t.ThrowNo == tag.ThrowNo }
	for i := range s.explosions {
		if same(s.explosions[i].FXTag) {
			return true
		}
	}
	for i := range s.blasts {
		if same(s.blasts[i].FXTag) {
			return true
		}
	}
	for i := range s.sparks {
		if same(s.sparks[i].FXTag) {
			return true
		}
	}
	for i := range s.fires {
		if same(s.fires[i].FXTag) {
			return true
		}
	}
	for i := range s.areas {
		if same(s.areas[i].FXTag) {
			return true
		}
	}
	return false
}

// filterOwnBoomEcho removes the host's copies of the guest's own throws
// and detonations from the lists to draw (where the guest drew its own)
// and adds the guest's.
func (g *Game) filterOwnBoomEcho(s *netShotPredictor, id int) {
	hidden := func(tag FXTag) bool {
		if !tag.of(id) {
			return false
		}
		if tag.ThrowNo > 0 {
			if r := s.throwRecord(tag.ThrowNo); r != nil {
				r.authSeen = s.tick
			}
		}
		_, hide := s.boomOf(tag)
		return hide
	}
	g.grenades = filterFX(g.grenades, hidden, s.grenades)
	g.explosions = filterFX(g.explosions, hidden, s.explosions)
	g.blastFX = filterFX(g.blastFX, hidden, s.blasts)
	g.dynamiteFX = filterFX(g.dynamiteFX, hidden, s.sparks)
	g.firePatches = filterFX(g.firePatches, hidden, s.fires)
	g.areaEffects = filterFX(g.areaEffects, hidden, s.areas)
}

// filterFX drops the entries hidden reports from list and appends own.
func filterFX[T any, P interface {
	*T
	fxTagged
}](list []T, hidden func(FXTag) bool, own []T) []T {
	out := list[:0]
	for i := range list {
		if !hidden(P(&list[i]).fxTag()) {
			out = append(out, list[i])
		}
	}
	return append(out, own...)
}

// ownBoomSound decides a host sound of what the guest's own shot or throw
// set off: false when the guest played its own already.
func (s *netShotPredictor) ownBoomSound(ev netSFXEvent) bool {
	b, hide := s.boomOf(FXTag{ShooterID: ev.Shooter, ShotNo: ev.ShotNo, ThrowNo: ev.ThrowNo})
	if b != nil && hide && b.local {
		s.stats.boomEchoes++
		return false
	}
	if b != nil && b.verdict == netBoomOpen {
		// Heard from the host first: the guest shows none of its own.
		s.hostBoom(FXTag{ShotNo: ev.ShotNo, ThrowNo: ev.ThrowNo}, b)
	}
	s.stats.boomSoundsHost++
	return true
}
