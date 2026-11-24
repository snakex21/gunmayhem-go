package game

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eclipse/paho.golang/paho"
	mqtt "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
	"github.com/mochi-mqtt/server/v2/listeners"
)

// startTestMQTTBroker runs an in-process MQTT v5 broker (mochi-mqtt) with a
// WebSocket listener and returns its ws:// URL.
func startTestMQTTBroker(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	srv := mqtt.New(&mqtt.Options{InlineClient: false, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err := srv.AddHook(new(auth.AllowHook), nil); err != nil {
		t.Fatal(err)
	}
	if err := srv.AddListener(listeners.NewWebsocket(listeners.Config{ID: "ws-" + addr, Address: addr})); err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve() }()
	t.Cleanup(func() { _ = srv.Close() })
	deadline := time.Now().Add(3 * time.Second)
	for {
		c, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
		if err == nil {
			_ = c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("test broker did not start: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	return "ws://" + addr + "/mqtt"
}

// useTestMQTTList points the MQTT list at the given brokers under a fresh
// random TEST topic root and shortens the browser's settle time.
func useTestMQTTList(t *testing.T, urls ...string) mqttListConfig {
	t.Helper()
	cfg := mqttListConfig{Root: fmt.Sprintf("gmtest-%d", time.Now().UnixNano()%1e12)}
	for i, u := range urls {
		cfg.Brokers = append(cfg.Brokers, mqttBroker{Name: fmt.Sprintf("b%d", i), URL: u})
	}
	restore := setMQTTListConfig(cfg)
	prevSettle := mqttListSettle
	mqttListSettle = 150 * time.Millisecond
	t.Cleanup(func() {
		restore()
		mqttListSettle = prevSettle
	})
	return cfg
}

func fastMQTTAnnouncer(t *testing.T, src publicListSource, cfg mqttListConfig) *mqttListAnnouncer {
	t.Helper()
	a := newMQTTListAnnouncer(src, cfg)
	if a == nil {
		t.Fatal("MQTT announcer not created for a test config")
	}
	a.tick = 10 * time.Millisecond
	a.republish = 300 * time.Millisecond
	a.minSpacing = 20 * time.Millisecond
	a.backoffMin = 50 * time.Millisecond
	a.start()
	t.Cleanup(func() {
		a.Close()
		a.wait(3 * time.Second)
	})
	return a
}

// mqttEntries lists what a fresh browser watcher sees right now.
func mqttEntries(t *testing.T, cfg mqttListConfig) []publicListEntry {
	t.Helper()
	stopMQTTListWatcher()
	entries, err := fetchMQTTListEntries(cfg, 3*time.Second)
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	return entries
}

func currentMQTTEntries(cfg mqttListConfig) []publicListEntry {
	entries, _ := fetchMQTTListEntries(cfg, 3*time.Second)
	return entries
}

// rawMQTTPublisher connects like a host (optionally with the Last Will on
// topic) and keeps the underlying connection so a test can "crash" it.
type rawMQTTPublisher struct {
	c    *paho.Client
	mu   sync.Mutex
	conn net.Conn
}

func newRawMQTTPublisher(t *testing.T, brokerURL string, will *mqttListWill) *rawMQTTPublisher {
	t.Helper()
	p := &rawMQTTPublisher{}
	prev := mqttDialFunc
	mqttDialFunc = func(ctx context.Context, raw string) (net.Conn, error) {
		conn, err := dialMQTTWebSocket(ctx, raw)
		p.mu.Lock()
		p.conn = conn
		p.mu.Unlock()
		return conn, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := mqttListConnect(ctx, mqttBroker{Name: "raw", URL: brokerURL}, will, nil)
	mqttDialFunc = prev
	if err != nil {
		t.Fatal(err)
	}
	p.c = c
	t.Cleanup(func() { _ = c.Disconnect(&paho.Disconnect{}) })
	return p
}

func (p *rawMQTTPublisher) publish(t *testing.T, topic string, payload []byte, expiry time.Duration) {
	t.Helper()
	if err := mqttPublishRetained(context.Background(), p.c, topic, payload, expiry); err != nil {
		t.Fatal(err)
	}
}

func (p *rawMQTTPublisher) crash() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.conn != nil {
		_ = p.conn.Close()
	}
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func TestMQTTSessionTopicParse(t *testing.T) {
	root := "gmtest-root"
	topic := mqttSessionTopic(root, 28, "0123456789ABCDEF")
	if topic != "gmtest-root/v1/p28/sessions/0123456789ABCDEF" {
		t.Fatalf("topic=%q", topic)
	}
	if proto, sid, ok := parseMQTTSessionTopic(root, topic); !ok || proto != 28 || sid != "0123456789ABCDEF" {
		t.Fatalf("parse=%d %q %v", proto, sid, ok)
	}
	for _, bad := range []string{
		"other-root/v1/p28/sessions/0123456789ABCDEF",
		"gmtest-root/v2/p28/sessions/0123456789ABCDEF",
		"gmtest-root/v1/28/sessions/0123456789ABCDEF",
		"gmtest-root/v1/p028/sessions/0123456789ABCDEF",
		"gmtest-root/v1/p0/sessions/0123456789ABCDEF",
		"gmtest-root/v1/p28/session/0123456789ABCDEF",
		"gmtest-root/v1/p28/sessions/0123456789abcdef",
		"gmtest-root/v1/p28/sessions/0123456789ABCDEF/x",
	} {
		if _, _, ok := parseMQTTSessionTopic(root, bad); ok {
			t.Fatalf("accepted %q", bad)
		}
	}
	if mqttSessionFilter(root) != "gmtest-root/v1/+/sessions/+" {
		t.Fatal(mqttSessionFilter(root))
	}
}

func TestMQTTListNeverUsesProductionRootFromTests(t *testing.T) {
	prod := mqttListConfig{Brokers: mqttListDefaultBrokers, Root: mqttListTopicRoot}
	if mqttListConfigUsable(prod) {
		t.Fatal("a test binary may not use the production MQTT topic root")
	}
	if newMQTTListAnnouncer(newTestListSource().source(), prod) != nil {
		t.Fatal("announcer created for the production root")
	}
	if _, err := fetchMQTTListEntries(prod, time.Second); err == nil {
		t.Fatal("browser subscribed to the production root from a test")
	}
	if !mqttTopicRootRE.MatchString(mqttListTopicRoot) || len(mqttListDefaultBrokers) < 2 {
		t.Fatal("production MQTT config invalid")
	}
	for _, b := range mqttListDefaultBrokers {
		if !strings.HasPrefix(b.URL, "wss://") {
			t.Fatalf("production broker %s must use secure WebSockets", b.URL)
		}
	}
}

func TestMQTTListRetainedAnnouncementUpdateAndClose(t *testing.T) {
	broker := startTestMQTTBroker(t)
	cfg := useTestMQTTList(t, broker)
	src := newTestListSource()
	a := fastMQTTAnnouncer(t, src.source(), cfg)
	waitFor(t, "first publish", func() bool { return a.listed() })

	// A browser that connects AFTER the publish still gets it (retained).
	entries := mqttEntries(t, cfg)
	if len(entries) != 1 {
		t.Fatalf("entries=%+v", entries)
	}
	e := entries[0]
	if e.Ann.SessionID != "0123456789ABCDEF" || e.Ann.Name != "Friday Mayhem" || e.Ann.Mode != "campaign" ||
		e.Ann.Players != 1 || e.Ann.MaxPlayers != 4 || e.Ann.Tunnel != "brave-otter.trycloudflare.com" ||
		e.WSURL != testPublicTunnel || e.NeedsUpdate {
		t.Fatalf("entry=%+v", e)
	}
	if life := e.Ann.ExpiresAt - e.Ann.Timestamp; life != int64(mqttListLifetime/time.Second) {
		t.Fatalf("lifetime=%d", life)
	}
	raw := mustJSON(e.Ann)
	for _, banned := range []string{"203.0.113.5", "DirectAddress", "Probe"} {
		if strings.Contains(string(raw), banned) {
			t.Fatalf("payload leaks %q: %s", banned, raw)
		}
	}

	// Player count changes reach the live subscription early.
	src.setPlayers(3)
	waitFor(t, "player update", func() bool {
		es := currentMQTTEntries(cfg)
		return len(es) == 1 && es[0].Ann.Players == 3
	})

	// Closing clears the retained entry: live subscribers drop it and a new
	// subscriber never sees it.
	a.Close()
	if !a.wait(3 * time.Second) {
		t.Fatal("announcer did not stop")
	}
	waitFor(t, "live removal", func() bool { return len(currentMQTTEntries(cfg)) == 0 })
	if es := mqttEntries(t, cfg); len(es) != 0 {
		t.Fatalf("closed session still retained: %+v", es)
	}
}

func TestMQTTListLastWillClearsCrashedHost(t *testing.T) {
	broker := startTestMQTTBroker(t)
	cfg := useTestMQTTList(t, broker)
	sid := "0123456789ABCDEF"
	topic := mqttSessionTopic(cfg.Root, netplayProtocolVersion, sid)
	host := newRawMQTTPublisher(t, broker, mqttListWillFor(cfg.Root, sid, time.Now().Add(-time.Hour))) // an old Will still clears
	host.publish(t, topic, mustJSON(goodAnnLife(sid, time.Now(), mqttListLifetime)), mqttListLifetime)
	waitFor(t, "announcement", func() bool { return len(currentMQTTEntries(cfg)) == 1 })
	host.crash() // no DISCONNECT: the broker sends the Last Will
	waitFor(t, "Last Will removal", func() bool { return len(currentMQTTEntries(cfg)) == 0 })
	if es := mqttEntries(t, cfg); len(es) != 0 {
		t.Fatalf("crashed host still retained: %+v", es)
	}
}

func goodAnnLife(sid string, now time.Time, life time.Duration) publicListAnnouncement {
	a := goodAnn(sid, now)
	a.ExpiresAt = now.Add(life).Unix()
	return a
}

func TestMQTTListEntriesExpire(t *testing.T) {
	broker := startTestMQTTBroker(t)
	cfg := useTestMQTTList(t, broker)
	sid := "0123456789ABCDEF"
	topic := mqttSessionTopic(cfg.Root, netplayProtocolVersion, sid)
	pub := newRawMQTTPublisher(t, broker, nil)
	pub.publish(t, topic, mustJSON(goodAnnLife(sid, time.Now(), 2*time.Second)), 2*time.Second)
	waitFor(t, "announcement", func() bool { return len(currentMQTTEntries(cfg)) == 1 })
	time.Sleep(2300 * time.Millisecond)
	if es := currentMQTTEntries(cfg); len(es) != 0 {
		t.Fatalf("expired entry still listed by the running browser: %+v", es)
	}
	// The broker dropped the retained message too (Message Expiry Interval).
	time.Sleep(1200 * time.Millisecond)
	if es := mqttEntries(t, cfg); len(es) != 0 {
		t.Fatalf("expired retained message delivered to a new browser: %+v", es)
	}
}

func TestMQTTListMergesBrokers(t *testing.T) {
	b1, b2 := startTestMQTTBroker(t), startTestMQTTBroker(t)
	// A third broker that does not answer must not break the list.
	cfg := useTestMQTTList(t, b1, b2, "ws://127.0.0.1:1/mqtt")
	p1 := newRawMQTTPublisher(t, b1, nil)
	p2 := newRawMQTTPublisher(t, b2, nil)
	now := time.Now()
	topic := func(sid string) string { return mqttSessionTopic(cfg.Root, netplayProtocolVersion, sid) }
	only1 := goodAnnLife("1111111111111111", now, time.Minute)
	only2 := goodAnnLife("2222222222222222", now, time.Minute)
	only2.Tunnel = "calm-heron.trycloudflare.com"
	older := goodAnnLife("3333333333333333", now.Add(-10*time.Second), time.Minute)
	older.Players = 1
	newer := goodAnnLife("3333333333333333", now, time.Minute)
	newer.Players = 2
	p1.publish(t, topic(only1.SessionID), mustJSON(only1), time.Minute)
	p2.publish(t, topic(only2.SessionID), mustJSON(only2), time.Minute)
	p1.publish(t, topic(newer.SessionID), mustJSON(newer), time.Minute)
	p2.publish(t, topic(older.SessionID), mustJSON(older), time.Minute)
	entries := mqttEntries(t, cfg)
	if len(entries) != 3 {
		t.Fatalf("entries=%+v", entries)
	}
	for _, e := range entries {
		if e.Ann.SessionID == "3333333333333333" && e.Ann.Players != 2 {
			t.Fatalf("older duplicate won: %+v", e.Ann)
		}
	}
}

func TestMQTTListRejectsMalformedAndSpam(t *testing.T) {
	broker := startTestMQTTBroker(t)
	cfg := useTestMQTTList(t, broker)
	pub := newRawMQTTPublisher(t, broker, nil)
	now := time.Now()
	topic := func(proto int, sid string) string { return mqttSessionTopic(cfg.Root, proto, sid) }
	good := goodAnnLife("0123456789ABCDEF", now, time.Minute)
	pub.publish(t, topic(netplayProtocolVersion, good.SessionID), mustJSON(good), time.Minute)

	sidMismatch := goodAnnLife("1111111111111111", now, time.Minute)
	pub.publish(t, topic(netplayProtocolVersion, "2222222222222222"), mustJSON(sidMismatch), time.Minute)
	protoMismatch := goodAnnLife("3333333333333333", now, time.Minute)
	pub.publish(t, topic(netplayProtocolVersion+1, protoMismatch.SessionID), mustJSON(protoMismatch), time.Minute)
	foreignTunnel := goodAnnLife("4444444444444444", now, time.Minute)
	foreignTunnel.Tunnel = "evil.example.com"
	pub.publish(t, topic(netplayProtocolVersion, foreignTunnel.SessionID), mustJSON(foreignTunnel), time.Minute)
	tooLong := goodAnnLife("5555555555555555", now, 5*time.Minute)
	pub.publish(t, topic(netplayProtocolVersion, tooLong.SessionID), mustJSON(tooLong), time.Minute)
	foreignApp := goodAnnLife("6666666666666666", now, time.Minute)
	foreignApp.App = "other-game"
	pub.publish(t, topic(netplayProtocolVersion, foreignApp.SessionID), mustJSON(foreignApp), time.Minute)
	pub.publish(t, topic(netplayProtocolVersion, "7777777777777777"), []byte("{not json"), time.Minute)
	pub.publish(t, topic(netplayProtocolVersion, "8888888888888888"), []byte(strings.Repeat("x", publicListMaxMessage+1)), time.Minute)
	badName := goodAnnLife("9999999999999999", now, time.Minute)
	badName.Name = "evil\x07name"
	pub.publish(t, topic(netplayProtocolVersion, badName.SessionID), mustJSON(badName), time.Minute)

	entries := mqttEntries(t, cfg)
	if len(entries) != 1 || entries[0].Ann.SessionID != good.SessionID {
		t.Fatalf("entries=%+v", entries)
	}

	// Flooding with valid-looking entries stays bounded.
	for i := 0; i < mqttListMaxEntriesPerBroker+40; i++ {
		a := goodAnnLife(fmt.Sprintf("A%015X", i), now, time.Minute)
		pub.publish(t, topic(netplayProtocolVersion, a.SessionID), mustJSON(a), time.Minute)
	}
	waitFor(t, "flood", func() bool { return len(currentMQTTEntries(cfg)) == publicListMaxSessions })
	w := acquireMQTTListWatcher(cfg)
	w.mu.Lock()
	n := 0
	for _, st := range w.brokers {
		n += len(st.entries)
	}
	w.mu.Unlock()
	if n > mqttListMaxEntriesPerBroker {
		t.Fatalf("watcher keeps %d entries", n)
	}
}

func TestMQTTListNeverPublishesIneligibleSession(t *testing.T) {
	broker := startTestMQTTBroker(t)
	cfg := useTestMQTTList(t, broker)
	src := newTestListSource()
	src.allowed = false // INVITE / closed
	a := fastMQTTAnnouncer(t, src.source(), cfg)
	time.Sleep(300 * time.Millisecond)
	if a.listed() || a.sent.Load() != 0 {
		t.Fatal("ineligible session published")
	}
	if es := mqttEntries(t, cfg); len(es) != 0 {
		t.Fatalf("entries=%+v", es)
	}
	// Becoming ineligible after publishing clears the entry.
	src.mu.Lock()
	src.allowed = true
	src.mu.Unlock()
	waitFor(t, "publish", func() bool { return a.listed() })
	src.mu.Lock()
	src.allowed = false
	src.mu.Unlock()
	waitFor(t, "clear", func() bool { return !a.listed() })
	if es := mqttEntries(t, cfg); len(es) != 0 {
		t.Fatalf("entry kept after the session became ineligible: %+v", es)
	}
}

func TestDiscoverMQTTOpenServersProbesTheTunnel(t *testing.T) {
	broker := startTestMQTTBroker(t)
	cfg := useTestMQTTList(t, broker)
	host := startProbeTarget(t, false)
	a := fastMQTTAnnouncer(t, publicListSource{
		info:     host.publicProbeInfo,
		tunnel:   func() (string, bool) { return testPublicTunnel, true },
		eligible: func() bool { return !host.inviteOnly },
	}, cfg)
	waitFor(t, "announcement", func() bool { return a.listed() })
	// Spam that points at a tunnel which is not this session.
	pub := newRawMQTTPublisher(t, broker, nil)
	spam := goodAnnLife("ABABABABABABABAB", time.Now(), time.Minute)
	spam.Tunnel = "spam-host.trycloudflare.com"
	pub.publish(t, mqttSessionTopic(cfg.Root, netplayProtocolVersion, spam.SessionID), mustJSON(spam), time.Minute)
	stopMQTTListWatcher()

	servers, err := discoverMQTTOpenServers(5 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(servers) != 1 || servers[0].ID != "0123456789ABCDEF" || servers[0].Sources != "MQTT" || servers[0].Transport != "cloudflare" {
		t.Fatalf("servers=%+v", servers)
	}
	if onlineServerSource(servers[0]) != "MQTT" {
		t.Fatalf("badge=%q", onlineServerSource(servers[0]))
	}
	dht, https := servers[0], servers[0]
	dht.Sources, https.Sources = "DHT", "HTTPS"
	merged := mergeServerLists(mergeServerLists([]multiplayerServerInfo{dht}, servers), []multiplayerServerInfo{https})
	if len(merged) != 1 || merged[0].Sources != "DHT + MQTT + HTTPS" || onlineServerSource(merged[0]) != "DHT+MQTT" {
		t.Fatalf("merged=%+v badge=%q", merged, onlineServerSource(merged[0]))
	}
	if got := onlineServerSource(multiplayerServerInfo{Sources: "HTTPS + DHT"}); got != "DHT+HTTPS" {
		t.Fatalf("HTTPS badge=%q", got)
	}
}

func TestSyncPublicListAnnouncerStartsMQTTOnlyForOpenInternet(t *testing.T) {
	newFakeNtfy(t)
	useTestMQTTList(t, "ws://127.0.0.1:1/mqtt")
	s, err := newHostNetplay("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	g := New()
	g.netplay = s
	g.cloudflareTunnel = &cloudflareQuickTunnel{}
	defer func() {
		g.cloudflareTunnel = nil
		g.closePublicListAnnouncers()
	}()
	cases := []struct {
		name              string
		scope, visibility int
		toggle            bool
		want              bool
	}{
		{"open internet", onlineSessionScopeInternet, onlineSessionOpen, true, true},
		{"open internet opted out", onlineSessionScopeInternet, onlineSessionOpen, false, false},
		{"invite internet", onlineSessionScopeInternet, onlineSessionInviteOnly, true, false},
		{"open lan", onlineSessionScopeLAN, onlineSessionOpen, true, false},
		{"invite lan", onlineSessionScopeLAN, onlineSessionInviteOnly, true, false},
	}
	for _, tc := range cases {
		g.onlineSessionScope = tc.scope
		g.onlineSessionVisibility = tc.visibility
		s.inviteOnly = tc.visibility == onlineSessionInviteOnly
		g.publicListHTTPS = tc.toggle
		g.syncPublicListAnnouncer()
		if got := g.publicListMQTT != nil; got != tc.want {
			t.Fatalf("%s: MQTT announcer=%v want %v", tc.name, got, tc.want)
		}
		if got := g.publicListAnnouncer != nil; got != tc.want {
			t.Fatalf("%s: ntfy announcer=%v want %v", tc.name, got, tc.want)
		}
	}
}

func TestInternetListUnavailableCountsMQTT(t *testing.T) {
	dhtErr := errors.New("DHT unavailable")
	if (serverDiscoveryResult{DHTErr: dhtErr, MQTTOK: true}).internetListUnavailable() {
		t.Fatal("MQTT answered: the list is available")
	}
	if !(serverDiscoveryResult{DHTErr: dhtErr, MQTTErr: errors.New("x"), HTTPSErr: errors.New("y")}).internetListUnavailable() {
		t.Fatal("all lists failed: unavailable")
	}
}

// Live check against the real public brokers with a random TEST topic root
// (never the production one). Each broker is tested on its own: live
// delivery to a running browser, retained delivery to a fresh browser, and
// the Last Will clearing a crashed host. Only a broker that cannot deliver
// live messages fails the test; missing retain support is reported.
//
//	set GUNMAYHEM_LIVE_MQTT_TEST=1
//	go test ./internal/game -run TestLivePublicListMQTT -v -count=1 -timeout 3m
func TestLivePublicListMQTT(t *testing.T) {
	if os.Getenv("GUNMAYHEM_LIVE_MQTT_TEST") != "1" {
		t.Skip("set GUNMAYHEM_LIVE_MQTT_TEST=1 to use the real public MQTT brokers with a test topic")
	}
	brokers := append([]mqttBroker(nil), mqttListDefaultBrokers...)
	brokers = append(brokers, mqttBroker{Name: "hivemq-not-used-by-the-game", URL: "wss://broker.hivemq.com:8884/mqtt"})
	for _, b := range brokers {
		t.Run(b.Name, func(t *testing.T) {
			cfg := mqttListConfig{Brokers: []mqttBroker{b}, Root: fmt.Sprintf("gmlivetest-%d", time.Now().UnixNano()%1e12)}
			restore := setMQTTListConfig(cfg)
			defer restore()
			sid := "0123456789ABCDEF"
			topic := mqttSessionTopic(cfg.Root, netplayProtocolVersion, sid)
			waitEntries := func(want int, limit time.Duration) (time.Duration, bool) {
				start := time.Now()
				for time.Since(start) < limit {
					if len(currentMQTTEntries(cfg)) == want {
						return time.Since(start), true
					}
					time.Sleep(50 * time.Millisecond)
				}
				return limit, false
			}

			start := time.Now()
			if _, err := fetchMQTTListEntries(cfg, 10*time.Second); err != nil {
				t.Fatalf("browser subscribe: %v", err)
			}
			subscribe := time.Since(start)

			start = time.Now()
			host := newRawMQTTPublisher(t, b.URL, mqttListWillFor(cfg.Root, sid, time.Now()))
			connect := time.Since(start)
			host.publish(t, topic, mustJSON(goodAnnLife(sid, time.Now(), mqttListLifetime)), mqttListLifetime)
			live, ok := waitEntries(1, 10*time.Second)
			if !ok {
				t.Fatal("live announcement not delivered to the running browser")
			}

			stopMQTTListWatcher()
			start = time.Now()
			entries, err := fetchMQTTListEntries(cfg, 10*time.Second)
			retained := err == nil && len(entries) == 1
			fresh := time.Since(start)

			if !retained {
				// Live watcher again, so the Will is seen as a live message.
				stopMQTTListWatcher()
				_, _ = fetchMQTTListEntries(cfg, 10*time.Second)
				host.publish(t, topic, mustJSON(goodAnnLife(sid, time.Now(), mqttListLifetime)), mqttListLifetime)
				if _, ok := waitEntries(1, 10*time.Second); !ok {
					t.Fatal("re-announcement not delivered")
				}
			}
			host.crash()
			will, willOK := waitEntries(0, 30*time.Second)
			t.Logf("%s: browser-subscribe=%v host-connect=%v live-delivery=%v retained-to-new-browser=%v (%v) last-will-clear=%v (%v)",
				b.URL, subscribe.Round(time.Millisecond), connect.Round(time.Millisecond), live.Round(time.Millisecond),
				retained, fresh.Round(time.Millisecond), willOK, will.Round(time.Millisecond))
		})
	}
}
