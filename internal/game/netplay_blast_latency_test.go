package game

import (
	"fmt"
	"math"
	"os"
	"testing"
	"time"
)

// netplay_blast_latency_test.go: how late a guest sees what its own rockets
// and throwables set off, and its own throws, measured on the whole guest
// Game against a host Game (runGuestGameSim). It uses only what a guest
// draws, so the same measurement runs on builds without the prediction.
//
// Before guest detonation and throw prediction (protocol 30, same harness,
// seed 3, RTT 150 ms, jitter 40 ms): the PIAT round vanished at its impact
// and its explosion appeared 8 ticks (267 ms; max 8, 15 rounds) later; a
// thrown Mk 2 grenade appeared 8 ticks after the release and went off 66
// ticks after it (its fuse is 58). Now: 0, 0 and 58 ticks.

type boomLatency struct {
	impactToBoom  []float64 // own projectile gone -> explosion drawn (ticks)
	releaseToShow []float64 // throw released -> own throwable drawn (ticks)
	releaseToBoom []float64 // throw released -> its detonation drawn (ticks)
	fuseToBoom    []float64 // own throwable gone -> its detonation drawn (ticks)
	booms         int       // detonations drawn (births)
	maxAtOnce     int       // most explosions/clouds near one point at once
}

func (r boomLatency) String() string {
	return fmt.Sprintf("projectile impact -> explosion %.0f ticks (max %.0f, %d); release -> throwable shown %.0f ticks (max %.0f, %d); release -> detonation %.0f ticks (max %.0f); throwable gone -> detonation %.0f ticks (max %.0f, %d); detonations drawn %d, most at one point %d",
		median(r.impactToBoom), maxOf(r.impactToBoom), len(r.impactToBoom), median(r.releaseToShow), maxOf(r.releaseToShow), len(r.releaseToShow), median(r.releaseToBoom), maxOf(r.releaseToBoom),
		median(r.fuseToBoom), maxOf(r.fuseToBoom), len(r.fuseToBoom), r.booms, r.maxAtOnce)
}

// turnTapScript taps fire every period ticks from first, turning around
// (one tick of LEFT or RIGHT) before every shot, so a heavy recoil never
// walks the player off the map.
func turnTapScript(first, period int) feelScript {
	return func(k int) PlayerInputState {
		if k < first {
			return PlayerInputState{Left: k >= 10 && k < 12}
		}
		n, at := (k-first)/period, (k-first)%period
		turn := at == period-4
		return PlayerInputState{Shoot: at == 0, Left: turn && n%2 == 1, Right: turn && n%2 == 0}
	}
}

// throwScript holds the throw key for hold ticks every period ticks, turning
// around (one tick of LEFT or RIGHT) before every throw.
func throwScript(first, period, hold int) feelScript {
	return func(k int) PlayerInputState {
		if k < first {
			return PlayerInputState{Left: k >= 10 && k < 12}
		}
		n, at := (k-first)/period, (k-first)%period
		turn := at == period-4
		return PlayerInputState{Grenade: at < hold, Left: turn && n%2 == 1, Right: turn && n%2 == 0}
	}
}

func equipThrowable(kind int) func(*Game) {
	return func(g *Game) {
		shotSimSetup(g)
		p := g.players[1]
		p.ThrowableType = kind
		p.Grenades = 999
	}
}

// boomPoint is a detonation effect drawn on the guest (explosion, cloud or
// fire strip), keyed by its rounded position.
type boomPoint struct{ x, y int }

func guestBoomPoints(g *Game) map[boomPoint]int {
	out := map[boomPoint]int{}
	for _, e := range g.explosions {
		if e.Life > 0 {
			out[boomPoint{int(math.Round(e.X)), int(math.Round(e.Y))}]++
		}
	}
	for _, a := range g.areaEffects {
		if !a.Dead {
			out[boomPoint{int(math.Round(a.X)), int(math.Round(a.Y))}]++
		}
	}
	firstFire := map[int]bool{}
	for _, f := range g.firePatches {
		// One strip of patches counts once (by its owner's tick of birth).
		if !f.Dead && !firstFire[f.Life] {
			firstFire[f.Life] = true
			out[boomPoint{-1, f.Life}]++
		}
	}
	return out
}

func measureBoomLatency(t *testing.T, cfg guestSimConfig) boomLatency {
	t.Helper()
	var r boomLatency
	k := 0
	prevBullets := map[int]bool{}
	pendingImpact := []int{} // guest ticks of own projectile impacts not yet matched
	pendingRelease := []int{}
	pendingFuse := []int{}
	var releases []int
	prevGrenades := 0
	prevPoints := map[boomPoint]int{}
	script := cfg.script
	cfg.guestHook = func(now float64, g *Game, arrived []guestSimSnapshot) {
		if k > 0 && script(k-1).Grenade && !script(k).Grenade {
			pendingRelease = append(pendingRelease, k)
			releases = append(releases, k)
		}
		bullets := map[int]bool{}
		for _, b := range g.bullets {
			if b.ShooterID == 2 && b.ShotNo > 0 && !b.Dead {
				bullets[b.ShotNo] = true
			}
		}
		for no := range prevBullets {
			if !bullets[no] {
				pendingImpact = append(pendingImpact, k)
			}
		}
		prevBullets = bullets
		grenades := 0
		for _, gr := range g.grenades {
			if gr.OwnerID == 2 && !gr.Dead {
				grenades++
			}
		}
		for i := prevGrenades; i < grenades && len(pendingRelease) > 0; i++ {
			r.releaseToShow = append(r.releaseToShow, float64(k-pendingRelease[0]))
			pendingRelease = pendingRelease[1:]
		}
		for i := grenades; i < prevGrenades; i++ {
			pendingFuse = append(pendingFuse, k)
		}
		prevGrenades = grenades
		points := guestBoomPoints(g)
		for p, n := range points {
			r.maxAtOnce = max(r.maxAtOnce, n)
			if prevPoints[p] > 0 {
				continue
			}
			r.booms++
			switch {
			case len(pendingImpact) > 0:
				r.impactToBoom = append(r.impactToBoom, float64(k-pendingImpact[0]))
				pendingImpact = pendingImpact[1:]
			case len(pendingFuse) > 0:
				r.fuseToBoom = append(r.fuseToBoom, float64(k-pendingFuse[0]))
				pendingFuse = pendingFuse[1:]
				if len(releases) > 0 {
					r.releaseToBoom = append(r.releaseToBoom, float64(k-releases[0]))
					releases = releases[1:]
				}
			}
		}
		prevPoints = points
		k++
	}
	runGuestGameSim(t, cfg)
	return r
}

// TestGuestOwnBoomLatency logs (and, with prediction, checks) how late the
// guest sees its own PIAT explosions and frag grenade throws and blasts.
func TestGuestOwnBoomLatency(t *testing.T) {
	piat := measureBoomLatency(t, guestSimConfig{rttMS: 150, jitterMS: 40, seed: 3, ticks: 1100, script: turnTapScript(60, 70), setup: equipGuest(88)})
	t.Logf("PIAT: %v", piat)
	frag := measureBoomLatency(t, guestSimConfig{rttMS: 150, jitterMS: 40, seed: 3, ticks: 900, script: throwScript(60, 90, 12), setup: equipThrowable(ThrowableMk2)})
	t.Logf("Mk 2 grenade: %v", frag)
	if len(piat.impactToBoom) < 10 || len(frag.releaseToShow) < 8 || len(frag.fuseToBoom) < 8 {
		t.Fatalf("too few samples: %v / %v", piat, frag)
	}
	if maxOf(piat.impactToBoom) > 0 || maxOf(frag.releaseToShow) > 0 || maxOf(frag.fuseToBoom) > 0 {
		t.Errorf("own detonations or throws not shown at once")
	}
	if piat.maxAtOnce > 1 || frag.maxAtOnce > 1 {
		t.Errorf("a detonation drawn twice")
	}
}

// TestLiveGuestBoomsOverCloudflare: the guest's own PIAT explosions and
// frag grenade throws through a real Quick Tunnel (GMT1 code, Cloudflare
// edge, WSS). Needs GUNMAYHEM_LIVE_TUNNEL_TEST=1 and GUNMAYHEM_CLOUDFLARED.
// Logs how the guest's detonations and throws were matched with the host's.
func TestLiveGuestBoomsOverCloudflare(t *testing.T) {
	if os.Getenv("GUNMAYHEM_LIVE_TUNNEL_TEST") != "1" {
		t.Skip("set GUNMAYHEM_LIVE_TUNNEL_TEST=1 to run the real Internet tunnel test")
	}
	host, _ := liveStartHost(t)
	defer host.CloseNetplay()
	code, _ := liveWaitForCode(t, host)
	guest, _, took := liveGuestJoin(t, code)
	defer guest.CloseNetplay()
	t.Logf("guest joined through Cloudflare in %v", took.Round(time.Millisecond))
	waitFor(t, "host sees guest", func() bool { return host.netplay.connectedCount() == 1 })
	setupFeelHostGameplay(host)
	equipGuest(88)(host)
	host.players[1].ThrowableType = ThrowableMk2
	host.players[1].Grenades = 999
	seconds := float64(liveEnvInt("GUNMAYHEM_LIVE_SECONDS", 40))
	shots, throws := turnTapScript(60, 70), throwScript(95, 140, 14)
	script := func(k int) PlayerInputState {
		in := shots(k)
		if k >= 95 {
			in.Grenade = throws(k).Grenade
		}
		return in
	}
	driveGuestFeel(t, host, guest, feelConfig{seconds: seconds, script: script, guestClock: time.Second / TicksPerSecond * 999 / 1000})
	rtt, _ := guest.netplay.hostRTTMillis()
	_, delay := guest.netplay.playout.stats()
	st := guest.netShots.stats
	hp := host.players[1]
	t.Logf("live: rtt %d ms, playout delay %d ticks; host fired %d rounds, threw %d; guest shots shown %d confirmed %d rejected %d; throws shown %d confirmed %d rejected %d off path %d; detonations shown %d matched %d from the host %d; detonation sounds local %d host echoes skipped %d host played %d",
		rtt, delay, hp.ShotsFired, hp.ThrowsMade, st.local, st.confirmed, st.rejected, st.throwsLocal, st.throwsConfirmed, st.throwsRejected, st.throwsOffPath,
		st.boomsLocal, st.boomsMatched, st.boomsHost, st.boomSoundsLocal, st.boomEchoes, st.boomSoundsHost)
	if st.boomsLocal == 0 || st.throwsLocal == 0 || st.boomsMatched < st.boomsLocal*8/10 {
		t.Errorf("guest showed %d detonations (%d matched) and %d throws", st.boomsLocal, st.boomsMatched, st.throwsLocal)
	}
}
