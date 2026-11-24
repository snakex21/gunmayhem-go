package game

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"golang.org/x/net/websocket"

	"gunmayhem-go/internal/updater"
)

// Public session list over HTTPS (ntfy.sh).
//
// The Mainline DHT needs outbound UDP, which many mobile hotspots, VPNs and
// filtering networks block. An OPEN Internet host therefore ALSO posts a tiny
// JSON announcement to one fixed public ntfy.sh topic over plain HTTPS, and
// the server browser reads the last few minutes of that topic. ntfy.sh is a
// public, account-less pub/sub service; the topic is only a shared mailbox, so
// nothing read from it is trusted: every entry is checked against the tunnel
// itself (the existing OPEN probe over the Cloudflare WSS path) before the
// browser shows it.
//
// What is sent (publicListAnnouncement): app id, format, protocol and game
// version, the public session id (a hash, not the session key), the session
// name the host typed (sanitised, 24 runes), mode + rules line, player
// count/capacity, the temporary trycloudflare hostname and two timestamps.
// No player names, no IP addresses, no invite secrets. INVITE and LAN
// sessions are never announced.
const (
	publicListNtfyBaseURL = "https://ntfy.sh"
	// publicListNtfyTopic is the production topic. It is long and random-
	// looking so that it does not collide with somebody else's topic; it is
	// not a secret (every build carries it).
	publicListNtfyTopic = "gunmayhem-go-open-sessions-v1-q7k2x9m4w8r3t6p1z5"

	publicListAppID  = "gunmayhem-go"
	publicListFormat = 1

	// Browser badges of the two Internet-service lists.
	publicListSourceHTTPS = "HTTPS"
	publicListSourceMQTT  = "MQTT"

	publicListStateOpen   = "open"
	publicListStateClosed = "closed"

	// Cadence. ntfy.sh allows an anonymous IP 250 messages per day (checked
	// at /v1/account, 2026-11-24), so a host announces every 25 s only while
	// the session is new and then every 75 s: about 5 hours of hosting a day.
	// Player-count changes are announced early (no sooner than 20 s after the
	// previous announcement).
	publicListAnnounceFast     = 25 * time.Second
	publicListAnnounceSlow     = 75 * time.Second
	publicListFastPhase        = 5 * time.Minute
	publicListChangeMinSpacing = 20 * time.Second
	publicListRetryAfterError  = 30 * time.Second
	publicListBackoffMin       = 2 * time.Minute
	publicListBackoffMax       = 15 * time.Minute
	// An announcement stays valid for three periods of the current cadence.
	publicListExpiryPeriods = 3
	publicListMaxLifetime   = 10 * time.Minute
	publicListMinLifetime   = time.Minute

	// Browser.
	publicListPollSince       = "5m"
	publicListPollMinInterval = 12 * time.Second
	publicListPollBackoffMin  = 15 * time.Second
	publicListPollBackoffMax  = 5 * time.Minute
	publicListMaxResponse     = 1 << 20
	publicListMaxLines        = 2000
	publicListMaxMessage      = 1024
	publicListMaxSessions     = 24
	publicListMaxNeedsUpdate  = 4
	publicListClockSkew       = 2 * time.Minute
	publicListProbeTimeout    = 8 * time.Second
	publicListProbeParallel   = 4
	publicListProbeCacheOK    = 60 * time.Second
	publicListProbeCacheFail  = 30 * time.Second
	publicListHTTPTimeout     = 10 * time.Second
	publicListMaxNameRunes    = 24
	publicListMaxDetail       = 120
	publicListMaxGameVersion  = 32
)

// publicListEndpoint is the ntfy server and topic in use. Tests point it at
// an httptest server; the live test uses a separate test topic.
type publicListEndpoint struct {
	BaseURL string
	Topic   string
}

var publicListEndpointMu sync.RWMutex
var publicListCurrentEndpoint = publicListEndpoint{BaseURL: publicListNtfyBaseURL, Topic: publicListNtfyTopic}

func currentPublicListEndpoint() publicListEndpoint {
	publicListEndpointMu.RLock()
	defer publicListEndpointMu.RUnlock()
	return publicListCurrentEndpoint
}

func setPublicListEndpoint(e publicListEndpoint) func() {
	publicListEndpointMu.Lock()
	prev := publicListCurrentEndpoint
	publicListCurrentEndpoint = e
	publicListEndpointMu.Unlock()
	resetPublicListBrowserState()
	return func() {
		publicListEndpointMu.Lock()
		publicListCurrentEndpoint = prev
		publicListEndpointMu.Unlock()
		resetPublicListBrowserState()
	}
}

// publicListEndpointUsable: a test binary never talks to the production
// topic (an accidental OPEN host in a test must not appear in real browsers).
func publicListEndpointUsable(e publicListEndpoint) bool {
	if strings.TrimSpace(e.BaseURL) == "" || !validNtfyTopic(e.Topic) {
		return false
	}
	if testing.Testing() && e.BaseURL == publicListNtfyBaseURL && e.Topic == publicListNtfyTopic {
		return false
	}
	return true
}

var ntfyTopicRE = regexp.MustCompile(`^[-_A-Za-z0-9]{1,64}$`)

func validNtfyTopic(topic string) bool { return ntfyTopicRE.MatchString(topic) }

var publicListSessionIDRE = regexp.MustCompile(`^[0-9A-F]{16}$`)

// publicListAnnouncement is the whole message body posted to the topic.
type publicListAnnouncement struct {
	App        string `json:"app"`
	Format     int    `json:"fmt"`
	State      string `json:"state"`
	Protocol   int    `json:"proto"`
	Game       string `json:"game,omitempty"`
	SessionID  string `json:"sid"`
	Name       string `json:"name,omitempty"`
	Mode       string `json:"mode,omitempty"`
	Detail     string `json:"detail,omitempty"`
	Players    int    `json:"players,omitempty"`
	MaxPlayers int    `json:"max,omitempty"`
	Tunnel     string `json:"tunnel,omitempty"`
	Timestamp  int64  `json:"ts"`
	ExpiresAt  int64  `json:"exp"`
}

// ---------------------------------------------------------------------------
// HTTP client (proxy from the environment, DoH fallback when DNS fails)

var publicListHTTPClient = newPublicListHTTPClient()

func newPublicListHTTPClient() *http.Client {
	dialer := &net.Dialer{Timeout: 6 * time.Second, KeepAlive: 15 * time.Second}
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			conn, err := dialer.DialContext(ctx, network, addr)
			if err == nil {
				return conn, nil
			}
			var dnsErr *net.DNSError
			if !errors.As(err, &dnsErr) {
				return nil, err
			}
			// System DNS failed (dead VPN DNS proxy, filtering resolver): look
			// the name up over DNS-over-HTTPS as the tunnel dialer does.
			host, port, splitErr := net.SplitHostPort(addr)
			if splitErr != nil {
				return nil, err
			}
			ips, lookupErr := lookupIPv4WithDoHFallback(ctx, host)
			if lookupErr != nil {
				return nil, fmt.Errorf("%w (DNS-over-HTTPS: %v)", err, lookupErr)
			}
			var lastErr error = err
			for _, ip := range ips {
				conn, dialErr := dialer.DialContext(ctx, "tcp4", net.JoinHostPort(ip.String(), port))
				if dialErr == nil {
					return conn, nil
				}
				lastErr = dialErr
			}
			return nil, lastErr
		},
		TLSHandshakeTimeout:   6 * time.Second,
		ResponseHeaderTimeout: 8 * time.Second,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       60 * time.Second,
		ForceAttemptHTTP2:     true,
	}
	return &http.Client{Timeout: publicListHTTPTimeout, Transport: transport}
}

func publicListUserAgent() string {
	return "GunMayhemGo/" + strings.TrimSpace(updater.CurrentVersion)
}

// errPublicListRateLimited: ntfy answered 429 (or 5xx); retryAfter is the
// server's hint, 0 when it gave none.
type publicListHTTPError struct {
	Status     int
	RetryAfter time.Duration
}

func (e *publicListHTTPError) Error() string {
	return fmt.Sprintf("public list HTTP %d", e.Status)
}

func (e *publicListHTTPError) backoffWorthy() bool {
	return e.Status == http.StatusTooManyRequests || e.Status >= 500
}

func parseRetryAfter(raw string, now time.Time) time.Duration {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if secs, err := strconv.Atoi(raw); err == nil && secs > 0 {
		return min(time.Duration(secs)*time.Second, time.Hour)
	}
	if t, err := http.ParseTime(raw); err == nil && t.After(now) {
		return min(t.Sub(now), time.Hour)
	}
	return 0
}

func publishPublicListAnnouncement(ctx context.Context, e publicListEndpoint, a publicListAnnouncement) error {
	if !publicListEndpointUsable(e) {
		return errors.New("public list endpoint disabled")
	}
	body, err := json.Marshal(a)
	if err != nil {
		return err
	}
	if len(body) > publicListMaxMessage {
		return fmt.Errorf("public list announcement too large: %d bytes", len(body))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(e.BaseURL, "/")+"/"+e.Topic, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	req.Header.Set("User-Agent", publicListUserAgent())
	// Lowest priority: anybody subscribed to the topic on a phone is not
	// buzzed by these machine messages.
	req.Header.Set("X-Priority", "1")
	resp, err := publicListHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &publicListHTTPError{Status: resp.StatusCode, RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After"), time.Now())}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Host side

// publicListSource is what the announcer reads each time; production wires
// it to the netplay session and the Cloudflare tunnel.
type publicListSource struct {
	// info returns the current public probe info (thread-safe).
	info func() netProbeInfo
	// tunnel returns the public WSS URL once the tunnel is healthy.
	tunnel func() (wsURL string, ready bool)
	// eligible re-checks OPEN + Internet each time (never INVITE or LAN).
	eligible func() bool
}

type publicListAnnouncer struct {
	src      publicListSource
	endpoint publicListEndpoint
	stop     chan struct{}
	done     chan struct{}
	closed   atomic.Bool

	// published: an "open" announcement went out, so Close sends "closed".
	published atomic.Bool
	sent      atomic.Int32
	lastErr   atomic.Value // string

	// tick drives the loop; tests shorten it.
	tick        time.Duration
	fast, slow  time.Duration
	fastPhase   time.Duration
	minSpacing  time.Duration
	retryAfter  time.Duration
	backoffMin  time.Duration
	backoffMax  time.Duration
	closeBudget time.Duration
}

func startPublicListAnnouncer(src publicListSource, endpoint publicListEndpoint) *publicListAnnouncer {
	a := newPublicListAnnouncer(src, endpoint)
	if a != nil {
		go a.loop()
	}
	return a
}

// newPublicListAnnouncer builds an announcer without starting it (tests
// shorten the timings first).
func newPublicListAnnouncer(src publicListSource, endpoint publicListEndpoint) *publicListAnnouncer {
	if src.info == nil || src.tunnel == nil || src.eligible == nil || !publicListEndpointUsable(endpoint) {
		return nil
	}
	a := &publicListAnnouncer{
		src: src, endpoint: endpoint,
		stop: make(chan struct{}), done: make(chan struct{}),
		tick: time.Second, fast: publicListAnnounceFast, slow: publicListAnnounceSlow,
		fastPhase: publicListFastPhase, minSpacing: publicListChangeMinSpacing,
		retryAfter: publicListRetryAfterError, backoffMin: publicListBackoffMin, backoffMax: publicListBackoffMax,
		closeBudget: 4 * time.Second,
	}
	return a
}

// Close stops announcing and, if the session was announced, posts a
// best-effort "closed" message in the background. It never blocks the game.
func (a *publicListAnnouncer) Close() {
	if a == nil || a.closed.Swap(true) {
		return
	}
	close(a.stop)
}

// wait blocks until the loop (and its closing message) finished.
func (a *publicListAnnouncer) wait(timeout time.Duration) bool {
	if a == nil {
		return true
	}
	select {
	case <-a.done:
		return true
	case <-time.After(timeout):
		return false
	}
}

func (a *publicListAnnouncer) interval(age time.Duration) time.Duration {
	if age < a.fastPhase {
		return a.fast
	}
	return a.slow
}

func publicListMode(ruleSummary string) string {
	upper := strings.ToUpper(strings.TrimSpace(ruleSummary))
	switch {
	case strings.HasPrefix(upper, "ZOMBIE CO-OP"):
		return "zombie"
	case strings.HasPrefix(upper, "CAMPAIGN CO-OP"):
		return "campaign"
	default:
		return "versus"
	}
}

// publicListSessionName keeps the typed session name, but never the PC name
// (the host field shows it as a placeholder) and never control characters.
func publicListSessionName(name string) string {
	name = sanitizeRemotePlayerName(name)
	if name == "" {
		return "Gun Mayhem Game"
	}
	if host, err := os.Hostname(); err == nil && strings.EqualFold(strings.TrimSpace(host), name) {
		return "Gun Mayhem Game"
	}
	return name
}

func truncateUTF8(s string, maxBytes int) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxBytes {
		return s
	}
	s = s[:maxBytes]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return strings.TrimSpace(s)
}

func publicListTunnelHost(wsURL string) (string, bool) {
	normalized, err := normalizeCloudflareTunnelURL(wsURL)
	if err != nil {
		return "", false
	}
	u, err := url.Parse(normalized)
	if err != nil {
		return "", false
	}
	return u.Hostname(), true
}

func (a *publicListAnnouncer) buildAnnouncement(state string, now time.Time, period time.Duration, wsURL string) (publicListAnnouncement, bool) {
	lifetime := min(max(period*publicListExpiryPeriods, publicListMinLifetime), publicListMaxLifetime)
	return buildPublicListAnnouncement(a.src.info(), state, now, lifetime, wsURL)
}

// buildPublicListAnnouncement is the one announcement format shared by every
// public list (ntfy.sh topic, MQTT retained messages). lifetime is how long
// the "open" entry stays valid without a refresh.
func buildPublicListAnnouncement(info netProbeInfo, state string, now time.Time, lifetime time.Duration, wsURL string) (publicListAnnouncement, bool) {
	sid := strings.TrimSpace(info.ID)
	if !publicListSessionIDRE.MatchString(sid) {
		return publicListAnnouncement{}, false
	}
	ann := publicListAnnouncement{
		App: publicListAppID, Format: publicListFormat, State: state,
		Protocol: netplayProtocolVersion, Game: truncateUTF8(updater.CurrentVersion, publicListMaxGameVersion),
		SessionID: sid, Timestamp: now.Unix(),
	}
	if state == publicListStateClosed {
		ann.ExpiresAt = now.Add(publicListMaxLifetime).Unix()
		return ann, true
	}
	host, ok := publicListTunnelHost(wsURL)
	if !ok {
		return publicListAnnouncement{}, false
	}
	ann.Name = publicListSessionName(info.Name)
	ann.Mode = publicListMode(info.RuleSummary)
	ann.Detail = truncateUTF8(info.RuleSummary, publicListMaxDetail)
	ann.Players = info.Players
	ann.MaxPlayers = info.MaxPlayers
	ann.Tunnel = host
	ann.ExpiresAt = now.Add(lifetime).Unix()
	return ann, true
}

func (a *publicListAnnouncer) recordErr(err error) {
	if err == nil {
		a.lastErr.Store("")
		return
	}
	a.lastErr.Store(err.Error())
}

func (a *publicListAnnouncer) loop() {
	defer close(a.done)
	ticker := time.NewTicker(a.tick)
	defer ticker.Stop()
	var started, lastSent, nextAt time.Time
	lastPlayers := -1
	backoff := time.Duration(0)
	sid := ""
	for {
		select {
		case <-a.stop:
			a.sendClosed(sid)
			return
		case <-ticker.C:
		}
		if !a.src.eligible() {
			continue
		}
		wsURL, ready := a.src.tunnel()
		if !ready {
			continue
		}
		now := time.Now()
		if started.IsZero() {
			started = now
		}
		info := a.src.info()
		changed := lastPlayers >= 0 && info.Players != lastPlayers && now.Sub(lastSent) >= a.minSpacing
		if !nextAt.IsZero() && now.Before(nextAt) && !changed {
			continue
		}
		if backoff > 0 && now.Before(nextAt) {
			continue
		}
		period := a.interval(now.Sub(started))
		ann, ok := a.buildAnnouncement(publicListStateOpen, now, period, wsURL)
		if !ok {
			nextAt = now.Add(a.retryAfter)
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), publicListHTTPTimeout)
		err := publishPublicListAnnouncement(ctx, a.endpoint, ann)
		cancel()
		a.recordErr(err)
		if err != nil {
			var httpErr *publicListHTTPError
			if errors.As(err, &httpErr) && httpErr.backoffWorthy() {
				if backoff == 0 {
					backoff = a.backoffMin
				} else {
					backoff = min(backoff*2, a.backoffMax)
				}
				wait := max(backoff, httpErr.RetryAfter)
				nextAt = now.Add(wait)
				networkDiagnostic("HTTPS LIST announce rejected status=%d retry_in=%v", httpErr.Status, wait)
			} else {
				nextAt = now.Add(a.retryAfter)
				networkDiagnostic("HTTPS LIST announce failed retry_in=%v err=%v", a.retryAfter, err)
			}
			continue
		}
		backoff = 0
		sid = ann.SessionID
		lastSent = now
		lastPlayers = ann.Players
		nextAt = now.Add(period)
		a.sent.Add(1)
		if a.published.CompareAndSwap(false, true) {
			networkDiagnostic("HTTPS LIST announced session=%s tunnel=%s topic=%s", ann.SessionID, ann.Tunnel, a.endpoint.Topic)
		}
	}
}

func (a *publicListAnnouncer) sendClosed(sid string) {
	if !a.published.Load() || sid == "" {
		return
	}
	ann := publicListAnnouncement{
		App: publicListAppID, Format: publicListFormat, State: publicListStateClosed,
		Protocol: netplayProtocolVersion, Game: truncateUTF8(updater.CurrentVersion, publicListMaxGameVersion),
		SessionID: sid, Timestamp: time.Now().Unix(), ExpiresAt: time.Now().Add(publicListMaxLifetime).Unix(),
	}
	ctx, cancel := context.WithTimeout(context.Background(), a.closeBudget)
	defer cancel()
	err := publishPublicListAnnouncement(ctx, a.endpoint, ann)
	a.recordErr(err)
	networkDiagnostic("HTTPS LIST closed session=%s err=%v", sid, err)
}

// syncPublicListAnnouncer starts or stops the public-list announcements
// (MQTT retained messages and the ntfy.sh topic) for the current hosted
// session: only OPEN + Internet + Cloudflare tunnel + the Options toggle on.
// Called when hosting starts and when the toggle changes.
func (g *Game) syncPublicListAnnouncer() {
	if g == nil {
		return
	}
	s := g.netplay
	want := g.publicListHTTPS && s != nil && s.mode == netplayHost && !s.inviteOnly &&
		g.onlineSessionScope == onlineSessionScopeInternet && g.onlineSessionVisibility == onlineSessionOpen &&
		g.cloudflareTunnel != nil
	if !want {
		g.closePublicListAnnouncers()
		return
	}
	tunnel := g.cloudflareTunnel
	src := publicListSource{
		info: s.publicProbeInfo,
		tunnel: func() (string, bool) {
			ready, _, wsURL, err := tunnel.Status()
			return wsURL, ready && err == nil
		},
		eligible: func() bool { return !s.inviteOnly && !s.closed.Load() },
	}
	if g.publicListMQTT == nil {
		g.publicListMQTT = startMQTTListAnnouncer(src, currentMQTTListConfig())
	}
	if g.publicListAnnouncer == nil {
		g.publicListAnnouncer = startPublicListAnnouncer(src, currentPublicListEndpoint())
	}
}

// closePublicListAnnouncers stops both announcers; each clears its entry
// (ntfy "closed" message, empty MQTT retained message) in the background.
func (g *Game) closePublicListAnnouncers() {
	if g.publicListMQTT != nil {
		g.publicListMQTT.Close()
		g.publicListMQTT = nil
	}
	if g.publicListAnnouncer != nil {
		g.publicListAnnouncer.Close()
		g.publicListAnnouncer = nil
	}
}

// publicListListed: the hosted session is on at least one Internet-service
// list right now (an MQTT broker holds it, or ntfy.sh accepted it).
func (g *Game) publicListListed() bool {
	return g.publicListMQTT.listed() || (g.publicListAnnouncer != nil && g.publicListAnnouncer.published.Load())
}

// ---------------------------------------------------------------------------
// Browser side

type ntfyStreamMessage struct {
	ID      string `json:"id"`
	Time    int64  `json:"time"`
	Event   string `json:"event"`
	Topic   string `json:"topic"`
	Message string `json:"message"`
}

// publicListEntry is one validated announcement (latest per session id).
type publicListEntry struct {
	Ann         publicListAnnouncement
	WSURL       string
	NeedsUpdate bool
}

// parsePublicListStream reads ntfy's newline-delimited JSON and keeps the
// newest valid announcement per session id. Closed, expired, malformed,
// oversized and foreign entries are dropped.
func parsePublicListStream(r io.Reader, topic string, now time.Time) ([]publicListEntry, int) {
	scanner := bufio.NewScanner(io.LimitReader(r, publicListMaxResponse))
	scanner.Buffer(make([]byte, 0, 16*1024), 16*1024)
	latest := make(map[string]publicListAnnouncement)
	rejected := 0
	lines := 0
	for scanner.Scan() {
		lines++
		if lines > publicListMaxLines {
			break
		}
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var msg ntfyStreamMessage
		if json.Unmarshal(line, &msg) != nil {
			rejected++
			continue
		}
		if msg.Event != "message" {
			continue
		}
		if msg.Topic != topic || len(msg.Message) == 0 || len(msg.Message) > publicListMaxMessage {
			rejected++
			continue
		}
		ann, ok := decodePublicListAnnouncement(msg.Message, now)
		if !ok {
			rejected++
			continue
		}
		if old, seen := latest[ann.SessionID]; seen && old.Timestamp > ann.Timestamp {
			continue
		}
		latest[ann.SessionID] = ann
	}
	alive := func(ann publicListAnnouncement) bool { return ann.ExpiresAt > now.Unix() }
	kept, dropped := finalizePublicListEntries(latest, alive)
	return kept, rejected + dropped
}

// finalizePublicListEntries turns the newest announcement per session id into
// the bounded, sorted list the browser probes: closed and expired entries
// (alive == false) are dropped, newest first, at most publicListMaxSessions
// rows of which at most publicListMaxNeedsUpdate are other-protocol hosts.
func finalizePublicListEntries(latest map[string]publicListAnnouncement, alive func(publicListAnnouncement) bool) ([]publicListEntry, int) {
	rejected := 0
	out := make([]publicListEntry, 0, len(latest))
	for _, ann := range latest {
		if ann.State != publicListStateOpen || !alive(ann) {
			continue
		}
		wsURL, err := normalizeCloudflareTunnelURL(ann.Tunnel)
		if err != nil {
			rejected++
			continue
		}
		out = append(out, publicListEntry{Ann: ann, WSURL: wsURL, NeedsUpdate: ann.Protocol != netplayProtocolVersion})
	}
	// Newest first; keep the list bounded and the "needs update" rows few.
	sort.Slice(out, func(i, j int) bool {
		if out[i].NeedsUpdate != out[j].NeedsUpdate {
			return !out[i].NeedsUpdate
		}
		if out[i].Ann.Timestamp != out[j].Ann.Timestamp {
			return out[i].Ann.Timestamp > out[j].Ann.Timestamp
		}
		return out[i].Ann.SessionID < out[j].Ann.SessionID
	})
	kept := out[:0]
	updates := 0
	for _, e := range out {
		if e.NeedsUpdate {
			if updates >= publicListMaxNeedsUpdate {
				continue
			}
			updates++
		}
		kept = append(kept, e)
		if len(kept) >= publicListMaxSessions {
			break
		}
	}
	return kept, rejected
}

func decodePublicListAnnouncement(raw string, now time.Time) (publicListAnnouncement, bool) {
	if !utf8.ValidString(raw) {
		return publicListAnnouncement{}, false
	}
	var ann publicListAnnouncement
	if json.Unmarshal([]byte(raw), &ann) != nil {
		return publicListAnnouncement{}, false
	}
	if ann.App != publicListAppID || ann.Format != publicListFormat || !publicListSessionIDRE.MatchString(ann.SessionID) {
		return publicListAnnouncement{}, false
	}
	if ann.Protocol <= 0 || ann.Protocol > 10000 {
		return publicListAnnouncement{}, false
	}
	ts := time.Unix(ann.Timestamp, 0)
	if ts.After(now.Add(publicListClockSkew)) || ts.Before(now.Add(-publicListMaxLifetime-publicListClockSkew)) {
		return publicListAnnouncement{}, false
	}
	if ann.ExpiresAt < ann.Timestamp || time.Duration(ann.ExpiresAt-ann.Timestamp)*time.Second > publicListMaxLifetime {
		return publicListAnnouncement{}, false
	}
	switch ann.State {
	case publicListStateClosed:
		return ann, true
	case publicListStateOpen:
	default:
		return publicListAnnouncement{}, false
	}
	if len(ann.Game) > publicListMaxGameVersion || len(ann.Detail) > publicListMaxDetail || len(ann.Mode) > 16 {
		return publicListAnnouncement{}, false
	}
	switch ann.Mode {
	case "", "versus", "zombie", "campaign":
	default:
		return publicListAnnouncement{}, false
	}
	if utf8.RuneCountInString(ann.Name) > publicListMaxNameRunes || sanitizeRemotePlayerName(ann.Name) != strings.TrimSpace(ann.Name) {
		return publicListAnnouncement{}, false
	}
	if ann.MaxPlayers < 1 || ann.MaxPlayers > maxOnlinePlayers || ann.Players < 1 || ann.Players > ann.MaxPlayers {
		return publicListAnnouncement{}, false
	}
	if _, err := normalizeCloudflareTunnelURL(ann.Tunnel); err != nil || strings.Contains(ann.Tunnel, "/") {
		return publicListAnnouncement{}, false
	}
	return ann, true
}

// Poll state shared by every browser refresh: one request per 12 s at most,
// exponential backoff on 429/5xx, last good result reused meanwhile.
type publicListPollState struct {
	mu           sync.Mutex
	lastFetch    time.Time
	lastOK       time.Time
	lastEntries  []publicListEntry
	backoff      time.Duration
	backoffUntil time.Time
	requests     int
}

var publicListPoll publicListPollState

type publicListProbeResult struct {
	ok          bool
	server      multiplayerServerInfo
	checkedAt   time.Time
	needsUpdate bool
}

var publicListProbeCache = struct {
	sync.Mutex
	m map[string]publicListProbeResult
}{m: make(map[string]publicListProbeResult)}

func resetPublicListBrowserState() {
	publicListPoll.mu.Lock()
	publicListPoll.lastFetch = time.Time{}
	publicListPoll.lastOK = time.Time{}
	publicListPoll.lastEntries = nil
	publicListPoll.backoff = 0
	publicListPoll.backoffUntil = time.Time{}
	publicListPoll.requests = 0
	publicListPoll.mu.Unlock()
	publicListProbeCache.Lock()
	publicListProbeCache.m = make(map[string]publicListProbeResult)
	publicListProbeCache.Unlock()
}

var errPublicListBackoff = errors.New("public HTTPS list is rate limited; retrying later")

// fetchPublicListEntries returns the current announcements, from the network
// or (within the poll interval / during backoff) from the last good poll.
func fetchPublicListEntries(ctx context.Context, e publicListEndpoint) ([]publicListEntry, error) {
	if !publicListEndpointUsable(e) {
		return nil, errors.New("public HTTPS list disabled")
	}
	p := &publicListPoll
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	fresh := !p.lastOK.IsZero() && now.Sub(p.lastOK) < publicListMaxLifetime
	if now.Before(p.backoffUntil) {
		if fresh {
			return filterExpiredPublicList(p.lastEntries, now), nil
		}
		return nil, errPublicListBackoff
	}
	if !p.lastFetch.IsZero() && now.Sub(p.lastFetch) < publicListPollMinInterval && fresh {
		return filterExpiredPublicList(p.lastEntries, now), nil
	}
	p.lastFetch = now
	p.requests++
	reqURL := strings.TrimRight(e.BaseURL, "/") + "/" + e.Topic + "/json?poll=1&since=" + publicListPollSince
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", publicListUserAgent())
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := publicListHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		httpErr := &publicListHTTPError{Status: resp.StatusCode, RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After"), now)}
		if httpErr.backoffWorthy() {
			if p.backoff == 0 {
				p.backoff = publicListPollBackoffMin
			} else {
				p.backoff = min(p.backoff*2, publicListPollBackoffMax)
			}
			p.backoffUntil = now.Add(max(p.backoff, httpErr.RetryAfter))
		}
		return nil, httpErr
	}
	entries, rejected := parsePublicListStream(resp.Body, e.Topic, now)
	if rejected > 0 {
		networkDiagnostic("HTTPS LIST rejected %d malformed/foreign entries", rejected)
	}
	p.backoff = 0
	p.backoffUntil = time.Time{}
	p.lastOK = now
	p.lastEntries = entries
	return entries, nil
}

func filterExpiredPublicList(entries []publicListEntry, now time.Time) []publicListEntry {
	out := make([]publicListEntry, 0, len(entries))
	for _, e := range entries {
		if e.Ann.ExpiresAt > now.Unix() {
			out = append(out, e)
		}
	}
	return out
}

// publicListProbeFunc checks one announced tunnel. Tests replace it only when
// they need to; by default it is the real WSS probe below.
var publicListProbeFunc = probePublicListTunnel

// probePublicListTunnel opens the tunnel's netplay WebSocket with the same
// dialer as a real join (system DNS + DNS-over-HTTPS + trycloudflare anycast,
// HTTPS proxy) and runs the existing OPEN probe. It returns the probe info, or
// for a host of another protocol its protocol number (needs update).
func probePublicListTunnel(ctx context.Context, wsURL string) (netProbeInfo, int, error) {
	config, err := websocket.NewConfig(wsURL, "https://gunmayhem.invalid/")
	if err != nil {
		return netProbeInfo{}, 0, err
	}
	config.Protocol = []string{cloudflareNetplayProtocol}
	ws, err := cloudflareWebSocketDial(ctx, config)
	if err != nil {
		return netProbeInfo{}, 0, err
	}
	ws.PayloadType = websocket.BinaryFrame
	defer ws.Close()
	deadline := time.Now().Add(publicListProbeTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = ws.SetDeadline(deadline)
	var challenge netWireMessage
	if err := readNetFrame(ws, lenientCodecAdapter{cborNetplayCodec{}}, maxServerWireFrame, &challenge); err != nil || challenge.Type != netMessageChallenge {
		return netProbeInfo{}, 0, errors.New("not a Gun Mayhem host")
	}
	if challenge.Protocol != netplayProtocolVersion {
		if challenge.Protocol <= 0 || len(challenge.Challenge) < 16 || len(challenge.Challenge) > 64 {
			return netProbeInfo{}, 0, errors.New("not a Gun Mayhem host")
		}
		return netProbeInfo{}, challenge.Protocol, nil
	}
	if err := validateNetMessageForClient(challenge); err != nil {
		return netProbeInfo{}, 0, err
	}
	if err := writeNetMessage(ws, netWireMessage{Type: netMessageProbe, Protocol: netplayProtocolVersion}, maxClientWireFrame); err != nil {
		return netProbeInfo{}, 0, err
	}
	var reply netWireMessage
	if err := readNetMessage(ws, maxServerWireFrame, &reply); err != nil || reply.Type != netMessageProbeReply {
		return netProbeInfo{}, 0, errors.New("host did not answer public probe")
	}
	if err := validateNetMessageForClient(reply); err != nil {
		return netProbeInfo{}, 0, err
	}
	return reply.Probe, netplayProtocolVersion, nil
}

func publicListServerFromEntry(e publicListEntry, source string) multiplayerServerInfo {
	name := strings.TrimSpace(e.Ann.Name)
	if name == "" {
		name = "Gun Mayhem Game"
	}
	return multiplayerServerInfo{
		ID: e.Ann.SessionID, Name: name, Address: e.WSURL, TunnelAddress: e.WSURL,
		Transport: "cloudflare", Sources: source,
		Players: e.Ann.Players, MaxPlayers: e.Ann.MaxPlayers, Protocol: e.Ann.Protocol,
		RuleSummary: e.Ann.Detail, NeedsUpdate: e.NeedsUpdate,
	}
}

// verifyPublicListEntries probes every entry (cached, at most four at once)
// and returns only the hosts that proved to be the announced session.
func verifyPublicListEntries(entries []publicListEntry, timeout time.Duration) []multiplayerServerInfo {
	return verifyPublicListEntriesFrom(entries, timeout, publicListSourceHTTPS)
}

// verifyPublicListEntriesFrom is verifyPublicListEntries for any public list;
// source is the browser badge of that list ("HTTPS", "MQTT").
func verifyPublicListEntriesFrom(entries []publicListEntry, timeout time.Duration, source string) []multiplayerServerInfo {
	if len(entries) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	results := make([]publicListProbeResult, len(entries))
	sem := make(chan struct{}, publicListProbeParallel)
	var wg sync.WaitGroup
	for i, entry := range entries {
		key := entry.Ann.SessionID + "|" + entry.WSURL
		publicListProbeCache.Lock()
		cached, ok := publicListProbeCache.m[key]
		publicListProbeCache.Unlock()
		if ok {
			ttl := publicListProbeCacheFail
			if cached.ok {
				ttl = publicListProbeCacheOK
			}
			if time.Since(cached.checkedAt) < ttl {
				results[i] = cached
				continue
			}
		}
		wg.Add(1)
		go func(i int, entry publicListEntry, key string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			res := checkPublicListEntry(ctx, entry)
			if ctx.Err() == nil || res.ok {
				publicListProbeCache.Lock()
				if len(publicListProbeCache.m) > 256 {
					publicListProbeCache.m = make(map[string]publicListProbeResult)
				}
				publicListProbeCache.m[key] = res
				publicListProbeCache.Unlock()
			}
			results[i] = res
		}(i, entry, key)
	}
	wg.Wait()
	out := make([]multiplayerServerInfo, 0, len(entries))
	for i, res := range results {
		if !res.ok {
			continue
		}
		server := res.server
		if !res.needsUpdate {
			// Player counts change: keep the probe's view, refresh nothing else.
			server.Sources = source
		} else {
			server = publicListServerFromEntry(entries[i], source)
		}
		out = append(out, server)
	}
	return out
}

func checkPublicListEntry(ctx context.Context, entry publicListEntry) publicListProbeResult {
	res := publicListProbeResult{checkedAt: time.Now()}
	probeCtx, cancel := context.WithTimeout(ctx, publicListProbeTimeout)
	defer cancel()
	info, proto, err := publicListProbeFunc(probeCtx, entry.WSURL)
	if err != nil {
		networkDiagnostic("HTTPS LIST probe failed session=%s tunnel=%s err=%v", entry.Ann.SessionID, entry.WSURL, err)
		return res
	}
	if proto != netplayProtocolVersion {
		// Another build: the tunnel is a real Gun Mayhem host speaking the
		// protocol it announced. It cannot prove the session id (its probe
		// format may differ), so it is shown only as "needs update".
		if proto == entry.Ann.Protocol {
			res.ok, res.needsUpdate = true, true
		}
		return res
	}
	if entry.NeedsUpdate {
		return res // announced another protocol but speaks ours: inconsistent
	}
	probeTunnel, err := normalizeCloudflareTunnelURL(info.TunnelAddress)
	if err != nil || probeTunnel != entry.WSURL || strings.TrimSpace(info.ID) != entry.Ann.SessionID {
		networkDiagnostic("HTTPS LIST probe mismatch session=%s tunnel=%s probe_id=%s probe_tunnel=%s", entry.Ann.SessionID, entry.WSURL, info.ID, info.TunnelAddress)
		return res
	}
	server := applyProbeInfoToServer(publicListServerFromEntry(entry, publicListSourceHTTPS), info)
	if strings.TrimSpace(server.Name) == "" {
		server.Name = "Gun Mayhem Host"
	}
	server.Protocol = netplayProtocolVersion
	res.ok, res.server = true, server
	return res
}

// discoverHTTPSOpenServers is the browser's HTTPS half of the public list.
func discoverHTTPSOpenServers(timeout time.Duration) ([]multiplayerServerInfo, error) {
	e := currentPublicListEndpoint()
	ctx, cancel := context.WithTimeout(context.Background(), publicListHTTPTimeout)
	entries, err := fetchPublicListEntries(ctx, e)
	cancel()
	if err != nil {
		return nil, err
	}
	servers := verifyPublicListEntries(entries, timeout)
	networkDiagnostic("BROWSER https announced=%d verified=%d", len(entries), len(servers))
	return servers, nil
}
