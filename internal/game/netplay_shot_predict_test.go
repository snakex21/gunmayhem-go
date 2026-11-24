package game

import (
	"testing"
)

// netplay_shot_predict_test.go: the guest's own shots (netplay_shot_predict.go).

// localShotCount plays script on a host Game for player 2 directly (no
// network): the shots the same keys fire locally.
func localShotCount(t *testing.T, script feelScript, ticks int, setup func(*Game)) int {
	t.Helper()
	g := newFeelHostGame()
	shotSimSetup(g)
	if setup != nil {
		setup(g)
	}
	p := g.players[1]
	for k := 0; k < ticks; k++ {
		p.RemoteInput = script(k)
		if err := g.Update(); err != nil {
			t.Fatal(err)
		}
	}
	return p.ShotsFired
}

func equipGuest(number int) func(*Game) {
	return func(g *Game) {
		shotSimSetup(g)
		g.players[1].EquipWeapon(number)
		// A pickup keeps one magazine; never run dry in these tests.
		g.players[1].Weapon.Bullets = 9999
	}
}

// Fire presses crossing the network at tick boundaries, with latency,
// jitter and stalls, are never lost or merged: the host fires exactly the
// shots the same keys fire locally, the guest shows each one itself at once
// (none rejected), and no shot is drawn twice.
func TestGuestFirePressesNotLostOverLatency(t *testing.T) {
	taps := func(k int) PlayerInputState { // single taps, every 23 ticks
		if k < 60 || k >= 900 {
			return tapScript(60, 23, 1)(min(k, 59))
		}
		return PlayerInputState{Shoot: (k-60)%23 == 0}
	}
	rapid := func(k int) PlayerInputState { // 1 on / 1 off bursts
		if k < 60 || k >= 900 {
			return tapScript(60, 1, 0)(min(k, 59))
		}
		return PlayerInputState{Shoot: (k-60)%60 < 20 && k%2 == 0}
	}
	held := func(k int) PlayerInputState { // held 2 s, released 2 s
		if k < 60 || k >= 900 {
			return tapScript(60, 1, 0)(min(k, 59))
		}
		return PlayerInputState{Shoot: (k-60)%120 < 60}
	}
	scripts := []struct {
		name   string
		script feelScript
	}{{"taps", taps}, {"rapid taps", rapid}, {"held", held}}
	weapons := []struct {
		name    string
		number  int
		pellets int
	}{{"pistol", 1, 1}, {"auto shotgun", 82, 7}, {"minigun", 55, 1}}
	links := []struct {
		name              string
		rtt, jitter, loss float64
	}{{"rtt80 jitter30", 80, 30, 0}, {"rtt150 jitter40 loss2%", 150, 40, 0.02}, {"rtt52 tick boundary", 52.7, 3, 0}}
	for _, w := range weapons {
		for _, sc := range scripts {
			want := localShotCount(t, sc.script, 1200, equipGuest(w.number))
			for _, l := range links {
				t.Run(w.name+"/"+sc.name+"/"+l.name, func(t *testing.T) {
					r := measureShotLatency(t, guestSimConfig{rttMS: l.rtt, jitterMS: l.jitter, loss: l.loss, seed: 7, ticks: 1200, script: sc.script, setup: equipGuest(w.number)})
					t.Logf("local shots %d; %v", want, r)
					if want < 10 {
						t.Fatalf("script fires only %d shots locally", want)
					}
					// With TCP stalls (loss) the host repeats the held keys
					// for the late frames (netInputReplay): a trigger let go
					// during a stall can fire a fast weapon a few extra
					// times, and a hold on a minigun can gain or lose one
					// tick around a stall. A tap is never lost. (A 2 s hold
					// on the minigun fires 109 or 110 rounds even locally,
					// depending on the run's random state.)
					extra, lower := 0, want
					if sc.name == "held" {
						extra, lower = 1, want-1
					}
					if l.loss > 0 {
						extra = max(1, want/20)
						if sc.name == "held" {
							lower = want - extra
						}
						if sc.name == "rapid taps" {
							// Taps on the late frames of a stall come after
							// repeats without the trigger (netInputRepeatFireGrace):
							// the stall gives the gun extra cooldown time, so a
							// pistol tapped faster than it fires can gain a round
							// per stall (pistol: 32 rounds for 28 locally).
							extra = max(2, want/6)
						}
					}
					if r.hostShots < lower || r.hostShots > want+extra {
						t.Errorf("host fired %d shots, the same keys fire %d locally", r.hostShots, want)
					}
					if r.stats.local < r.hostShots-extra || r.stats.rejected > extra || r.stats.confirmed < r.hostShots-extra {
						t.Errorf("guest showed %d shots, %d confirmed, %d rejected; host fired %d", r.stats.local, r.stats.confirmed, r.stats.rejected, r.hostShots)
					}
					if r.maxCopies > w.pellets && l.loss == 0 {
						t.Errorf("%d rounds of one shot drawn at once (pellets %d)", r.maxCopies, w.pellets)
					}
					// Every shot sounds once; a shot the guest showed that the
					// host then did not fire (rejected) was heard already.
					if r.stats.soundsLocal+r.stats.soundsHost != r.hostShots+r.stats.rejected || r.stats.soundsHost > extra || r.stats.echoes < r.hostShots-extra {
						t.Errorf("sounds: local %d, host %d, echoes skipped %d for %d shots", r.stats.soundsLocal, r.stats.soundsHost, r.stats.echoes, r.hostShots)
					}
				})
			}
		}
	}
}

// Projectiles with game state (harpoon rope) are shown by the guest at once
// and handed over to the host's projectile: never two at a time, and the
// host's copy is the one drawn once it is in the playout. Flamethrower
// flames are the guest's own, with the flame sound rule (every 6th shot).
func TestGuestShotHandoverAndFlames(t *testing.T) {
	t.Run("harpoon", func(t *testing.T) {
		script := tapScript(60, 70, 1)
		cfg := guestSimConfig{rttMS: 150, jitterMS: 40, seed: 3, ticks: 600, script: script, setup: equipGuest(weaponHarpoonGun)}
		handedOver := 0
		cfg.guestHook = func(now float64, g *Game, _ []guestSimSnapshot) {
			per := map[int]int{}
			for _, b := range g.bullets {
				if b.ShooterID == 2 && b.ShotNo > 0 && b.DevelopedProjectile == DevelopedProjectileHarpoon {
					per[b.ShotNo]++
				}
			}
			for no, n := range per {
				if n > 1 {
					t.Fatalf("%d harpoons of shot %d drawn at once", n, no)
				}
				if r := g.netShots.record(no); r != nil && r.handover {
					for _, c := range g.netShots.bullets {
						if c.ShotNo == no && c.DevelopedProjectile == DevelopedProjectileHarpoon {
							t.Fatalf("guest copy of harpoon %d still drawn after the handover", no)
						}
					}
					handedOver++
				}
			}
		}
		runGuestGameSim(t, cfg)
		if handedOver == 0 {
			t.Fatal("no harpoon was handed over to the host's")
		}
	})
	t.Run("flamethrower", func(t *testing.T) {
		held := func(k int) PlayerInputState {
			if k < 60 {
				return tapScript(60, 1, 0)(k)
			}
			return PlayerInputState{Shoot: k < 160}
		}
		r := measureShotLatency(t, guestSimConfig{rttMS: 80, jitterMS: 20, seed: 5, ticks: 400, script: held, setup: equipGuest(187)})
		wantSounds := 0
		for n := 1; n <= r.hostShots; n++ {
			if n%6 == 1 {
				wantSounds++
			}
		}
		t.Logf("%v", r)
		if r.hostShots < 30 || r.stats.local != r.hostShots || r.stats.rejected != 0 {
			t.Errorf("flames: host %d, shown %d, rejected %d", r.hostShots, r.stats.local, r.stats.rejected)
		}
		if r.stats.soundsLocal != wantSounds || r.stats.soundsHost != 0 {
			t.Errorf("flame sounds: local %d (want %d), host %d", r.stats.soundsLocal, wantSounds, r.stats.soundsHost)
		}
	})
}

// netShotTestGame is a guest Game with one predicted pistol shot (number 1,
// frame 10) handed to updateNetShots.
func netShotTestGame() *Game {
	g := New()
	g.screen = screenGameplay
	g.arena = OriginalMap1()
	s := &g.netShots
	s.fx.begin(0)
	s.fx.shots = append(s.fx.shots, netPredictedShot{no: 1, weapon: 1, sound: true, seq: 10})
	s.fx.bullets = append(s.fx.bullets, Bullet{Kind: BulletNormal, X: 300, Y: 100, VX: 25, Facing: 1, OwnerID: 2, ShooterID: 2, ShotNo: 1, Alpha: 1, Time: 1, TrailWidth: 20, TrailFrame: 1})
	s.fx.flashes = append(s.fx.flashes, MuzzleFlash{X: 300, Y: 100, Facing: 1, Alpha: 1, Fresh: true, ShooterID: 2, ShotNo: 1})
	return g
}

func ownShotBullets(g *Game, no int) (n int, alpha float64) {
	for _, b := range g.bullets {
		if b.ShooterID == 2 && b.ShotNo == no && !b.Dead {
			n++
			alpha = b.Alpha
		}
	}
	return n, alpha
}

// A shot the host does not fire (it simulated the frame and its shot count
// stayed below) is rejected: the guest's bullet fades out within a few
// ticks and the record goes away.
func TestGuestRejectedShotFadesOut(t *testing.T) {
	g := netShotTestGame()
	base := Player{ShotsFired: 0}
	g.netShots.noteBase(&base, 9, OriginalMap1())
	g.updateNetShots(2)
	if n, a := ownShotBullets(g, 1); n != 1 || a != 1 {
		t.Fatalf("predicted bullet not drawn: %d, alpha %.2f", n, a)
	}
	if g.netShots.stats.soundsLocal != 1 {
		t.Fatalf("predicted shot sound not played")
	}
	rejectedAt := -1
	for k := 1; k <= 20; k++ {
		g.bullets = g.bullets[:0] // the playout state: no host copy
		g.flashes = g.flashes[:0]
		g.netShots.noteBase(&base, uint32(9+k), OriginalMap1())
		g.updateNetShots(2)
		if g.netShots.stats.rejected == 1 && rejectedAt < 0 {
			rejectedAt = k
		}
		if n, _ := ownShotBullets(g, 1); n == 0 {
			if rejectedAt < 0 || k-rejectedAt > 3 {
				t.Fatalf("bullet gone at tick %d, rejected at %d", k, rejectedAt)
			}
			t.Logf("rejected at tick %d (ack %d), faded out by tick %d", rejectedAt, 9+rejectedAt, k)
			break
		}
		if k == 20 {
			t.Fatal("rejected bullet never faded out")
		}
	}
	if rejectedAt != 1+netShotRejectFrames { // tick k acknowledges frame 9+k
		t.Errorf("rejected at tick %d, want once the host simulated frame 10+%d", rejectedAt, netShotRejectFrames)
	}
	for k := 0; k < netShotKeepTicks+5; k++ {
		g.netShots.noteBase(&base, 40, OriginalMap1())
		g.updateNetShots(2)
	}
	if len(g.netShots.records) != 0 {
		t.Errorf("records left: %+v", g.netShots.records)
	}
}

// When the host's copy of a shown shot arrives, it is not drawn (the guest's
// own bullet flies on) and its sound is not played again; a shot the guest
// did not show plays the host's sound and is drawn from the host.
func TestGuestOwnShotMatchesHostCopy(t *testing.T) {
	g := netShotTestGame()
	base := Player{ShotsFired: 0}
	g.netShots.noteBase(&base, 9, OriginalMap1())
	g.updateNetShots(2)
	hostCopy := Bullet{Kind: BulletNormal, X: 250, Y: 100, VX: 25, Facing: 1, OwnerID: 2, ShooterID: 2, ShotNo: 1, Alpha: 1, Time: 1}
	unseen := Bullet{Kind: BulletNormal, X: 200, Y: 100, VX: 25, Facing: 1, OwnerID: 2, ShooterID: 2, ShotNo: 2, Alpha: 1, Time: 1}
	other := Bullet{Kind: BulletNormal, X: 600, Y: 100, VX: -25, Facing: -1, OwnerID: 1, ShooterID: 1, ShotNo: 1, Alpha: 1, Time: 1}
	base.ShotsFired = 2
	for k := 0; k < 4; k++ {
		g.bullets = append(g.bullets[:0], hostCopy, unseen, other)
		g.flashes = append(g.flashes[:0], MuzzleFlash{Alpha: 1, ShooterID: 2, ShotNo: 1}, MuzzleFlash{Alpha: 1, ShooterID: 2, ShotNo: 2})
		g.netClientSFXPending = g.netClientSFXPending[:0]
		if k == 0 {
			g.netClientSFXPending = append(g.netClientSFXPending,
				netSFXEvent{Seq: 1, Name: "pistol.wav", Shooter: 2, ShotNo: 1},
				netSFXEvent{Seq: 2, Name: "pistol.wav", Shooter: 2, ShotNo: 2},
				netSFXEvent{Seq: 3, Name: "hit1.wav"})
		}
		g.netShots.noteBase(&base, uint32(10+k), OriginalMap1())
		g.updateNetShots(2)
		if n, _ := ownShotBullets(g, 1); n != 1 {
			t.Fatalf("tick %d: %d bullets of shot 1 drawn", k, n)
		}
		for _, b := range g.bullets {
			if b.ShotNo == 1 && b.ShooterID == 2 && b.X == hostCopy.X {
				t.Fatalf("tick %d: host copy of a shown shot drawn", k)
			}
		}
		if n, _ := ownShotBullets(g, 2); n != 1 {
			t.Fatalf("tick %d: shot 2 (not shown by the guest) drawn %d times", k, n)
		}
		found := false
		for _, b := range g.bullets {
			if b.ShooterID == 1 {
				found = true
			}
		}
		if !found {
			t.Fatal("another player's bullet with the same shot number was hidden")
		}
		flashes := 0
		for _, f := range g.flashes {
			if f.ShooterID == 2 && f.ShotNo == 1 {
				flashes++
			}
		}
		if flashes > 1 {
			t.Fatalf("tick %d: %d flashes of shot 1", k, flashes)
		}
		if k == 0 {
			if len(g.netClientSFXPending) != 2 || g.netClientSFXPending[0].ShotNo != 2 || g.netClientSFXPending[1].Name != "hit1.wav" {
				t.Fatalf("sounds to play %+v", g.netClientSFXPending)
			}
		}
	}
	st := g.netShots.stats
	if st.soundsLocal != 1 || st.echoes != 1 || st.soundsHost != 1 || st.confirmed != 1 || st.rejected != 0 {
		t.Errorf("stats %+v", st)
	}
	// Shot 3, heard from the host before the guest predicted it (and before
	// a snapshot shows it), is not shown or played again by the guest.
	g.bullets = g.bullets[:0]
	g.netClientSFXPending = append(g.netClientSFXPending[:0], netSFXEvent{Seq: 4, Name: "pistol.wav", Shooter: 2, ShotNo: 3})
	g.netShots.noteBase(&base, 14, OriginalMap1())
	g.updateNetShots(2)
	g.netShots.fx.begin(0)
	g.netShots.fx.shots = append(g.netShots.fx.shots, netPredictedShot{no: 3, weapon: 1, sound: true, seq: 15})
	g.netShots.noteBase(&base, 14, OriginalMap1())
	g.updateNetShots(2)
	if st := g.netShots.stats; st.soundsLocal != 1 || st.local != 1 || st.soundsHost != 2 {
		t.Errorf("shot heard from the host shown again: %+v", st)
	}
}

// predictStepFX hands out exactly what the host's weapon step creates, and
// the prediction itself is unchanged by collecting it.
func TestPredictStepFXMatchesHostShot(t *testing.T) {
	g := newFeelHostGame()
	shotSimSetup(g)
	p := g.players[1]
	pred, plain := *p, *p
	env := &netPredictEnv{arena: g.customRuntimeArena()}
	var fx netPredictFX
	fx.begin(0)
	for k := 0; k < 120; k++ {
		in := PlayerInputState{Shoot: k%9 < 2}
		p.RemoteInput = in
		before := len(g.bullets)
		shots := p.ShotsFired
		if err := g.Update(); err != nil {
			t.Fatal(err)
		}
		nfx := len(fx.bullets)
		if !predictStepFX(&pred, in, env, &fx) || !predictStep(&plain, in, env) {
			t.Fatal("prediction refused")
		}
		if pred.X != plain.X || pred.VX != plain.VX || pred.ShotsFired != plain.ShotsFired {
			t.Fatalf("tick %d: collecting shots changed the prediction", k)
		}
		if pred.ShotsFired != p.ShotsFired {
			t.Fatalf("tick %d: predicted %d shots, host %d", k, pred.ShotsFired, p.ShotsFired)
		}
		if p.ShotsFired > shots {
			if len(fx.bullets)-nfx != 1 || fx.bullets[len(fx.bullets)-1].ShotNo != p.ShotsFired || fx.bullets[len(fx.bullets)-1].ShooterID != 2 {
				t.Fatalf("tick %d: predicted bullets %+v", k, fx.bullets[nfx:])
			}
			found := false
			for _, b := range g.bullets {
				if b.ShotNo == p.ShotsFired && b.ShooterID == 2 {
					found = true
				}
			}
			if !found && len(g.bullets) > before {
				t.Fatalf("tick %d: host bullet not tagged", k)
			}
		}
	}
	if len(fx.shots) < 3 {
		t.Fatalf("only %d shots", len(fx.shots))
	}
}
