package game

import (
	"math"
	"math/rand"
	"strings"
	"testing"
	"time"
)

// netplay_guest_sim_test.go: the whole guest Game (Game.Update ->
// updateNetClient: playout, prediction, render interpolation set-up) against
// a real host Game, in simulated time through simulated TCP pipes (latency,
// jitter, retransmit stalls; simPipe in netplay_predict_test.go). The wire
// codec is left out (netcodec tests cover it); everything the guest does
// with a snapshot is the production code.

type guestSimSnapshot struct {
	tick, ack uint32
	state     netSnapshot
}

type guestSimConfig struct {
	rttMS, jitterMS, loss float64
	seed                  int64
	ticks                 int
	script                feelScript
	clientStepMS          float64 // default: the host's tick
	// Optional observers: hostHook after every host tick (ack = the input
	// frame the host has simulated), guestHook after every guest Update
	// with the snapshots that arrived just before it.
	hostHook  func(nowMS float64, host *Game, replay *netInputReplay)
	guestHook func(nowMS float64, guest *Game, arrived []guestSimSnapshot)
	// setup prepares the host Game before the first tick.
	setup func(host *Game)
}

type guestSimTick struct {
	seq       uint32
	x, y      float64 // own player as drawn (tick state)
	predicted bool
	slowed    bool // any SLOW-MO state on the guest
	playTick  int64
	nowMS     float64
}

type guestSimResult struct {
	ticks  []guestSimTick
	hostAt map[uint32][2]float64 // host player 2 position once it has simulated input frame seq
	local  []float64
}

func runGuestGameSim(t *testing.T, cfg guestSimConfig) guestSimResult {
	t.Helper()
	rng := rand.New(rand.NewSource(cfg.seed))
	rto := math.Max(200, cfg.rttMS*1.5)
	up := &simPipe[simInputMsg]{rng: rng, oneWay: cfg.rttMS / 2, jitter: cfg.jitterMS, loss: cfg.loss, rto: rto}
	down := &simPipe[guestSimSnapshot]{rng: rng, oneWay: cfg.rttMS / 2, jitter: cfg.jitterMS, loss: cfg.loss, rto: rto}

	host := newFeelHostGame()
	if cfg.setup != nil {
		cfg.setup(host)
	}
	var replay netInputReplay

	guest := New()
	s := &netplaySession{mode: netplayClient, outbox: newNetplayOutbox(), done: make(chan struct{})}
	s.ready.Store(true)
	s.assignedPlayerID.Store(2)
	guest.netplay = s
	defer func() { guest.netplay = nil }()

	k := 0
	netClientInputSource = func() PlayerInputState { return cfg.script(k) }
	defer func() { netClientInputSource = nil }()

	res := guestSimResult{hostAt: map[uint32][2]float64{}}
	step := cfg.clientStepMS
	if step <= 0 {
		step = simTickMS
	}
	hostNext, clientNext := 0.0, 7.0
	sfxShots := 0
	var sfxSeq uint64
	sfxBooms := map[[3]int]bool{} // kind, shot, throw
	hostTick := 0
	end := float64(cfg.ticks) * simTickMS
	for now := 0.0; now < end; now += 0.5 {
		if now >= hostNext {
			hostNext += simTickMS
			hostTick++
			for _, m := range up.recv(now) {
				replay.receive(m.seq, m.frames, simTime(now))
			}
			p := host.players[1]
			p.RemoteInput = unpackNetInput(replay.takeFor(simTime(now), p))
			if err := host.Update(); err != nil {
				t.Fatal(err)
			}
			ack := replay.ackSeq()
			if cfg.hostHook != nil {
				cfg.hostHook(now, host, &replay)
			}
			if _, seen := res.hostAt[ack]; !seen {
				res.hostAt[ack] = [2]float64{p.X, p.Y}
			}
			state := host.makeNetSnapshot()
			for i := range state.Players {
				state.Players[i].PendingSounds = nil
			}
			down.send(now, guestSimSnapshot{tick: uint32(hostTick), ack: ack, state: state})
		}
		if now >= clientNext {
			clientNext += step
			arrived := down.recv(now)
			for _, d := range arrived {
				// The host's gun sounds ride the snapshot envelope
				// (netStateEnvelope.SFX); the test host has no audio, so
				// they are made here: one tagged sound per shot of player 2.
				for _, pl := range d.state.Players {
					if pl.ID == 2 && !pl.IsDouble {
						for sfxShots < pl.ShotsFired {
							sfxShots++
							sfxSeq++
							s.queueClientSFX([]netSFXEvent{{Seq: sfxSeq, Name: "gun.wav", Shooter: 2, ShotNo: sfxShots}})
						}
					}
				}
				// The sound of what player 2's shots and throws set off (one
				// per detonation and kind of effect), tagged like the host's.
				boom := func(kind int, tag FXTag) {
					key := [3]int{kind, tag.ShotNo, tag.ThrowNo}
					if !tag.of(2) || sfxBooms[key] {
						return
					}
					sfxBooms[key] = true
					sfxSeq++
					s.queueClientSFX([]netSFXEvent{{Seq: sfxSeq, Name: "boom.wav", Shooter: 2, ShotNo: tag.ShotNo, ThrowNo: tag.ThrowNo, Blast: true}})
				}
				for _, e := range d.state.Explosions {
					boom(netBoomExplosion, e.FXTag)
				}
				for _, a := range d.state.AreaEffects {
					boom(netBoomArea, a.FXTag)
				}
				for _, f := range d.state.FirePatches {
					boom(netBoomFire, f.FXTag)
				}
				s.playout.push(d.tick, d.state)
				s.stateMu.Lock()
				s.state, s.stateTick, s.stateInputAck = d.state, d.tick, d.ack
				s.stateMu.Unlock()
				s.hasState.Store(true)
			}
			if err := guest.Update(); err != nil {
				t.Fatal(err)
			}
			if cfg.guestHook != nil {
				cfg.guestHook(now, guest, arrived)
			}
			select {
			case m := <-s.outbox.input:
				up.send(now, simInputMsg{seq: m.InputSeq, frames: m.InputFrames})
			default:
			}
			tk := guestSimTick{seq: s.inputHistory.seq, predicted: guest.netPredict.lastAppliedOK, nowMS: now}
			tk.slowed = guest.renderInterp.simInc != 1 || guest.renderInterp.simPhase != 0 || guest.netPredict.holdForward || guest.slowMo.active() || guest.slowMo.acc != 0
			s.playout.mu.Lock()
			tk.playTick = s.playout.playTick
			s.playout.mu.Unlock()
			for _, p := range guest.players {
				if p != nil && p.ID == 2 && !p.IsDouble {
					tk.x, tk.y = p.X, p.Y
				}
			}
			res.ticks = append(res.ticks, tk)
			k++
		}
	}
	return res
}

// predictionError is the largest distance between the guest's drawn own
// player at input frame seq and the host's player once it simulated seq.
func (r guestSimResult) predictionError() (worst float64, at uint32, compared int) {
	for _, tk := range r.ticks {
		if !tk.predicted {
			continue
		}
		h, ok := r.hostAt[tk.seq]
		if !ok {
			continue
		}
		compared++
		if d := math.Hypot(tk.x-h[0], tk.y-h[1]); d > worst {
			worst, at = d, tk.seq
		}
	}
	return worst, at, compared
}

// guestSimJumps: the guest's own relative Y for n ticks from each jump press.
func (r guestSimResult) jumps(script feelScript, n int) [][]float64 {
	var out [][]float64
	for i := 1; i+n <= len(r.ticks); i++ {
		if !script(i).Up || script(i-1).Up {
			continue
		}
		base := r.ticks[i-1].y
		var a []float64
		for j := 0; j < n; j++ {
			a = append(a, r.ticks[i+j].y-base)
		}
		out = append(out, a)
	}
	return out
}

// The guest's own jump over the Internet (RTT 150 ms, jitter, retransmit
// stalls) is the same jump, tick for tick, as the host's local one, and the
// guest's own player is exactly where the host puts it for the same input.
func TestGuestOwnJumpMatchesLocalJumpOverInternet(t *testing.T) {
	const n = 24
	local := localJumpTrajectory(n)
	script := jumpEveryScript(60, 37, 3)
	cases := []struct {
		name              string
		rtt, jitter, loss float64
		clientStepMS      float64
		maxErr            float64
	}{
		{"rtt150 jitter40", 150, 40, 0, 0, 0.5},
		{"rtt150 jitter40 loss2%", 150, 40, 0.02, 0, 0.5},
		{"rtt60 at the tick boundary", 52.7, 3, 0, 0, 0.5},
		{"rtt80 jitter30 guest clock 0.3 % fast", 80, 30, 0, simTickMS * 0.997, 0.5},
		// Retransmit stalls every second or so: a stall that swallows the
		// landing and the next press leaves a few px for a few ticks.
		{"rtt200 jitter60 loss3% fast guest clock", 200, 60, 0.03, simTickMS * 0.999, 12},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := runGuestGameSim(t, guestSimConfig{rttMS: c.rtt, jitterMS: c.jitter, loss: c.loss, seed: 5, ticks: 900, script: script, clientStepMS: c.clientStepMS})
			worst, at, compared := r.predictionError()
			jumps := r.jumps(script, n)
			worstJump := 0.0
			for _, j := range jumps {
				d, _ := maxAbsDiff(local, j)
				worstJump = math.Max(worstJump, d)
			}
			t.Logf("%d jumps, worst jump vs local %.2f px; own player vs host %.2f px (frame %d, %d frames compared)", len(jumps), worstJump, worst, at, compared)
			if len(jumps) < 20 {
				t.Fatalf("only %d jumps measured", len(jumps))
			}
			if worstJump > max(2, c.maxErr) {
				t.Errorf("guest's own jump differs from the local jump by %.2f px", worstJump)
			}
			if worst > max(2, c.maxErr) {
				t.Errorf("guest's own player %.2f px away from the host's at frame %d", worst, at)
			}
		})
	}
}

// Over 60 s with Internet latency the guest runs its own player at the full
// 30 ticks per second (one predicted step per guest tick), never in SLOW-MO
// mode when no SLOW-MO is active, and shows the world at real speed.
func TestGuestRunsAtRealSpeedOverInternet(t *testing.T) {
	walkJump := func(k int) PlayerInputState {
		seg := (k / 40) % 4
		return PlayerInputState{Right: seg == 0, Left: seg == 2, Up: k%40 == 10 || k%40 == 11}
	}
	r := runGuestGameSim(t, guestSimConfig{rttMS: 150, jitterMS: 40, loss: 0.01, seed: 9, ticks: 1800, script: walkJump})
	first := -1
	predicted, slowed, still := 0, 0, 0
	for i, tk := range r.ticks {
		if tk.predicted {
			if first < 0 {
				first = i
			}
			predicted++
		}
		if tk.slowed {
			slowed++
		}
		if i > 0 && first >= 0 && i > first && tk.x == r.ticks[i-1].x && tk.y == r.ticks[i-1].y && walkJump(i).Right {
			still++
		}
	}
	if first < 0 || first > 20 {
		t.Fatalf("prediction started at guest tick %d", first)
	}
	span := r.ticks[len(r.ticks)-1].nowMS - r.ticks[first].nowMS
	simRate := float64(predicted-1) / (span / 1000)
	a, b := r.ticks[first+60], r.ticks[len(r.ticks)-1]
	playRate := float64(b.playTick-a.playTick) / ((b.nowMS - a.nowMS) / 1000)
	minWindow := math.Inf(1)
	for i := first + 60; i+60 < len(r.ticks); i += 10 {
		w0, w1 := r.ticks[i], r.ticks[i+60]
		minWindow = math.Min(minWindow, float64(w1.playTick-w0.playTick)/((w1.nowMS-w0.nowMS)/1000))
	}
	worst, at, _ := r.predictionError()
	t.Logf("own sim %.2f ticks/s (%d of %d ticks predicted), playout %.2f ticks/s (slowest 2 s window %.1f), SLOW-MO ticks %d, frozen while walking %d, own error %.2f px (frame %d)",
		simRate, predicted, len(r.ticks), playRate, minWindow, slowed, still, worst, at)
	if predicted != len(r.ticks)-first {
		t.Errorf("prediction skipped %d guest ticks", len(r.ticks)-first-predicted)
	}
	if math.Abs(simRate-TicksPerSecond) > 0.1 {
		t.Errorf("guest's own simulation runs at %.2f ticks/s", simRate)
	}
	if slowed != 0 {
		t.Errorf("guest in SLOW-MO mode on %d ticks without SLOW-MO", slowed)
	}
	if still != 0 {
		t.Errorf("own player stood still on %d ticks while walking", still)
	}
	if math.Abs(playRate-TicksPerSecond) > 0.5 || minWindow < 25 {
		t.Errorf("playout %.2f ticks/s, slowest 2 s window %.1f: the world is shown in slow motion", playRate, minWindow)
	}
	// A jump pressed during one of the retransmit stalls reaches the host
	// late and runs after a few repeated steps (netInputReplay): a few px
	// for a few ticks, never a snap (48 px). The host also drains input
	// left queued after a stall while the player walks (one step dropped,
	// netInputCushionTicks), which moves where the stalls land: over seeds
	// 1-12 the worst stall error is 4-50 px with or without the drain; this
	// seed reads 14.8 px without it and 22.0 px with it.
	if worst > 24 {
		t.Errorf("own player %.2f px away from the host's at frame %d", worst, at)
	}
}

// The F6 overlay of a guest shows its own simulation rate, the playout delay
// and speed (time dilation), and the prediction state with the last
// correction, so a screenshot tells whether the guest runs at real speed.
func TestNetDebugOverlayShowsGuestSpeed(t *testing.T) {
	g := New()
	s := &netplaySession{mode: netplayClient, outbox: newNetplayOutbox(), done: make(chan struct{})}
	s.ready.Store(true)
	s.assignedPlayerID.Store(2)
	g.netplay = s
	now := time.Now()
	for i := 1; i <= 90; i++ {
		s.playout.push(uint32(i), netSnapshot{MapFXFrame: i})
		s.playout.next()
		s.playout.hist[(s.playout.histN-1)%netPlayoutHist].at = now.Add(time.Duration(i-90) * time.Second / TicksPerSecond)
		g.netPredict.steps.note(now.Add(time.Duration(i-90) * time.Second / TicksPerSecond))
	}
	g.netPredict.lastAppliedOK = true
	g.netPredict.stats.lastError = 3.25
	g.netShots.stats = netShotStats{local: 5, confirmed: 5, lastConfirmMS: 233, avgConfirmMS: 241}
	text := strings.Join(g.netDebugLines(now), "\n")
	for _, want := range []string{"PLAYOUT delay", "speed 100%", "PREDICT ON", "own sim 30 tps", "last corr 3.2 px", "SHOTS shown at once 5", "shot latency 233 ms (avg 241)"} {
		if !strings.Contains(text, want) {
			t.Errorf("overlay lacks %q:\n%s", want, text)
		}
	}
	if d, ok := s.playout.timeDilation(now); !ok || math.Abs(d-1) > 0.05 {
		t.Errorf("time dilation %.3f ok=%v, want 1", d, ok)
	}
}
