package game

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strings"
	"time"
)

const (
	onlineSessionOpen = iota
	onlineSessionInviteOnly
)

// Network reach and access policy are intentionally independent. A session can
// therefore be LAN+OPEN, LAN+INVITE, INTERNET+OPEN, or INTERNET+INVITE.
const (
	onlineSessionScopeLAN = iota
	onlineSessionScopeInternet
)

const shortOpenCodePrefix = "GM-"

var inviteCodeEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

func decentralizedOpenCode(sessionKey string) string {
	sessionKey = strings.TrimSpace(sessionKey)
	if sessionKey == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("GunMayhem-RE-open-code-16|" + sessionKey))
	return inviteCodeEncoding.EncodeToString(sum[:])[:6]
}

func decentralizedOpenCodeDHTHash(code string) [20]byte {
	code = strings.ToUpper(strings.TrimSpace(code))
	code = strings.TrimPrefix(code, shortOpenCodePrefix)
	return sha1.Sum([]byte("GunMayhem-RE-open-code-dht-16|" + code))
}

func decentralizedCodeSessionKey(code string) string {
	code = strings.ToUpper(strings.TrimSpace(code))
	code = strings.TrimPrefix(code, shortOpenCodePrefix)
	sum := sha256.Sum256([]byte("GunMayhem-RE-short-code-auth-16|" + code))
	return inviteCodeEncoding.EncodeToString(sum[:16])
}

func validDecentralizedOpenCode(code string) bool {
	code = strings.ToUpper(strings.TrimSpace(code))
	if len(code) != 6 {
		return false
	}
	for _, r := range code {
		if !(r >= 'A' && r <= 'Z') && !(r >= '2' && r <= '7') {
			return false
		}
	}
	return true
}

type inviteCandidate struct {
	Addr netip.Addr
	Port uint16
}

func decodeShortOpenCode(code string) (string, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	code = strings.ReplaceAll(code, " ", "")
	if !strings.HasPrefix(code, shortOpenCodePrefix) {
		return "", errors.New(netMsgEN("net.msg.err.not_short_code"))
	}
	encoded := strings.TrimPrefix(code, shortOpenCodePrefix)
	if len(encoded) != 10 {
		return "", errors.New(netMsgEN("net.msg.err.invalid_short_code"))
	}
	raw, err := inviteCodeEncoding.DecodeString(encoded)
	if err != nil || len(raw) != 6 {
		return "", errors.New(netMsgEN("net.msg.err.invalid_short_code"))
	}
	port := binary.BigEndian.Uint16(raw[4:])
	if port == 0 {
		return "", errors.New(netMsgEN("net.msg.err.invalid_short_port"))
	}
	addr := netip.AddrFrom4([4]byte{raw[0], raw[1], raw[2], raw[3]})
	return net.JoinHostPort(addr.String(), fmt.Sprint(port)), nil
}

func newOnlineSessionKey() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return inviteCodeEncoding.EncodeToString(raw[:]), nil
}

func newOnlineAuthChallenge() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return inviteCodeEncoding.EncodeToString(raw[:]), nil
}

func onlineSessionProof(sessionKey, challenge string) (string, error) {
	key, err := decodeOnlineSessionKey(sessionKey)
	if err != nil {
		return "", err
	}
	challenge = strings.TrimSpace(challenge)
	if challenge == "" || len(challenge) > 64 {
		return "", errors.New("invalid authentication challenge")
	}
	mac := hmac.New(sha256.New, key[:])
	_, _ = mac.Write([]byte(challenge))
	sum := mac.Sum(nil)
	return inviteCodeEncoding.EncodeToString(sum[:16]), nil
}

func onlineSessionProofEqual(sessionKey, challenge, proof string) bool {
	expected, err := onlineSessionProof(sessionKey, challenge)
	if err != nil || proof == "" || len(expected) != len(proof) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(proof)) == 1
}

// normalizeTypedSessionKey repairs look-alike characters in a hand-copied
// session key. The base32 alphabet has no 0, 1 or 8, so those can only be
// misread O, I and B (field log 2026-11-24: the guest typed
// "...LKZT5046..." for the host's "...LKZT5O46..." and every join failed
// with "invalid Cloudflare invite session key").
func normalizeTypedSessionKey(key string) string {
	return strings.NewReplacer("0", "O", "1", "I", "8", "B").Replace(strings.ToUpper(strings.TrimSpace(key)))
}

func decodeOnlineSessionKey(key string) ([16]byte, error) {
	var raw [16]byte
	decoded, err := inviteCodeEncoding.DecodeString(strings.ToUpper(strings.TrimSpace(key)))
	if err != nil || len(decoded) != len(raw) {
		return raw, errors.New(netMsgEN("net.msg.err.invalid_session_key"))
	}
	copy(raw[:], decoded)
	return raw, nil
}

func localInviteCandidates(port int) []inviteCandidate {
	if port <= 0 || port > 65535 {
		return nil
	}
	var out []inviteCandidate
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, rawAddr := range addrs {
			var ip net.IP
			switch v := rawAddr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			addr, ok := netip.AddrFromSlice(ip)
			if !ok {
				continue
			}
			addr = addr.Unmap()
			if addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsUnspecified() || addr.IsMulticast() {
				continue
			}
			if !addr.IsPrivate() && !isInternetRoutableAddr(addr) {
				continue
			}
			out = append(out, inviteCandidate{Addr: addr, Port: uint16(port)})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return inviteCandidateScore(out[i].Addr) < inviteCandidateScore(out[j].Addr)
	})
	return uniqueInviteCandidates(out, 8)
}

func isInternetRoutableAddr(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() || !addr.IsGlobalUnicast() || addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() {
		return false
	}
	if addr.Is4() {
		// RFC 6598 shared address space is CGNAT, not directly reachable from
		// arbitrary Internet clients even though Go classifies it as global unicast.
		if netip.MustParsePrefix("100.64.0.0/10").Contains(addr) {
			return false
		}
	}
	return true
}

func inviteCandidateScore(addr netip.Addr) int {
	switch {
	case addr.Is4() && addr.IsPrivate():
		return 0
	case addr.Is6() && addr.IsPrivate():
		return 1
	case addr.Is6() && isInternetRoutableAddr(addr):
		return 2
	case addr.Is4() && isInternetRoutableAddr(addr):
		return 3
	default:
		return 9
	}
}

func uniqueInviteCandidates(in []inviteCandidate, maxCount int) []inviteCandidate {
	seen := make(map[string]bool)
	out := make([]inviteCandidate, 0, min(len(in), maxCount))
	for _, c := range in {
		if !c.Addr.IsValid() || c.Port == 0 {
			continue
		}
		key := net.JoinHostPort(c.Addr.String(), fmt.Sprint(c.Port))
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, c)
		if len(out) >= maxCount {
			break
		}
	}
	return out
}

func (g *Game) currentHostShortOpenCode() (string, bool) {
	// Invite-only Internet sessions encode the temporary trycloudflare hostname
	// and the session secret directly in the invite code. No central lookup and
	// no DHT record is required. LAN invite sessions keep the compact GM-XXXXXX
	// rendezvous code used by local discovery.
	if g == nil || g.netplay == nil || g.netplay.mode != netplayHost || g.onlineSessionVisibility != onlineSessionInviteOnly {
		return "", false
	}
	if g.onlineSessionScope == onlineSessionScopeInternet && g.cloudflareTunnel != nil {
		ready, _, wsURL, _ := g.cloudflareTunnel.Status()
		if !ready || wsURL == "" {
			return "", false
		}
		code, err := encodeCloudflareInviteCode(wsURL, g.onlineSessionKey)
		return code, err == nil
	}
	shortCode := strings.TrimSpace(g.netplay.shortJoinCode)
	if shortCode == "" {
		shortCode = decentralizedOpenCode(g.onlineSessionKey)
	}
	if !validDecentralizedOpenCode(shortCode) {
		return "", false
	}
	if g.onlineSessionScope == onlineSessionScopeInternet {
		if g.p2pHost == nil {
			return "", false
		}
		if _, ready, _ := g.p2pHost.Status(); !ready {
			return "", false
		}
	}
	return shortOpenCodePrefix + shortCode, true
}

func (g *Game) currentHostDisplayJoinCode() (string, bool) {
	if code, ok := g.currentHostShortOpenCode(); ok {
		return code, true
	}
	return g.currentHostOpenListingFallbackCode()
}

// currentHostOpenListingFailed: an OPEN Internet session whose tunnel works
// but whose DHT publication failed (the network or VPN blocks P2P UDP). The
// session is not in anyone's browser, but an invite still works because it
// goes over HTTPS/WSS through the tunnel.
func (g *Game) currentHostOpenListingFailed() bool {
	if g == nil || g.netplay == nil || g.netplay.mode != netplayHost ||
		g.onlineSessionScope != onlineSessionScopeInternet || g.onlineSessionVisibility != onlineSessionOpen ||
		g.cloudflareTunnel == nil || g.p2pHost == nil {
		return false
	}
	if ready, _, wsURL, err := g.cloudflareTunnel.Status(); !ready || wsURL == "" || err != nil {
		return false
	}
	if g.publicListListed() {
		return false // listed over MQTT/HTTPS even though the DHT failed
	}
	_, published, dhtErr := g.p2pHost.Status()
	return !published && dhtErr != nil
}

// currentHostOpenListingFallbackCode is the GMT1 direct link for an OPEN
// Internet session once its tunnel is ready - whether or not the DHT listing
// worked. The browser only works when BOTH sides can use UDP: a guest on a
// mobile hotspot or a VPN that drops UDP never sees a listed host (field log
// 2026-11-24: host listed fine, the guest's DHT got "none of 16 bootstrap
// nodes answered"), so the host must always be able to hand out the link.
// OPEN hosts accept any client, so the session key in the code only satisfies
// the client side of the handshake.
func (g *Game) currentHostOpenListingFallbackCode() (string, bool) {
	if g == nil || g.netplay == nil || g.netplay.mode != netplayHost ||
		g.onlineSessionScope != onlineSessionScopeInternet || g.onlineSessionVisibility != onlineSessionOpen ||
		g.cloudflareTunnel == nil {
		return "", false
	}
	ready, _, wsURL, err := g.cloudflareTunnel.Status()
	if !ready || wsURL == "" || err != nil {
		return "", false
	}
	code, err := encodeCloudflareInviteCode(wsURL, g.onlineSessionKey)
	return code, err == nil
}

// currentHostDisplayJoinCodeLabel is the host's join code / session status
// line in the active language ("INVITE CODE: GM-ABC234").
func (g *Game) currentHostDisplayJoinCodeLabel() string {
	status, invite := g.currentHostJoinCodeStatus()
	if invite {
		return trf("invite.label", "status", status)
	}
	return status
}

// currentHostJoinCodeStatus is the same line without the "INVITE CODE: "
// prefix (in the active language); invite reports whether the full label
// carries that prefix.
func (g *Game) currentHostJoinCodeStatus() (status string, invite bool) {
	if g == nil || g.netplay == nil || g.netplay.mode != netplayHost {
		return tr("invite.offline"), false
	}
	if g.onlineSessionVisibility == onlineSessionInviteOnly {
		if code, ready := g.currentHostDisplayJoinCode(); ready && code != "" {
			return code, true
		}
		if g.onlineSessionScope == onlineSessionScopeInternet {
			if g.cloudflareTunnel == nil {
				return tr("invite.starting_tunnel"), true
			}
			ready, _, _, err := g.cloudflareTunnel.Status()
			switch {
			case ready:
				return tr("invite.preparing"), true
			case err != nil:
				return trf("invite.tunnel_error", "reason", strings.ToUpper(err.Error())), true
			default:
				return trNetMessage(g.cloudflareTunnel.StartupStatusText()), true
			}
		}
		return tr("invite.preparing_lan"), true
	}

	if g.onlineSessionScope == onlineSessionScopeInternet {
		return g.currentHostInternetReachability().openSessionLabel(), false
	}
	return tr("invite.open_lan"), false
}

func (g *Game) StartNetClientShortOpenCode(code string) error {
	normalized := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), " ", ""))
	encoded := strings.TrimPrefix(normalized, shortOpenCodePrefix)
	if len(encoded) == 6 {
		// Six-character GM- codes are INVITE ONLY rendezvous codes. Public OPEN
		// sessions are discovered in the server browser and are never resolved
		// by code.
		if !validDecentralizedOpenCode(encoded) {
			return errors.New(netMsgEN("net.msg.err.invalid_invite_code"))
		}
		authKey := decentralizedCodeSessionKey(encoded)
		lanServers, lanErr := discoverLANServersByCode(encoded, 900*time.Millisecond)
		networkDiagnostic("JOIN CODE LAN lookup code=%s candidates=%v err=%v", encoded, serverAddressesForDiagnostic(lanServers), lanErr)
		var failures []string
		for _, server := range lanServers {
			if err := g.startNetClientCodeServer(server, authKey); err == nil {
				return nil
			} else {
				failures = append(failures, "LAN "+server.Address+": "+err.Error())
			}
		}
		peers, dhtErr := discoverDHTPeerAddresses(decentralizedOpenCodeDHTHash(encoded), 12*time.Second)
		servers := dhtPeerServerCandidates(peers, "JOIN CODE "+encoded, "JOIN CODE")
		networkDiagnostic("JOIN CODE lookup code=%s candidates=%v err=%v", encoded, serverAddressesForDiagnostic(servers), dhtErr)
		for _, server := range servers {
			if err := g.startNetClientCodeServer(server, authKey); err == nil {
				return nil
			} else {
				failures = append(failures, server.Address+": "+err.Error())
			}
		}
		if len(failures) > 0 {
			return errors.New(netMsgEN("net.msg.err.code_connect_failed", "reason", strings.Join(failures, "; ")))
		}
		if dhtErr != nil {
			return netMsgErrorf(dhtErr, "net.msg.err.code_not_in_dht")
		}
		return errors.New(netMsgEN("net.msg.err.code_offline"))
	}
	address, err := decodeShortOpenCode(code)
	if err != nil {
		return err
	}
	host, _, splitErr := net.SplitHostPort(address)
	if splitErr == nil {
		if addr, parseErr := netip.ParseAddr(host); parseErr == nil && isInternetRoutableAddr(addr) {
			return g.StartNetClientServer(multiplayerServerInfo{
				Name: "JOIN CODE", Address: address, Transport: "quic", Sources: "JOIN CODE",
				Players: -1, MaxPlayers: maxOnlinePlayers, Protocol: netplayProtocolVersion,
			})
		}
	}
	return g.StartNetClient(address)
}

func (g *Game) startNetClientCodeServer(server multiplayerServerInfo, sessionKey string) error {
	if g == nil {
		return errors.New("nil game")
	}
	_ = g.CloseNetplay()
	if strings.EqualFold(strings.TrimSpace(server.Transport), "quic") {
		conn, err := dialP2PQUIC(server.Address, sessionKey, p2pDialTimeout)
		if err != nil {
			return err
		}
		s, err := newClientNetplayFromConnWithKey(conn, "P2P CODE "+server.Address, sessionKey)
		if err != nil {
			_ = conn.Close()
			return err
		}
		if err := waitForClientHandshake(s, 4*time.Second); err != nil {
			_ = s.Close()
			return err
		}
		g.netplay = s
		return nil
	}

	var directErr error
	if strings.TrimSpace(server.Address) != "" {
		timeout := 3 * time.Second
		if s, err := newClientNetplayWithKey(server.Address, sessionKey, timeout); err == nil {
			if err := waitForClientHandshake(s, 4*time.Second); err == nil {
				g.netplay = s
				return nil
			} else {
				directErr = err
				_ = s.Close()
			}
		} else {
			directErr = err
		}
	}

	if directErr != nil {
		return directErr
	}
	return errors.New(netMsgEN("net.msg.err.no_route"))
}
