package game

import (
	"testing"
)

// netplay_blast_predict_test.go: the guest's own detonations and throws
// (netplay_blast_predict.go).

// boomSimCounts watches what the guest draws of its own shots and throws.
type boomSimCounts struct {
	hostShots, hostThrows int
	// hostBooms: detonations of player 2's shots and throws on the host
	hostBooms int
	// most effects of one shot or throw drawn at once, per kind
	maxExplosions, maxAreas, maxGrenades int
	// detonation effects of a shot or throw drawn at two places at once
	split int
}

func watchOwnBooms(cfg *guestSimConfig, c *boomSimCounts) {
	seen := map[FXTag]bool{}
	cfg.hostHook = func(now float64, host *Game, replay *netInputReplay) {
		c.hostShots, c.hostThrows = host.players[1].ShotsFired, host.players[1].ThrowsMade
		boom := func(tag FXTag) {
			if tag.of(2) && !seen[tag] {
				seen[tag] = true
				c.hostBooms++
			}
		}
		for _, e := range host.explosions {
			boom(e.FXTag)
		}
		for _, a := range host.areaEffects {
			boom(a.FXTag)
		}
		for _, f := range host.firePatches {
			boom(f.FXTag)
		}
	}
	cfg.guestHook = func(now float64, g *Game, arrived []guestSimSnapshot) {
		type key struct{ shot, throw int }
		explosions, areas, grenades := map[key]int{}, map[key]int{}, map[key]int{}
		at := map[key][2]float64{}
		note := func(m map[key]int, tag FXTag, x, y float64) {
			if !tag.of(2) {
				return
			}
			k := key{tag.ShotNo, tag.ThrowNo}
			m[k]++
			if p, ok := at[k]; ok && (p[0]-x)*(p[0]-x)+(p[1]-y)*(p[1]-y) > netBoomMatchPx*netBoomMatchPx*4 {
				c.split++
			}
			at[k] = [2]float64{x, y}
		}
		for _, e := range g.explosions {
			if e.Life > 0 {
				note(explosions, e.FXTag, e.X, e.Y+20)
			}
		}
		for _, a := range g.areaEffects {
			if !a.Dead {
				note(areas, a.FXTag, a.X, a.Y)
			}
		}
		for _, gr := range g.grenades {
			if gr.FXTag.of(2) && !gr.Dead {
				grenades[key{0, gr.ThrowNo}]++
			}
		}
		for _, n := range explosions {
			c.maxExplosions = max(c.maxExplosions, n)
		}
		for _, n := range areas {
			c.maxAreas = max(c.maxAreas, n)
		}
		for _, n := range grenades {
			c.maxGrenades = max(c.maxGrenades, n)
		}
	}
}

// The guest's own PIAT rounds go off where the guest draws them strike, at
// once, with the explosion sound; the host's explosion of each one is
// matched with it (not drawn, not heard again) on every link, also with
// TCP stalls.
func TestGuestOwnExplosionMatchedOnce(t *testing.T) {
	for _, l := range []struct {
		name              string
		rtt, jitter, loss float64
		seed              int64
	}{{"rtt80 jitter20", 80, 20, 0, 4}, {"rtt150 jitter40", 150, 40, 0, 3}, {"rtt150 jitter40 loss2%", 150, 40, 0.02, 6}} {
		t.Run(l.name, func(t *testing.T) {
			var c boomSimCounts
			cfg := guestSimConfig{rttMS: l.rtt, jitterMS: l.jitter, loss: l.loss, seed: l.seed, ticks: 1100, script: turnTapScript(60, 70), setup: equipGuest(88)}
			watchOwnBooms(&cfg, &c)
			var guest *Game
			hook := cfg.guestHook
			cfg.guestHook = func(now float64, g *Game, arrived []guestSimSnapshot) {
				guest = g
				hook(now, g, arrived)
			}
			runGuestGameSim(t, cfg)
			st := guest.netShots.stats
			t.Logf("host shots %d; booms local %d matched %d host %d; sounds local %d, host echoes skipped %d, host played %d; most explosions of one shot at once %d",
				c.hostShots, st.boomsLocal, st.boomsMatched, st.boomsHost, st.boomSoundsLocal, st.boomEchoes, st.boomSoundsHost, c.maxExplosions)
			if c.hostShots < 14 || st.boomsLocal < c.hostShots-1 {
				t.Fatalf("host fired %d rounds, guest showed %d explosions", c.hostShots, st.boomsLocal)
			}
			if st.boomsMatched < st.boomsLocal-1 || st.boomsHost != 0 {
				t.Errorf("explosions: %d shown, %d matched, %d from the host", st.boomsLocal, st.boomsMatched, st.boomsHost)
			}
			if c.maxExplosions != 1 || c.split != 0 {
				t.Errorf("an explosion drawn twice (%d at once, %d split)", c.maxExplosions, c.split)
			}
			if st.boomSoundsLocal != st.boomsLocal || st.boomSoundsHost != 0 || st.boomEchoes < st.boomsMatched {
				t.Errorf("explosion sounds: local %d for %d explosions, host %d, echoes skipped %d", st.boomSoundsLocal, st.boomsLocal, st.boomSoundsHost, st.boomEchoes)
			}
		})
	}
}

// Every throwable: the guest's own throw is shown on its release tick and
// flies on the host's path, its detonation is shown when its fuse runs out
// (or a Molotov breaks) with its sound, and the host's throwable and
// detonation are matched with it (each drawn and heard once).
func TestGuestOwnThrowsPredictedAndMatched(t *testing.T) {
	kinds := []int{ThrowableDynamite, ThrowableMk2, ThrowableMolotov, ThrowableShock, ThrowableFlashbang, ThrowableSmoke, ThrowableTearGas}
	for _, kind := range kinds {
		t.Run(throwableName(kind), func(t *testing.T) {
			var c boomSimCounts
			cfg := guestSimConfig{rttMS: 150, jitterMS: 40, seed: 5, ticks: 1000, script: throwScript(60, 100, 16), setup: equipThrowable(kind)}
			watchOwnBooms(&cfg, &c)
			var guest *Game
			hook := cfg.guestHook
			shownLate, local := 0, 0
			k := 0
			cfg.guestHook = func(now float64, g *Game, arrived []guestSimSnapshot) {
				guest = g
				hook(now, g, arrived)
				if n := g.netShots.stats.throwsLocal; n != local {
					// A throw shown: on its release tick.
					local = n
					if k == 0 || !cfg.script(k-1).Grenade || cfg.script(k).Grenade {
						shownLate++
					}
				}
				k++
			}
			runGuestGameSim(t, cfg)
			st := guest.netShots.stats
			t.Logf("host throws %d detonations %d; guest throws %d confirmed %d rejected %d off path %d, not shown on release %d; booms local %d matched %d host %d; sounds local %d echoes %d host %d; most at once: throwables %d explosions %d clouds %d",
				c.hostThrows, c.hostBooms, st.throwsLocal, st.throwsConfirmed, st.throwsRejected, st.throwsOffPath, shownLate, st.boomsLocal, st.boomsMatched, st.boomsHost,
				st.boomSoundsLocal, st.boomEchoes, st.boomSoundsHost, c.maxGrenades, c.maxExplosions, c.maxAreas)
			// (A flashbang that blinds its thrower costs that player a throw.)
			if c.hostThrows < 5 || st.throwsLocal != c.hostThrows || st.throwsConfirmed != c.hostThrows || st.throwsRejected != 0 || shownLate != 0 {
				t.Fatalf("host threw %d, guest showed %d (confirmed %d, rejected %d, %d not on the release tick)", c.hostThrows, st.throwsLocal, st.throwsConfirmed, st.throwsRejected, shownLate)
			}
			if st.throwsOffPath != 0 || st.boomsHost != 0 || c.hostBooms < 5 || st.boomsLocal < c.hostBooms || st.boomsLocal > c.hostBooms+1 || st.boomsMatched < st.boomsLocal-1 {
				t.Errorf("detonations: %d on the host, %d shown by the guest, %d matched, %d from the host, %d off the path", c.hostBooms, st.boomsLocal, st.boomsMatched, st.boomsHost, st.throwsOffPath)
			}
			if c.maxGrenades != 1 || c.maxExplosions > 1 || c.maxAreas > 1 || c.split != 0 {
				t.Errorf("drawn twice: throwables %d, explosions %d, clouds %d at once, %d split", c.maxGrenades, c.maxExplosions, c.maxAreas, c.split)
			}
			if st.boomSoundsHost != 0 || st.boomEchoes < st.boomsMatched {
				t.Errorf("detonation sounds: local %d, echoes skipped %d, host %d", st.boomSoundsLocal, st.boomEchoes, st.boomSoundsHost)
			}
		})
	}
}

// predictStepFX releases exactly the throwable the host's step releases.
func TestPredictStepFXMatchesHostThrow(t *testing.T) {
	g := newFeelHostGame()
	equipThrowable(ThrowableSmoke)(g) // no push: the host player moves only by its keys
	p := g.players[1]
	pred := *p
	env := &netPredictEnv{arena: g.customRuntimeArena()}
	var fx netPredictFX
	fx.begin(0)
	throws := 0
	for k := 0; k < 200; k++ {
		in := PlayerInputState{Grenade: k%40 < 8+k/40, Right: k%40 == 30}
		p.RemoteInput = in
		before := len(g.grenades)
		if err := g.Update(); err != nil {
			t.Fatal(err)
		}
		n := len(fx.grenades)
		if !predictStepFX(&pred, in, env, &fx) {
			t.Fatal("prediction refused")
		}
		if pred.ThrowsMade != p.ThrowsMade || pred.X != p.X {
			t.Fatalf("tick %d: predicted %d throws at x %.2f, host %d at %.2f", k, pred.ThrowsMade, pred.X, p.ThrowsMade, p.X)
		}
		if len(g.grenades) > before {
			throws++
			host := g.grenades[len(g.grenades)-1]
			if len(fx.grenades) != n+1 {
				t.Fatalf("tick %d: host threw, prediction released %d", k, len(fx.grenades)-n)
			}
			own := fx.grenades[n]
			// The host's has had its first flight step already.
			stepGrenadeFlight(g.customRuntimeArena(), &own, nil)
			own.Fuse++
			if own.FXTag != host.FXTag || own.ThrowNo != p.ThrowsMade || own.ShooterID != 2 || own.X != host.X || own.Y != host.Y || own.VX != host.VX || own.VY != host.VY {
				t.Fatalf("tick %d: predicted throwable %+v, host %+v", k, own, host)
			}
			if fx.throws[len(fx.throws)-1].no != p.ThrowsMade {
				t.Fatalf("tick %d: throw record %+v", k, fx.throws)
			}
		}
	}
	if throws < 4 {
		t.Fatalf("only %d throws", throws)
	}
}

// boomTestGame is a guest Game with one predicted PIAT shot (number 1,
// frame 10) whose copy has gone off at (300, 480).
func boomTestGame(t *testing.T) *Game {
	t.Helper()
	g := netShotTestGame()
	s := &g.netShots
	s.fx.bullets = s.fx.bullets[:0]
	base := Player{ShotsFired: 0}
	s.noteBase(&base, 9, OriginalMap1())
	g.updateNetShots(2)
	// The copy strikes: what updateBullets made of it.
	s.explosions = append(s.explosions, Explosion{X: 300, Y: 480, Life: 18, FXTag: FXTag{ShooterID: 2, ShotNo: 1}})
	g.noteLocalBooms(s, fxListMarks{})
	if b, _ := s.boomOf(FXTag{ShotNo: 1}); b == nil || !b.local {
		t.Fatal("local explosion not recorded")
	}
	return g
}

// The host's explosion of a shot the guest showed going off: near the
// guest's, it is not drawn or heard; far from it (the host's round hit
// something else), it is drawn and heard where it happened.
func TestGuestOwnExplosionMismatch(t *testing.T) {
	for _, c := range []struct {
		name  string
		hostX float64
		match bool
	}{{"same place", 310, true}, {"far away", 620, false}} {
		t.Run(c.name, func(t *testing.T) {
			g := boomTestGame(t)
			s := &g.netShots
			host := Explosion{X: c.hostX, Y: 480, Life: 18, FXTag: FXTag{ShooterID: 2, ShotNo: 1}}
			base := Player{ShotsFired: 1}
			g.explosions = append(g.explosions[:0], host)
			g.netClientSFXPending = append(g.netClientSFXPending[:0], netSFXEvent{Seq: 5, Name: "explosion1.wav", Shooter: 2, ShotNo: 1, Blast: true})
			s.noteBase(&base, 12, OriginalMap1())
			s.own = addOwnFX(s.own[:0], netBoomExplosion, host.FXTag, host.X, host.Y, 0)
			g.updateNetShots(2)
			drawnHost := false
			for _, e := range g.explosions {
				if e.X == c.hostX {
					drawnHost = true
				}
			}
			heard := len(g.netClientSFXPending) == 1
			st := s.stats
			if c.match && (drawnHost || heard || st.boomsMatched != 1 || st.boomEchoes != 1) {
				t.Errorf("matched explosion drawn %v / heard %v again; stats %+v", drawnHost, heard, st)
			}
			if !c.match && (!drawnHost || !heard || st.boomsHost != 1 || st.boomSoundsHost != 1) {
				t.Errorf("host's explosion elsewhere drawn %v heard %v; stats %+v", drawnHost, heard, st)
			}
		})
	}
	t.Run("no explosion on the host", func(t *testing.T) {
		// The guest's round went off on a target the host's round missed:
		// once the host is past that frame with its round still flying, the
		// host's round is drawn.
		g := boomTestGame(t)
		s := &g.netShots
		hostRound := Bullet{Kind: BulletNormal, X: 200, Y: 480, VX: -17, OwnerID: 2, ShooterID: 2, ShotNo: 1, Alpha: 1, Time: 9}
		base := Player{ShotsFired: 1}
		drawn := -1
		for k := 0; k < 20 && drawn < 0; k++ {
			g.bullets = append(g.bullets[:0], hostRound)
			s.noteBase(&base, uint32(12+k), OriginalMap1())
			s.own = addOwnFX(s.own[:0], netOwnBullet, FXTag{ShooterID: 2, ShotNo: 1}, hostRound.X, hostRound.Y, 0)
			g.updateNetShots(2)
			if n, _ := ownShotBullets(g, 1); n == 1 {
				drawn = k
			}
		}
		// Frame 10 + flight 1 tick + netBoomLateFrames.
		if drawn < 0 || s.stats.boomsHost != 1 {
			t.Fatalf("host's round never drawn (stats %+v)", s.stats)
		}
		t.Logf("host round drawn from ack %d", 12+drawn)
	})
	t.Run("host first", func(t *testing.T) {
		// The host's explosion arrives while the guest's copy still flies
		// (the host's round hit a target the guest does not see there yet):
		// the host's is drawn and heard, and the guest's copy is removed so
		// it never goes off a second time.
		g := netShotTestGame()
		s := &g.netShots
		base := Player{ShotsFired: 0}
		s.noteBase(&base, 9, OriginalMap1())
		g.updateNetShots(2)
		if n, _ := ownShotBullets(g, 1); n != 1 {
			t.Fatal("guest copy not drawn")
		}
		base.ShotsFired = 1
		host := Explosion{X: 700, Y: 300, Life: 18, FXTag: FXTag{ShooterID: 2, ShotNo: 1}}
		g.bullets = g.bullets[:0]
		g.explosions = append(g.explosions[:0], host)
		g.netClientSFXPending = append(g.netClientSFXPending[:0], netSFXEvent{Seq: 5, Name: "explosion1.wav", Shooter: 2, ShotNo: 1, Blast: true})
		s.noteBase(&base, 11, OriginalMap1())
		s.own = addOwnFX(s.own[:0], netBoomExplosion, host.FXTag, host.X, host.Y, 0)
		g.updateNetShots(2)
		if n, _ := ownShotBullets(g, 1); n != 0 || len(s.bullets) != 0 {
			t.Errorf("guest copy still flies after the host's explosion")
		}
		if len(g.explosions) != 1 || len(g.netClientSFXPending) != 1 || s.stats.boomsHost != 1 {
			t.Errorf("host's explosion not drawn and heard: %d explosions, %d sounds, stats %+v", len(g.explosions), len(g.netClientSFXPending), s.stats)
		}
	})
}

// A throwable the host's copy of which leaves the guest's predicted path
// (a portal on the host, a different wind-up) is handed to the host's at
// once: the guest's copy goes and never detonates.
func TestGuestOwnThrowOffPath(t *testing.T) {
	g := New()
	g.screen = screenGameplay
	g.arena = OriginalMap1()
	s := &g.netShots
	thrown := throwSpawnGrenade(300, 400, 1, 8, ThrowableMk2)
	thrown.FXTag = FXTag{ShooterID: 2, ThrowNo: 1}
	thrown.OwnerID = 2
	s.fx.begin(0)
	s.fx.throws = append(s.fx.throws, netPredictedThrow{no: 1, kind: ThrowableMk2, seq: 10})
	s.fx.grenades = append(s.fx.grenades, thrown)
	base := Player{}
	s.noteBase(&base, 9, OriginalMap1())
	g.updateNetShots(2)
	if len(s.grenades) != 1 || s.stats.throwsLocal != 1 {
		t.Fatalf("throw not shown: %+v", s.stats)
	}
	for k := 0; k < 3; k++ {
		s.noteBase(&base, uint32(10+k), OriginalMap1())
		g.updateNetShots(2)
	}
	r := s.throwRecord(1)
	if r == nil || len(r.path) != 4 {
		t.Fatalf("path not recorded: %+v", r)
	}
	// On the path: kept.
	base.ThrowsMade = 1
	p := r.path[1]
	s.noteBase(&base, 13, OriginalMap1())
	s.own = addOwnFX(s.own[:0], netOwnGrenade, thrown.FXTag, p.X+5, p.Y, 2)
	g.updateNetShots(2)
	if len(s.grenades) != 1 || r.boom.verdict != netBoomOpen {
		t.Fatalf("throw on the guest's path handed over")
	}
	// Off the path (a portal moved it): the host's.
	hostCopy := Grenade{X: 900, Y: 100, Fuse: 3, OwnerID: 2, FXTag: thrown.FXTag}
	g.grenades = append(g.grenades[:0], hostCopy)
	s.noteBase(&base, 14, OriginalMap1())
	s.own = addOwnFX(s.own[:0], netOwnGrenade, thrown.FXTag, hostCopy.X, hostCopy.Y, hostCopy.Fuse)
	g.updateNetShots(2)
	r = s.throwRecord(1)
	if len(s.grenades) != 0 || r.boom.verdict != netBoomHost || s.stats.throwsOffPath != 1 {
		t.Fatalf("throw off the path not handed to the host: copies %d, stats %+v", len(s.grenades), s.stats)
	}
	if len(g.grenades) != 1 || g.grenades[0].X != hostCopy.X {
		t.Errorf("host's throwable not drawn: %+v", g.grenades)
	}
}

// A host snapshot with a negative shot or throw number is refused.
func TestValidateNetSnapshotFXTags(t *testing.T) {
	bad := []func(*netSnapshot){
		func(s *netSnapshot) { s.Grenades = []Grenade{{FXTag: FXTag{ShooterID: 2, ThrowNo: -1}}} },
		func(s *netSnapshot) { s.Explosions = []Explosion{{Life: 3, FXTag: FXTag{ShooterID: 2, ShotNo: -4}}} },
		func(s *netSnapshot) { s.AreaEffects = []AreaEffect{{Life: 3, FXTag: FXTag{ShooterID: -2, ThrowNo: 1}}} },
		func(s *netSnapshot) {
			s.SFXEvents = []netSFXEvent{{Seq: 1, Name: "a.wav", Shooter: 2, ThrowNo: -1, Blast: true}}
		},
	}
	for i, mutate := range bad {
		var s netSnapshot
		if err := validateNetSnapshot(s); err != nil {
			t.Fatalf("empty snapshot refused: %v", err)
		}
		mutate(&s)
		if validateNetSnapshot(s) == nil {
			t.Errorf("case %d: snapshot with a negative tag accepted", i)
		}
	}
}

// With TCP stalls the host may run a throw's wind-up a few ticks longer
// (it repeats the held key while the release is late), so the host's
// throwable can leave the guest's path; it is then handed to the host's at
// once. Nothing is ever drawn twice and every detonation is heard once.
func TestGuestOwnThrowsWithStalls(t *testing.T) {
	total := boomSimCounts{}
	var local, matched, host, offPath, soundsLocal, echoes, soundsHost int
	for seed := int64(1); seed <= 6; seed++ {
		var c boomSimCounts
		cfg := guestSimConfig{rttMS: 150, jitterMS: 40, loss: 0.03, seed: seed, ticks: 1000, script: throwScript(60, 100, 16), setup: equipThrowable(ThrowableMk2)}
		watchOwnBooms(&cfg, &c)
		var guest *Game
		hook := cfg.guestHook
		cfg.guestHook = func(now float64, g *Game, arrived []guestSimSnapshot) {
			guest = g
			hook(now, g, arrived)
		}
		runGuestGameSim(t, cfg)
		st := guest.netShots.stats
		total.hostBooms += c.hostBooms
		total.maxGrenades = max(total.maxGrenades, c.maxGrenades)
		total.maxExplosions = max(total.maxExplosions, c.maxExplosions)
		total.split += c.split
		local += st.boomsLocal
		matched += st.boomsMatched
		host += st.boomsHost
		offPath += st.throwsOffPath
		soundsLocal += st.boomSoundsLocal
		echoes += st.boomEchoes
		soundsHost += st.boomSoundsHost
	}
	t.Logf("seeds 1-6, 3 %% loss: host detonations %d; guest shown %d, matched %d, handed to the host %d (%d off the path); sounds local %d, host echoes skipped %d, host played %d; most at once: throwables %d, explosions %d, split %d",
		total.hostBooms, local, matched, host, offPath, soundsLocal, echoes, soundsHost, total.maxGrenades, total.maxExplosions, total.split)
	if total.maxGrenades > 1 || total.maxExplosions > 1 || total.split != 0 {
		t.Errorf("drawn twice")
	}
	// Each host detonation is shown once: matched with the guest's, or
	// drawn from the host. Each is heard once: the guest's own sound
	// (echo skipped) or the host's.
	if matched+host < total.hostBooms-6 || soundsLocal-echoes > local-matched || soundsHost > host {
		t.Errorf("detonations not shown or heard exactly once")
	}
}
