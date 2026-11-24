package game

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
	"golang.org/x/net/websocket"
)

// offlineDHTBootstrapEnv is the unit-test default (see TestMain): every DNS
// lookup fails and there are no fallbacks or cache, so nothing leaves the
// machine.
func offlineDHTBootstrapEnv() *dhtBootstrapEnv {
	return &dhtBootstrapEnv{
		routers: []string{"router.bittorrent.com:6881"},
		lookup: func(context.Context, string) ([]netip.Addr, error) {
			return nil, &net.DNSError{Err: "no such host", Name: "test", IsNotFound: true}
		},
	}
}

// withDHTBootstrapEnv installs env for one test.
func withDHTBootstrapEnv(t *testing.T, env *dhtBootstrapEnv) {
	t.Helper()
	prev := setDHTBootstrapEnv(env)
	t.Cleanup(func() { setDHTBootstrapEnv(prev) })
}

// fakeDHTNode answers get_peers on 127.0.0.1 with a token and the given peer.
func fakeDHTNode(t *testing.T, peer string) (*net.UDPAddr, *atomic.Int32) {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	var queries atomic.Int32
	var values []any
	if peer != "" {
		ap := netip.MustParseAddrPort(peer)
		compact := make([]byte, 6)
		ip4 := ap.Addr().As4()
		copy(compact, ip4[:])
		binary.BigEndian.PutUint16(compact[4:], ap.Port())
		values = []any{compact}
	}
	go func() {
		buf := make([]byte, globalDHTPacketMax)
		for {
			n, from, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			msg, err := decodeBencodeMessage(buf[:n])
			if err != nil || string(bgetBytes(msg, "q")) != "get_peers" {
				continue
			}
			queries.Add(1)
			r := map[string]any{"id": make([]byte, 20), "token": []byte("tok")}
			if len(values) > 0 {
				r["values"] = values
			}
			_, _ = conn.WriteToUDP(bencodeMap(map[string]any{"r": r, "t": bgetBytes(msg, "t"), "y": []byte("r")}), from)
		}
	}()
	return conn.LocalAddr().(*net.UDPAddr), &queries
}

// deadUDPAddr is a loopback port that nobody answers on.
func deadUDPAddr(t *testing.T) string {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	addr := conn.LocalAddr().String()
	_ = conn.Close()
	return addr
}

func failingDNS(calls *atomic.Int32) func(context.Context, string) ([]netip.Addr, error) {
	return func(context.Context, string) ([]netip.Addr, error) {
		if calls != nil {
			calls.Add(1)
		}
		return nil, &net.DNSError{Err: "server misbehaving", Name: "blocked", IsNotFound: true}
	}
}

func TestDHTBootstrapDNSFailureFallsBackToLiteralNodes(t *testing.T) {
	node, queries := fakeDHTNode(t, "203.0.113.9:40000")
	var dns atomic.Int32
	withDHTBootstrapEnv(t, &dhtBootstrapEnv{
		routers:       []string{"router.bittorrent.com:6881", "dht.transmissionbt.com:6881"},
		fallbacks:     []string{node.String()},
		lookup:        failingDNS(&dns),
		allowLoopback: true,
	})
	nodes, report := resolveDHTBootstrap(context.Background())
	if len(nodes) != 1 || report.DNSOK != 0 || report.Fallbacks != 1 || len(report.DNSErrors) != 2 || dns.Load() != 2 {
		t.Fatalf("nodes=%v report=%+v dns=%d", nodes, report, dns.Load())
	}
	peers, err := discoverDHTPeerAddresses(globalOpenDHTInfoHashAt(time.Now()), 3*time.Second)
	if err != nil || len(peers) != 1 || peers[0] != "203.0.113.9:40000" {
		t.Fatalf("peers=%v err=%v", peers, err)
	}
	if queries.Load() == 0 {
		t.Fatal("fallback node was never queried")
	}
}

func TestDHTBootstrapStalledDNSDoesNotEatTheBudget(t *testing.T) {
	node, _ := fakeDHTNode(t, "203.0.113.10:40001")
	withDHTBootstrapEnv(t, &dhtBootstrapEnv{
		routers:   []string{"a.example:6881", "b.example:6881", "c.example:6881", "d.example:6881"},
		fallbacks: []string{node.String()},
		lookup: func(ctx context.Context, _ string) ([]netip.Addr, error) {
			<-ctx.Done() // a resolver that never answers
			return nil, ctx.Err()
		},
		allowLoopback: true,
	})
	start := time.Now()
	nodes, report := resolveDHTBootstrap(context.Background())
	if elapsed := time.Since(start); elapsed > dhtBootstrapDNSTimeout+time.Second {
		t.Fatalf("parallel DNS took %v", elapsed)
	}
	if len(nodes) != 1 || len(report.DNSErrors) != 4 || !strings.Contains(report.String(), "timeout") {
		t.Fatalf("nodes=%v report=%s", nodes, report)
	}
}

func TestDHTBootstrapAllNodesUnreachableIsUnavailable(t *testing.T) {
	withDHTBootstrapEnv(t, &dhtBootstrapEnv{
		routers:       []string{"router.bittorrent.com:6881"},
		fallbacks:     []string{deadUDPAddr(t), deadUDPAddr(t)},
		lookup:        failingDNS(nil),
		allowLoopback: true,
	})
	client, err := newDHTLiteClient()
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	_, _, err = dhtTraversal(ctx, client, globalOpenDHTInfoHashAt(time.Now()))
	if !isDHTUnavailable(err) || !strings.Contains(err.Error(), "none of 2 bootstrap nodes answered") {
		t.Fatalf("err=%v", err)
	}

	// No address at all (DNS blocked, no cache, no fallback) is the same class.
	withDHTBootstrapEnv(t, offlineDHTBootstrapEnv())
	_, _, err = dhtTraversal(ctx, client, globalOpenDHTInfoHashAt(time.Now()))
	if !isDHTUnavailable(err) {
		t.Fatalf("no-address err=%v", err)
	}
}

func TestGlobalBrowserReportsDHTUnavailableOnce(t *testing.T) {
	withDHTBootstrapEnv(t, offlineDHTBootstrapEnv())
	servers, err := discoverGlobalOpenServers(2 * time.Second)
	if len(servers) != 0 || !isDHTUnavailable(err) {
		t.Fatalf("servers=%v err=%v", servers, err)
	}
	if n := strings.Count(err.Error(), "DHT unavailable"); n != 1 {
		t.Fatalf("error repeated %d times: %q", n, err)
	}
}

func TestGlobalBrowserNobodyHostingIsNotAnError(t *testing.T) {
	node, _ := fakeDHTNode(t, "") // answers with a token, no peers
	withDHTBootstrapEnv(t, &dhtBootstrapEnv{fallbacks: []string{node.String()}, allowLoopback: true})
	servers, err := discoverGlobalOpenServers(3 * time.Second)
	if len(servers) != 0 || err != nil {
		t.Fatalf("servers=%v err=%v", servers, err)
	}
}

func TestDHTNodeCacheBootstrapsWithoutDNS(t *testing.T) {
	dir := projectTestDir(t)
	path := filepath.Join(dir, dhtNodeCacheFile)
	cache := newDHTNodeCache(func() (string, error) { return path, nil })
	node, queries := fakeDHTNode(t, "203.0.113.11:40002")
	env := &dhtBootstrapEnv{
		fallbacks:     []string{node.String()},
		lookup:        failingDNS(nil),
		routers:       []string{"router.bittorrent.com:6881"},
		cache:         cache,
		allowLoopback: true,
	}
	withDHTBootstrapEnv(t, env)
	if _, err := discoverDHTPeerAddresses(globalOpenDHTInfoHashAt(time.Now()), 3*time.Second); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("responder cache not written: %v", err)
	}
	var data dhtNodeCacheData
	if err := json.Unmarshal(raw, &data); err != nil || data.Version != dhtNodeCacheVersion || len(data.Nodes) != 1 || data.Nodes[0].Addr != node.String() {
		t.Fatalf("cache=%s err=%v", raw, err)
	}

	// Next start: no DNS, no fallback - only the cache file.
	before := queries.Load()
	withDHTBootstrapEnv(t, &dhtBootstrapEnv{
		routers:       []string{"router.bittorrent.com:6881"},
		lookup:        failingDNS(nil),
		cache:         newDHTNodeCache(func() (string, error) { return path, nil }),
		allowLoopback: true,
	})
	nodes, report := resolveDHTBootstrap(context.Background())
	if len(nodes) != 1 || report.Cached != 1 {
		t.Fatalf("nodes=%v report=%+v", nodes, report)
	}
	peers, err := discoverDHTPeerAddresses(globalOpenDHTInfoHashAt(time.Now()), 3*time.Second)
	if err != nil || len(peers) != 1 || queries.Load() == before {
		t.Fatalf("cache bootstrap peers=%v err=%v", peers, err)
	}
}

func TestDHTNodeCacheRejectsBadEntries(t *testing.T) {
	now := time.Now()
	in := []dhtCachedNode{
		{Addr: "198.51.100.7:6881", Seen: now.Unix()},
		{Addr: "198.51.100.7:6881", Seen: now.Unix() - 10},                         // duplicate
		{Addr: "10.0.0.1:6881", Seen: now.Unix()},                                  // private
		{Addr: "127.0.0.1:6881", Seen: now.Unix()},                                 // loopback
		{Addr: "[2001:db8::1]:6881", Seen: now.Unix()},                             // not IPv4
		{Addr: "198.51.100.8:0", Seen: now.Unix()},                                 // no port
		{Addr: "198.51.100.9:6881", Seen: now.Add(-dhtNodeCacheMaxAge * 2).Unix()}, // too old
		{Addr: "198.51.100.10:6881", Seen: now.Add(48 * time.Hour).Unix()},         // future
		{Addr: "not an address", Seen: now.Unix()},
		{Addr: "198.51.100.11:6881", Seen: now.Unix() - 5},
	}
	got := sanitizeDHTCachedNodes(in, now, false)
	if len(got) != 2 || got[0].Addr != "198.51.100.7:6881" || got[1].Addr != "198.51.100.11:6881" {
		t.Fatalf("sanitized=%+v", got)
	}

	// A corrupt or oversized file is ignored, never fatal.
	dir := projectTestDir(t)
	path := filepath.Join(dir, dhtNodeCacheFile)
	if err := os.WriteFile(path, []byte("{garbage"), 0o644); err != nil {
		t.Fatal(err)
	}
	cache := newDHTNodeCache(func() (string, error) { return path, nil })
	if addrs := cache.bootstrapAddrs(now, false, 8); len(addrs) != 0 {
		t.Fatalf("corrupt cache produced %v", addrs)
	}
	if err := os.WriteFile(path, make([]byte, dhtNodeCacheMaxBytes+1), 0o644); err != nil {
		t.Fatal(err)
	}
	cache = newDHTNodeCache(func() (string, error) { return path, nil })
	if addrs := cache.bootstrapAddrs(now, false, 8); len(addrs) != 0 {
		t.Fatalf("oversized cache produced %v", addrs)
	}
}

// The browser must keep LAN results and show ONE friendly line (plus RETRY)
// when the public list is unreachable - never "SERVER SEARCH ERROR".
func TestBrowserDHTUnavailableKeepsLANAndShowsOneFriendlyLine(t *testing.T) {
	g := newOnlineBrowserGame(t, 1)
	ch := make(chan serverDiscoveryResult, 2)
	g.multiplayerDiscoveryCh = ch
	g.multiplayerDiscoveryDone = false
	lan := testOnlineServers(1)[:1]
	dhtErr := distinctDHTError([]error{
		&dhtUnavailableError{reason: "none of 6 bootstrap nodes answered"},
		&dhtUnavailableError{reason: "none of 6 bootstrap nodes answered"},
	})
	ch <- serverDiscoveryResult{Servers: lan, Done: false}
	g.pollMultiplayerServerBrowser()
	ch <- serverDiscoveryResult{Servers: lan, DHTErr: dhtErr, Done: true}
	g.pollMultiplayerServerBrowser()

	if len(g.multiplayerServers) != 1 || g.multiplayerServers[0].Name != "Open LAN" {
		t.Fatalf("LAN result lost: %+v", g.multiplayerServers)
	}
	if g.multiplayerMessage != onlineInternetListUnavailableText() {
		t.Fatalf("status=%q", g.multiplayerMessage)
	}
	upper := strings.ToUpper(g.multiplayerMessage)
	if strings.Contains(upper, "ERROR") || strings.Count(upper, "UNAVAILABLE") != 1 || strings.Contains(upper, "BOOTSTRAP") {
		t.Fatalf("status not a single friendly line: %q", g.multiplayerMessage)
	}
	if onlineMessageKind(g.multiplayerMessage) != uiToastWarning {
		t.Fatal("unavailable line is not a warning")
	}

	k := onlineBrowserKit(g)
	k.run(uiInput{X: -10, Y: -10})
	if !k.has("ob.retry") {
		t.Fatal("no RETRY next to the unavailable line")
	}
	if !k.has(onlineBrowserRowID(0)) {
		t.Fatal("LAN row not listed")
	}
	k.click(t, "ob.retry")
	if g.multiplayerDiscoveryCh == nil || g.multiplayerInternetUnavailable {
		t.Fatal("RETRY did not start a new search")
	}
	if k.run(uiInput{X: -10, Y: -10}); k.has("ob.retry") {
		t.Fatal("RETRY still shown while searching")
	}
	g.multiplayerDiscoveryCh = nil
}

func TestBrowserDHTUnavailableWithoutLANMakesJoinByCodePrimary(t *testing.T) {
	g := newOnlineBrowserGame(t, 0)
	g.multiplayerDiscoveryDone = false
	ch := make(chan serverDiscoveryResult, 1)
	g.multiplayerDiscoveryCh = ch
	ch <- serverDiscoveryResult{DHTErr: &dhtUnavailableError{reason: "x"}, Done: true}
	g.pollMultiplayerServerBrowser()
	if g.multiplayerMessage != onlineInternetListUnavailableText() || g.onlineBrowserStatusText() != "NO LAN SESSIONS" {
		t.Fatalf("status=%q / %q", g.multiplayerMessage, g.onlineBrowserStatusText())
	}
	g.multiplayerAddress = "GMT1-X.Y"
	k := onlineBrowserKit(g)
	k.run(uiInput{X: -10, Y: -10})
	if !k.has("ob.retry") || !k.has("ob.join") {
		t.Fatal("RETRY / JOIN missing")
	}
	g.drawCustomGameMenu(ebiten.NewImage(ScreenWidth, ScreenHeight))
}

func TestHostOpenListingFailedOffersInviteLink(t *testing.T) {
	g := newOnlineHostLobby(t, onlineSessionOpen)
	g.onlineSessionTab = true
	g.onlineSessionScope = onlineSessionScopeInternet
	tun := &cloudflareQuickTunnel{wsURL: "wss://brave-otter.trycloudflare.com/gm/netplay"}
	tun.publicReady.Store(true)
	tun.running.Store(true)
	g.cloudflareTunnel = tun
	g.p2pHost = &p2pQUICHost{}
	defer func() { g.cloudflareTunnel, g.p2pHost, g.onlineSessionScope = nil, nil, onlineSessionScopeLAN }()

	// Still publishing: no fallback yet.
	if g.currentHostOpenListingFailed() {
		t.Fatal("listing failed before any attempt")
	}
	g.p2pHost.setStatus("", false, &dhtUnavailableError{reason: "none answered"})
	if !g.currentHostOpenListingFailed() {
		t.Fatal("DHT failure not detected")
	}
	if s := g.onlineHostSteps()[1]; s.state != onlineStepError || s.title != "OPEN LISTING FAILED" || !strings.Contains(s.detail, "invite link") {
		t.Fatalf("step=%+v", s)
	}
	code, ready := g.currentHostDisplayJoinCode()
	if !ready || !strings.HasPrefix(code, cloudflareInviteCodePrefix) {
		t.Fatalf("fallback code=%q ready=%v", code, ready)
	}
	if wsURL, _, err := decodeCloudflareInviteCode(code); err != nil || !strings.Contains(wsURL, "brave-otter") {
		t.Fatalf("fallback code does not point at the tunnel: %v %v", wsURL, err)
	}
	k := onlineLobbyKit(g)
	k.run(uiInput{X: -10, Y: -10})
	if it, _ := g.customUI.item("on.copybig"); it.disabled {
		t.Fatal("COPY LINK disabled although the invite works")
	}
	g.drawCustomGameMenu(ebiten.NewImage(ScreenWidth, ScreenHeight))

	// Once DHT publishing succeeds the session is listed again.
	g.p2pHost.setStatus("198.51.100.4:7777", true, nil)
	if g.currentHostOpenListingFailed() {
		t.Fatal("still failed after publishing")
	}
}

// INVITE (GMT1) joins go over WSS only: the DHT bootstrap must never run.
func TestInviteJoinDoesNotTouchDHT(t *testing.T) {
	var bootstraps, dns atomic.Int32
	withDHTBootstrapEnv(t, &dhtBootstrapEnv{
		routers:     []string{"router.bittorrent.com:6881"},
		lookup:      failingDNS(&dns),
		onBootstrap: func() { bootstraps.Add(1) },
	})

	host, err := newHostNetplay("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	key, err := newOnlineSessionKey()
	if err != nil {
		t.Fatal(err)
	}
	authKey := decentralizedCodeSessionKey(decentralizedOpenCode(key))
	host.inviteOnly = true
	host.expectedSessionKey = authKey
	host.setAllowedRemotePlayers([5]bool{false, true, true, true, true})
	gateway := httptest.NewServer(newCloudflareGatewayMux(host))
	defer gateway.Close()

	prevDial := cloudflareWebSocketDial
	cloudflareWebSocketDial = func(ctx context.Context, config *websocket.Config) (*websocket.Conn, error) {
		if !strings.HasSuffix(config.Location.Hostname(), cloudflareTunnelHostSuffix) {
			return nil, errors.New("invite did not target the tunnel host")
		}
		local, _ := url.Parse(strings.Replace(gateway.URL, "http://", "ws://", 1) + config.Location.Path)
		cfg := *config
		cfg.Location = local
		return cfg.DialContext(ctx)
	}
	defer func() { cloudflareWebSocketDial = prevDial }()

	code, err := encodeCloudflareInviteCode("wss://brave-otter.trycloudflare.com", authKey)
	if err != nil {
		t.Fatal(err)
	}
	guest := New()
	defer guest.CloseNetplay()
	if err := guest.startNetClientFromInput(code); err != nil {
		t.Fatalf("invite join failed with DHT unavailable: %v", err)
	}
	if guest.netplay == nil || guest.netplay.assignedPlayer() < 2 {
		t.Fatal("guest has no player slot")
	}
	if bootstraps.Load() != 0 || dns.Load() != 0 {
		t.Fatalf("invite join touched the DHT: bootstraps=%d dns=%d", bootstraps.Load(), dns.Load())
	}
}

// Manual live check (real network): GUNMAYHEM_DHT_LIVE_TEST=1 go test -run TestDHTBootstrapLiveReport -v
func TestDHTBootstrapLiveReport(t *testing.T) {
	if os.Getenv("GUNMAYHEM_DHT_LIVE_TEST") != "1" {
		t.Skip("set GUNMAYHEM_DHT_LIVE_TEST=1 for the public Mainline DHT bootstrap report")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	nodes, report := resolveDHTBootstrap(ctx)
	t.Logf("bootstrap nodes=%d %s", len(nodes), report)
	client, err := newDHTLiteClient()
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	for _, node := range nodes {
		resp, err := client.getPeersTimeout(ctx, node, globalOpenDHTInfoHashAt(time.Now()), dhtBootstrapQueryTimeout)
		t.Logf("get_peers %s err=%v nodes=%d token=%d", node.Addr, err, len(resp.Nodes), len(resp.Token))
	}
	servers, err := discoverGlobalOpenServers(globalDHTLookupTimeout)
	t.Logf("browser lookup servers=%d err=%v", len(servers), err)

	// Same lookup with DNS blocked (VPN / filtering resolver): literal
	// fallbacks only, no cache.
	withDHTBootstrapEnv(t, &dhtBootstrapEnv{routers: globalDHTBootstrapRouters, fallbacks: globalDHTBootstrapFallbacks, lookup: failingDNS(nil)})
	servers, err = discoverGlobalOpenServers(globalDHTLookupTimeout)
	t.Logf("DNS-blocked browser lookup servers=%d err=%v", len(servers), err)
	if isDHTUnavailable(err) {
		t.Errorf("literal fallbacks did not bootstrap: %v", err)
	}
}
