package game

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Mainline DHT bootstrap for the OPEN Internet directory.
//
// A browser or host needs at least one live DHT node to start a traversal.
// Nodes come from three sources, all queried in parallel:
//
//  1. a small cache of nodes that answered in earlier sessions
//     (data/dht_nodes.json), so a later start does not depend on DNS at all;
//  2. the well-known router hostnames, resolved in parallel with a short
//     per-lookup timeout (VPN and filtering resolvers often block or stall
//     these "torrent" names);
//  3. literal IP:port fallbacks for the same routers, used when DNS fails.
//
// When none of them answers, the network most likely blocks P2P UDP. Callers
// get errDHTUnavailable (via errors.Is) and present it as one friendly line:
// LAN and invite codes do not use the DHT at all.

const (
	dhtBootstrapDNSTimeout    = 2500 * time.Millisecond
	dhtBootstrapDNSMemo       = 10 * time.Minute
	dhtBootstrapMaxNodes      = 28
	dhtBootstrapCacheUse      = 12
	dhtBootstrapRounds        = 3
	dhtBootstrapRetryBackoff  = 400 * time.Millisecond
	dhtBootstrapQueryTimeout  = 1500 * time.Millisecond
	dhtNodeCacheFile          = "dht_nodes.json"
	dhtNodeCacheVersion       = 1
	dhtNodeCacheMaxNodes      = 32
	dhtNodeCacheMaxBytes      = 16 << 10
	dhtNodeCacheMaxAge        = 30 * 24 * time.Hour
	dhtNodeCacheSaveThrottle  = time.Minute
	dhtNodeCacheFutureLeeway  = 24 * time.Hour
	dhtUnavailableDetailLimit = 4
)

// Router hostnames (host:port). Only names that resolved at some point are
// listed; dead names cost nothing because lookups run in parallel.
var globalDHTBootstrapRouters = []string{
	"router.bittorrent.com:6881",
	"router.utorrent.com:6881",
	"dht.transmissionbt.com:6881",
	"dht.libtorrent.org:25401",
	"dht.aelitis.com:6881",
	"router.bitcomet.com:6881",
	"router.silotis.us:6881",
	"dht.anacrolix.link:42069",
}

// Literal fallbacks for the routers above, resolved at development time
// (2026-11). They let the browser bootstrap when the resolver refuses the
// router names. Stale entries simply do not answer.
var globalDHTBootstrapFallbacks = []string{
	"67.215.246.10:6881",    // router.bittorrent.com
	"82.221.103.244:6881",   // router.utorrent.com
	"87.98.162.88:6881",     // dht.transmissionbt.com
	"212.129.33.59:6881",    // dht.transmissionbt.com
	"185.157.221.247:25401", // dht.libtorrent.org
	"54.156.25.148:6881",    // dht.aelitis.com / dht.vuze.com
}

// errDHTUnavailable marks "no DHT node could be reached at all" (no bootstrap
// address, or none answered). Test with errors.Is.
var errDHTUnavailable = errors.New("DHT unavailable")

type dhtUnavailableError struct {
	reason string
	report dhtBootstrapReport
}

func (e *dhtUnavailableError) Error() string {
	return "DHT unavailable: " + e.reason + " (" + e.report.String() + ")"
}

func (e *dhtUnavailableError) Is(target error) bool { return target == errDHTUnavailable }

func isDHTUnavailable(err error) bool { return err != nil && errors.Is(err, errDHTUnavailable) }

// dhtBootstrapReport says where the bootstrap addresses came from; it ends
// up in network.log through the unavailable error and the browser/host lines.
type dhtBootstrapReport struct {
	Cached    int
	DNSHosts  int
	DNSOK     int
	DNSNodes  int
	Fallbacks int
	DNSErrors []string
}

func (r dhtBootstrapReport) String() string {
	s := fmt.Sprintf("cache=%d dns=%d/%d hosts (%d addrs) fallback=%d", r.Cached, r.DNSOK, r.DNSHosts, r.DNSNodes, r.Fallbacks)
	if len(r.DNSErrors) > 0 {
		errs := r.DNSErrors
		more := ""
		if len(errs) > dhtUnavailableDetailLimit {
			more = fmt.Sprintf(" +%d more", len(errs)-dhtUnavailableDetailLimit)
			errs = errs[:dhtUnavailableDetailLimit]
		}
		s += "; dns errors: " + strings.Join(errs, "; ") + more
	}
	return s
}

// dhtBootstrapEnv is everything bootstrap reads from the outside world.
// Tests install fakes with setDHTBootstrapEnv; production uses the default.
type dhtBootstrapEnv struct {
	routers   []string
	fallbacks []string
	lookup    func(ctx context.Context, host string) ([]netip.Addr, error)
	cache     *dhtNodeCache
	// allowLoopback admits 127.0.0.0/8 fallback/cache entries (fake nodes
	// in tests). Production never sets it.
	allowLoopback bool
	// onBootstrap, when set, is called on every bootstrap (tests count it).
	onBootstrap func()
}

var (
	dhtBootstrapEnvPtr atomic.Pointer[dhtBootstrapEnv]
	dhtDefaultEnvOnce  sync.Once
	dhtDefaultEnv      *dhtBootstrapEnv
)

func defaultDHTBootstrapEnv() *dhtBootstrapEnv {
	dhtDefaultEnvOnce.Do(func() {
		dhtDefaultEnv = &dhtBootstrapEnv{
			routers:   globalDHTBootstrapRouters,
			fallbacks: globalDHTBootstrapFallbacks,
			lookup:    memoizedDHTLookup,
			cache:     newDHTNodeCache(func() (string, error) { return persistentPath(dhtNodeCacheFile) }),
		}
	})
	return dhtDefaultEnv
}

func currentDHTBootstrapEnv() *dhtBootstrapEnv {
	if env := dhtBootstrapEnvPtr.Load(); env != nil {
		return env
	}
	return defaultDHTBootstrapEnv()
}

// setDHTBootstrapEnv installs env (nil restores the default) and returns the
// previous override so tests can restore it.
func setDHTBootstrapEnv(env *dhtBootstrapEnv) *dhtBootstrapEnv {
	return dhtBootstrapEnvPtr.Swap(env)
}

// memoizedDHTLookup resolves router names, remembering successes for a few
// minutes: the host's punch rendezvous runs a traversal every second, and a
// slow VPN resolver must not be asked the same names each time.
var dhtDNSMemo struct {
	sync.Mutex
	entries map[string]dhtDNSMemoEntry
}

type dhtDNSMemoEntry struct {
	addrs   []netip.Addr
	expires time.Time
}

func memoizedDHTLookup(ctx context.Context, host string) ([]netip.Addr, error) {
	now := time.Now()
	dhtDNSMemo.Lock()
	if e, ok := dhtDNSMemo.entries[host]; ok && now.Before(e.expires) {
		addrs := append([]netip.Addr(nil), e.addrs...)
		dhtDNSMemo.Unlock()
		return addrs, nil
	}
	dhtDNSMemo.Unlock()
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
	if err != nil || len(addrs) == 0 {
		if err == nil {
			err = errors.New("no IPv4 address")
		}
		return nil, err
	}
	dhtDNSMemo.Lock()
	if dhtDNSMemo.entries == nil {
		dhtDNSMemo.entries = make(map[string]dhtDNSMemoEntry)
	}
	dhtDNSMemo.entries[host] = dhtDNSMemoEntry{addrs: append([]netip.Addr(nil), addrs...), expires: now.Add(dhtBootstrapDNSMemo)}
	dhtDNSMemo.Unlock()
	return addrs, nil
}

func validDHTBootstrapAddr(ap netip.AddrPort, allowLoopback bool) bool {
	ip := ap.Addr().Unmap()
	if !ip.Is4() || ap.Port() == 0 {
		return false
	}
	if allowLoopback && ip.IsLoopback() {
		return true
	}
	return isInternetRoutableAddr(ip)
}

func udpAddrFromAddrPort(ap netip.AddrPort) *net.UDPAddr {
	ip := ap.Addr().Unmap()
	return &net.UDPAddr{IP: net.IP(ip.AsSlice()), Port: int(ap.Port())}
}

// resolveDHTBootstrap returns the bootstrap nodes (cache first, then DNS
// routers, then literal fallbacks; deduplicated and capped) and a report of
// where they came from. DNS lookups run in parallel and never take longer
// than dhtBootstrapDNSTimeout, so a stalled resolver cannot eat the whole
// lookup budget the way the old sequential loop did.
func resolveDHTBootstrap(ctx context.Context) ([]dhtLiteNode, dhtBootstrapReport) {
	env := currentDHTBootstrapEnv()
	if env.onBootstrap != nil {
		env.onBootstrap()
	}
	var report dhtBootstrapReport
	seen := make(map[string]bool)
	out := make([]dhtLiteNode, 0, dhtBootstrapMaxNodes)
	add := func(addr *net.UDPAddr) bool {
		if addr == nil || len(out) >= dhtBootstrapMaxNodes {
			return false
		}
		key := addr.String()
		if seen[key] {
			return false
		}
		seen[key] = true
		out = append(out, dhtLiteNode{Addr: addr})
		return true
	}

	if env.cache != nil {
		for _, addr := range env.cache.bootstrapAddrs(time.Now(), env.allowLoopback, dhtBootstrapCacheUse) {
			if add(addr) {
				report.Cached++
			}
		}
	}

	report.DNSHosts = len(env.routers)
	if len(env.routers) > 0 && env.lookup != nil {
		type dnsResult struct {
			index int
			addrs []*net.UDPAddr
			err   error
		}
		dnsCtx, cancel := context.WithTimeout(ctx, dhtBootstrapDNSTimeout)
		results := make(chan dnsResult, len(env.routers))
		for i, raw := range env.routers {
			go func(i int, raw string) {
				host, portText, err := net.SplitHostPort(raw)
				if err != nil {
					results <- dnsResult{index: i, err: err}
					return
				}
				port, err := strconv.Atoi(portText)
				if err != nil || port <= 0 || port > 65535 {
					results <- dnsResult{index: i, err: errors.New("bad port")}
					return
				}
				ips, err := env.lookup(dnsCtx, host)
				if err != nil {
					results <- dnsResult{index: i, err: err}
					return
				}
				var addrs []*net.UDPAddr
				for _, ip := range ips {
					ap := netip.AddrPortFrom(ip.Unmap(), uint16(port))
					if validDHTBootstrapAddr(ap, false) {
						addrs = append(addrs, udpAddrFromAddrPort(ap))
					}
				}
				if len(addrs) == 0 {
					err = errors.New("no usable IPv4 address")
				}
				results <- dnsResult{index: i, addrs: addrs, err: err}
			}(i, raw)
		}
		byIndex := make([][]*net.UDPAddr, len(env.routers))
		errs := make([]string, len(env.routers))
		for range env.routers {
			r := <-results
			byIndex[r.index] = r.addrs
			if r.err != nil {
				host, _, _ := net.SplitHostPort(env.routers[r.index])
				errs[r.index] = host + ": " + shortDNSError(r.err)
			}
		}
		cancel()
		for i := range env.routers {
			if len(byIndex[i]) > 0 {
				report.DNSOK++
			}
			for _, addr := range byIndex[i] {
				if add(addr) {
					report.DNSNodes++
				}
			}
			if errs[i] != "" {
				report.DNSErrors = append(report.DNSErrors, errs[i])
			}
		}
	}

	for _, raw := range env.fallbacks {
		ap, err := netip.ParseAddrPort(strings.TrimSpace(raw))
		if err != nil || !validDHTBootstrapAddr(ap, env.allowLoopback) {
			continue
		}
		if add(udpAddrFromAddrPort(ap)) {
			report.Fallbacks++
		}
	}
	return out, report
}

func shortDNSError(err error) string {
	var dnsErr *net.DNSError
	switch {
	case errors.As(err, &dnsErr) && dnsErr.IsNotFound:
		return "not found"
	case errors.As(err, &dnsErr) && dnsErr.IsTimeout, errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	}
	msg := err.Error()
	if len(msg) > 60 {
		msg = msg[:60]
	}
	return msg
}

// recordDHTResponders remembers nodes that answered, for the next bootstrap.
func recordDHTResponders(addrs []*net.UDPAddr) {
	env := currentDHTBootstrapEnv()
	if env.cache == nil || len(addrs) == 0 {
		return
	}
	env.cache.record(addrs, time.Now(), env.allowLoopback)
}

// ---------------------------------------------------------------------------
// Node cache (data/dht_nodes.json)

type dhtCachedNode struct {
	Addr string `json:"addr"`
	Seen int64  `json:"seen"`
}

type dhtNodeCacheData struct {
	Version int             `json:"version"`
	Nodes   []dhtCachedNode `json:"nodes"`
}

type dhtNodeCache struct {
	path func() (string, error)

	mu       sync.Mutex
	loaded   bool
	nodes    []dhtCachedNode // newest first, validated
	lastSave time.Time
}

func newDHTNodeCache(path func() (string, error)) *dhtNodeCache {
	return &dhtNodeCache{path: path}
}

// sanitizeDHTCachedNodes validates untrusted cache entries: IPv4 with a
// port, routable (or loopback when allowed), seen within the max age and not
// in the future; deduplicated, newest first, capped.
func sanitizeDHTCachedNodes(in []dhtCachedNode, now time.Time, allowLoopback bool) []dhtCachedNode {
	oldest := now.Add(-dhtNodeCacheMaxAge).Unix()
	newest := now.Add(dhtNodeCacheFutureLeeway).Unix()
	seen := make(map[string]bool)
	out := make([]dhtCachedNode, 0, min(len(in), dhtNodeCacheMaxNodes))
	sorted := append([]dhtCachedNode(nil), in...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Seen > sorted[j].Seen })
	for _, n := range sorted {
		if n.Seen < oldest || n.Seen > newest || len(n.Addr) > 64 {
			continue
		}
		ap, err := netip.ParseAddrPort(strings.TrimSpace(n.Addr))
		if err != nil || !validDHTBootstrapAddr(ap, allowLoopback) {
			continue
		}
		key := netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port()).String()
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, dhtCachedNode{Addr: key, Seen: n.Seen})
		if len(out) >= dhtNodeCacheMaxNodes {
			break
		}
	}
	return out
}

func (c *dhtNodeCache) loadLocked(now time.Time, allowLoopback bool) {
	if c.loaded {
		return
	}
	c.loaded = true
	if c.path == nil {
		return
	}
	path, err := c.path()
	if err != nil || path == "" {
		return
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() <= 0 || info.Size() > dhtNodeCacheMaxBytes {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var data dhtNodeCacheData
	if json.Unmarshal(raw, &data) != nil || data.Version != dhtNodeCacheVersion {
		networkDiagnostic("DHT node cache ignored path=%s (invalid or old format)", path)
		return
	}
	c.nodes = sanitizeDHTCachedNodes(data.Nodes, now, allowLoopback)
}

func (c *dhtNodeCache) bootstrapAddrs(now time.Time, allowLoopback bool, limit int) []*net.UDPAddr {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loadLocked(now, allowLoopback)
	out := make([]*net.UDPAddr, 0, min(limit, len(c.nodes)))
	for _, n := range c.nodes {
		if len(out) >= limit {
			break
		}
		ap, err := netip.ParseAddrPort(n.Addr)
		if err != nil {
			continue
		}
		out = append(out, udpAddrFromAddrPort(ap))
	}
	return out
}

func (c *dhtNodeCache) record(addrs []*net.UDPAddr, now time.Time, allowLoopback bool) {
	if c == nil || len(addrs) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loadLocked(now, allowLoopback)
	merged := make([]dhtCachedNode, 0, len(addrs)+len(c.nodes))
	for _, addr := range addrs {
		if addr == nil {
			continue
		}
		merged = append(merged, dhtCachedNode{Addr: addr.String(), Seen: now.Unix()})
	}
	merged = append(merged, c.nodes...)
	c.nodes = sanitizeDHTCachedNodes(merged, now, allowLoopback)
	if !c.lastSave.IsZero() && now.Sub(c.lastSave) < dhtNodeCacheSaveThrottle {
		return
	}
	c.saveLocked(now)
}

func (c *dhtNodeCache) saveLocked(now time.Time) {
	if c.path == nil || len(c.nodes) == 0 {
		return
	}
	path, err := c.path()
	if err != nil || path == "" {
		return
	}
	c.lastSave = now
	if err := writeJSON(path, dhtNodeCacheData{Version: dhtNodeCacheVersion, Nodes: c.nodes}); err != nil {
		networkDiagnostic("DHT node cache save failed path=%s err=%v", path, err)
	}
}
