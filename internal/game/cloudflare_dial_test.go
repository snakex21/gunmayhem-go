package game

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

func withTunnelResolvers(t *testing.T, rs ...tunnelResolver) {
	t.Helper()
	prev, prevApex := tunnelResolvers, tunnelAnycastApex
	tunnelResolvers = rs
	tunnelAnycastApex = "" // anycast tests enable it explicitly
	resetTunnelResolveCache()
	t.Cleanup(func() {
		tunnelResolvers, tunnelAnycastApex = prev, prevApex
		resetTunnelResolveCache()
	})
}

// fakeZone answers only the names it knows; everything else is NXDOMAIN.
func fakeZone(asked *[]string, zone map[string][]string) tunnelLookupFunc {
	return func(_ context.Context, host string) ([]string, error) {
		*asked = append(*asked, host)
		if a, ok := zone[host]; ok {
			return a, nil
		}
		return nil, fmt.Errorf("%w: %s", errTunnelHostNotFound, host)
	}
}

// No resolver knows the fresh name yet: the guest falls back to the anycast
// addresses of trycloudflare.com (the edge routes by SNI).
func TestResolveTunnelHostFallsBackToAnycastApex(t *testing.T) {
	var asked []string
	withTunnelResolvers(t, tunnelResolver{name: "system", lookup: fakeZone(&asked, map[string][]string{"trycloudflare.com": {"104.16.230.132"}})})
	tunnelAnycastApex = "trycloudflare.com"
	addrs, source, err := resolveTunnelHost(context.Background(), "fresh-name.trycloudflare.com")
	if err != nil || len(addrs) != 1 || addrs[0] != "104.16.230.132" || !strings.HasPrefix(source, "anycast trycloudflare.com") {
		t.Fatalf("addrs=%v source=%s err=%v", addrs, source, err)
	}
	if len(asked) != 2 || asked[0] != "fresh-name.trycloudflare.com" {
		t.Fatalf("guest must try the real name first: asked=%v", asked)
	}
	// Names outside the apex never use the fallback.
	if _, _, err := resolveTunnelHost(context.Background(), "example.org"); !errors.Is(err, errTunnelHostNotFound) {
		t.Fatalf("example.org err=%v", err)
	}
}

// The host's probe uses the apex first and never asks DNS for the fresh name,
// so it cannot seed negative caches a guest's resolver might share.
func TestHostProbeResolutionDoesNotQueryFreshName(t *testing.T) {
	var asked []string
	withTunnelResolvers(t, tunnelResolver{name: "doh:fake", lookup: fakeZone(&asked, map[string][]string{"trycloudflare.com": {"104.16.231.132"}})})
	tunnelAnycastApex = "trycloudflare.com"
	addrs, source, err := resolveTunnelHostMode(context.Background(), "fresh-name.trycloudflare.com", true)
	if err != nil || addrs[0] != "104.16.231.132" || !strings.HasPrefix(source, "anycast") {
		t.Fatalf("addrs=%v source=%s err=%v", addrs, source, err)
	}
	for _, h := range asked {
		if h == "fresh-name.trycloudflare.com" {
			t.Fatalf("host probe queried the fresh name: %v", asked)
		}
	}
}

func nxdomainLookup(_ context.Context, host string) ([]string, error) {
	return nil, fmt.Errorf("%w: %s", errTunnelHostNotFound, host)
}

func TestParseDoHJSONAnswer(t *testing.T) {
	addrs, err := parseDoHJSONAnswer("a.trycloudflare.com", []byte(`{"Status":0,"Answer":[{"type":5,"data":"x.example."},{"type":1,"data":"104.16.230.132"},{"type":1,"data":"104.16.231.132"}]}`))
	if err != nil || len(addrs) != 2 || addrs[0] != "104.16.230.132" {
		t.Fatalf("addrs=%v err=%v", addrs, err)
	}
	if _, err := parseDoHJSONAnswer("a.trycloudflare.com", []byte(`{"Status":3}`)); !errors.Is(err, errTunnelHostNotFound) {
		t.Fatalf("NXDOMAIN not recognised: %v", err)
	}
	if _, err := parseDoHJSONAnswer("a.trycloudflare.com", []byte(`{"Status":0,"Answer":[]}`)); !errors.Is(err, errTunnelHostNotFound) {
		t.Fatalf("empty answer must count as not found yet: %v", err)
	}
	if _, err := parseDoHJSONAnswer("a.trycloudflare.com", []byte(`{"Status":2}`)); err == nil || errors.Is(err, errTunnelHostNotFound) {
		t.Fatalf("SERVFAIL must be a plain error: %v", err)
	}
}

// The field failure: the system resolver (mobile hotspot / VPN / Windows
// negative cache) answers NXDOMAIN for a fresh tunnel name that DoH already
// knows. The DoH answer must win.
func TestResolveTunnelHostFallsBackToDoHWhenSystemSaysNXDOMAIN(t *testing.T) {
	withTunnelResolvers(t,
		tunnelResolver{name: "system", lookup: nxdomainLookup},
		tunnelResolver{name: "doh:fake", lookup: func(context.Context, string) ([]string, error) { return []string{"198.51.100.7"}, nil }},
	)
	addrs, source, err := resolveTunnelHost(context.Background(), "fresh-name.trycloudflare.com")
	if err != nil || source != "doh:fake" || len(addrs) != 1 || addrs[0] != "198.51.100.7" {
		t.Fatalf("addrs=%v source=%s err=%v", addrs, source, err)
	}
	// A second lookup is served from the cache.
	if _, source, _ = resolveTunnelHost(context.Background(), "fresh-name.trycloudflare.com"); !strings.Contains(source, "cached") {
		t.Fatalf("second lookup not cached: %s", source)
	}
}

func TestResolveTunnelHostAllNotFound(t *testing.T) {
	withTunnelResolvers(t,
		tunnelResolver{name: "system", lookup: nxdomainLookup},
		tunnelResolver{name: "doh:a", lookup: func(context.Context, string) ([]string, error) { return nil, errors.New("blocked") }},
	)
	_, _, err := resolveTunnelHost(context.Background(), "gone.trycloudflare.com")
	if !errors.Is(err, errTunnelHostNotFound) || !strings.Contains(err.Error(), "doh:a: blocked") {
		t.Fatalf("err=%v", err)
	}
	// Failures are not cached: the next lookup asks again.
	calls := atomic.Int32{}
	withTunnelResolvers(t, tunnelResolver{name: "system", lookup: func(context.Context, string) ([]string, error) {
		calls.Add(1)
		return nil, fmt.Errorf("%w", errTunnelHostNotFound)
	}})
	_, _, _ = resolveTunnelHost(context.Background(), "gone.trycloudflare.com")
	_, _, _ = resolveTunnelHost(context.Background(), "gone.trycloudflare.com")
	if calls.Load() != 2 {
		t.Fatalf("negative answer was cached: calls=%d", calls.Load())
	}
}

func TestDialTunnelTCPUsesResolvedAddress(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		if c, err := ln.Accept(); err == nil {
			_, _ = c.Write([]byte("ok"))
			_ = c.Close()
		}
	}()
	withTunnelResolvers(t,
		tunnelResolver{name: "system", lookup: nxdomainLookup},
		tunnelResolver{name: "doh:fake", lookup: func(context.Context, string) ([]string, error) { return []string{"127.0.0.1"}, nil }},
	)
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	conn, route, err := dialTunnelTCP(context.Background(), nil, "fresh-name.trycloudflare.com", port)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if !strings.Contains(route, "doh:fake 127.0.0.1") {
		t.Fatalf("route=%s", route)
	}
	buf := make([]byte, 2)
	if _, err := io.ReadFull(conn, buf); err != nil || string(buf) != "ok" {
		t.Fatalf("read %q err=%v", buf, err)
	}
}

// The host's /healthz probe transport keeps the trycloudflare Host header but
// dials the address our resolvers found.
func TestCloudflareHTTPTransportResolvesTunnelNames(t *testing.T) {
	var gotHost atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost.Store(r.Host)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	withTunnelResolvers(t, tunnelResolver{name: "doh:fake", lookup: func(context.Context, string) ([]string, error) { return []string{"127.0.0.1"}, nil }})
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	tr := newCloudflareHTTPTransport()
	tr.Proxy = nil
	client := &http.Client{Transport: tr, Timeout: 3 * time.Second}
	resp, err := client.Get("http://fresh-name.trycloudflare.com:" + port + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent || gotHost.Load() != "fresh-name.trycloudflare.com:"+port {
		t.Fatalf("status=%d host=%v", resp.StatusCode, gotHost.Load())
	}
}

func TestDialViaHTTPProxyConnect(t *testing.T) {
	target, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	go func() {
		if c, err := target.Accept(); err == nil {
			_, _ = io.Copy(c, c) // echo
			_ = c.Close()
		}
	}()
	proxyLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer proxyLn.Close()
	var gotConnect atomic.Value
	go func() {
		c, err := proxyLn.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		req, err := http.ReadRequest(bufio.NewReader(c))
		if err != nil {
			return
		}
		gotConnect.Store(req.Method + " " + req.Host + " " + req.Header.Get("Proxy-Authorization"))
		up, err := net.Dial("tcp4", target.Addr().String())
		if err != nil {
			return
		}
		defer up.Close()
		_, _ = io.WriteString(c, "HTTP/1.1 200 Connection established\r\n\r\n")
		go func() { _, _ = io.Copy(up, c) }()
		_, _ = io.Copy(c, up)
	}()
	proxy, _ := url.Parse("http://user:pw@" + proxyLn.Addr().String())
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := dialViaHTTPProxy(ctx, &net.Dialer{}, proxy, "fresh-name.trycloudflare.com:443")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(conn, buf); err != nil || string(buf) != "ping" {
		t.Fatalf("echo %q err=%v", buf, err)
	}
	if got, _ := gotConnect.Load().(string); !strings.HasPrefix(got, "CONNECT fresh-name.trycloudflare.com:443 Basic ") {
		t.Fatalf("proxy saw %q", got)
	}
}

func TestIsRetryableTunnelDialError(t *testing.T) {
	retry := []error{
		fmt.Errorf("x: %w", errTunnelHostNotFound),
		&websocket.DialError{Config: &websocket.Config{}, Err: websocket.ErrBadStatus},
		&net.DNSError{Err: "no such host", IsNotFound: true},
		context.DeadlineExceeded,
		&net.OpError{Op: "dial", Err: errors.New("connection refused")},
		io.EOF,
	}
	for _, err := range retry {
		if !isRetryableTunnelDialError(err) {
			t.Errorf("should retry: %v", err)
		}
	}
	for _, err := range []error{nil, context.Canceled, errors.New("Gun Mayhem WebSocket protocol required"), errors.New("x509: certificate signed by unknown authority")} {
		if isRetryableTunnelDialError(err) {
			t.Errorf("should not retry: %v", err)
		}
	}
}

func shortJoinWait(t *testing.T, wait time.Duration) {
	t.Helper()
	prevWait, prevBackoff := cloudflareJoinReachWait, cloudflareJoinRetryBackoff
	cloudflareJoinReachWait = wait
	cloudflareJoinRetryBackoff = []time.Duration{10 * time.Millisecond}
	t.Cleanup(func() { cloudflareJoinReachWait, cloudflareJoinRetryBackoff = prevWait, prevBackoff })
}

// A guest that pastes the code while the name is not in its DNS yet waits
// with a visible status and then joins, instead of failing with "no such host".
func TestCloudflareInviteJoinWaitsForFreshTunnelName(t *testing.T) {
	shortJoinWait(t, 5*time.Second)
	host, err := newHostNetplay("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	host.inviteOnly = true
	host.expectedSessionKey = fieldLogRealKey
	host.setAllowedRemotePlayers([5]bool{false, true, true, true, true})
	gateway := httptest.NewServer(newCloudflareGatewayMux(host))
	defer gateway.Close()

	attempts := atomic.Int32{}
	prevDial := cloudflareWebSocketDial
	cloudflareWebSocketDial = func(ctx context.Context, config *websocket.Config) (*websocket.Conn, error) {
		if attempts.Add(1) <= 3 {
			return nil, &websocket.DialError{Config: config, Err: fmt.Errorf("lookup %s: %w", config.Location.Hostname(), errTunnelHostNotFound)}
		}
		local, _ := url.Parse(strings.Replace(gateway.URL, "http://", "ws://", 1) + config.Location.Path)
		cfg := *config
		cfg.Location = local
		return cfg.DialContext(ctx)
	}
	defer func() { cloudflareWebSocketDial = prevDial }()

	guest := New()
	defer guest.CloseNetplay()
	var progress []string
	guest.netJoinHooks = &netJoinHooks{ctx: context.Background(), progress: func(s string) { progress = append(progress, s) }}
	if err := guest.startNetClientFromInput("GMT1-FARM-AUSTIN-IDEAS-BIZRATE." + fieldLogRealKey); err != nil {
		t.Fatalf("join failed: %v", err)
	}
	if guest.netplay == nil || guest.netplay.assignedPlayer() < 2 || attempts.Load() != 4 {
		t.Fatalf("attempts=%d", attempts.Load())
	}
	if len(progress) < 3 || !strings.Contains(progress[0], "NOT IN DNS YET") || progress[len(progress)-1] != "" {
		t.Fatalf("progress=%q", progress)
	}
}

func TestCloudflareInviteJoinGivesUpAfterWaitWindow(t *testing.T) {
	shortJoinWait(t, 150*time.Millisecond)
	prevDial := cloudflareWebSocketDial
	cloudflareWebSocketDial = func(ctx context.Context, config *websocket.Config) (*websocket.Conn, error) {
		return nil, &websocket.DialError{Config: config, Err: fmt.Errorf("lookup: %w", errTunnelHostNotFound)}
	}
	defer func() { cloudflareWebSocketDial = prevDial }()
	start := time.Now()
	err := New().startNetClientFromInput("GMT1-GONE-TUNNEL." + fieldLogRealKey)
	if err == nil || !strings.Contains(err.Error(), "gone-tunnel.trycloudflare.com does not exist") {
		t.Fatalf("err=%v", err)
	}
	if took := time.Since(start); took < 150*time.Millisecond || took > 3*time.Second {
		t.Fatalf("gave up after %v", took)
	}
}

func TestCloudflareJoinDoesNotRetryRejectedHandshakeAndCancels(t *testing.T) {
	shortJoinWait(t, 5*time.Second)
	calls := atomic.Int32{}
	prevDial := cloudflareWebSocketDial
	cloudflareWebSocketDial = func(ctx context.Context, config *websocket.Config) (*websocket.Conn, error) {
		calls.Add(1)
		return nil, errors.New("x509: certificate is not valid")
	}
	defer func() { cloudflareWebSocketDial = prevDial }()
	if _, err := newClientNetplayCloudflareWait(context.Background(), "wss://a-b.trycloudflare.com", fieldLogRealKey, time.Second, 5*time.Second, nil); err == nil || calls.Load() != 1 {
		t.Fatalf("calls=%d err=%v", calls.Load(), err)
	}

	cloudflareWebSocketDial = func(ctx context.Context, config *websocket.Config) (*websocket.Conn, error) {
		return nil, fmt.Errorf("lookup: %w", errTunnelHostNotFound)
	}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	start := time.Now()
	if _, err := newClientNetplayCloudflareWait(ctx, "wss://a-b.trycloudflare.com", fieldLogRealKey, time.Second, 5*time.Second, nil); err == nil || time.Since(start) > 2*time.Second {
		t.Fatalf("cancel did not stop the wait: err=%v after %v", err, time.Since(start))
	}
}

func TestPendingJoinMessageShowsTunnelWait(t *testing.T) {
	g := &Game{}
	job := &pendingNetJoin{target: "GMT1-X", started: time.Now()}
	g.pendingNetJoin = job
	g.refreshPendingNetJoinMessage()
	if !strings.HasPrefix(g.multiplayerMessage, "CONNECTING TO GMT1-X") {
		t.Fatalf("msg=%q", g.multiplayerMessage)
	}
	text := "WAITING FOR THE HOST'S TUNNEL: TUNNEL ADDRESS NOT IN DNS YET (TRY 2, UP TO 90 S)"
	job.progress.Store(&text)
	g.refreshPendingNetJoinMessage()
	if !strings.HasPrefix(g.multiplayerMessage, text) || !strings.Contains(g.multiplayerMessage, "ESC TO CANCEL") {
		t.Fatalf("msg=%q", g.multiplayerMessage)
	}
}

// Field report 2026-11-24: the guest PC's DNS was 127.0.0.2 (a VPN's DNS
// proxy that answers nothing while the VPN is off). The join error says so.
func TestJoinErrorMentionsLoopbackDNSServer(t *testing.T) {
	prev := systemDNSServersFunc
	defer func() { systemDNSServersFunc = prev }()
	systemDNSServersFunc = func() []string { return []string{"127.0.0.2"} }
	err := explainCloudflareDialError("gone.trycloudflare.com", fmt.Errorf("lookup: %w", errTunnelHostNotFound))
	if !strings.Contains(err.Error(), "does not exist") || !strings.Contains(err.Error(), "DNS server is 127.0.0.2") || !strings.Contains(err.Error(), "1.1.1.1") {
		t.Fatalf("err=%v", err)
	}
	systemDNSServersFunc = func() []string { return []string{"192.168.0.1", "1.1.1.1"} }
	if err := explainCloudflareDialError("gone.trycloudflare.com", errors.New("x")); strings.Contains(err.Error(), "DNS server is") {
		t.Fatalf("hint without loopback DNS: %v", err)
	}
	t.Logf("this PC's DNS servers: %v", systemDNSServers())
}

// DHT router names resolve through DoH when the system resolver is dead.
func TestDHTRouterLookupUsesDoHFallback(t *testing.T) {
	withTunnelResolvers(t,
		tunnelResolver{name: "system", lookup: func(context.Context, string) ([]string, error) {
			return nil, errors.New("read udp 127.0.0.2:53: connection refused")
		}},
		tunnelResolver{name: "doh:fake", lookup: func(context.Context, string) ([]string, error) {
			return []string{"2001:db8::1", "67.215.246.10"}, nil
		}},
	)
	addrs, err := lookupIPv4WithDoHFallback(context.Background(), "router.example.test")
	if err != nil || len(addrs) != 1 || addrs[0].String() != "67.215.246.10" {
		t.Fatalf("addrs=%v err=%v", addrs, err)
	}
}

func TestOrderTunnelAddrsPrefersIPv4(t *testing.T) {
	got := orderTunnelAddrs([]string{"2606:4700::6810:e784", "104.16.231.132", "bogus", "104.16.231.132", "104.16.230.132"})
	want := []string{"104.16.231.132", "104.16.230.132", "2606:4700::6810:e784"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v", got)
	}
}

// An address from DNS that does not connect (broken route, filtered IP) falls
// back to the trycloudflare.com anycast addresses.
func TestDialTunnelTCPFallsBackToAnycastWhenDNSAddressFails(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		if c, err := ln.Accept(); err == nil {
			_ = c.Close()
		}
	}()
	var asked []string
	withTunnelResolvers(t, tunnelResolver{name: "system", lookup: fakeZone(&asked, map[string][]string{
		"fresh-name.trycloudflare.com": {"192.0.2.1"}, // TEST-NET: never answers
		"trycloudflare.com":            {"127.0.0.1"},
	})})
	tunnelAnycastApex = "trycloudflare.com"
	prev := tunnelPerAddressDialTimeout
	tunnelPerAddressDialTimeout = 200 * time.Millisecond
	defer func() { tunnelPerAddressDialTimeout = prev }()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	conn, route, err := dialTunnelTCP(context.Background(), nil, "fresh-name.trycloudflare.com", port)
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	if !strings.Contains(route, "anycast trycloudflare.com") {
		t.Fatalf("route=%s", route)
	}
}

func TestStatusLineRecorderKeepsUpgradeStatus(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	go func() { _, _ = io.WriteString(b, "HTTP/1.1 530 <none>\r\nServer: cloudflare\r\n\r\n") }()
	rec := &statusLineRecorder{Conn: a}
	buf := make([]byte, 64)
	_, _ = rec.Read(buf)
	if got := rec.statusLine(); got != "HTTP/1.1 530 <none>" {
		t.Fatalf("status=%q", got)
	}
}

func TestNetDiagTargetParsing(t *testing.T) {
	host, key, err := diagHostFromTarget("GMT1-FARM-AUSTIN-IDEAS-BIZRATE." + fieldLogRealKey)
	if err != nil || host != "farm-austin-ideas-bizrate.trycloudflare.com" || key == "" {
		t.Fatalf("host=%s key=%s err=%v", host, key, err)
	}
	host, key, err = diagHostFromTarget("https://brave-otter.trycloudflare.com")
	if err != nil || host != "brave-otter.trycloudflare.com" || key != "" {
		t.Fatalf("host=%s key=%s err=%v", host, key, err)
	}
	if _, _, err := diagHostFromTarget("example.com"); err == nil {
		t.Fatal("non-tunnel target accepted")
	}
	if HandleNetDiagMode([]string{"--host"}) {
		t.Fatal("--host treated as --net-diag")
	}
}
