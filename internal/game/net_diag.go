package game

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"gunmayhem-go/internal/updater"
)

// Internet join diagnostics: `GunMayhem.exe --net-diag <GMT1 code or URL>`
// checks every step of the invite path from the guest's PC (DNS servers,
// proxies, each resolver's answer, TCP to every address, TLS with the tunnel
// name, the tunnel's /healthz and WebSocket upgrade, and finally a real join
// that leaves at once) and writes a readable report to data\net_diag.txt.

// HandleNetDiagMode runs the diagnostics when args contain --net-diag and
// returns true; the caller then exits without starting the game window.
func HandleNetDiagMode(args []string) bool {
	target, found := "", false
	for i, a := range args {
		a = strings.TrimLeft(a, "-")
		if a == "net-diag" {
			found = true
			if i+1 < len(args) {
				target = args[i+1]
			}
		} else if strings.HasPrefix(a, "net-diag=") {
			found = true
			target = strings.TrimPrefix(a, "net-diag=")
		}
	}
	if !found {
		return false
	}
	report := RunNetDiagnostics(context.Background(), target)
	fmt.Print(report)
	dir, err := persistentDataDir()
	if err != nil || dir == "" {
		dir = "data"
	}
	_ = os.MkdirAll(dir, 0o755)
	path := filepath.Join(dir, "net_diag.txt")
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(report, "\n", "\r\n")), 0o644); err == nil && runtime.GOOS == "windows" && os.Getenv("GUNMAYHEM_NET_DIAG_NO_OPEN") == "" {
		// The game exe has no console: show the report in Notepad.
		_ = exec.Command("notepad.exe", path).Start()
	}
	return true
}

type netDiagReport struct {
	b     strings.Builder
	start time.Time
}

func (r *netDiagReport) f(format string, args ...any) {
	fmt.Fprintf(&r.b, format+"\n", args...)
}

func diagHostFromTarget(target string) (host, key string, err error) {
	target = strings.TrimSpace(target)
	if strings.HasPrefix(strings.ToUpper(target), cloudflareInviteCodePrefix) {
		wsURL, k, err := decodeCloudflareInviteCode(target)
		if err != nil {
			return "", "", err
		}
		return strings.TrimSuffix(strings.TrimPrefix(wsURL, "wss://"), cloudflareNetplayPath), k, nil
	}
	wsURL, err := normalizeCloudflareTunnelURL(target)
	if err != nil {
		return "", "", err
	}
	return strings.TrimSuffix(strings.TrimPrefix(wsURL, "wss://"), cloudflareNetplayPath), "", nil
}

// RunNetDiagnostics returns the report text.
func RunNetDiagnostics(ctx context.Context, target string) string {
	r := &netDiagReport{start: time.Now()}
	r.f("Gun Mayhem Internet join diagnostics")
	r.f("time=%s version=%s os=%s/%s", time.Now().Format(time.RFC3339), updater.CurrentVersion, runtime.GOOS, runtime.GOARCH)
	host, key, err := diagHostFromTarget(target)
	if err != nil {
		r.f("")
		r.f("Usage: GunMayhem.exe --net-diag GMT1-XXXX.YYYY   (or a https://....trycloudflare.com URL)")
		r.f("target %q: %v", target, err)
		r.f("Only the generic network checks below were run.")
		host = ""
	} else {
		r.f("tunnel host=%s (invite key %s)", host, map[bool]string{true: "present", false: "absent"}[key != ""])
	}

	r.f("")
	r.f("== This PC ==")
	servers := systemDNSServersFunc()
	r.f("DNS servers: %v", servers)
	for _, s := range servers {
		if ip := net.ParseIP(s); ip != nil && ip.IsLoopback() {
			r.f("  WARNING: DNS server %s is on this PC (a VPN / DNS proxy program). If that program is not running, normal lookups fail.", s)
		}
	}
	for _, name := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "NO_PROXY"} {
		if v := os.Getenv(name); v != "" {
			r.f("env %s=%s", name, v)
		}
	}
	r.f("Windows (Internet Options) proxy: %s  (the game does not use it)", systemProxySetting())

	r.f("")
	r.f("== General HTTPS (control) ==")
	diagTrace(ctx, r)

	if host == "" {
		return r.b.String()
	}

	r.f("")
	r.f("== Name lookups of %s ==", host)
	type answer struct {
		label string
		addrs []string
	}
	var all []answer
	lookup := func(label string, fn func(context.Context, string) ([]string, error), name string) {
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		start := time.Now()
		addrs, err := fn(c, name)
		cancel()
		took := time.Since(start).Round(time.Millisecond)
		if err != nil {
			r.f("%-26s %-8v ERROR %v", label, took, err)
			return
		}
		r.f("%-26s %-8v %v", label, took, addrs)
		all = append(all, answer{label, addrs})
	}
	lookup("system resolver", func(c context.Context, h string) ([]string, error) { return net.DefaultResolver.LookupHost(c, h) }, host)
	for _, ep := range cloudflareDoHEndpoints {
		ep := ep
		lookup("DoH "+strings.TrimPrefix(ep, "https://")+" A", func(c context.Context, h string) ([]string, error) { return dohLookupA(c, ep, h) }, host)
	}
	lookup("DoH 1.1.1.1 AAAA", func(c context.Context, h string) ([]string, error) {
		return dohLookupAAAA(c, "https://1.1.1.1/dns-query", h)
	}, host)
	for _, srv := range []string{"1.1.1.1:53", "8.8.8.8:53"} {
		srv := srv
		res := &net.Resolver{PreferGo: true, Dial: func(c context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(c, "udp", srv)
		}}
		lookup("plain DNS "+srv, res.LookupHost, host)
	}
	if apex := tunnelAnycastApex; apex != "" {
		lookup("anycast "+apex+" (system)", func(c context.Context, h string) ([]string, error) { return net.DefaultResolver.LookupHost(c, h) }, apex)
		lookup("anycast "+apex+" (DoH)", func(c context.Context, h string) ([]string, error) {
			return dohLookupA(c, "https://1.1.1.1/dns-query", h)
		}, apex)
	}

	r.f("")
	r.f("== Connections (TCP 443, TLS with SNI %s, GET /healthz) ==", host)
	var ips []string
	for _, a := range all {
		ips = append(ips, a.addrs...)
	}
	ips = orderTunnelAddrsAll(ips)
	working := ""
	for _, ip := range ips {
		if ok := diagConnect(ctx, r, host, ip); ok && working == "" {
			working = ip
		}
	}
	if len(ips) == 0 {
		r.f("no addresses to test")
	}

	if working != "" {
		r.f("")
		r.f("== WebSocket upgrade %s via %s ==", cloudflareNetplayPath, working)
		diagUpgrade(ctx, r, host, working)
	}

	r.f("")
	r.f("== Game join path (as the JOIN CODE field does it, one attempt) ==")
	jctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	start := time.Now()
	s, err := newClientNetplayCloudflareWait(jctx, "wss://"+host, key, cloudflareDialAttemptTime, 0, nil)
	if err == nil && key != "" {
		err = waitForClientHandshake(s, netHandshakeTimeout+time.Second)
	}
	cancel()
	took := time.Since(start).Round(time.Millisecond)
	switch {
	case err != nil:
		r.f("FAILED after %v: %v", took, err)
	case key != "":
		r.f("OK: joined the host as player %d in %v and left again", s.assignedPlayer(), took)
	default:
		r.f("OK: WebSocket connected in %v (no invite key given, so no game handshake)", took)
	}
	if s != nil {
		_ = s.Close()
	}

	r.f("")
	r.f("== Summary ==")
	switch {
	case err == nil:
		r.f("The Internet path works from this PC right now.")
	case working == "":
		r.f("No address of the tunnel accepted TCP+TLS. Something on this network (ISP filter, firewall, antivirus HTTPS scanning, VPN) blocks Cloudflare tunnels, or the host's session is gone.")
	default:
		r.f("TCP/TLS works but the game connection failed; see above. If /healthz is not 204 the host's tunnel is not connected (host closed the session or its Internet dropped).")
	}
	r.f("report took %v", time.Since(r.start).Round(time.Millisecond))
	return r.b.String()
}

// orderTunnelAddrsAll is orderTunnelAddrs without the six-address cap.
func orderTunnelAddrsAll(addrs []string) []string {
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
	if len(out) > 10 {
		out = out[:10]
	}
	return out
}

func dohLookupAAAA(ctx context.Context, endpoint, host string) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?name="+host+"&type=AAAA", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/dns-json")
	resp, err := dohHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var msg struct {
		Status int `json:"Status"`
		Answer []struct {
			Type int    `json:"type"`
			Data string `json:"data"`
		} `json:"Answer"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&msg); err != nil {
		return nil, err
	}
	if msg.Status != 0 {
		return nil, fmt.Errorf("DNS rcode %d", msg.Status)
	}
	var out []string
	for _, a := range msg.Answer {
		if a.Type == 28 {
			out = append(out, a.Data)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no AAAA record")
	}
	return out, nil
}

func diagTLSDial(ctx context.Context, host, ip string) (*tls.Conn, time.Duration, time.Duration, error) {
	start := time.Now()
	d := &net.Dialer{Timeout: 5 * time.Second}
	c, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	raw, err := d.DialContext(c, "tcp", net.JoinHostPort(ip, "443"))
	tcpTook := time.Since(start)
	if err != nil {
		return nil, tcpTook, 0, fmt.Errorf("TCP: %w", err)
	}
	tlsStart := time.Now()
	conn := tls.Client(raw, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}})
	if err := conn.HandshakeContext(c); err != nil {
		_ = raw.Close()
		return nil, tcpTook, time.Since(tlsStart), fmt.Errorf("TLS: %w", err)
	}
	return conn, tcpTook, time.Since(tlsStart), nil
}

func diagConnect(ctx context.Context, r *netDiagReport, host, ip string) bool {
	conn, tcpTook, tlsTook, err := diagTLSDial(ctx, host, ip)
	if err != nil {
		r.f("%-40s tcp=%v tls=%v FAILED %v", ip, tcpTook.Round(time.Millisecond), tlsTook.Round(time.Millisecond), err)
		return false
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	_, _ = io.WriteString(conn, "GET /healthz HTTP/1.1\r\nHost: "+host+"\r\nCache-Control: no-cache\r\nConnection: close\r\n\r\n")
	status, _ := bufio.NewReader(conn).ReadString('\n')
	r.f("%-40s tcp=%v tls=%v %s healthz=%q", ip, tcpTook.Round(time.Millisecond), tlsTook.Round(time.Millisecond), describeTLSState(conn.ConnectionState()), strings.TrimSpace(status))
	return strings.Contains(status, " 204")
}

func diagUpgrade(ctx context.Context, r *netDiagReport, host, ip string) {
	conn, _, _, err := diagTLSDial(ctx, host, ip)
	if err != nil {
		r.f("FAILED %v", err)
		return
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	req := "GET " + cloudflareNetplayPath + " HTTP/1.1\r\nHost: " + host + "\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
		"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\nOrigin: https://gunmayhem.invalid\r\n" +
		"Sec-WebSocket-Protocol: " + cloudflareNetplayProtocol + "\r\n\r\n"
	_, _ = io.WriteString(conn, req)
	status, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil && status == "" {
		r.f("no response: %v", err)
		return
	}
	r.f("status=%q (101 = the host's game answered)", strings.TrimSpace(status))
}

// diagTrace asks Cloudflare's trace page (shows WARP on/off and the PoP).
func diagTrace(ctx context.Context, r *netDiagReport) {
	c, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(c, http.MethodGet, "https://www.cloudflare.com/cdn-cgi/trace", nil)
	start := time.Now()
	resp, err := (&http.Client{Timeout: 6 * time.Second}).Do(req)
	if err != nil {
		r.f("https://www.cloudflare.com/cdn-cgi/trace: FAILED %v", err)
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var keep []string
	for _, line := range strings.Split(string(body), "\n") {
		if k, _, ok := strings.Cut(line, "="); ok && (k == "colo" || k == "warp" || k == "http" || k == "tls" || k == "sni" || k == "loc") {
			keep = append(keep, line)
		}
	}
	r.f("cloudflare.com trace: HTTP %d in %v %s", resp.StatusCode, time.Since(start).Round(time.Millisecond), strings.Join(keep, " "))
}
