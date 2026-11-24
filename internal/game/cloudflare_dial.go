package game

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/websocket"
)

// Reaching a fresh Quick Tunnel from the Internet.
//
// cloudflared prints its trycloudflare.com hostname seconds before that name
// resolves everywhere. A resolver that is asked too early (the host's own
// health probe, a guest that pastes the code at once) answers NXDOMAIN and
// many resolvers - mobile carriers, VPNs, the Windows DNS client cache - keep
// that negative answer for tens of seconds. Field logs (2026-11-24) show the
// host's own probe getting "no such host" for 30+ s and restarting a tunnel
// that was already working, and guests seeing "no such host" on a code that
// was valid.
//
// So every tunnel connection (the host's /healthz probe and the guest's WSS)
// resolves the hostname with the system resolver AND DNS-over-HTTPS (Cloudflare
// and Google, addressed by IP so no DNS is needed to reach them) in parallel,
// takes the first answer, dials that IP and keeps the real hostname for TLS SNI
// and the HTTP Host header. When no resolver knows the name yet, it dials the
// anycast addresses of trycloudflare.com itself with the tunnel name as SNI
// (see tunnelAnycastApex); the host's probe tries those first so it never
// seeds negative caches. A guest that still cannot reach the tunnel keeps
// retrying for cloudflareJoinReachWait with a visible status instead of
// failing on the first NXDOMAIN. An HTTPS proxy from the environment
// (HTTPS_PROXY) is used through CONNECT; the proxy then resolves the name.

const (
	cloudflareDoHTimeout      = 4 * time.Second
	cloudflareDialAttemptTime = 10 * time.Second
	cloudflareResolveCacheTTL = 2 * time.Minute
)

// cloudflareJoinReachWait is how long a guest keeps retrying a tunnel that is
// not reachable yet (NXDOMAIN, Cloudflare 530/1033, timeouts). Tests shorten it.
var cloudflareJoinReachWait = 90 * time.Second

// cloudflareJoinRetryBackoff is the pause between guest connection attempts.
var cloudflareJoinRetryBackoff = []time.Duration{time.Second, 2 * time.Second, 3 * time.Second}

// errTunnelHostNotFound marks "no resolver knows this name (yet)".
var errTunnelHostNotFound = errors.New("tunnel hostname does not resolve")

type tunnelLookupFunc func(ctx context.Context, host string) ([]string, error)

// tunnelResolver is one named lookup method.
type tunnelResolver struct {
	name   string
	lookup tunnelLookupFunc
}

// cloudflareDoHEndpoints are JSON DNS-over-HTTPS APIs addressed by IP literal
// (their certificates cover the IPs), so they work while the local resolver is
// broken, filtering or negatively caching the name.
var cloudflareDoHEndpoints = []string{
	"https://1.1.1.1/dns-query",
	"https://8.8.8.8/resolve",
	"https://1.0.0.1/dns-query",
	"https://8.8.4.4/resolve",
}

// tunnelResolvers is the lookup set used for trycloudflare hostnames. Tests
// replace it with fakes.
var tunnelResolvers = defaultTunnelResolvers()

func defaultTunnelResolvers() []tunnelResolver {
	out := []tunnelResolver{{name: "system", lookup: systemTunnelLookup}}
	for _, endpoint := range cloudflareDoHEndpoints {
		endpoint := endpoint
		u, _ := url.Parse(endpoint)
		out = append(out, tunnelResolver{name: "doh:" + u.Host, lookup: func(ctx context.Context, host string) ([]string, error) {
			return dohLookupA(ctx, endpoint, host)
		}})
	}
	return out
}

func systemTunnelLookup(ctx context.Context, host string) ([]string, error) {
	addrs, err := net.DefaultResolver.LookupHost(ctx, host)
	if err != nil {
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
			return nil, fmt.Errorf("%w: %v", errTunnelHostNotFound, err)
		}
		return nil, err
	}
	return addrs, nil
}

var dohHTTPClient = &http.Client{
	Timeout: cloudflareDoHTimeout,
	Transport: &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		TLSHandshakeTimeout: cloudflareDoHTimeout,
		MaxIdleConnsPerHost: 2,
		IdleConnTimeout:     30 * time.Second,
		ForceAttemptHTTP2:   true,
	},
}

// dohLookupA asks a JSON DoH endpoint for A records.
func dohLookupA(ctx context.Context, endpoint, host string) ([]string, error) {
	q := url.Values{}
	q.Set("name", host)
	q.Set("type", "A")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/dns-json")
	resp, err := dohHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("DoH HTTP %d", resp.StatusCode)
	}
	return parseDoHJSONAnswer(host, body)
}

// parseDoHJSONAnswer reads the Cloudflare/Google JSON DNS format and returns
// the IPv4 addresses. Status 3 is NXDOMAIN.
func parseDoHJSONAnswer(host string, body []byte) ([]string, error) {
	var msg struct {
		Status int `json:"Status"`
		Answer []struct {
			Type int    `json:"type"`
			Data string `json:"data"`
		} `json:"Answer"`
	}
	if err := json.Unmarshal(body, &msg); err != nil {
		return nil, fmt.Errorf("DoH answer: %w", err)
	}
	if msg.Status == 3 {
		return nil, fmt.Errorf("%w: %s NXDOMAIN", errTunnelHostNotFound, host)
	}
	if msg.Status != 0 {
		return nil, fmt.Errorf("DoH rcode %d for %s", msg.Status, host)
	}
	var out []string
	for _, a := range msg.Answer {
		if a.Type != 1 {
			continue
		}
		if ip := net.ParseIP(strings.TrimSpace(a.Data)); ip != nil && ip.To4() != nil {
			out = append(out, ip.String())
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: %s has no A record yet", errTunnelHostNotFound, host)
	}
	return out, nil
}

type tunnelResolveCacheEntry struct {
	addrs   []string
	source  string
	expires time.Time
}

var tunnelResolveCache = struct {
	sync.Mutex
	m map[string]tunnelResolveCacheEntry
}{m: map[string]tunnelResolveCacheEntry{}}

func resetTunnelResolveCache() {
	tunnelResolveCache.Lock()
	tunnelResolveCache.m = map[string]tunnelResolveCacheEntry{}
	tunnelResolveCache.Unlock()
}

// tunnelAnycastApex is the stable name whose addresses serve every Quick
// Tunnel: Cloudflare's edge routes by TLS SNI / Host, so any of its anycast
// addresses reaches a fresh tunnel before its own DNS name exists anywhere
// (measured 2026-11-24: HTTP through 104.16.230.132 with the fresh name as SNI
// worked about 1 s after cloudflared printed it, while public resolvers that
// had been asked too early kept answering NXDOMAIN for 60+ s). Empty disables
// the fallback (tests).
var tunnelAnycastApex = "trycloudflare.com"

// resolveTunnelHost resolves a tunnel name for a guest: DNS first (system and
// DoH in parallel), then the anycast addresses of tunnelAnycastApex.
func resolveTunnelHost(ctx context.Context, host string) ([]string, string, error) {
	return resolveTunnelHostMode(ctx, host, false)
}

// resolveTunnelHostMode with anycastFirst (the host's own health probe) never
// asks DNS for the fresh name before trying the apex addresses: an early
// NXDOMAIN would be cached by shared resolvers (1.1.1.1, 8.8.8.8, the ISP)
// that the guest may use too.
func resolveTunnelHostMode(ctx context.Context, host string, anycastFirst bool) ([]string, string, error) {
	host = strings.ToLower(strings.TrimSpace(host))
	if ip := net.ParseIP(host); ip != nil {
		return []string{ip.String()}, "literal", nil
	}
	apex := strings.ToLower(strings.TrimSpace(tunnelAnycastApex))
	useApex := apex != "" && host != apex && strings.HasSuffix(host, "."+apex)
	if anycastFirst && useApex {
		if addrs, source, err := lookupTunnelHostAll(ctx, apex); err == nil {
			return addrs, "anycast " + apex + " via " + source, nil
		}
	}
	addrs, source, err := lookupTunnelHostAll(ctx, host)
	if err == nil || !useApex || anycastFirst || ctx.Err() != nil {
		return addrs, source, err
	}
	if apexAddrs, apexSource, apexErr := lookupTunnelHostAll(ctx, apex); apexErr == nil {
		return apexAddrs, "anycast " + apex + " via " + apexSource, nil
	}
	return nil, "", err
}

// lookupTunnelHostAll runs every resolver in parallel and returns the first
// non-empty answer and the name of the resolver that gave it. When all fail,
// the error wraps errTunnelHostNotFound if any resolver reported NXDOMAIN.
// Only answers are cached, never failures.
func lookupTunnelHostAll(ctx context.Context, host string) ([]string, string, error) {
	host = strings.ToLower(strings.TrimSpace(host))
	if ip := net.ParseIP(host); ip != nil {
		return []string{ip.String()}, "literal", nil
	}
	tunnelResolveCache.Lock()
	if e, ok := tunnelResolveCache.m[host]; ok && time.Now().Before(e.expires) {
		tunnelResolveCache.Unlock()
		return append([]string(nil), e.addrs...), e.source + "(cached)", nil
	}
	tunnelResolveCache.Unlock()

	resolvers := tunnelResolvers
	if len(resolvers) == 0 {
		return nil, "", errors.New("no tunnel resolvers configured")
	}
	type result struct {
		name  string
		addrs []string
		err   error
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan result, len(resolvers))
	for _, r := range resolvers {
		go func(r tunnelResolver) {
			addrs, err := r.lookup(ctx, host)
			results <- result{name: r.name, addrs: addrs, err: err}
		}(r)
	}
	var errs []string
	notFound := false
	for range resolvers {
		res := <-results
		if res.err == nil && len(res.addrs) > 0 {
			tunnelResolveCache.Lock()
			tunnelResolveCache.m[host] = tunnelResolveCacheEntry{addrs: res.addrs, source: res.name, expires: time.Now().Add(cloudflareResolveCacheTTL)}
			tunnelResolveCache.Unlock()
			return res.addrs, res.name, nil
		}
		if res.err == nil {
			res.err = errors.New("empty answer")
		}
		if errors.Is(res.err, errTunnelHostNotFound) {
			notFound = true
		}
		errs = append(errs, res.name+": "+res.err.Error())
	}
	if ctxErr := ctx.Err(); ctxErr != nil && len(errs) == 0 {
		return nil, "", ctxErr
	}
	joined := strings.Join(errs, "; ")
	if notFound {
		return nil, "", fmt.Errorf("lookup %s: %w (%s)", host, errTunnelHostNotFound, joined)
	}
	return nil, "", fmt.Errorf("lookup %s failed (%s)", host, joined)
}

// lookupIPv4WithDoHFallback resolves any public name with the system resolver
// and DNS-over-HTTPS in parallel (used for the DHT router names): a PC whose
// DNS points at a dead VPN proxy (127.0.0.2, field report 2026-11-24) must not
// lose name resolution in the game.
func lookupIPv4WithDoHFallback(ctx context.Context, host string) ([]netip.Addr, error) {
	addrs, _, err := lookupTunnelHostAll(ctx, host)
	if err != nil {
		return nil, err
	}
	var out []netip.Addr
	for _, a := range addrs {
		if ip, perr := netip.ParseAddr(a); perr == nil && ip.Unmap().Is4() {
			out = append(out, ip.Unmap())
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no IPv4 address")
	}
	return out, nil
}

// systemDNSServersFunc lists this PC's DNS servers (diagnostics only).
var systemDNSServersFunc = systemDNSServers

// systemDNSLoopbackHint explains a DNS server on 127.x / ::1: a VPN or DNS
// proxy program that is often dead when the VPN is off.
func systemDNSLoopbackHint() string {
	for _, s := range systemDNSServersFunc() {
		if ip := net.ParseIP(s); ip != nil && ip.IsLoopback() {
			return fmt.Sprintf("note: this PC's DNS server is %s (a VPN or DNS proxy program); the game also used DNS-over-HTTPS, but if joining still fails set the network's DNS to automatic or 1.1.1.1, or turn that VPN fully on or uninstall it", s)
		}
	}
	return ""
}

// dialTunnelTCP opens a TCP connection to host:port, resolving trycloudflare
// names with resolveTunnelHost. Other names use the normal dialer.
func dialTunnelTCP(ctx context.Context, dialer *net.Dialer, host, port string) (net.Conn, string, error) {
	return dialTunnelTCPMode(ctx, dialer, host, port, false)
}

func dialTunnelTCPMode(ctx context.Context, dialer *net.Dialer, host, port string, anycastFirst bool) (net.Conn, string, error) {
	if dialer == nil {
		dialer = &net.Dialer{Timeout: cloudflareDialAttemptTime, KeepAlive: 15 * time.Second}
	}
	if !strings.HasSuffix(strings.ToLower(host), cloudflareTunnelHostSuffix) {
		conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, port))
		return conn, "direct", err
	}
	// The host's probe runs every second or two; only the guest logs details.
	verbose := !anycastFirst
	addrs, source, err := resolveTunnelHostMode(ctx, host, anycastFirst)
	if err != nil {
		if verbose {
			networkDiagnostic("JOIN resolve host=%s err=%v", host, err)
		}
		return nil, "", err
	}
	if verbose {
		networkDiagnostic("JOIN resolve host=%s via=%s addrs=%v", host, source, addrs)
	}
	conn, route, err := dialTunnelAddrs(ctx, dialer, source, addrs, port, verbose)
	if err == nil || ctx.Err() != nil || strings.HasPrefix(source, "anycast") {
		return conn, route, err
	}
	// DNS gave addresses that do not connect (stale answer, broken IPv6, a
	// filtered address): try the trycloudflare.com anycast addresses too.
	apex := strings.ToLower(strings.TrimSpace(tunnelAnycastApex))
	if apex == "" || !strings.HasSuffix(strings.ToLower(host), "."+apex) {
		return nil, route, err
	}
	apexAddrs, apexSource, apexErr := lookupTunnelHostAll(ctx, apex)
	if apexErr != nil {
		return nil, route, err
	}
	if conn, route2, err2 := dialTunnelAddrs(ctx, dialer, "anycast "+apex+" via "+apexSource, apexAddrs, port, verbose); err2 == nil {
		return conn, route2, nil
	}
	return nil, route, err
}

// tunnelPerAddressDialTimeout bounds one TCP connect so a dead IPv6 route or
// a filtered address cannot eat the whole attempt.
var tunnelPerAddressDialTimeout = 4 * time.Second

// orderTunnelAddrs puts IPv4 first (a broken IPv6 path is the common failure
// on mobile hotspots and VPNs), dedupes, and keeps at most six addresses.
func orderTunnelAddrs(addrs []string) []string {
	var v4, v6 []string
	seen := map[string]bool{}
	for _, a := range addrs {
		ip := net.ParseIP(strings.TrimSpace(a))
		if ip == nil || seen[ip.String()] {
			continue
		}
		seen[ip.String()] = true
		if ip.To4() != nil {
			v4 = append(v4, ip.String())
		} else {
			v6 = append(v6, ip.String())
		}
	}
	out := append(v4, v6...)
	if len(out) > 6 {
		out = out[:6]
	}
	return out
}

func dialTunnelAddrs(ctx context.Context, dialer *net.Dialer, source string, addrs []string, port string, verbose bool) (net.Conn, string, error) {
	var lastErr error
	for _, ip := range orderTunnelAddrs(addrs) {
		if ctx.Err() != nil {
			break
		}
		start := time.Now()
		addrCtx, cancel := context.WithTimeout(ctx, tunnelPerAddressDialTimeout)
		conn, dialErr := dialer.DialContext(addrCtx, "tcp", net.JoinHostPort(ip, port))
		cancel()
		if verbose {
			networkDiagnostic("JOIN tcp %s:%s via=%s took=%v err=%v", ip, port, source, time.Since(start).Round(time.Millisecond), dialErr)
		}
		if dialErr == nil {
			return conn, source + " " + ip, nil
		}
		lastErr = dialErr
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no usable address from %s", source)
		if ctx.Err() != nil {
			lastErr = ctx.Err()
		}
	}
	return nil, source, lastErr
}

// newCloudflareHTTPTransport is the transport for the host's public /healthz
// probe. SNI and Host stay the trycloudflare name; only the address lookup
// changes (anycast apex first, so the probe does not seed negative DNS caches).
func newCloudflareHTTPTransport() *http.Transport {
	dialer := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 15 * time.Second}
	return &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			conn, _, err := dialTunnelTCPMode(ctx, dialer, host, port, true)
			return conn, err
		},
		TLSHandshakeTimeout: 5 * time.Second,
		DisableKeepAlives:   true,
	}
}

var cloudflareHealthHTTPClient = &http.Client{Timeout: 4 * time.Second, Transport: newCloudflareHTTPTransport()}

// cloudflareProxyFunc returns the proxy for a URL; tests replace it.
var cloudflareProxyFunc = func(u *url.URL) (*url.URL, error) {
	return http.ProxyFromEnvironment(&http.Request{URL: u})
}

// dialViaHTTPProxy opens a CONNECT tunnel to target through an HTTP proxy.
func dialViaHTTPProxy(ctx context.Context, dialer *net.Dialer, proxy *url.URL, target string) (net.Conn, error) {
	proxyAddr := proxy.Host
	if proxy.Port() == "" {
		if proxy.Scheme == "https" {
			proxyAddr = net.JoinHostPort(proxy.Hostname(), "443")
		} else {
			proxyAddr = net.JoinHostPort(proxy.Hostname(), "80")
		}
	}
	conn, err := dialer.DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, fmt.Errorf("dial proxy %s: %w", proxyAddr, err)
	}
	if proxy.Scheme == "https" {
		tlsConn := tls.Client(conn, &tls.Config{ServerName: proxy.Hostname(), MinVersion: tls.VersionTLS12})
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("proxy TLS: %w", err)
		}
		conn = tlsConn
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	req := "CONNECT " + target + " HTTP/1.1\r\nHost: " + target + "\r\n"
	if proxy.User != nil {
		pass, _ := proxy.User.Password()
		auth := base64.StdEncoding.EncodeToString([]byte(proxy.User.Username() + ":" + pass))
		req += "Proxy-Authorization: Basic " + auth + "\r\n"
	}
	req += "\r\n"
	if _, err := io.WriteString(conn, req); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("proxy CONNECT: %w", err)
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("proxy CONNECT: %w", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_ = conn.Close()
		return nil, fmt.Errorf("proxy CONNECT %s: %s", target, resp.Status)
	}
	if br.Buffered() > 0 {
		_ = conn.Close()
		return nil, errors.New("proxy CONNECT: unexpected data after response")
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

// dialCloudflareWebSocket is the production WSS dial: own resolution (system +
// DoH), TLS with the tunnel hostname as SNI, then the WebSocket handshake.
func dialCloudflareWebSocket(ctx context.Context, config *websocket.Config) (*websocket.Conn, error) {
	if config == nil || config.Location == nil {
		return nil, errors.New("invalid WebSocket config")
	}
	if config.Location.Scheme != "wss" {
		return config.DialContext(ctx)
	}
	host := config.Location.Hostname()
	port := config.Location.Port()
	if port == "" {
		port = "443"
	}
	dialer := &net.Dialer{Timeout: cloudflareDialAttemptTime, KeepAlive: 15 * time.Second}
	var raw net.Conn
	route := ""
	httpsURL := &url.URL{Scheme: "https", Host: config.Location.Host}
	if proxy, err := cloudflareProxyFunc(httpsURL); err == nil && proxy != nil {
		proxyConn, proxyErr := dialViaHTTPProxy(ctx, dialer, proxy, net.JoinHostPort(host, port))
		if proxyErr == nil {
			raw, route = proxyConn, "proxy "+proxy.Host
		} else {
			// A proxy left behind by a VPN is often dead: try direct as well.
			networkDiagnostic("JOIN proxy %s failed, trying direct: %v", proxy.Host, proxyErr)
		}
	}
	if raw == nil {
		var dialErr error
		raw, route, dialErr = dialTunnelTCP(ctx, dialer, host, port)
		if dialErr != nil {
			return nil, &websocket.DialError{Config: config, Err: dialErr}
		}
	}
	tlsConf := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}}
	if config.TlsConfig != nil {
		tlsConf = config.TlsConfig.Clone()
		tlsConf.ServerName = host
	}
	tlsStart := time.Now()
	tlsConn := tls.Client(raw, tlsConf)
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		_ = raw.Close()
		// A reset or a foreign certificate here means something between the
		// guest and Cloudflare (ISP filter, antivirus, VPN) blocks the name.
		networkDiagnostic("JOIN tls host=%s via=%s took=%v err=%v", host, route, time.Since(tlsStart).Round(time.Millisecond), err)
		return nil, &websocket.DialError{Config: config, Err: fmt.Errorf("TLS via %s (something on the network may block or intercept %s): %w", route, host, err)}
	}
	networkDiagnostic("JOIN tls host=%s via=%s took=%v %s", host, route, time.Since(tlsStart).Round(time.Millisecond), describeTLSState(tlsConn.ConnectionState()))
	if deadline, ok := ctx.Deadline(); ok {
		_ = tlsConn.SetDeadline(deadline)
	}
	stop := context.AfterFunc(ctx, func() { _ = tlsConn.SetDeadline(time.Now()) })
	rec := &statusLineRecorder{Conn: tlsConn}
	ws, err := websocket.NewClient(config, rec)
	stop()
	status := rec.statusLine()
	networkDiagnostic("JOIN upgrade host=%s via=%s status=%q err=%v", host, route, status, err)
	if err != nil {
		_ = tlsConn.Close()
		if status != "" {
			return nil, &websocket.DialError{Config: config, Err: fmt.Errorf("WebSocket via %s: %w (%s)", route, err, status)}
		}
		return nil, &websocket.DialError{Config: config, Err: fmt.Errorf("WebSocket via %s: %w", route, err)}
	}
	_ = tlsConn.SetDeadline(time.Time{})
	networkDiagnostic("CLOUDFLARE wss connected host=%s via=%s", host, route)
	return ws, nil
}

// statusLineRecorder keeps the first response line of the WebSocket upgrade
// (x/net/websocket hides the HTTP status behind ErrBadStatus).
type statusLineRecorder struct {
	net.Conn
	mu   sync.Mutex
	head []byte
}

func (r *statusLineRecorder) Read(p []byte) (int, error) {
	n, err := r.Conn.Read(p)
	if n > 0 {
		r.mu.Lock()
		if len(r.head) < 160 {
			r.head = append(r.head, p[:min(n, 160-len(r.head))]...)
		}
		r.mu.Unlock()
	}
	return n, err
}

func (r *statusLineRecorder) statusLine() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	line, _, _ := strings.Cut(string(r.head), "\n")
	return strings.TrimSpace(line)
}

func describeTLSState(st tls.ConnectionState) string {
	issuer := ""
	if len(st.PeerCertificates) > 0 {
		issuer = st.PeerCertificates[0].Issuer.String()
	}
	return fmt.Sprintf("tls=%s alpn=%q issuer=%q", tls.VersionName(st.Version), st.NegotiatedProtocol, issuer)
}

// isRetryableTunnelDialError: errors a fresh or briefly unreachable tunnel
// produces. A rejected handshake or a mistyped code is not retried.
func isRetryableTunnelDialError(err error) bool {
	err = unwrapWebSocketDialError(err)
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, errTunnelHostNotFound) || errors.Is(err, websocket.ErrBadStatus) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, s := range []string{"no such host", "connection refused", "connection reset", "timeout", "bad status", "lookup "} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

// unwrapWebSocketDialError returns the cause inside x/net's DialError, which
// has no Unwrap method (errors.Is cannot see through it).
func unwrapWebSocketDialError(err error) error {
	var dialErr *websocket.DialError
	if errors.As(err, &dialErr) && dialErr.Err != nil {
		return dialErr.Err
	}
	return err
}

// dialCloudflareWithWait retries cloudflareWebSocketDial until it succeeds, the
// error is not retryable, ctx ends, or wait has passed. progress (optional)
// receives a short upper-case status while the guest waits.
func dialCloudflareWithWait(ctx context.Context, config *websocket.Config, perAttempt, wait time.Duration, progress func(string)) (*websocket.Conn, error) {
	if perAttempt <= 0 {
		perAttempt = cloudflareDialAttemptTime
	}
	host := config.Location.Hostname()
	start := time.Now()
	for attempt := 1; ; attempt++ {
		attemptCtx, cancel := context.WithTimeout(ctx, perAttempt)
		conn, err := cloudflareWebSocketDial(attemptCtx, config)
		cancel()
		if err == nil {
			if attempt > 1 {
				networkDiagnostic("JOIN cloudflare reachable host=%s attempt=%d after=%v", host, attempt, time.Since(start).Round(time.Millisecond))
			}
			return conn, nil
		}
		elapsed := time.Since(start)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if !isRetryableTunnelDialError(err) || elapsed >= wait {
			networkDiagnostic("JOIN cloudflare dial failed host=%s attempt=%d after=%v err=%v", host, attempt, elapsed.Round(time.Millisecond), err)
			return nil, err
		}
		pause := cloudflareJoinRetryBackoff[min(attempt-1, len(cloudflareJoinRetryBackoff)-1)]
		networkDiagnostic("JOIN cloudflare not reachable yet host=%s attempt=%d after=%v retry_in=%v err=%v", host, attempt, elapsed.Round(time.Millisecond), pause, err)
		if progress != nil {
			// English status (translated at display by trNetMessage).
			what := netMsgEN("net.msg.tunnel_wait.unreachable")
			cause := unwrapWebSocketDialError(err)
			if errors.Is(cause, errTunnelHostNotFound) || strings.Contains(cause.Error(), "no such host") {
				what = netMsgEN("net.msg.tunnel_wait.dns")
			} else if errors.Is(cause, websocket.ErrBadStatus) {
				what = netMsgEN("net.msg.tunnel_wait.edge")
			}
			progress(netMsgEN("net.msg.tunnel_wait", "what", what, "n", attempt+1, "max", int(wait.Seconds())))
		}
		timer := time.NewTimer(pause)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}
