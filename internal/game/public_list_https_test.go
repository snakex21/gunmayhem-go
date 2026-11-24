package game

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

// fakeNtfy is an httptest stand-in for ntfy.sh: POST /<topic> stores a
// message, GET /<topic>/json?poll=1 returns stored messages as NDJSON.
type fakeNtfy struct {
	t      *testing.T
	srv    *httptest.Server
	topic  string
	mu     sync.Mutex
	posts  []string
	extra  []string // raw lines appended to every poll response
	gets   atomic.Int32
	status atomic.Int32 // non-zero: answer every request with this status
	retry  string
}

func newFakeNtfy(t *testing.T) *fakeNtfy {
	t.Helper()
	f := &fakeNtfy{t: t, topic: "gm-test-topic-" + fmt.Sprint(time.Now().UnixNano()%1e9)}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	restore := setPublicListEndpoint(publicListEndpoint{BaseURL: f.srv.URL, Topic: f.topic})
	t.Cleanup(func() {
		restore()
		f.srv.Close()
	})
	return f
}

func (f *fakeNtfy) serve(w http.ResponseWriter, r *http.Request) {
	if code := f.status.Load(); code != 0 {
		if f.retry != "" {
			w.Header().Set("Retry-After", f.retry)
		}
		if r.Method == http.MethodGet {
			f.gets.Add(1)
		} else {
			f.mu.Lock()
			f.posts = append(f.posts, "<rejected>")
			f.mu.Unlock()
		}
		http.Error(w, "limit", int(code))
		return
	}
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/"+f.topic:
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.posts = append(f.posts, string(body))
		f.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	case r.Method == http.MethodGet && r.URL.Path == "/"+f.topic+"/json":
		f.gets.Add(1)
		if r.URL.Query().Get("poll") != "1" || r.URL.Query().Get("since") == "" {
			http.Error(w, "bad poll", http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		for i, body := range f.posts {
			if body == "<rejected>" {
				continue
			}
			line, _ := json.Marshal(ntfyStreamMessage{ID: fmt.Sprintf("m%d", i), Time: time.Now().Unix(), Event: "message", Topic: f.topic, Message: body})
			fmt.Fprintf(w, "%s\n", line)
		}
		for _, line := range f.extra {
			fmt.Fprintf(w, "%s\n", line)
		}
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeNtfy) postedBodies() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.posts...)
}

func (f *fakeNtfy) addRaw(ann publicListAnnouncement) {
	body, _ := json.Marshal(ann)
	f.mu.Lock()
	f.posts = append(f.posts, string(body))
	f.mu.Unlock()
}

const testPublicTunnel = "wss://brave-otter.trycloudflare.com/gm/netplay"

type testListSource struct {
	mu      sync.Mutex
	info    netProbeInfo
	ready   bool
	allowed bool
}

func (s *testListSource) source() publicListSource {
	return publicListSource{
		info: func() netProbeInfo {
			s.mu.Lock()
			defer s.mu.Unlock()
			return s.info
		},
		tunnel: func() (string, bool) {
			s.mu.Lock()
			defer s.mu.Unlock()
			return testPublicTunnel, s.ready
		},
		eligible: func() bool {
			s.mu.Lock()
			defer s.mu.Unlock()
			return s.allowed
		},
	}
}

func (s *testListSource) setPlayers(n int) {
	s.mu.Lock()
	s.info.Players = n
	s.mu.Unlock()
}

func newTestListSource() *testListSource {
	return &testListSource{
		ready: true, allowed: true,
		info: netProbeInfo{
			ID: "0123456789ABCDEF", Name: "Friday Mayhem", Players: 1, MaxPlayers: 4,
			RuleSummary:   "CAMPAIGN CO-OP - EXTRA - MISSION 3: DRONE YARD",
			DirectAddress: "203.0.113.5:7777", GameMode: SourceGameModeNormal, Lives: 5, Rounds: 3,
			TunnelAddress: testPublicTunnel,
		},
	}
}

func fastAnnouncer(t *testing.T, src publicListSource, tune ...func(*publicListAnnouncer)) *publicListAnnouncer {
	t.Helper()
	a := newPublicListAnnouncer(src, currentPublicListEndpoint())
	if a == nil {
		t.Fatal("announcer not created for a test endpoint")
	}
	a.tick = 5 * time.Millisecond
	a.fast = 60 * time.Millisecond
	a.slow = 250 * time.Millisecond
	a.fastPhase = 200 * time.Millisecond
	a.minSpacing = 30 * time.Millisecond
	a.retryAfter = 40 * time.Millisecond
	a.backoffMin = 300 * time.Millisecond
	a.backoffMax = time.Second
	for _, f := range tune {
		f(a)
	}
	go a.loop()
	t.Cleanup(func() { a.Close(); a.wait(2 * time.Second) })
	return a
}

func decodeAnn(t *testing.T, body string) publicListAnnouncement {
	t.Helper()
	var ann publicListAnnouncement
	if err := json.Unmarshal([]byte(body), &ann); err != nil {
		t.Fatalf("announcement is not JSON: %v %q", err, body)
	}
	return ann
}

func TestPublicListAnnouncerCadencePayloadAndClose(t *testing.T) {
	f := newFakeNtfy(t)
	src := newTestListSource()
	src.ready = false
	a := fastAnnouncer(t, src.source())
	time.Sleep(80 * time.Millisecond)
	if n := len(f.postedBodies()); n != 0 {
		t.Fatalf("announced %d times before the tunnel was ready", n)
	}
	src.mu.Lock()
	src.ready = true
	src.mu.Unlock()
	time.Sleep(190 * time.Millisecond) // fast phase: ~every 60 ms
	fastCount := len(f.postedBodies())
	if fastCount < 2 || fastCount > 5 {
		t.Fatalf("fast phase announcements=%d want 2..5", fastCount)
	}
	time.Sleep(400 * time.Millisecond) // slow phase: ~every 250 ms
	slowCount := len(f.postedBodies()) - fastCount
	if slowCount < 1 || slowCount > 3 {
		t.Fatalf("slow phase announcements=%d want 1..3", slowCount)
	}

	bodies := f.postedBodies()
	raw := bodies[0]
	ann := decodeAnn(t, raw)
	if ann.App != publicListAppID || ann.Format != publicListFormat || ann.State != publicListStateOpen ||
		ann.Protocol != netplayProtocolVersion || ann.SessionID != "0123456789ABCDEF" ||
		ann.Name != "Friday Mayhem" || ann.Mode != "campaign" || !strings.Contains(ann.Detail, "MISSION 3") ||
		ann.Players != 1 || ann.MaxPlayers != 4 || ann.Tunnel != "brave-otter.trycloudflare.com" {
		t.Fatalf("payload=%+v", ann)
	}
	if ann.ExpiresAt <= ann.Timestamp || time.Duration(ann.ExpiresAt-ann.Timestamp)*time.Second > publicListMaxLifetime {
		t.Fatalf("expiry ts=%d exp=%d", ann.Timestamp, ann.ExpiresAt)
	}
	// No personal data: no IP/direct address, no PC name, only known keys.
	if strings.Contains(raw, "203.0.113.5") {
		t.Fatalf("announcement leaks the direct address: %s", raw)
	}
	if host, err := os.Hostname(); err == nil && host != "" && strings.Contains(strings.ToLower(raw), strings.ToLower(host)) {
		t.Fatalf("announcement leaks the PC name: %s", raw)
	}
	var keys map[string]any
	_ = json.Unmarshal([]byte(raw), &keys)
	allowed := map[string]bool{"app": true, "fmt": true, "state": true, "proto": true, "game": true, "sid": true, "name": true,
		"mode": true, "detail": true, "players": true, "max": true, "tunnel": true, "ts": true, "exp": true}
	for k := range keys {
		if !allowed[k] {
			t.Fatalf("unexpected announcement field %q", k)
		}
	}
	if len(raw) > publicListMaxMessage {
		t.Fatalf("announcement too large: %d", len(raw))
	}

	before := len(f.postedBodies())
	a.Close()
	if !a.wait(2 * time.Second) {
		t.Fatal("announcer did not stop")
	}
	after := f.postedBodies()
	if len(after) != before+1 {
		t.Fatalf("close posted %d messages, want 1", len(after)-before)
	}
	closed := decodeAnn(t, after[len(after)-1])
	if closed.State != publicListStateClosed || closed.SessionID != "0123456789ABCDEF" || closed.Tunnel != "" || closed.Name != "" {
		t.Fatalf("closed message=%+v", closed)
	}
}

func TestPublicListAnnouncerPublishesPlayerCountChangeEarly(t *testing.T) {
	f := newFakeNtfy(t)
	src := newTestListSource()
	fastAnnouncer(t, src.source(), func(a *publicListAnnouncer) { a.fast = time.Hour }) // only the first announcement and changes
	waitFor(t, "first announcement", func() bool { return len(f.postedBodies()) >= 1 })
	src.setPlayers(3)
	waitFor(t, "change announcement", func() bool { return len(f.postedBodies()) >= 2 })
	if got := decodeAnn(t, f.postedBodies()[1]); got.Players != 3 {
		t.Fatalf("players=%d want 3", got.Players)
	}
}

func TestPublicListAnnouncerBacksOffOnRateLimit(t *testing.T) {
	f := newFakeNtfy(t)
	f.status.Store(http.StatusTooManyRequests)
	src := newTestListSource()
	a := fastAnnouncer(t, src.source())
	waitFor(t, "first attempt", func() bool { return len(f.postedBodies()) >= 1 })
	time.Sleep(200 * time.Millisecond) // within backoffMin (300 ms)
	if n := len(f.postedBodies()); n != 1 {
		t.Fatalf("attempts during backoff=%d want 1", n)
	}
	f.status.Store(0)
	waitFor(t, "retry after backoff", func() bool { return len(f.postedBodies()) >= 2 })
	if !a.published.Load() {
		t.Fatal("announcement not published after the backoff")
	}
	// A rejected-only session never sends "closed".
	f2 := newFakeNtfy(t)
	f2.status.Store(http.StatusTooManyRequests)
	b := fastAnnouncer(t, src.source())
	waitFor(t, "rejected attempt", func() bool { return len(f2.postedBodies()) >= 1 })
	b.Close()
	b.wait(2 * time.Second)
	if n := len(f2.postedBodies()); n != 1 {
		t.Fatalf("unpublished session posted %d messages", n)
	}
}

func TestPublicListAnnouncerSkipsIneligibleSession(t *testing.T) {
	f := newFakeNtfy(t)
	src := newTestListSource()
	src.allowed = false // e.g. the session became INVITE ONLY
	fastAnnouncer(t, src.source())
	time.Sleep(100 * time.Millisecond)
	if n := len(f.postedBodies()); n != 0 {
		t.Fatalf("ineligible session announced %d times", n)
	}
}

func TestPublicListNeverUsesProductionTopicFromTests(t *testing.T) {
	if publicListEndpointUsable(publicListEndpoint{BaseURL: publicListNtfyBaseURL, Topic: publicListNtfyTopic}) {
		t.Fatal("a test binary may not publish to the production topic")
	}
	if newPublicListAnnouncer(newTestListSource().source(), publicListEndpoint{BaseURL: publicListNtfyBaseURL, Topic: publicListNtfyTopic}) != nil {
		t.Fatal("announcer created for the production topic")
	}
	if !validNtfyTopic(publicListNtfyTopic) || len(publicListNtfyTopic) < 32 {
		t.Fatalf("production topic %q is not a valid long ntfy topic", publicListNtfyTopic)
	}
}

func TestSyncPublicListAnnouncerOnlyForOpenInternetWithToggle(t *testing.T) {
	newFakeNtfy(t)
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
		if g.publicListAnnouncer != nil {
			g.publicListAnnouncer.Close()
		}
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
		if got := g.publicListAnnouncer != nil; got != tc.want {
			t.Fatalf("%s: announcer=%v want %v", tc.name, got, tc.want)
		}
	}
	// No tunnel (LAN-only harness): never announced.
	g.onlineSessionScope, g.onlineSessionVisibility, s.inviteOnly, g.publicListHTTPS = onlineSessionScopeInternet, onlineSessionOpen, false, true
	g.cloudflareTunnel = nil
	g.syncPublicListAnnouncer()
	if g.publicListAnnouncer != nil {
		t.Fatal("announced without a Cloudflare tunnel")
	}
}

func goodAnn(sid string, now time.Time) publicListAnnouncement {
	return publicListAnnouncement{
		App: publicListAppID, Format: publicListFormat, State: publicListStateOpen, Protocol: netplayProtocolVersion,
		Game: "v0.17.0", SessionID: sid, Name: "Open Game", Mode: "versus", Players: 1, MaxPlayers: 4,
		Tunnel: "brave-otter.trycloudflare.com", Timestamp: now.Unix(), ExpiresAt: now.Add(3 * time.Minute).Unix(),
	}
}

func streamLine(topic string, ann any) string {
	body, _ := json.Marshal(ann)
	line, _ := json.Marshal(ntfyStreamMessage{ID: "x", Time: time.Now().Unix(), Event: "message", Topic: topic, Message: string(body)})
	return string(line)
}

func TestParsePublicListStreamFiltersAndDedupes(t *testing.T) {
	now := time.Now()
	topic := "gm-topic"
	var lines []string
	add := func(a any) { lines = append(lines, streamLine(topic, a)) }

	// Same session twice: the newer one wins (player count 2).
	older := goodAnn("AAAAAAAAAAAAAAAA", now.Add(-time.Minute))
	newer := goodAnn("AAAAAAAAAAAAAAAA", now)
	newer.Players = 2
	add(newer)
	add(older)
	// Opened, then closed: dropped.
	add(goodAnn("BBBBBBBBBBBBBBBB", now.Add(-30*time.Second)))
	closed := goodAnn("BBBBBBBBBBBBBBBB", now)
	closed.State = publicListStateClosed
	closed.Tunnel, closed.Name, closed.Mode, closed.Players, closed.MaxPlayers = "", "", "", 0, 0
	add(closed)
	// Expired.
	expired := goodAnn("CCCCCCCCCCCCCCCC", now.Add(-4*time.Minute))
	add(expired)
	// Another protocol: kept, flagged.
	other := goodAnn("DDDDDDDDDDDDDDDD", now)
	other.Protocol = netplayProtocolVersion - 1
	other.Tunnel = "other-host.trycloudflare.com"
	add(other)
	// Spam / malformed.
	wrongApp := goodAnn("EEEEEEEEEEEEEEEE", now)
	wrongApp.App = "spam"
	add(wrongApp)
	evil := goodAnn("FFFFFFFFFFFFFFFF", now)
	evil.Tunnel = "evil.example.com"
	add(evil)
	pathTunnel := goodAnn("1111111111111111", now)
	pathTunnel.Tunnel = "brave-otter.trycloudflare.com/x"
	add(pathTunnel)
	badSID := goodAnn("not-a-session-id", now)
	add(badSID)
	tooMany := goodAnn("2222222222222222", now)
	tooMany.Players, tooMany.MaxPlayers = 9, 9
	add(tooMany)
	future := goodAnn("3333333333333333", now.Add(time.Hour))
	add(future)
	longLife := goodAnn("4444444444444444", now)
	longLife.ExpiresAt = now.Add(time.Hour).Unix()
	add(longLife)
	ctrlName := goodAnn("5555555555555555", now)
	ctrlName.Name = "bad\x07name"
	add(ctrlName)
	oversized := goodAnn("6666666666666666", now)
	oversized.Detail = strings.Repeat("X", 2000)
	add(oversized)
	lines = append(lines,
		`{"event":"open","topic":"gm-topic"}`,
		`{"event":"keepalive"}`,
		`not json at all`,
		streamLine("other-topic", goodAnn("7777777777777777", now)),
		`{"id":"y","event":"message","topic":"gm-topic","message":"{\"app\":"}`,
	)

	entries, rejected := parsePublicListStream(strings.NewReader(strings.Join(lines, "\n")), topic, now)
	if len(entries) != 2 {
		t.Fatalf("entries=%+v want 2", entries)
	}
	if entries[0].Ann.SessionID != "AAAAAAAAAAAAAAAA" || entries[0].Ann.Players != 2 || entries[0].NeedsUpdate || entries[0].WSURL != testPublicTunnel {
		t.Fatalf("first entry=%+v", entries[0])
	}
	if entries[1].Ann.SessionID != "DDDDDDDDDDDDDDDD" || !entries[1].NeedsUpdate {
		t.Fatalf("protocol mismatch entry=%+v", entries[1])
	}
	if rejected < 12 {
		t.Fatalf("rejected=%d, want every spam/malformed line counted", rejected)
	}
}

func TestParsePublicListStreamCapsSessions(t *testing.T) {
	now := time.Now()
	var lines []string
	for i := 0; i < 100; i++ {
		lines = append(lines, streamLine("t", goodAnn(fmt.Sprintf("%016X", i+1), now)))
	}
	for i := 0; i < 20; i++ {
		a := goodAnn(fmt.Sprintf("%016X", 1000+i), now)
		a.Protocol = 1
		lines = append(lines, streamLine("t", a))
	}
	entries, _ := parsePublicListStream(strings.NewReader(strings.Join(lines, "\n")), "t", now)
	if len(entries) != publicListMaxSessions {
		t.Fatalf("entries=%d want cap %d", len(entries), publicListMaxSessions)
	}
	// Oversized response line (beyond the scanner buffer) ends the parse safely.
	huge := strings.Repeat("A", 64*1024)
	entries, _ = parsePublicListStream(strings.NewReader(huge+"\n"+lines[0]), "t", now)
	if len(entries) > 1 {
		t.Fatalf("oversized line parse returned %d entries", len(entries))
	}
}

func TestFetchPublicListRespectsPollIntervalAndBackoff(t *testing.T) {
	f := newFakeNtfy(t)
	f.addRaw(goodAnn("AAAAAAAAAAAAAAAA", time.Now()))
	e := currentPublicListEndpoint()
	got, err := fetchPublicListEntries(context.Background(), e)
	if err != nil || len(got) != 1 {
		t.Fatalf("first fetch=%v err=%v", got, err)
	}
	got, err = fetchPublicListEntries(context.Background(), e)
	if err != nil || len(got) != 1 || f.gets.Load() != 1 {
		t.Fatalf("second fetch within %v must reuse the result: gets=%d err=%v", publicListPollMinInterval, f.gets.Load(), err)
	}

	resetPublicListBrowserState()
	f.status.Store(http.StatusTooManyRequests)
	f.retry = "120"
	_, err = fetchPublicListEntries(context.Background(), e)
	var httpErr *publicListHTTPError
	if !errors.As(err, &httpErr) || httpErr.Status != http.StatusTooManyRequests {
		t.Fatalf("429 error=%v", err)
	}
	gets := f.gets.Load()
	f.status.Store(0)
	_, err = fetchPublicListEntries(context.Background(), e)
	if !errors.Is(err, errPublicListBackoff) || f.gets.Load() != gets {
		t.Fatalf("during backoff: err=%v gets=%d->%d", err, gets, f.gets.Load())
	}
	publicListPoll.mu.Lock()
	until := publicListPoll.backoffUntil
	publicListPoll.mu.Unlock()
	if time.Until(until) < 100*time.Second {
		t.Fatalf("Retry-After ignored: backoff until %v", time.Until(until))
	}
}

// startProbeTarget runs a real OPEN host behind the local WebSocket gateway
// and routes every *.trycloudflare.com WSS dial to it.
func startProbeTarget(t *testing.T, inviteOnly bool) *netplaySession {
	t.Helper()
	host, err := newHostNetplay("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { host.Close() })
	host.inviteOnly = inviteOnly
	host.publicSessionID = "0123456789ABCDEF"
	host.publicSessionName = "Probe Target"
	host.setPublicTunnelURL(testPublicTunnel)
	host.setPublicProbeDetails(netProbeInfo{GameMode: SourceGameModeNormal, Lives: 5, Rounds: 3})
	host.setAllowedRemotePlayers([5]bool{false, true, true, true, true})
	gateway := httptest.NewServer(newCloudflareGatewayMux(host))
	t.Cleanup(gateway.Close)
	prevDial := cloudflareWebSocketDial
	cloudflareWebSocketDial = func(ctx context.Context, config *websocket.Config) (*websocket.Conn, error) {
		local, _ := url.Parse(strings.Replace(gateway.URL, "http://", "ws://", 1) + config.Location.Path)
		cfg := *config
		cfg.Location = local
		return cfg.DialContext(ctx)
	}
	t.Cleanup(func() { cloudflareWebSocketDial = prevDial })
	resetPublicListBrowserState()
	t.Cleanup(resetPublicListBrowserState)
	return host
}

func entryFor(sid, tunnel string, proto int) publicListEntry {
	a := goodAnn(sid, time.Now())
	a.Protocol = proto
	ws, _ := normalizeCloudflareTunnelURL(tunnel)
	return publicListEntry{Ann: a, WSURL: ws, NeedsUpdate: proto != netplayProtocolVersion}
}

func TestVerifyPublicListEntriesProbesTheTunnel(t *testing.T) {
	startProbeTarget(t, false)
	servers := verifyPublicListEntries([]publicListEntry{
		entryFor("0123456789ABCDEF", "brave-otter.trycloudflare.com", netplayProtocolVersion), // genuine
		entryFor("FEDCBA9876543210", "brave-otter.trycloudflare.com", netplayProtocolVersion), // spoofed id
	}, 5*time.Second)
	if len(servers) != 1 {
		t.Fatalf("verified=%+v want only the genuine session", servers)
	}
	s := servers[0]
	if s.ID != "0123456789ABCDEF" || s.Name != "Probe Target" || s.Sources != "HTTPS" || s.Transport != "cloudflare" ||
		s.TunnelAddress != testPublicTunnel || s.Players != 1 || s.NeedsUpdate {
		t.Fatalf("server=%+v", s)
	}
}

func TestVerifyPublicListEntriesRejectsInviteOnlyHost(t *testing.T) {
	startProbeTarget(t, true)
	servers := verifyPublicListEntries([]publicListEntry{
		entryFor("0123456789ABCDEF", "brave-otter.trycloudflare.com", netplayProtocolVersion),
	}, 5*time.Second)
	if len(servers) != 0 {
		t.Fatalf("an INVITE host must not verify: %+v", servers)
	}
}

func TestVerifyPublicListEntriesProtocolMismatchAndCache(t *testing.T) {
	resetPublicListBrowserState()
	t.Cleanup(resetPublicListBrowserState)
	calls := atomic.Int32{}
	prev := publicListProbeFunc
	publicListProbeFunc = func(ctx context.Context, wsURL string) (netProbeInfo, int, error) {
		calls.Add(1)
		switch {
		case strings.Contains(wsURL, "old-host"):
			return netProbeInfo{}, netplayProtocolVersion - 1, nil
		case strings.Contains(wsURL, "liar-host"):
			return netProbeInfo{}, netplayProtocolVersion - 3, nil // announced -1
		default:
			return netProbeInfo{}, 0, errors.New("dial failed")
		}
	}
	t.Cleanup(func() { publicListProbeFunc = prev })
	entries := []publicListEntry{
		entryFor("1111111111111111", "old-host.trycloudflare.com", netplayProtocolVersion-1),
		entryFor("2222222222222222", "liar-host.trycloudflare.com", netplayProtocolVersion-1),
		entryFor("3333333333333333", "dead-host.trycloudflare.com", netplayProtocolVersion),
	}
	servers := verifyPublicListEntries(entries, 3*time.Second)
	if len(servers) != 1 || !servers[0].NeedsUpdate || servers[0].ID != "1111111111111111" || onlineServerSource(servers[0]) != "UPDATE" {
		t.Fatalf("servers=%+v", servers)
	}
	if calls.Load() != 3 {
		t.Fatalf("probes=%d want 3", calls.Load())
	}
	verifyPublicListEntries(entries, 3*time.Second)
	if calls.Load() != 3 {
		t.Fatalf("cached probe results not reused: probes=%d", calls.Load())
	}
	g := New()
	g.multiplayerServers = servers
	g.multiplayerSelectedServer = 0
	g.joinSelectedCustomServer()
	if g.pendingNetJoin != nil || !strings.Contains(g.multiplayerMessage, "DIFFERENT GAME VERSION") {
		t.Fatalf("needs-update row must not join: msg=%q", g.multiplayerMessage)
	}
}

func TestDiscoverHTTPSOpenServersEndToEndWithFakeNtfy(t *testing.T) {
	f := newFakeNtfy(t)
	host := startProbeTarget(t, false)
	// The host's own announcer posts to the fake ntfy...
	a := fastAnnouncer(t, publicListSource{
		info:     host.publicProbeInfo,
		tunnel:   func() (string, bool) { return testPublicTunnel, true },
		eligible: func() bool { return !host.inviteOnly },
	})
	waitFor(t, "announcement", func() bool { return len(f.postedBodies()) >= 1 })
	// ...plus some spam that points at nothing.
	spam := goodAnn("ABABABABABABABAB", time.Now())
	spam.Tunnel = "spam-host.trycloudflare.com"
	f.addRaw(spam)

	servers, err := discoverHTTPSOpenServers(5 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(servers) != 1 || servers[0].ID != "0123456789ABCDEF" {
		t.Fatalf("servers=%+v", servers)
	}
	// Merged with the same session found over DHT: one row, both sources.
	dht := servers[0]
	dht.Sources = "DHT"
	merged := mergeServerLists([]multiplayerServerInfo{dht}, servers)
	if len(merged) != 1 || merged[0].Sources != "DHT + HTTPS" || onlineServerSource(merged[0]) != "DHT+HTTPS" {
		t.Fatalf("merged=%+v", merged)
	}

	// After "closed" the session disappears from the list.
	a.Close()
	a.wait(2 * time.Second)
	resetPublicListBrowserState()
	servers, err = discoverHTTPSOpenServers(5 * time.Second)
	if err != nil || len(servers) != 0 {
		t.Fatalf("closed session still listed: %+v err=%v", servers, err)
	}
}

func TestInternetListUnavailableNeedsBothListsDown(t *testing.T) {
	dhtErr := errors.New("DHT unavailable")
	cases := []struct {
		r    serverDiscoveryResult
		want bool
	}{
		{serverDiscoveryResult{}, false},
		{serverDiscoveryResult{DHTErr: dhtErr, HTTPSOK: true}, false}, // HTTPS worked
		{serverDiscoveryResult{DHTErr: dhtErr, HTTPSErr: errors.New("x")}, true},
		{serverDiscoveryResult{DHTErr: dhtErr}, true},             // HTTPS off
		{serverDiscoveryResult{HTTPSErr: errors.New("x")}, false}, // DHT worked
	}
	for i, tc := range cases {
		if got := tc.r.internetListUnavailable(); got != tc.want {
			t.Fatalf("case %d: unavailable=%v want %v", i, got, tc.want)
		}
	}
	g := New()
	ch := make(chan serverDiscoveryResult, 1)
	g.multiplayerDiscoveryCh = ch
	ch <- serverDiscoveryResult{DHTErr: dhtErr, HTTPSOK: true, Done: true, Servers: []multiplayerServerInfo{{ID: "X", Name: "A", Address: testPublicTunnel, Sources: "HTTPS"}}}
	g.pollMultiplayerServerBrowser()
	if g.multiplayerInternetUnavailable || g.onlineBrowserInternetUnavailable() {
		t.Fatal("HTTPS list worked: the unavailable warning must not show")
	}
}

func TestPublicListConfigMigrationAndToggle(t *testing.T) {
	if !DefaultAppConfig().PublicListHTTPS {
		t.Fatal("HTTPS public list must default to on")
	}
	if got := normalizeConfig(AppConfig{Version: 8, Quality: 2}); !got.PublicListHTTPS || got.Version != persistenceVersion {
		t.Fatalf("v8 migration: %+v", got)
	}
	if got := normalizeConfig(AppConfig{Version: 9, Quality: 2, PublicListHTTPS: false}); got.PublicListHTTPS {
		t.Fatal("v9 opt-out must be kept")
	}
	dir := t.TempDir()
	t.Setenv("GUNMAYHEM_DATA_DIR", dir)
	g := newOptionsTestGame()
	if !g.publicListHTTPS {
		t.Fatal("new game: toggle should be on")
	}
	optionsClick(t, g, "opt.publist")
	if g.publicListHTTPS {
		t.Fatal("toggle click did not switch the HTTPS list off")
	}
	if cfg := g.currentAppConfig(); cfg.PublicListHTTPS {
		t.Fatal("opt-out not written to the config")
	}
	g2 := NewPersistent(g.currentAppConfig(), DefaultSaveData())
	if g2.publicListHTTPS {
		t.Fatal("opt-out not restored from the config")
	}
	// Opted out: the browser never asks the HTTPS list, and a DHT failure
	// then shows the usual warning.
	stubPublicLists(t, nil, errors.New("DHT unavailable"), []multiplayerServerInfo{{ID: "H", Name: "H", Address: testPublicTunnel, Sources: "HTTPS"}}, nil)
	runBrowserRefresh(t, g2)
	if browserHTTPSCalls.Load() != 0 {
		t.Fatalf("opted-out browser asked the HTTPS list %d times", browserHTTPSCalls.Load())
	}
	if !g2.onlineBrowserInternetUnavailable() || g2.multiplayerMessage != onlineInternetListUnavailableText() {
		t.Fatalf("opted out + DHT down: unavailable=%v status=%q", g2.onlineBrowserInternetUnavailable(), g2.multiplayerMessage)
	}
}

var browserHTTPSCalls atomic.Int32

func stubPublicLists(t *testing.T, dht []multiplayerServerInfo, dhtErr error, https []multiplayerServerInfo, httpsErr error) {
	t.Helper()
	browserHTTPSCalls.Store(0)
	prevDHT, prevHTTPS := browserDHTDiscover, browserHTTPSDiscover
	browserDHTDiscover = func() ([]multiplayerServerInfo, error) { return dht, dhtErr }
	browserHTTPSDiscover = func() ([]multiplayerServerInfo, error) {
		browserHTTPSCalls.Add(1)
		return https, httpsErr
	}
	t.Cleanup(func() { browserDHTDiscover, browserHTTPSDiscover = prevDHT, prevHTTPS })
}

func runBrowserRefresh(t *testing.T, g *Game) {
	t.Helper()
	g.refreshMultiplayerServers()
	deadline := time.Now().Add(10 * time.Second)
	for g.multiplayerDiscoveryCh != nil {
		if time.Now().After(deadline) {
			t.Fatal("browser refresh did not finish")
		}
		g.pollMultiplayerServerBrowser()
		time.Sleep(10 * time.Millisecond)
	}
}

func TestBrowserRefreshMergesHTTPSWhenDHTIsDown(t *testing.T) {
	https := []multiplayerServerInfo{{ID: "0123456789ABCDEF", Name: "Over HTTPS", Address: testPublicTunnel, TunnelAddress: testPublicTunnel,
		Transport: "cloudflare", Sources: "HTTPS", Players: 1, MaxPlayers: 4, Protocol: netplayProtocolVersion}}
	stubPublicLists(t, nil, errors.New("DHT unavailable"), https, nil)
	g := New()
	runBrowserRefresh(t, g)
	if g.onlineBrowserInternetUnavailable() || g.multiplayerMessage == onlineInternetListUnavailableText() {
		t.Fatal("HTTPS list worked: no 'public list unavailable' warning")
	}
	found := false
	for _, s := range g.multiplayerServers {
		if s.ID == "0123456789ABCDEF" && onlineServerSource(s) == "HTTPS" {
			found = true
		}
	}
	if !found {
		t.Fatalf("HTTPS session missing: %+v", g.multiplayerServers)
	}

	// Both lists down: the friendly one-line status.
	stubPublicLists(t, nil, errors.New("DHT unavailable"), nil, errors.New("HTTP 503"))
	g = New()
	runBrowserRefresh(t, g)
	if !g.onlineBrowserInternetUnavailable() {
		t.Fatal("both lists down: warning expected")
	}

	// The same session over DHT and HTTPS is one row with both badges.
	dht := https[0]
	dht.Sources = "DHT"
	stubPublicLists(t, []multiplayerServerInfo{dht}, nil, https, nil)
	g = New()
	runBrowserRefresh(t, g)
	rows := 0
	for _, s := range g.multiplayerServers {
		if s.ID == "0123456789ABCDEF" {
			rows++
			if onlineServerSource(s) != "DHT+HTTPS" {
				t.Fatalf("source=%q", onlineServerSource(s))
			}
		}
	}
	if rows != 1 {
		t.Fatalf("rows=%d want 1", rows)
	}
}

// Live check against the real ntfy.sh with a separate TEST topic and a real
// Cloudflare Quick Tunnel:
//
//	set GUNMAYHEM_LIVE_NTFY_TEST=1
//	set GUNMAYHEM_CLOUDFLARED=<repo>\build\tools\cloudflared.exe
//	go test ./internal/game -run TestLivePublicListHTTPS -v -count=1 -timeout 5m
func TestLivePublicListHTTPS(t *testing.T) {
	if os.Getenv("GUNMAYHEM_LIVE_NTFY_TEST") != "1" {
		t.Skip("set GUNMAYHEM_LIVE_NTFY_TEST=1 to publish to a real ntfy.sh test topic")
	}
	topic := fmt.Sprintf("gunmayhem-go-livetest-%d", time.Now().UnixNano())
	restore := setPublicListEndpoint(publicListEndpoint{BaseURL: publicListNtfyBaseURL, Topic: topic})
	defer restore()
	t.Logf("test topic: %s", topic)

	host := New()
	host.publicListHTTPS = true
	host.multiplayerSessionName = "Live HTTPS List Test"
	start := time.Now()
	if err := host.StartNetHostConfig("0.0.0.0:0", onlineSessionScopeInternet, onlineSessionOpen); err != nil {
		t.Fatal(err)
	}
	defer host.CloseNetplay()
	if host.publicListAnnouncer == nil {
		t.Fatal("OPEN Internet host has no HTTPS announcer")
	}
	sid := host.netplay.publicSessionID
	ann := host.publicListAnnouncer
	deadline := time.Now().Add(3 * time.Minute)
	for !ann.published.Load() {
		if time.Now().After(deadline) {
			t.Fatalf("not announced: last error %v", ann.lastErr.Load())
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Logf("announced after %v", time.Since(start).Round(time.Millisecond))

	var found []multiplayerServerInfo
	for time.Now().Before(deadline) {
		resetPublicListBrowserState()
		servers, err := discoverHTTPSOpenServers(30 * time.Second)
		if err != nil {
			t.Logf("browse error: %v", err)
		}
		found = servers
		if len(servers) > 0 {
			break
		}
		time.Sleep(3 * time.Second)
	}
	if len(found) != 1 || found[0].ID != sid {
		t.Fatalf("browser found %+v, want session %s", found, sid)
	}
	t.Logf("browser verified session %s %q via %s players=%d/%d after %v", found[0].ID, found[0].Name, found[0].TunnelAddress,
		found[0].Players, found[0].MaxPlayers, time.Since(start).Round(time.Millisecond))

	closer := host.publicListAnnouncer
	_ = host.CloseNetplay()
	if !closer.wait(10 * time.Second) {
		t.Fatal("closing message not sent in time")
	}
	t.Logf("closed message sent (err=%v)", closer.lastErr.Load())
	// ntfy.sh writes its message cache in batches: a poll right after the
	// publish may not see it yet.
	var entries []publicListEntry
	for i := 0; i < 10; i++ {
		resetPublicListBrowserState()
		var err error
		entries, err = fetchPublicListEntries(context.Background(), currentPublicListEndpoint())
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) == 0 {
			t.Logf("closed message removed the session from the list after %d poll(s)", i+1)
			return
		}
		time.Sleep(2 * time.Second)
	}
	t.Fatalf("closed session still announced: %+v", entries)
}

func TestHostOpenLabelCountsHTTPSListing(t *testing.T) {
	s := hostInternetReachability{CloudflareRequired: true, CloudflareReady: true, P2PErr: errors.New("DHT unavailable")}
	if !strings.Contains(s.openSessionLabel(), "LISTING FAILED") {
		t.Fatalf("DHT only failed: %q", s.openSessionLabel())
	}
	s.HTTPSListed = true
	if !strings.Contains(s.openSessionLabel(), "IN SERVER BROWSER") {
		t.Fatalf("HTTPS listed: %q", s.openSessionLabel())
	}
}
