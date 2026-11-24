package game

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eclipse/paho.golang/packets"
	"github.com/eclipse/paho.golang/paho"
	"golang.org/x/net/websocket"
)

// Public session list over MQTT (secure WebSockets, TCP/443-style ports).
//
// Public, account-less MQTT brokers keep the last RETAINED message of every
// topic and hand it to each new subscriber at once. An OPEN Internet host
// keeps one connection per broker and publishes its announcement (the same
// JSON as the ntfy.sh list, publicListAnnouncement) retained on
//
//	<root>/v1/p<protocol>/sessions/<public session id>
//
// with an MQTT v5 Message Expiry Interval, refreshes it every 30 s and early
// when the player count changes, and clears it (an empty retained message)
// when the session closes. The CONNECT carries a retained Last Will - a
// "closed" message for the same session id (some brokers refuse an empty
// Will) - so a crashed or disconnected host is removed by the broker itself. The server browser subscribes to <root>/v1/+/sessions/+,
// receives every retained entry immediately plus live updates, merges the
// brokers and probes each tunnel exactly like ntfy.sh entries (nothing read
// from a public broker is trusted).
//
// No account, no personal data: the payload carries the session name typed on
// the HOST screen, mode/rules, player count, the trycloudflare hostname and
// the game version. INVITE and LAN sessions are never published.
const (
	// mqttListTopicRoot is the production topic root: random-looking so it
	// does not collide with other users of the public brokers. Not a secret.
	mqttListTopicRoot    = "gunmayhem-go-7q2x9m"
	mqttListTopicVersion = "v1"

	mqttListRepublish     = 30 * time.Second
	mqttListChangeSpacing = 5 * time.Second
	// mqttListLifetime is the Message Expiry Interval and the payload's
	// exp - ts: four refresh periods, so one lost refresh never drops a row.
	mqttListLifetime    = 120 * time.Second
	mqttListMaxLifetime = 180 * time.Second
	mqttListKeepAlive   = 30
	mqttListDialTimeout = 10 * time.Second
	mqttListBackoffMin  = 5 * time.Second
	mqttListBackoffMax  = 2 * time.Minute
	mqttListCloseBudget = 3 * time.Second
	// mqttListWillExpiry: how long a broker keeps the retained "closed" Will.
	mqttListWillExpiry = 10 * time.Minute

	// Browser.
	mqttListMaxEntriesPerBroker = 256
	mqttListFirstWait           = 4 * time.Second
	mqttListWatchIdle           = 90 * time.Second
)

// mqttListSettle: after SUBACK a broker sends its retained messages at once;
// the first browser refresh waits this long for that burst (tests shorten it).
var mqttListSettle = 1500 * time.Millisecond

// mqttBroker is one public broker reached over MQTT v5 on (secure) WebSockets.
type mqttBroker struct {
	Name string
	URL  string // wss://host:port/path (ws:// only in tests)
}

// mqttListDefaultBrokers: no-account public brokers with a secure WebSocket
// listener (live test 2026-11-24, TestLivePublicListMQTT):
//   - test.mosquitto.org wss :8081 - retained messages, Last Will, live updates.
//   - broker.emqx.io wss :8084 /mqtt - live updates and Last Will, but it does
//     not hand retained messages to new subscribers, so a browser sees an EMQX
//     host only after its next refresh (<= 30 s) while the watcher runs.
//
// broker.hivemq.com (wss :8884 /mqtt) works technically, but its terms of use
// forbid running an application other people rely on, so it is not used.
var mqttListDefaultBrokers = []mqttBroker{
	{Name: "emqx", URL: "wss://broker.emqx.io:8084/mqtt"},
	{Name: "mosquitto", URL: "wss://test.mosquitto.org:8081/mqtt"},
}

type mqttListConfig struct {
	Brokers []mqttBroker
	Root    string
}

var mqttListConfigMu sync.RWMutex
var mqttListCurrentConfig = mqttListConfig{Brokers: mqttListDefaultBrokers, Root: mqttListTopicRoot}

func currentMQTTListConfig() mqttListConfig {
	mqttListConfigMu.RLock()
	defer mqttListConfigMu.RUnlock()
	cfg := mqttListCurrentConfig
	cfg.Brokers = append([]mqttBroker(nil), cfg.Brokers...)
	return cfg
}

// setMQTTListConfig swaps the brokers/topic root (tests) and returns the
// restore function. The running browser watcher is stopped either way.
func setMQTTListConfig(cfg mqttListConfig) func() {
	mqttListConfigMu.Lock()
	prev := mqttListCurrentConfig
	mqttListCurrentConfig = cfg
	mqttListConfigMu.Unlock()
	stopMQTTListWatcher()
	return func() {
		mqttListConfigMu.Lock()
		mqttListCurrentConfig = prev
		mqttListConfigMu.Unlock()
		stopMQTTListWatcher()
	}
}

var mqttTopicRootRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{3,62}$`)

// mqttListConfigUsable: a test binary never touches the production topic root
// (an accidental OPEN host in a test must not appear in real browsers).
func mqttListConfigUsable(cfg mqttListConfig) bool {
	if len(cfg.Brokers) == 0 || !mqttTopicRootRE.MatchString(cfg.Root) {
		return false
	}
	if testing.Testing() && cfg.Root == mqttListTopicRoot {
		return false
	}
	return true
}

func mqttSessionTopic(root string, protocol int, sid string) string {
	return root + "/" + mqttListTopicVersion + "/p" + strconv.Itoa(protocol) + "/sessions/" + sid
}

func mqttSessionFilter(root string) string {
	return root + "/" + mqttListTopicVersion + "/+/sessions/+"
}

// parseMQTTSessionTopic returns the protocol and session id of a topic under
// root, or ok == false for anything else.
func parseMQTTSessionTopic(root, topic string) (protocol int, sid string, ok bool) {
	parts := strings.Split(topic, "/")
	if len(parts) != 5 || parts[0] != root || parts[1] != mqttListTopicVersion || parts[3] != "sessions" {
		return 0, "", false
	}
	if !strings.HasPrefix(parts[2], "p") {
		return 0, "", false
	}
	protocol, err := strconv.Atoi(parts[2][1:])
	if err != nil || protocol <= 0 || protocol > 10000 || strconv.Itoa(protocol) != parts[2][1:] {
		return 0, "", false
	}
	if !publicListSessionIDRE.MatchString(parts[4]) {
		return 0, "", false
	}
	return protocol, parts[4], true
}

func mqttRandomClientID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "gmg-" + hex.EncodeToString(b[:])
}

// ---------------------------------------------------------------------------
// Connection: WebSocket (subprotocol "mqtt") over TLS with the system roots;
// HTTPS proxy from the environment, DNS-over-HTTPS when system DNS fails.

// mqttDialFunc opens the broker connection; tests may replace it.
var mqttDialFunc = dialMQTTWebSocket

func dialMQTTWebSocket(ctx context.Context, rawURL string) (net.Conn, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "wss" && u.Scheme != "ws") || u.Hostname() == "" {
		return nil, fmt.Errorf("invalid MQTT broker URL %q", rawURL)
	}
	host := u.Hostname()
	port := u.Port()
	if port == "" {
		port = "443"
		if u.Scheme == "ws" {
			port = "80"
		}
	}
	origin := "https://" + host + "/"
	config, err := websocket.NewConfig(rawURL, origin)
	if err != nil {
		return nil, err
	}
	config.Protocol = []string{"mqtt"}
	config.Header.Set("User-Agent", publicListUserAgent())

	dialer := &net.Dialer{Timeout: 6 * time.Second, KeepAlive: 15 * time.Second}
	var raw net.Conn
	if u.Scheme == "wss" {
		if proxy, perr := cloudflareProxyFunc(&url.URL{Scheme: "https", Host: net.JoinHostPort(host, port)}); perr == nil && proxy != nil {
			if conn, cerr := dialViaHTTPProxy(ctx, dialer, proxy, net.JoinHostPort(host, port)); cerr == nil {
				raw = conn
			}
		}
	}
	if raw == nil {
		raw, err = dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, port))
		var dnsErr *net.DNSError
		if err != nil && errors.As(err, &dnsErr) {
			// System DNS failed (dead VPN DNS proxy, filtering resolver).
			ips, lookupErr := lookupIPv4WithDoHFallback(ctx, host)
			if lookupErr != nil {
				return nil, fmt.Errorf("%w (DNS-over-HTTPS: %v)", err, lookupErr)
			}
			for _, ip := range ips {
				if raw, err = dialer.DialContext(ctx, "tcp4", net.JoinHostPort(ip.String(), port)); err == nil {
					break
				}
			}
		}
		if err != nil {
			return nil, err
		}
	}
	conn := raw
	if u.Scheme == "wss" {
		tlsConn := tls.Client(raw, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}})
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			_ = raw.Close()
			return nil, fmt.Errorf("TLS %s: %w", host, err)
		}
		conn = tlsConn
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	ws, err := websocket.NewClient(config, conn)
	stop()
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("WebSocket %s: %w", host, err)
	}
	_ = conn.SetDeadline(time.Time{})
	ws.PayloadType = websocket.BinaryFrame
	return ws, nil
}

// mqttListWill is the retained Last Will of a host: a "closed" message for
// its session id that replaces the entry when the connection dies without a
// DISCONNECT.
type mqttListWill struct {
	Topic   string
	Payload []byte
}

func mqttListWillFor(root, sid string, now time.Time) *mqttListWill {
	ann, ok := buildPublicListAnnouncement(netProbeInfo{ID: sid}, publicListStateClosed, now, 0, "")
	if !ok {
		return nil
	}
	payload, err := json.Marshal(ann)
	if err != nil {
		return nil
	}
	return &mqttListWill{Topic: mqttSessionTopic(root, netplayProtocolVersion, sid), Payload: payload}
}

// mqttListConnect dials a broker and completes the MQTT v5 CONNECT (with the
// host's Last Will when will != nil).
func mqttListConnect(ctx context.Context, b mqttBroker, will *mqttListWill, onPublish func(paho.PublishReceived) (bool, error)) (*paho.Client, error) {
	conn, err := mqttDialFunc(ctx, b.URL)
	if err != nil {
		return nil, err
	}
	clientID := mqttRandomClientID()
	cfg := paho.ClientConfig{
		ClientID:      clientID,
		Conn:          packets.NewThreadSafeConn(conn),
		PacketTimeout: mqttListDialTimeout,
	}
	if onPublish != nil {
		cfg.OnPublishReceived = []func(paho.PublishReceived) (bool, error){onPublish}
	}
	c := paho.NewClient(cfg)
	zero := uint32(0)
	maxPacket := uint32(64 * 1024)
	cp := &paho.Connect{
		ClientID:   clientID,
		KeepAlive:  mqttListKeepAlive,
		CleanStart: true,
		Properties: &paho.ConnectProperties{SessionExpiryInterval: &zero, MaximumPacketSize: &maxPacket},
	}
	if will != nil {
		willExpiry := uint32(mqttListWillExpiry / time.Second)
		cp.WillMessage = &paho.WillMessage{Retain: true, QoS: 0, Topic: will.Topic, Payload: will.Payload}
		cp.WillProperties = &paho.WillProperties{WillDelayInterval: &zero, MessageExpiry: &willExpiry}
	}
	ack, err := c.Connect(ctx, cp)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if ack != nil && ack.ReasonCode != 0 {
		_ = conn.Close()
		return nil, fmt.Errorf("MQTT CONNACK reason %d", ack.ReasonCode)
	}
	return c, nil
}

func mqttPublishRetained(ctx context.Context, c *paho.Client, topic string, payload []byte, expiry time.Duration) error {
	p := &paho.Publish{Topic: topic, QoS: 0, Retain: true, Payload: payload}
	if len(payload) > 0 && expiry > 0 {
		secs := uint32(expiry / time.Second)
		p.Properties = &paho.PublishProperties{MessageExpiry: &secs}
	}
	_, err := c.Publish(ctx, p)
	return err
}

// mqttSleep waits d or until stop closes (false).
func mqttSleep(stop <-chan struct{}, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-stop:
		return false
	case <-t.C:
		return true
	}
}

func mqttNextBackoff(cur, lo, hi time.Duration) time.Duration {
	if cur <= 0 {
		return lo
	}
	return min(cur*2, hi)
}

// ---------------------------------------------------------------------------
// Host side

type mqttListAnnouncer struct {
	src  publicListSource
	cfg  mqttListConfig
	stop chan struct{}
	done chan struct{}

	closed atomic.Bool
	// live counts the brokers that currently hold this session's entry.
	live atomic.Int32
	sent atomic.Int32

	tick, republish, minSpacing, lifetime time.Duration
	backoffMin, backoffMax, closeBudget   time.Duration
}

func startMQTTListAnnouncer(src publicListSource, cfg mqttListConfig) *mqttListAnnouncer {
	a := newMQTTListAnnouncer(src, cfg)
	if a != nil {
		a.start()
	}
	return a
}

func newMQTTListAnnouncer(src publicListSource, cfg mqttListConfig) *mqttListAnnouncer {
	if src.info == nil || src.tunnel == nil || src.eligible == nil || !mqttListConfigUsable(cfg) {
		return nil
	}
	return &mqttListAnnouncer{
		src: src, cfg: cfg,
		stop: make(chan struct{}), done: make(chan struct{}),
		tick: time.Second, republish: mqttListRepublish, minSpacing: mqttListChangeSpacing, lifetime: mqttListLifetime,
		backoffMin: mqttListBackoffMin, backoffMax: mqttListBackoffMax, closeBudget: mqttListCloseBudget,
	}
}

func (a *mqttListAnnouncer) start() {
	var wg sync.WaitGroup
	for _, b := range a.cfg.Brokers {
		wg.Add(1)
		go func(b mqttBroker) {
			defer wg.Done()
			a.brokerLoop(b)
		}(b)
	}
	go func() {
		wg.Wait()
		close(a.done)
	}()
}

// Close clears the entry on every broker (in the background) and stops.
func (a *mqttListAnnouncer) Close() {
	if a == nil || a.closed.Swap(true) {
		return
	}
	close(a.stop)
}

// listed: at least one broker holds the session's current entry.
func (a *mqttListAnnouncer) listed() bool { return a != nil && a.live.Load() > 0 }

func (a *mqttListAnnouncer) wait(timeout time.Duration) bool {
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

// ready waits until the session may be announced; false when stopped.
func (a *mqttListAnnouncer) ready() (netProbeInfo, string, bool) {
	for {
		if a.src.eligible() {
			if wsURL, ok := a.src.tunnel(); ok {
				info := a.src.info()
				if publicListSessionIDRE.MatchString(strings.TrimSpace(info.ID)) {
					return info, wsURL, true
				}
			}
		}
		if !mqttSleep(a.stop, a.tick) {
			return netProbeInfo{}, "", false
		}
	}
}

func (a *mqttListAnnouncer) brokerLoop(b mqttBroker) {
	backoff := time.Duration(0)
	for {
		info, _, ok := a.ready()
		if !ok {
			return
		}
		sid := strings.TrimSpace(info.ID)
		topic := mqttSessionTopic(a.cfg.Root, netplayProtocolVersion, sid)
		ctx, cancel := context.WithTimeout(context.Background(), mqttListDialTimeout)
		c, err := mqttListConnect(ctx, b, mqttListWillFor(a.cfg.Root, sid, time.Now()), nil)
		cancel()
		if err != nil {
			backoff = mqttNextBackoff(backoff, a.backoffMin, a.backoffMax)
			networkDiagnostic("MQTT LIST host connect broker=%s failed retry_in=%v err=%v", b.Name, backoff, err)
			if !mqttSleep(a.stop, backoff) {
				return
			}
			continue
		}
		backoff = 0
		stopped := a.serve(b, c, sid, topic)
		if stopped {
			return
		}
		backoff = mqttNextBackoff(backoff, a.backoffMin, a.backoffMax)
		if !mqttSleep(a.stop, backoff) {
			return
		}
	}
}

// serve publishes on one connection until it drops (false) or the announcer
// stops (true, after clearing the entry).
func (a *mqttListAnnouncer) serve(b mqttBroker, c *paho.Client, sid, topic string) bool {
	published := false
	setPublished := func(v bool) {
		if v != published {
			published = v
			if v {
				a.live.Add(1)
			} else {
				a.live.Add(-1)
			}
		}
	}
	clearEntry := func() {
		if published {
			ctx, cancel := context.WithTimeout(context.Background(), a.closeBudget)
			err := mqttPublishRetained(ctx, c, topic, nil, 0)
			cancel()
			networkDiagnostic("MQTT LIST cleared broker=%s session=%s err=%v", b.Name, sid, err)
		}
		setPublished(false)
	}
	defer setPublished(false)
	ticker := time.NewTicker(a.tick)
	defer ticker.Stop()
	var lastSent time.Time
	lastPlayers := -1
	for first := true; ; first = false {
		if !first {
			select {
			case <-a.stop:
				clearEntry()
				_ = c.Disconnect(&paho.Disconnect{ReasonCode: 0})
				return true
			case <-c.Done():
				networkDiagnostic("MQTT LIST host connection lost broker=%s", b.Name)
				return false
			case <-ticker.C:
			}
		}
		if !a.src.eligible() {
			clearEntry()
			continue
		}
		wsURL, ready := a.src.tunnel()
		if !ready {
			continue
		}
		info := a.src.info()
		if strings.TrimSpace(info.ID) != sid {
			// A new session id needs a new Last Will: reconnect.
			clearEntry()
			_ = c.Disconnect(&paho.Disconnect{ReasonCode: 0})
			return false
		}
		now := time.Now()
		changed := info.Players != lastPlayers && now.Sub(lastSent) >= a.minSpacing
		if published && now.Sub(lastSent) < a.republish && !changed {
			continue
		}
		ann, ok := buildPublicListAnnouncement(info, publicListStateOpen, now, a.lifetime, wsURL)
		if !ok {
			continue
		}
		payload, err := json.Marshal(ann)
		if err != nil || len(payload) > publicListMaxMessage {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), mqttListDialTimeout)
		err = mqttPublishRetained(ctx, c, topic, payload, a.lifetime)
		cancel()
		if err != nil {
			networkDiagnostic("MQTT LIST publish failed broker=%s err=%v", b.Name, err)
			_ = c.Disconnect(&paho.Disconnect{ReasonCode: 0})
			return false
		}
		if !published {
			networkDiagnostic("MQTT LIST announced broker=%s session=%s tunnel=%s", b.Name, sid, ann.Tunnel)
		}
		setPublished(true)
		lastSent = now
		lastPlayers = info.Players
		a.sent.Add(1)
	}
}

// ---------------------------------------------------------------------------
// Browser side: one shared watcher subscribed to every broker while the
// server browser is in use; stopped after mqttListWatchIdle without use.

type mqttSeenEntry struct {
	ann      publicListAnnouncement
	received time.Time
}

type mqttWatchBroker struct {
	subscribedAt time.Time
	connected    bool
	err          error
	entries      map[string]mqttSeenEntry
}

type mqttListWatcher struct {
	cfg  mqttListConfig
	stop chan struct{}
	done chan struct{}

	mu       sync.Mutex
	brokers  map[string]*mqttWatchBroker
	lastUse  time.Time
	rejected int
	started  time.Time
}

var mqttWatch struct {
	sync.Mutex
	w *mqttListWatcher
}

func stopMQTTListWatcher() {
	mqttWatch.Lock()
	w := mqttWatch.w
	mqttWatch.w = nil
	mqttWatch.Unlock()
	if w != nil {
		w.Close()
	}
}

// acquireMQTTListWatcher returns the running watcher for cfg, starting one.
func acquireMQTTListWatcher(cfg mqttListConfig) *mqttListWatcher {
	mqttWatch.Lock()
	defer mqttWatch.Unlock()
	if w := mqttWatch.w; w != nil {
		select {
		case <-w.stop:
		default:
			w.touch()
			return w
		}
	}
	w := newMQTTListWatcher(cfg)
	mqttWatch.w = w
	w.start()
	return w
}

func newMQTTListWatcher(cfg mqttListConfig) *mqttListWatcher {
	w := &mqttListWatcher{
		cfg: cfg, stop: make(chan struct{}), done: make(chan struct{}),
		brokers: make(map[string]*mqttWatchBroker), lastUse: time.Now(), started: time.Now(),
	}
	for _, b := range cfg.Brokers {
		w.brokers[b.Name] = &mqttWatchBroker{entries: make(map[string]mqttSeenEntry)}
	}
	return w
}

func (w *mqttListWatcher) touch() {
	w.mu.Lock()
	w.lastUse = time.Now()
	w.mu.Unlock()
}

func (w *mqttListWatcher) Close() {
	select {
	case <-w.stop:
	default:
		close(w.stop)
	}
}

func (w *mqttListWatcher) start() {
	var wg sync.WaitGroup
	for _, b := range w.cfg.Brokers {
		wg.Add(1)
		go func(b mqttBroker) {
			defer wg.Done()
			w.brokerLoop(b)
		}(b)
	}
	go func() {
		// Idle shutdown: the browser stopped asking.
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-w.stop:
				return
			case <-t.C:
				w.mu.Lock()
				idle := time.Since(w.lastUse) > mqttListWatchIdle
				w.mu.Unlock()
				if idle {
					mqttWatch.Lock()
					if mqttWatch.w == w {
						mqttWatch.w = nil
					}
					mqttWatch.Unlock()
					w.Close()
					return
				}
			}
		}
	}()
	go func() {
		wg.Wait()
		close(w.done)
	}()
}

func (w *mqttListWatcher) setBrokerState(name string, fn func(*mqttWatchBroker)) {
	w.mu.Lock()
	if st := w.brokers[name]; st != nil {
		fn(st)
	}
	w.mu.Unlock()
}

func (w *mqttListWatcher) brokerLoop(b mqttBroker) {
	backoff := time.Duration(0)
	for {
		select {
		case <-w.stop:
			return
		default:
		}
		ctx, cancel := context.WithTimeout(context.Background(), mqttListDialTimeout)
		c, err := mqttListConnect(ctx, b, nil, func(pr paho.PublishReceived) (bool, error) {
			if pr.Packet != nil {
				w.handle(b.Name, pr.Packet.Topic, pr.Packet.Payload)
			}
			return true, nil
		})
		if err == nil {
			_, err = c.Subscribe(ctx, &paho.Subscribe{Subscriptions: []paho.SubscribeOptions{{Topic: mqttSessionFilter(w.cfg.Root), QoS: 0}}})
			if err != nil {
				_ = c.Disconnect(&paho.Disconnect{ReasonCode: 0})
			}
		}
		cancel()
		if err != nil {
			backoff = mqttNextBackoff(backoff, mqttListBackoffMin, mqttListBackoffMax)
			w.setBrokerState(b.Name, func(st *mqttWatchBroker) { st.connected, st.err = false, err })
			networkDiagnostic("MQTT LIST browser broker=%s failed retry_in=%v err=%v", b.Name, backoff, err)
			if !mqttSleep(w.stop, backoff) {
				return
			}
			continue
		}
		backoff = 0
		w.setBrokerState(b.Name, func(st *mqttWatchBroker) {
			st.connected, st.err, st.subscribedAt = true, nil, time.Now()
		})
		networkDiagnostic("MQTT LIST browser subscribed broker=%s", b.Name)
		select {
		case <-w.stop:
			_ = c.Disconnect(&paho.Disconnect{ReasonCode: 0})
			return
		case <-c.Done():
			lost := errors.New("connection lost")
			w.setBrokerState(b.Name, func(st *mqttWatchBroker) { st.connected, st.err = false, lost })
			networkDiagnostic("MQTT LIST browser broker=%s connection lost", b.Name)
			if !mqttSleep(w.stop, mqttListBackoffMin) {
				return
			}
		}
	}
}

// handle validates one received message. An empty payload (close) or a
// "closed" message for the topic's session (Last Will, possibly hours old)
// removes the entry; everything else must be a valid announcement whose
// session id and protocol match its topic.
func (w *mqttListWatcher) handle(broker, topic string, payload []byte) {
	proto, sid, ok := parseMQTTSessionTopic(w.cfg.Root, topic)
	now := time.Now()
	w.mu.Lock()
	defer w.mu.Unlock()
	st := w.brokers[broker]
	if st == nil {
		return
	}
	if !ok {
		w.rejected++
		return
	}
	if len(payload) == 0 {
		delete(st.entries, sid)
		return
	}
	if len(payload) > publicListMaxMessage {
		w.rejected++
		return
	}
	var head struct {
		App   string `json:"app"`
		State string `json:"state"`
		SID   string `json:"sid"`
	}
	if json.Unmarshal(payload, &head) == nil && head.App == publicListAppID && head.State == publicListStateClosed && head.SID == sid {
		delete(st.entries, sid)
		return
	}
	ann, valid := decodePublicListAnnouncement(string(payload), now)
	if !valid || ann.SessionID != sid || ann.Protocol != proto ||
		time.Duration(ann.ExpiresAt-ann.Timestamp)*time.Second > mqttListMaxLifetime {
		w.rejected++
		return
	}
	if ann.State != publicListStateOpen {
		delete(st.entries, sid)
		return
	}
	if old, seen := st.entries[sid]; seen && old.ann.Timestamp > ann.Timestamp {
		return
	}
	if _, seen := st.entries[sid]; !seen && len(st.entries) >= mqttListMaxEntriesPerBroker {
		w.rejected++
		return
	}
	st.entries[sid] = mqttSeenEntry{ann: ann, received: now}
}

// settled: every broker either delivered its retained burst (subscribed a
// moment ago) or failed.
func (w *mqttListWatcher) settled(now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, st := range w.brokers {
		if st.connected && now.Sub(st.subscribedAt) >= mqttListSettle {
			continue
		}
		if !st.connected && st.err != nil {
			continue
		}
		return false
	}
	return true
}

// snapshot merges the brokers: newest announcement per session id, alive by
// the local receive time (immune to clock skew between host and browser).
func (w *mqttListWatcher) snapshot(now time.Time) ([]publicListEntry, int, error) {
	w.mu.Lock()
	latest := make(map[string]publicListAnnouncement)
	deadline := make(map[string]time.Time)
	anyConnected := false
	var errs []error
	for name, st := range w.brokers {
		if st.connected {
			anyConnected = true
		} else if st.err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, st.err))
		}
		for sid, e := range st.entries {
			life := time.Duration(e.ann.ExpiresAt-e.ann.Timestamp) * time.Second
			until := e.received.Add(life)
			if !until.After(now) {
				delete(st.entries, sid)
				continue
			}
			if old, ok := latest[sid]; ok && old.Timestamp >= e.ann.Timestamp {
				continue
			}
			latest[sid] = e.ann
			deadline[sid] = until
		}
	}
	rejected := w.rejected
	w.rejected = 0
	w.mu.Unlock()
	alive := func(ann publicListAnnouncement) bool { return deadline[ann.SessionID].After(now) }
	entries, dropped := finalizePublicListEntries(latest, alive)
	if !anyConnected {
		if len(errs) == 0 {
			errs = append(errs, errors.New("no MQTT broker reachable yet"))
		}
		return entries, rejected + dropped, errors.Join(errs...)
	}
	return entries, rejected + dropped, nil
}

// fetchMQTTListEntries returns the current MQTT announcements; the first call
// starts the watcher and waits (at most wait) for the retained burst.
func fetchMQTTListEntries(cfg mqttListConfig, wait time.Duration) ([]publicListEntry, error) {
	if !mqttListConfigUsable(cfg) {
		return nil, errors.New("MQTT public list disabled")
	}
	w := acquireMQTTListWatcher(cfg)
	deadline := time.Now().Add(wait)
	for !w.settled(time.Now()) && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	entries, rejected, err := w.snapshot(time.Now())
	if rejected > 0 {
		networkDiagnostic("MQTT LIST rejected %d malformed/foreign entries", rejected)
	}
	return entries, err
}

// discoverMQTTOpenServers is the browser's MQTT half of the public list.
func discoverMQTTOpenServers(timeout time.Duration) ([]multiplayerServerInfo, error) {
	entries, err := fetchMQTTListEntries(currentMQTTListConfig(), mqttListFirstWait)
	if err != nil && len(entries) == 0 {
		return nil, err
	}
	servers := verifyPublicListEntriesFrom(entries, timeout, publicListSourceMQTT)
	networkDiagnostic("BROWSER mqtt announced=%d verified=%d", len(entries), len(servers))
	return servers, nil
}
