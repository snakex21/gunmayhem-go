package game

import (
	"fmt"
	"math"
	"os"
	"sort"
	"testing"
	"time"
)

// netplay_shot_latency_test.go: how long a guest's own shot takes to show,
// measured on the whole guest Game against a real host Game in simulated
// time (runGuestGameSim: latency, jitter, TCP retransmit stalls).
//
// For every trigger press of the guest:
//   flash   - guest ticks until a muzzle flash of that shot is drawn
//   bullet  - guest ticks until a bullet of that shot is drawn
//   host    - ms until the host fires the shot
//   sound   - ms until the shot's sound plays on the guest
//   confirm - ms until the guest has the host's confirmation (F6 stat)
//
// Before shot prediction (protocol 29), same harness and seeds: flash and
// bullet 2 / 5 / 8 ticks at RTT 30 / 80 / 150 (jitter 5 / 20 / 40), 15
// ticks with 1 % loss, 19 ticks (633 ms) for a guest that keeps moving
// with 2 % loss; the sound came with the host's snapshot (RTT + queue).

type shotLatency struct {
	flashTicks, bulletTicks    []float64
	hostMS, soundMS, confirmMS []float64
	presses, hostShots         int
	maxCopies                  int // most bullets of one shot drawn at once
	queue                      []float64
	stats                      netShotStats
}

// tapScript presses fire for hold ticks every period ticks from first,
// after turning left (away from player 1, see shotSimSetup).
func tapScript(first, period, hold int) feelScript {
	return func(k int) PlayerInputState {
		if k < first {
			return PlayerInputState{Left: k >= 10 && k < 12}
		}
		return PlayerInputState{Shoot: (k-first)%period < hold}
	}
}

// shotSimSetup puts player 1 to the right of the guest, out of the way of
// its shots to the left (recoil walks the guest right).
func shotSimSetup(host *Game) {
	host.players[0].X = 860
}

func measureShotLatency(t *testing.T, cfg guestSimConfig) shotLatency {
	t.Helper()
	if cfg.setup == nil {
		cfg.setup = shotSimSetup
	}
	var res shotLatency
	var pressAt []float64 // guest ms of each press
	var pressTick []int
	hostShots := 0
	guestTick := 0
	sounds := 0
	confirmed := 0
	script := cfg.script
	cfg.hostHook = func(now float64, host *Game, replay *netInputReplay) {
		res.queue = append(res.queue, float64(len(replay.queue)))
		p := host.players[1]
		for hostShots < p.ShotsFired {
			hostShots++
			if hostShots <= len(pressAt) {
				res.hostMS = append(res.hostMS, now-pressAt[hostShots-1])
			}
		}
	}
	flashDone, bulletDone := map[int]bool{}, map[int]bool{}
	var guest *Game
	cfg.guestHook = func(now float64, g *Game, arrived []guestSimSnapshot) {
		guest = g
		k := guestTick
		guestTick++
		in, prev := script(k), PlayerInputState{}
		if k > 0 {
			prev = script(k - 1)
		}
		if in.Shoot && !prev.Shoot {
			pressAt = append(pressAt, now)
			pressTick = append(pressTick, k)
			res.presses++
		}
		st := g.netShots.stats
		for sounds < st.soundsLocal+st.soundsHost {
			sounds++
			if sounds <= len(pressAt) {
				res.soundMS = append(res.soundMS, now-pressAt[sounds-1])
			}
		}
		for confirmed < st.confirmed {
			confirmed++
			res.confirmMS = append(res.confirmMS, st.lastConfirmMS)
		}
		copies := map[int]int{}
		for _, b := range g.bullets {
			if b.ShooterID == 2 && b.ShotNo > 0 && !b.Dead {
				copies[b.ShotNo]++
			}
		}
		for no, n := range copies {
			res.maxCopies = max(res.maxCopies, n)
			if i := no - 1; i < len(pressTick) && !bulletDone[i] {
				bulletDone[i] = true
				res.bulletTicks = append(res.bulletTicks, float64(k-pressTick[i]))
			}
		}
		for _, f := range g.flashes {
			if i := f.ShotNo - 1; f.ShooterID == 2 && i >= 0 && i < len(pressTick) && !flashDone[i] && f.Alpha > 0.5 {
				flashDone[i] = true
				res.flashTicks = append(res.flashTicks, float64(k-pressTick[i]))
			}
		}
	}
	runGuestGameSim(t, cfg)
	res.hostShots = hostShots
	if guest != nil {
		res.stats = guest.netShots.stats
	}
	return res
}

func median(a []float64) float64 {
	if len(a) == 0 {
		return math.NaN()
	}
	b := append([]float64(nil), a...)
	sort.Float64s(b)
	return b[len(b)/2]
}

func maxOf(a []float64) float64 {
	m := math.Inf(-1)
	for _, v := range a {
		m = math.Max(m, v)
	}
	return m
}

func (r shotLatency) String() string {
	return fmt.Sprintf("presses %d, host shots %d; flash %.0f ticks (max %.0f), bullet %.0f ticks (max %.0f), sound +%.0f ms (max %.0f); host fires +%.0f ms (max %.0f), confirmed +%.0f ms (max %.0f); host input queue median %.0f max %.0f; local %d confirmed %d rejected %d, sounds local %d host %d echoes skipped %d, max copies %d",
		r.presses, r.hostShots, median(r.flashTicks), maxOf(r.flashTicks), median(r.bulletTicks), maxOf(r.bulletTicks), median(r.soundMS), maxOf(r.soundMS),
		median(r.hostMS), maxOf(r.hostMS), median(r.confirmMS), maxOf(r.confirmMS), median(r.queue), maxOf(r.queue),
		r.stats.local, r.stats.confirmed, r.stats.rejected, r.stats.soundsLocal, r.stats.soundsHost, r.stats.echoes, r.maxCopies)
}

// TestGuestShotLatencyOverInternet: the guest's own muzzle flash, bullet and
// shot sound appear on the tick the trigger is pressed (client-side shot
// prediction), at RTT 30/80/150 with jitter, with no duplicate bullet or
// sound, every shot is confirmed by the host, and the host fires every press
// about half a round trip later.
func TestGuestShotLatencyOverInternet(t *testing.T) {
	cases := []struct {
		name        string
		rtt, jitter float64
		loss        float64
		walk        bool
		hostLimit   float64 // median press -> host shot (ms)
	}{
		{"rtt30 jitter5", 30, 5, 0, false, 0},
		{"rtt80 jitter20", 80, 20, 0, false, 0},
		{"rtt150 jitter40", 150, 40, 0, false, 0},
		{"rtt150 jitter40 loss1%", 150, 40, 0.01, false, 200},
		// Moving all the time with TCP stalls: the host drains the input
		// left queued after a stall (was +326 ms median, 6 frames queued).
		{"rtt150 jitter40 loss2% walking", 150, 40, 0.02, true, 260},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			script := tapScript(60, 50, 2)
			if c.walk {
				taps := script
				script = func(k int) PlayerInputState {
					in := taps(k)
					seg := (k / 40) % 4
					in.Right, in.Left = seg == 0, seg == 2
					in.Up = k%40 == 30
					return in
				}
			}
			r := measureShotLatency(t, guestSimConfig{rttMS: c.rtt, jitterMS: c.jitter, loss: c.loss, seed: 11, ticks: 1200, script: script})
			t.Log(r)
			if r.presses < 20 || r.hostShots != r.presses {
				t.Fatalf("%d presses, host fired %d shots", r.presses, r.hostShots)
			}
			if len(r.flashTicks) != r.presses || maxOf(r.flashTicks) != 0 {
				t.Errorf("own muzzle flash not on the press tick: %v", r.flashTicks)
			}
			if len(r.bulletTicks) != r.presses || maxOf(r.bulletTicks) != 0 {
				t.Errorf("own bullet not on the press tick: %v", r.bulletTicks)
			}
			if r.maxCopies != 1 {
				t.Errorf("up to %d bullets of one pistol shot drawn at once", r.maxCopies)
			}
			if len(r.soundMS) != r.presses || maxOf(r.soundMS) != 0 || r.stats.soundsHost != 0 || r.stats.echoes != r.presses {
				t.Errorf("shot sounds: local %d, host %d, echoes skipped %d for %d presses; delays %v",
					r.stats.soundsLocal, r.stats.soundsHost, r.stats.echoes, r.presses, r.soundMS)
			}
			if r.stats.confirmed != r.presses || r.stats.rejected != 0 {
				t.Errorf("%d shots confirmed, %d rejected, for %d presses", r.stats.confirmed, r.stats.rejected, r.presses)
			}
			// The host fires about half a round trip after the press:
			// one-way latency + jitter + up to one host tick, plus a tick.
			limit := c.rtt/2 + c.jitter + 2*simTickMS
			if c.hostLimit > 0 {
				limit = c.hostLimit
			}
			if median(r.hostMS) > limit {
				t.Errorf("host fires %.0f ms after the press (limit %.0f)", median(r.hostMS), limit)
			}
		})
	}
}

// TestLiveGuestShotsOverCloudflare: the guest's own shots through a real
// Quick Tunnel (GMT1 code, Cloudflare edge, WSS). Needs
// GUNMAYHEM_LIVE_TUNNEL_TEST=1 and GUNMAYHEM_CLOUDFLARED. Logs the shot
// latency (press -> host confirmation, the F6 stat) and what the guest saw
// before shot prediction: the host's copy only after the playout delay too.
func TestLiveGuestShotsOverCloudflare(t *testing.T) {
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
	shotSimSetup(host)
	seconds := float64(liveEnvInt("GUNMAYHEM_LIVE_SECONDS", 40))
	script := tapScript(60, 23, 2)
	r := driveGuestFeel(t, host, guest, feelConfig{seconds: seconds, script: script, guestClock: time.Second / TicksPerSecond * 999 / 1000})
	rtt, _ := guest.netplay.hostRTTMillis()
	_, delay := guest.netplay.playout.stats()
	st := guest.netShots.stats
	presses := 0
	for i := 1; i < len(r.samples); i++ {
		if r.samples[i].in.Shoot && !r.samples[i-1].in.Shoot {
			presses++
		}
	}
	host.netplay.peersMu.RLock()
	var in netInputStats
	for _, p := range host.netplay.peers {
		in = p.inputStats()
	}
	host.netplay.peersMu.RUnlock()
	t.Logf("live: rtt %d ms, playout delay %d ticks; presses %d, shown at once %d, confirmed %d, rejected %d; shot latency (press -> host confirmed) last %.0f ms avg %.0f ms; host copy visible without prediction ~%.0f ms; sounds local %d host %d echoes skipped %d; host input queue %d dropped %d",
		rtt, delay, presses, st.local, st.confirmed, st.rejected, st.lastConfirmMS, st.avgConfirmMS, st.avgConfirmMS+float64(delay)*1000/TicksPerSecond,
		st.soundsLocal, st.soundsHost, st.echoes, in.queued, in.dropped)
	if st.local == 0 || st.confirmed < st.local*9/10 {
		t.Errorf("guest showed %d shots, host confirmed %d", st.local, st.confirmed)
	}
}
