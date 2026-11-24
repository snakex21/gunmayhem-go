package game

import (
	"math"
	"math/rand"
	"net"
	"os"
	"sync"
	"testing"
	"time"
)

// netplay_guest_feel_test.go: end-to-end measurements of how the match feels
// on an online guest. A real host Game (Game.Update with a host session) and a
// real guest Game (Game.Update -> updateNetClient: playout, prediction, render
// interpolation) talk over loopback TCP through a proxy that adds Internet
// latency, jitter and TCP-like stalls (head-of-line blocking). Both games run
// in real time at 30 TPS on their own clocks.

// latencyLink is one direction of the proxy.
type latencyLink struct {
	oneWay, jitter time.Duration
	stallProb      float64       // per chunk
	stall          time.Duration // added to a stalled chunk (and all behind it)
}

type delayedChunk struct {
	at   time.Time
	data []byte
}

func pumpWithLatency(dst, src net.Conn, cfg latencyLink, rng *rand.Rand, rngMu *sync.Mutex) {
	ch := make(chan delayedChunk, 4096)
	go func() {
		defer close(ch)
		var last time.Time
		buf := make([]byte, 64*1024)
		for {
			n, err := src.Read(buf)
			if n > 0 {
				rngMu.Lock()
				d := cfg.oneWay + time.Duration(rng.Float64()*float64(cfg.jitter))
				if cfg.stallProb > 0 && rng.Float64() < cfg.stallProb {
					d += cfg.stall
				}
				rngMu.Unlock()
				at := time.Now().Add(d)
				if at.Before(last) {
					at = last // TCP delivers in order
				}
				last = at
				ch <- delayedChunk{at: at, data: append([]byte(nil), buf[:n]...)}
			}
			if err != nil {
				return
			}
		}
	}()
	for c := range ch {
		if w := time.Until(c.at); w > 0 {
			time.Sleep(w)
		}
		if _, err := dst.Write(c.data); err != nil {
			break
		}
	}
	_ = dst.Close()
	_ = src.Close()
}

// startLatencyProxy forwards one connection to target with the given links.
func startLatencyProxy(t *testing.T, target string, up, down latencyLink, seed int64) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	rng := rand.New(rand.NewSource(seed))
	var rngMu sync.Mutex
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s, err := net.Dial("tcp", target)
			if err != nil {
				_ = c.Close()
				continue
			}
			go pumpWithLatency(s, c, up, rng, &rngMu)
			go pumpWithLatency(c, s, down, rng, &rngMu)
		}
	}()
	return ln.Addr().String()
}

// feelScript is the guest's keyboard per guest tick.
type feelScript func(k int) PlayerInputState

// jumpEveryScript: stand still, jump (UP held jumpHold ticks) every period
// ticks starting at first.
func jumpEveryScript(first, period, hold int) feelScript {
	return func(k int) PlayerInputState {
		if k < first {
			return PlayerInputState{}
		}
		return PlayerInputState{Up: (k-first)%period < hold}
	}
}

// feelSample is the guest's view after one guest Update.
type feelSample struct {
	at        time.Time
	in        PlayerInputState
	x, y      float64 // own player, tick state (what Draw interpolates to)
	drawY     float64 // own player drawn half way through the tick
	playTick  int64
	predicted bool
	unacked   int
	updateDur time.Duration
	slowed    bool // render or prediction in SLOW-MO mode
}

type feelResult struct {
	samples      []feelSample
	hostTicks    int
	elapsed      time.Duration
	holds, skips int64
	delay        int64
}

type feelConfig struct {
	up, down   latencyLink
	seconds    float64
	script     feelScript
	guestClock time.Duration // guest tick length (default 1/30 s)
	seed       int64
}

func newFeelHostGame() *Game {
	g := New()
	g.screen = screenGameplay
	g.arena = OriginalMap1()
	g.fadeActive = false
	g.CrateON, g.PowerON = false, false
	g.customPlayers[1].Type = 1
	floor := g.arena.Platforms[2].Y
	for i, p := range g.players {
		p.AI = false
		p.RemoteControlled = true
		p.Lives, p.TotalLives = 99, 99
		p.X, p.Y, p.VX, p.VY = 250+float64(i)*200, floor-1, 0, 0
		p.ShieldTime = 0
	}
	return g
}

// runGuestFeel runs host and guest Games over the latency proxy.
func runGuestFeel(t *testing.T, cfg feelConfig) feelResult {
	t.Helper()
	hostSession, err := newHostNetplay("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	host := newFeelHostGame()
	host.netplay = hostSession
	defer host.CloseNetplay()
	hostSession.setAllowedRemotePlayers([5]bool{false, true, true, true, true})
	addr := startLatencyProxy(t, hostSession.listener.Addr().String(), cfg.up, cfg.down, cfg.seed)
	client, err := newClientNetplayWithTimeout(addr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	guest := New()
	guest.netplay = client
	defer guest.CloseNetplay()
	deadline := time.Now().Add(10 * time.Second)
	for !(client.assignedPlayer() == 2 && hostSession.connected()) {
		if time.Now().After(deadline) {
			t.Fatal("guest did not join through the proxy")
		}
		time.Sleep(5 * time.Millisecond)
	}
	return driveGuestFeel(t, host, guest, cfg)
}

// setupFeelHostGameplay puts a host Game (with its session) into a plain
// two-player match on map 1.
func setupFeelHostGameplay(g *Game) {
	ref := newFeelHostGame()
	g.screen = ref.screen
	g.arena = ref.arena
	g.fadeActive = false
	g.CrateON, g.PowerON = false, false
	g.customPlayers[1].Type = 1
	g.players = ref.players
}

// driveGuestFeel runs both Games in real time and samples the guest.
func driveGuestFeel(t *testing.T, host, guest *Game, cfg feelConfig) feelResult {
	t.Helper()
	client := guest.netplay
	var k int
	var kMu sync.Mutex
	netClientInputSource = func() PlayerInputState {
		kMu.Lock()
		defer kMu.Unlock()
		return cfg.script(k)
	}
	defer func() { netClientInputSource = nil }()

	tick := time.Second / TicksPerSecond
	guestTick := cfg.guestClock
	if guestTick <= 0 {
		guestTick = tick
	}
	total := time.Duration(cfg.seconds * float64(time.Second))
	stop := make(chan struct{})
	var wg sync.WaitGroup
	var res feelResult
	var hostErr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		next := time.Now()
		for {
			select {
			case <-stop:
				return
			default:
			}
			if w := time.Until(next); w > 0 {
				time.Sleep(w)
			}
			next = next.Add(tick)
			if err := host.Update(); err != nil {
				hostErr = err
				return
			}
			res.hostTicks++
		}
	}()
	start := time.Now()
	next := start.Add(7 * time.Millisecond)
	id := client.assignedPlayer()
	for time.Since(start) < total {
		if w := time.Until(next); w > 0 {
			time.Sleep(w)
		}
		next = next.Add(guestTick)
		t0 := time.Now()
		if err := guest.Update(); err != nil {
			t.Fatal(err)
		}
		dur := time.Since(t0)
		kMu.Lock()
		in := cfg.script(k)
		k++
		kMu.Unlock()
		s := feelSample{at: t0, in: in, updateDur: dur, predicted: guest.netPredict.lastAppliedOK, unacked: guest.netPredict.stats.unacked}
		s.slowed = guest.renderInterp.simInc != 1 || guest.renderInterp.simPhase != 0 || guest.netPredict.holdForward || guest.slowMo.active() || guest.slowMo.acc != 0
		client.playout.mu.Lock()
		s.playTick = client.playout.playTick
		client.playout.mu.Unlock()
		for _, p := range guest.players {
			if p != nil && p.ID == id && !p.IsDouble {
				s.x, s.y = p.X, p.Y
			}
		}
		s.drawY = s.y
		restore := guest.beginRenderInterpolation(guest.renderInterp.lastUpdate.Add(tick / 2))
		for _, p := range guest.players {
			if p != nil && p.ID == id && !p.IsDouble {
				s.drawY = p.Y
			}
		}
		restore()
		res.samples = append(res.samples, s)
		if !client.connected() {
			t.Fatalf("guest disconnected: %v", client.LastError())
		}
	}
	res.elapsed = time.Since(start)
	res.holds, res.skips = client.playout.counters()
	_, res.delay = client.playout.stats()
	close(stop)
	wg.Wait()
	if hostErr != nil {
		t.Fatal(hostErr)
	}
	return res
}

// localJumpTrajectory is the same jump played on a local (host) Game:
// relative Y for n ticks from the tick UP is first pressed.
func localJumpTrajectory(n int) []float64 {
	g := newFeelHostGame()
	p := g.players[1]
	var ys []float64
	var base float64
	for k := 0; k < 60+n; k++ {
		in := PlayerInputState{Up: k >= 60 && k < 63}
		p.RemoteInput = in
		if k == 60 {
			base = p.Y
		}
		_ = g.Update()
		if k >= 60 {
			ys = append(ys, p.Y-base)
		}
	}
	return ys
}

// guestJumps returns the guest's own relative Y trajectories (tick state and
// drawn) for every jump press in the samples.
func guestJumps(samples []feelSample, n int) (ticks, drawn [][]float64) {
	for i := 1; i+n <= len(samples); i++ {
		if !samples[i].in.Up || samples[i-1].in.Up {
			continue
		}
		base := samples[i-1].y
		var a, b []float64
		for j := 0; j < n; j++ {
			a = append(a, samples[i+j].y-base)
			b = append(b, samples[i+j].drawY-base)
		}
		ticks = append(ticks, a)
		drawn = append(drawn, b)
	}
	return ticks, drawn
}

func maxAbsDiff(a, b []float64) (float64, int) {
	worst, at := 0.0, -1
	for i := range a {
		if i >= len(b) {
			break
		}
		if d := math.Abs(a[i] - b[i]); d > worst {
			worst, at = d, i
		}
	}
	return worst, at
}

// playoutRate is host ticks played per real second over the samples after
// skip (time dilation: 30 = real time).
func playoutRate(samples []feelSample, skip int) float64 {
	if len(samples) <= skip+1 {
		return 0
	}
	a, b := samples[skip], samples[len(samples)-1]
	return float64(b.playTick-a.playTick) / b.at.Sub(a.at).Seconds()
}

// feelMetrics summarises a guest run against the local jump.
type feelMetrics struct {
	jumps            int
	worstTick        float64 // largest |guest - local| of any jump tick (px)
	worstDrawn       float64 // the same for the drawn (half-tick) position
	badJumps         int     // jumps off by more than 4 px anywhere
	updatesPerSec    float64
	playoutPerSec    float64 // host ticks shown per real second
	minPlayoutWindow float64 // slowest 2 s window of the playout
	predictedShare   float64 // guest updates that drew a prediction
	slowestUpdate    time.Duration
	slowedTicks      int // guest ticks in SLOW-MO mode (must be 0 without SLOW-MO)
	holds, skips     int64
	delay            int64
}

func measureGuestFeel(t *testing.T, local []float64, r feelResult) feelMetrics {
	t.Helper()
	n := len(local)
	ticks, drawn := guestJumps(r.samples, n)
	var m feelMetrics
	m.jumps = len(ticks)
	half := make([]float64, n)
	for j := range local {
		prev := -0.0
		if j > 0 {
			prev = local[j-1]
		}
		half[j] = (prev + local[j]) / 2
	}
	for i := range ticks {
		d, at := maxAbsDiff(local, ticks[i])
		dd, _ := maxAbsDiff(half, drawn[i])
		m.worstTick = math.Max(m.worstTick, d)
		m.worstDrawn = math.Max(m.worstDrawn, dd)
		if d > 4 {
			m.badJumps++
			t.Logf("jump %d off by %.1f px at tick %d: %v", i, d, at, roundAll(ticks[i][:min(18, n)]))
		}
	}
	m.updatesPerSec = float64(len(r.samples)) / r.elapsed.Seconds()
	m.playoutPerSec = playoutRate(r.samples, 60)
	m.minPlayoutWindow = math.Inf(1)
	for i := 60; i+60 < len(r.samples); i += 15 {
		w := playoutRate(r.samples[i:i+61], 0)
		m.minPlayoutWindow = math.Min(m.minPlayoutWindow, w)
	}
	pred := 0
	for _, s := range r.samples {
		if s.slowed {
			m.slowedTicks++
		}
		m.slowestUpdate = max(m.slowestUpdate, s.updateDur)
		if s.predicted {
			pred++
		}
	}
	m.predictedShare = float64(pred) / math.Max(1, float64(len(r.samples)))
	m.holds, m.skips, m.delay = r.holds, r.skips, r.delay
	t.Logf("jumps %d (off >4px: %d), worst jump diff %.1f px (drawn %.1f), guest %.1f updates/s, playout %.1f ticks/s (slowest 2 s: %.1f), holds %d skips %d delay %d, predicted %.0f%%, slowed ticks %d, slowest update %v, host ticks %d",
		m.jumps, m.badJumps, m.worstTick, m.worstDrawn, m.updatesPerSec, m.playoutPerSec, m.minPlayoutWindow, m.holds, m.skips, m.delay, 100*m.predictedShare, m.slowedTicks, m.slowestUpdate, r.hostTicks)
	return m
}

// TestGuestFeelJumpMatchesLocalOverInternet is the real-time version of
// TestGuestOwnJumpMatchesLocalJumpOverInternet: real sessions over loopback
// TCP through a latency proxy, both Games on their own 30 TPS clocks. It
// takes a minute, so it runs only with GUNMAYHEM_NET_FEEL_TEST=1.
func TestGuestFeelJumpMatchesLocalOverInternet(t *testing.T) {
	if os.Getenv("GUNMAYHEM_NET_FEEL_TEST") != "1" {
		t.Skip("set GUNMAYHEM_NET_FEEL_TEST=1 to run the real-time guest feel measurement")
	}
	const n = 24
	local := localJumpTrajectory(n)
	t.Logf("local jump: apex %.1f px at tick %d, curve %v", minVal(local), argMin(local), roundAll(local[:16]))
	link := func(oneWay, jitter, stall time.Duration, p float64) latencyLink {
		return latencyLink{oneWay: oneWay, jitter: jitter, stall: stall, stallProb: p}
	}
	ms := time.Millisecond
	cases := []struct {
		name     string
		up, down latencyLink
		maxJump  float64
	}{
		{"rtt52 jitter3 phase", link(26*ms, 3*ms, 0, 0), link(26*ms, 3*ms, 0, 0), 2},
		{"rtt60 jitter30", link(30*ms, 30*ms, 0, 0), link(30*ms, 30*ms, 0, 0), 2},
		{"rtt150 jitter40 stalls", link(75*ms, 40*ms, 180*ms, 0.01), link(75*ms, 40*ms, 180*ms, 0.01), 4},
		{"rtt200 jitter60 stalls", link(100*ms, 60*ms, 350*ms, 0.02), link(100*ms, 60*ms, 350*ms, 0.02), 32},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := runGuestFeel(t, feelConfig{up: c.up, down: c.down, seconds: 15, seed: 3, script: jumpEveryScript(60, 45, 3)})
			m := measureGuestFeel(t, local, r)
			if m.worstTick > c.maxJump {
				t.Errorf("guest's own jump off by %.1f px", m.worstTick)
			}
			if m.slowedTicks != 0 {
				t.Errorf("guest in SLOW-MO mode on %d ticks", m.slowedTicks)
			}
			if m.minPlayoutWindow < 24 || math.Abs(m.updatesPerSec-TicksPerSecond) > 0.5 {
				t.Errorf("guest at %.1f updates/s, playout slowest 2 s %.1f ticks/s", m.updatesPerSec, m.minPlayoutWindow)
			}
		})
	}
}

// TestLiveGuestFeelOverCloudflare: the same measurement through a real Quick
// Tunnel (GMT1 code, Cloudflare edge, WSS). Needs GUNMAYHEM_LIVE_TUNNEL_TEST=1
// and GUNMAYHEM_CLOUDFLARED.
func TestLiveGuestFeelOverCloudflare(t *testing.T) {
	if os.Getenv("GUNMAYHEM_LIVE_TUNNEL_TEST") != "1" {
		t.Skip("set GUNMAYHEM_LIVE_TUNNEL_TEST=1 to run the real Internet tunnel test")
	}
	const n = 24
	local := localJumpTrajectory(n)
	host, _ := liveStartHost(t)
	defer host.CloseNetplay()
	code, _ := liveWaitForCode(t, host)
	guest, _, took := liveGuestJoin(t, code)
	defer guest.CloseNetplay()
	t.Logf("guest joined through Cloudflare in %v", took.Round(time.Millisecond))
	waitFor(t, "host sees guest", func() bool { return host.netplay.connectedCount() == 1 })
	setupFeelHostGameplay(host)
	seconds := float64(liveEnvInt("GUNMAYHEM_LIVE_SECONDS", 40))
	// The guest's clock runs 0.1 % fast, so the arrival of its input frames
	// sweeps once through the host's tick (as two PCs drift in real play).
	r := driveGuestFeel(t, host, guest, feelConfig{seconds: seconds, script: jumpEveryScript(60, 45, 3), guestClock: time.Second / TicksPerSecond * 999 / 1000})
	rtt, _ := guest.netplay.hostRTTMillis()
	rate, jitter, gap := guest.netplay.snapshotMeter.stats(time.Now())
	_, delay := guest.netplay.playout.stats()
	t.Logf("live: rtt %d ms, snapshots %.0f/s, jitter %.1f ms, max gap %.0f ms, playout delay %d ticks", rtt, rate, jitter, gap, delay)
	measureGuestFeel(t, local, r)
}

func minVal(a []float64) float64 {
	m := math.Inf(1)
	for _, v := range a {
		m = math.Min(m, v)
	}
	return m
}

func argMin(a []float64) int {
	at, m := 0, math.Inf(1)
	for i, v := range a {
		if v < m {
			at, m = i, v
		}
	}
	return at
}

func roundAll(a []float64) []float64 {
	out := make([]float64, len(a))
	for i, v := range a {
		out[i] = math.Round(v*10) / 10
	}
	return out
}
