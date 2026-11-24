package game

import (
	"context"
	"encoding/json"
	"math/rand"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestLiveInternetTunnelSelfTest is the real Internet self-test of the GMT1
// invite path: a host with the bundled cloudflared opens a Quick Tunnel and
// shows its GMT1 code, a guest joins with only that code (DNS lookup of the
// fresh trycloudflare name, TLS + WSS to Cloudflare's edge and back through
// the tunnel), snapshots and inputs flow, then the guest leaves cleanly. It
// also measures when the fresh hostname becomes resolvable through the system
// resolver, plain DNS to 1.1.1.1/8.8.8.8 and DNS-over-HTTPS.
//
//	set GUNMAYHEM_LIVE_TUNNEL_TEST=1
//	set GUNMAYHEM_CLOUDFLARED=L:\...\gunmayhem-go\build\tools\cloudflared.exe
//	go test ./internal/game -run TestLiveInternetTunnelSelfTest -v -timeout 30m
//
// Options:
//
//	GUNMAYHEM_LIVE_SECONDS=60       session length per run
//	GUNMAYHEM_LIVE_RUNS=3           number of fresh tunnels
//	GUNMAYHEM_LIVE_JOIN_EARLY=1     guest joins as soon as cloudflared prints the
//	                                URL (before the host's health check) - the
//	                                "fresh name not in DNS yet" case
//	GUNMAYHEM_LIVE_GUEST_RESOLVERS=doh|system|all  resolvers the guest may use
//	GUNMAYHEM_LIVE_TUNNEL_ROLE=host|guest  run host and guest as two processes;
//	GUNMAYHEM_LIVE_TUNNEL_CODE_FILE=path   the host writes the code there and
//	                                       the guest reads it
func TestLiveInternetTunnelSelfTest(t *testing.T) {
	if os.Getenv("GUNMAYHEM_LIVE_TUNNEL_TEST") != "1" {
		t.Skip("set GUNMAYHEM_LIVE_TUNNEL_TEST=1 to run the real Internet tunnel self-test")
	}
	seconds := liveEnvInt("GUNMAYHEM_LIVE_SECONDS", 60)
	runs := liveEnvInt("GUNMAYHEM_LIVE_RUNS", 1)
	role := strings.ToLower(strings.TrimSpace(os.Getenv("GUNMAYHEM_LIVE_TUNNEL_ROLE")))
	codeFile := strings.TrimSpace(os.Getenv("GUNMAYHEM_LIVE_TUNNEL_CODE_FILE"))
	if role != "" && codeFile == "" {
		t.Fatal("GUNMAYHEM_LIVE_TUNNEL_ROLE needs GUNMAYHEM_LIVE_TUNNEL_CODE_FILE")
	}
	for run := 1; run <= runs; run++ {
		t.Logf("===== live run %d/%d =====", run, runs)
		resetTunnelResolveCache()
		switch role {
		case "host":
			liveHostOnly(t, seconds, codeFile)
		case "guest":
			liveGuestOnly(t, seconds, codeFile)
		default:
			liveHostAndGuest(t, seconds)
		}
	}
}

func liveEnvInt(name string, def int) int {
	if v, err := strconv.Atoi(strings.TrimSpace(os.Getenv(name))); err == nil && v > 0 {
		return v
	}
	return def
}

// liveStartHost mirrors StartNetHostConfig(Internet, INVITE) but keeps the
// game listener on loopback (no firewall prompt); the tunnel origin is a
// separate loopback gateway in production too.
func liveStartHost(t *testing.T) (*Game, time.Time) {
	t.Helper()
	g := New()
	g.customPlayers[1].Type = 1
	key, err := newOnlineSessionKey()
	if err != nil {
		t.Fatal(err)
	}
	s, err := newHostNetplay("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	authKey := decentralizedCodeSessionKey(decentralizedOpenCode(key))
	g.netplay = s
	g.onlineSessionScope = onlineSessionScopeInternet
	g.onlineSessionVisibility = onlineSessionInviteOnly
	g.onlineSessionKey = authKey
	s.inviteOnly = true
	s.expectedSessionKey = authKey
	s.publicSessionID = publicOnlineSessionID(authKey)
	s.setAllowedRemotePlayers([5]bool{false, true, true, true, true})
	started := time.Now()
	tunnel, err := startCloudflareQuickTunnel(s)
	if err != nil {
		_ = s.Close()
		t.Fatal(err)
	}
	g.cloudflareTunnel = tunnel
	tunnel.monitorStartup()
	return g, started
}

// liveWaitForURL waits until cloudflared prints its hostname.
func liveWaitForURL(t *testing.T, g *Game) (string, time.Time) {
	t.Helper()
	deadline := time.Now().Add(3 * cloudflareTunnelStartWindow)
	for time.Now().Before(deadline) {
		_, publicURL, _, err := g.cloudflareTunnel.Status()
		if err != nil {
			t.Fatalf("tunnel: %v", err)
		}
		if publicURL != "" {
			return publicURL, time.Now()
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("cloudflared printed no URL")
	return "", time.Time{}
}

// liveWaitForCode waits for the code the host UI would show.
func liveWaitForCode(t *testing.T, g *Game) (string, time.Time) {
	t.Helper()
	deadline := time.Now().Add(time.Duration(cloudflareTunnelMaxAttempts) * (cloudflareTunnelStartWindow + 5*time.Second))
	for time.Now().Before(deadline) {
		if code, ok := g.currentHostShortOpenCode(); ok {
			return code, time.Now()
		}
		if _, _, _, err := g.cloudflareTunnel.Status(); err != nil {
			t.Fatalf("tunnel: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("host never showed a GMT1 code")
	return "", time.Time{}
}

// dnsProbeReport measures when a fresh hostname resolves with each method.
type dnsProbeReport struct {
	mu        sync.Mutex
	firstOK   map[string]time.Duration
	failsPre  map[string]int
	lastError map[string]string
}

func startLiveDNSProbe(host string, origin time.Time, stop <-chan struct{}) *dnsProbeReport {
	r := &dnsProbeReport{firstOK: map[string]time.Duration{}, failsPre: map[string]int{}, lastError: map[string]string{}}
	udp := func(server string) func(context.Context, string) ([]string, error) {
		res := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "udp", server)
		}}
		return func(ctx context.Context, h string) ([]string, error) { return res.LookupHost(ctx, h) }
	}
	methods := map[string]func(context.Context, string) ([]string, error){
		"system(os cache)": func(ctx context.Context, h string) ([]string, error) { return net.DefaultResolver.LookupHost(ctx, h) },
		"udp 1.1.1.1":      udp("1.1.1.1:53"),
		"udp 8.8.8.8":      udp("8.8.8.8:53"),
		"doh 1.1.1.1": func(ctx context.Context, h string) ([]string, error) {
			return dohLookupA(ctx, "https://1.1.1.1/dns-query", h)
		},
		"doh 8.8.8.8": func(ctx context.Context, h string) ([]string, error) {
			return dohLookupA(ctx, "https://8.8.8.8/resolve", h)
		},
	}
	for name, fn := range methods {
		go func(name string, fn func(context.Context, string) ([]string, error)) {
			tick := time.NewTicker(time.Second)
			defer tick.Stop()
			for {
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				addrs, err := fn(ctx, host)
				cancel()
				r.mu.Lock()
				if err == nil && len(addrs) > 0 {
					r.firstOK[name] = time.Since(origin)
					r.mu.Unlock()
					return
				}
				r.failsPre[name]++
				if err != nil {
					r.lastError[name] = err.Error()
				}
				r.mu.Unlock()
				select {
				case <-stop:
					return
				case <-tick.C:
				}
				if time.Since(origin) > 150*time.Second {
					return
				}
			}
		}(name, fn)
	}
	return r
}

func (r *dnsProbeReport) log(t *testing.T) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, name := range []string{"system(os cache)", "udp 1.1.1.1", "udp 8.8.8.8", "doh 1.1.1.1", "doh 8.8.8.8"} {
		if d, ok := r.firstOK[name]; ok {
			t.Logf("DNS %-17s resolvable after %5.1fs (failed lookups before: %d)", name, d.Seconds(), r.failsPre[name])
		} else {
			t.Logf("DNS %-17s NOT resolvable yet (failed lookups: %d, last error: %s)", name, r.failsPre[name], r.lastError[name])
		}
	}
}

func liveRestrictGuestResolvers(t *testing.T) func() {
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("GUNMAYHEM_LIVE_GUEST_RESOLVERS")))
	prev := tunnelResolvers
	all := defaultTunnelResolvers()
	switch mode {
	case "doh":
		tunnelResolvers = all[1:]
	case "system":
		tunnelResolvers = all[:1]
	default:
		return func() {}
	}
	t.Logf("guest resolvers restricted to %s", mode)
	resetTunnelResolveCache()
	return func() { tunnelResolvers = prev }
}

// liveGuestJoin joins with only the code, like the JOIN CODE field.
func liveGuestJoin(t *testing.T, code string) (*Game, []string, time.Duration) {
	t.Helper()
	restore := liveRestrictGuestResolvers(t)
	defer restore()
	// The host's health probe filled the shared lookup cache; a remote guest
	// starts without it.
	resetTunnelResolveCache()
	guest := New()
	var progressMu sync.Mutex
	var progress []string
	guest.netJoinHooks = &netJoinHooks{ctx: context.Background(), progress: func(s string) {
		progressMu.Lock()
		if s != "" {
			progress = append(progress, s)
		}
		progressMu.Unlock()
	}}
	start := time.Now()
	err := guest.startNetClientFromInput(code)
	took := time.Since(start)
	guest.netJoinHooks = nil
	if err != nil {
		t.Fatalf("guest join with %s failed after %v: %v (progress=%q)", code, took, err, progress)
	}
	if guest.netplay == nil || guest.netplay.assignedPlayer() < 2 {
		t.Fatal("guest has no player slot after join")
	}
	return guest, progress, took
}

type liveSessionStats struct {
	frames, holds, inputs, nonZeroInputs int
	hostRTT, clientRTT                   []int64
}

// liveRunSession drives host snapshots and guest inputs at 30 Hz.
func liveRunSession(t *testing.T, host, guest *Game, seconds int) liveSessionStats {
	t.Helper()
	rand.Seed(29)
	quiet, busy := quietNetTestScene(), realisticNetSnapshot()
	tick := time.NewTicker(time.Second / 30)
	defer tick.Stop()
	var st liveSessionStats
	lastFX := -1
	start := time.Now()
	for i := 0; time.Since(start) < time.Duration(seconds)*time.Second; i++ {
		<-tick.C
		scene := &quiet
		if (i/150)%2 == 1 {
			scene = &busy
		}
		netStepTestScene(scene, i)
		state := *scene
		state.Players = append([]Player(nil), scene.Players...)
		state.MapFXFrame = i
		host.netplay.queueState(state)
		guest.netplay.queueInput(PlayerInputState{Right: i%20 < 10, Shoot: i%7 == 0})
		if s, ok := guest.netplay.nextPlayoutState(); ok {
			st.frames++
			if s.MapFXFrame == lastFX {
				st.holds++
			}
			lastFX = s.MapFXFrame
		}
		in := host.netplay.takeInputFor(2)
		st.inputs++
		if in.Right || in.Shoot {
			st.nonZeroInputs++
		}
		if i%300 == 299 {
			h, _ := host.netplay.peerRTTMillis(2)
			c, _ := guest.netplay.hostRTTMillis()
			st.hostRTT = append(st.hostRTT, h)
			st.clientRTT = append(st.clientRTT, c)
		}
		if !guest.netplay.connected() {
			t.Fatalf("guest disconnected after %v: %v", time.Since(start), guest.netplay.LastError())
		}
	}
	return st
}

func liveCheckCleanLeave(t *testing.T, host, guest *Game) time.Duration {
	t.Helper()
	start := time.Now()
	_ = guest.CloseNetplay()
	for time.Since(start) < 15*time.Second {
		if host.netplay.connectedCount() == 0 {
			return time.Since(start)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("host still lists the guest 15 s after it left")
	return 0
}

func liveHostAndGuest(t *testing.T, seconds int) {
	host, started := liveStartHost(t)
	defer host.CloseNetplay()
	publicURL, urlAt := liveWaitForURL(t, host)
	hostname := strings.TrimPrefix(publicURL, "https://")
	t.Logf("cloudflared printed %s after %.1fs", publicURL, urlAt.Sub(started).Seconds())
	stop := make(chan struct{})
	defer close(stop)
	dns := startLiveDNSProbe(hostname, urlAt, stop)

	var code string
	if os.Getenv("GUNMAYHEM_LIVE_JOIN_EARLY") == "1" {
		_, _, wsURL, _ := host.cloudflareTunnel.Status()
		if wsURL == "" {
			wsURL = "wss://" + hostname + cloudflareNetplayPath
		}
		var err error
		code, err = encodeCloudflareInviteCode(wsURL, host.onlineSessionKey)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("EARLY join: guest uses the code before the host's health check passed")
	} else {
		var codeAt time.Time
		code, codeAt = liveWaitForCode(t, host)
		t.Logf("host showed the GMT1 code %.1fs after the URL (%.1fs after start)", codeAt.Sub(urlAt).Seconds(), codeAt.Sub(started).Seconds())
	}
	guest, progress, took := liveGuestJoin(t, code)
	t.Logf("guest joined with the code in %v (%.1fs after URL) player=%d progress=%q", took.Round(time.Millisecond), time.Since(urlAt).Seconds(), guest.netplay.assignedPlayer(), progress)
	waitFor(t, "host sees guest", func() bool { return host.netplay.connectedCount() == 1 })

	st := liveRunSession(t, host, guest, seconds)
	leave := liveCheckCleanLeave(t, host, guest)
	dns.log(t)
	t.Logf("session %ds: playout frames=%d holds=%d (%.1f%%), host took %d input ticks (%d non-zero), rtt host=%v ms client=%v ms, clean leave seen by host after %v",
		seconds, st.frames, st.holds, 100*float64(st.holds)/float64(max(st.frames, 1)), st.inputs, st.nonZeroInputs, st.hostRTT, st.clientRTT, leave.Round(time.Millisecond))
	if st.frames < seconds*20 {
		t.Errorf("too few snapshots reached the guest: %d in %ds", st.frames, seconds)
	}
	if st.nonZeroInputs == 0 {
		t.Error("no guest input reached the host")
	}
}

type liveCodeFile struct {
	Code string    `json:"code"`
	URL  time.Time `json:"url_at"`
	Done bool      `json:"done"`
}

func liveHostOnly(t *testing.T, seconds int, codeFile string) {
	_ = os.Remove(codeFile)
	host, started := liveStartHost(t)
	defer host.CloseNetplay()
	publicURL, urlAt := liveWaitForURL(t, host)
	t.Logf("cloudflared printed %s after %.1fs", publicURL, urlAt.Sub(started).Seconds())
	stop := make(chan struct{})
	defer close(stop)
	dns := startLiveDNSProbe(strings.TrimPrefix(publicURL, "https://"), urlAt, stop)
	code, codeAt := liveWaitForCode(t, host)
	t.Logf("host showed %s %.1fs after the URL", code, codeAt.Sub(urlAt).Seconds())
	raw, _ := json.Marshal(liveCodeFile{Code: code, URL: urlAt})
	if err := os.WriteFile(codeFile, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(120 * time.Second)
	for host.netplay.connectedCount() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("no guest joined within 120 s")
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Logf("guest process joined %.1fs after the code was shown", time.Since(codeAt).Seconds())
	rand.Seed(29)
	quiet := quietNetTestScene()
	tick := time.NewTicker(time.Second / 30)
	defer tick.Stop()
	inputs := 0
	for i := 0; host.netplay.connectedCount() > 0 && i < (seconds+60)*30; i++ {
		<-tick.C
		netStepTestScene(&quiet, i)
		state := quiet
		state.Players = append([]Player(nil), quiet.Players...)
		state.MapFXFrame = i
		host.netplay.queueState(state)
		if in := host.netplay.takeInputFor(2); in.Right || in.Shoot {
			inputs++
		}
	}
	rtt, _ := host.netplay.peerRTTMillis(2)
	dns.log(t)
	t.Logf("host: guest left=%v, non-zero guest inputs=%d, last rtt=%dms", host.netplay.connectedCount() == 0, inputs, rtt)
	if inputs == 0 {
		t.Error("no guest input reached the host")
	}
}

func liveGuestOnly(t *testing.T, seconds int, codeFile string) {
	deadline := time.Now().Add(4 * time.Minute)
	var cf liveCodeFile
	for {
		if raw, err := os.ReadFile(codeFile); err == nil && json.Unmarshal(raw, &cf) == nil && cf.Code != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no code file from the host process")
		}
		time.Sleep(200 * time.Millisecond)
	}
	_ = os.Remove(codeFile)
	guest, progress, took := liveGuestJoin(t, cf.Code)
	t.Logf("guest process joined %s in %v (%.1fs after URL) progress=%q", cf.Code, took.Round(time.Millisecond), time.Since(cf.URL).Seconds(), progress)
	tick := time.NewTicker(time.Second / 30)
	defer tick.Stop()
	frames := 0
	start := time.Now()
	for i := 0; time.Since(start) < time.Duration(seconds)*time.Second; i++ {
		<-tick.C
		guest.netplay.queueInput(PlayerInputState{Right: i%20 < 10, Shoot: i%7 == 0})
		if _, ok := guest.netplay.nextPlayoutState(); ok {
			frames++
		}
		if !guest.netplay.connected() {
			t.Fatalf("guest disconnected after %v: %v", time.Since(start), guest.netplay.LastError())
		}
	}
	rtt, _ := guest.netplay.hostRTTMillis()
	_ = guest.CloseNetplay()
	t.Logf("guest: %d snapshots in %ds, rtt=%dms, left", frames, seconds, rtt)
	if frames < seconds*20 {
		t.Errorf("too few snapshots: %d", frames)
	}
}
