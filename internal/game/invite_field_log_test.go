package game

import (
	"context"
	"net"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/hajimehoshi/ebiten/v2"
	"golang.org/x/net/websocket"
)

// Regressions from the 2026-11-24 field logs: a guest on a mobile hotspot
// could not see the host in the browser (its DHT got no UDP answers) and every
// hand-copied GMT1 code failed with "invalid Cloudflare invite session key"
// because the key was typed with 0 instead of O.

const fieldLogTypedKey = "QUIETRIVER02345ABCDEFGH1JK" // typed: 0 for O, 1 for I
const fieldLogRealKey = "QUIETRIVERO2345ABCDEFGHIJK"

func TestInviteCodeToleratesLookAlikeDigitsInSessionKey(t *testing.T) {
	if _, err := decodeOnlineSessionKey(fieldLogRealKey); err != nil {
		t.Fatalf("fixture key invalid: %v", err)
	}
	// Same shape as the field log: GMT1-FARM-AUSTIN-IDEAS-BIZRATE.LKZT5046...
	wsURL, key, err := decodeCloudflareInviteCode("GMT1-FARM-AUSTIN-IDEAS-BIZRATE." + fieldLogTypedKey)
	if err != nil {
		t.Fatalf("typed code rejected: %v", err)
	}
	if wsURL != "wss://farm-austin-ideas-bizrate.trycloudflare.com/gm/netplay" || key != fieldLogRealKey {
		t.Fatalf("decoded %q / %q", wsURL, key)
	}
	// Lower case and spaces, as typed from a phone screen.
	if _, key, err = decodeCloudflareInviteCode("gmt1-farm-austin-ideas-bizrate. " + strings.ToLower(fieldLogTypedKey)); err != nil || key != fieldLogRealKey {
		t.Fatalf("lower-case code: key=%q err=%v", key, err)
	}
}

func TestInviteCodeMistypedKeyExplainsTheProblem(t *testing.T) {
	_, _, err := decodeCloudflareInviteCode("GMT1-FARM-AUSTIN-IDEAS-BIZRATE.QUIETRIVER")
	if err == nil || !strings.Contains(err.Error(), "must have 26") || !strings.Contains(err.Error(), "CTRL+V") {
		t.Fatalf("short key err=%v", err)
	}
	_, _, err = decodeCloudflareInviteCode("GMT1-FARM-AUSTIN-IDEAS-BIZRATE.QUIETRIVER9345ABCDEFGHIJKL")
	if err == nil || !strings.Contains(err.Error(), "A-Z and digits 2-7") {
		t.Fatalf("bad character err=%v", err)
	}
}

// The typed code must actually authenticate against an INVITE host whose key
// contains the real letters.
func TestTypedInviteCodeJoinsInviteHost(t *testing.T) {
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

	prevDial := cloudflareWebSocketDial
	cloudflareWebSocketDial = func(ctx context.Context, config *websocket.Config) (*websocket.Conn, error) {
		local, _ := url.Parse(strings.Replace(gateway.URL, "http://", "ws://", 1) + config.Location.Path)
		cfg := *config
		cfg.Location = local
		return cfg.DialContext(ctx)
	}
	defer func() { cloudflareWebSocketDial = prevDial }()

	guest := New()
	defer guest.CloseNetplay()
	if err := guest.startNetClientFromInput("GMT1-FARM-AUSTIN-IDEAS-BIZRATE." + fieldLogTypedKey); err != nil {
		t.Fatalf("typed invite join failed: %v", err)
	}
	if guest.netplay == nil || guest.netplay.assignedPlayer() < 2 {
		t.Fatal("guest has no player slot")
	}
}

func TestCloudflareJoinExplainsUnknownTunnelHost(t *testing.T) {
	prevDial := cloudflareWebSocketDial
	cloudflareWebSocketDial = func(ctx context.Context, config *websocket.Config) (*websocket.Conn, error) {
		return nil, &websocket.DialError{Config: config, Err: &net.OpError{Op: "dial", Net: "tcp",
			Err: &net.DNSError{Err: "no such host", Name: config.Location.Hostname(), IsNotFound: true}}}
	}
	defer func() { cloudflareWebSocketDial = prevDial }()

	_, err := newClientNetplayCloudflare("wss://gone-tunnel.trycloudflare.com/gm/netplay", fieldLogRealKey, 0)
	if err == nil || !strings.Contains(err.Error(), "gone-tunnel.trycloudflare.com does not exist") || !strings.Contains(err.Error(), "new code") {
		t.Fatalf("err=%v", err)
	}
}

// An OPEN Internet host that IS listed must still offer its direct link: a
// guest whose network drops UDP never sees it in the browser.
func TestOpenInternetHostOffersDirectLinkEvenWhenListed(t *testing.T) {
	g := newOnlineHostLobby(t, onlineSessionOpen)
	g.onlineSessionTab = true
	g.onlineSessionScope = onlineSessionScopeInternet
	tun := &cloudflareQuickTunnel{wsURL: "wss://farm-austin-ideas-bizrate.trycloudflare.com/gm/netplay"}
	tun.publicReady.Store(true)
	tun.running.Store(true)
	g.cloudflareTunnel = tun
	g.p2pHost = &p2pQUICHost{}
	g.p2pHost.setStatus("198.51.100.4:7777", true, nil)
	defer func() { g.cloudflareTunnel, g.p2pHost, g.onlineSessionScope = nil, nil, onlineSessionScopeLAN }()

	if g.currentHostOpenListingFailed() {
		t.Fatal("listed session reported as failed")
	}
	if s := g.onlineHostSteps()[1]; s.title != "LISTED IN THE SERVER BROWSER" {
		t.Fatalf("step=%+v", s)
	}
	code, ready := g.currentHostDisplayJoinCode()
	if !ready || !strings.HasPrefix(code, cloudflareInviteCodePrefix) {
		t.Fatalf("direct link code=%q ready=%v", code, ready)
	}
	if wsURL, _, err := decodeCloudflareInviteCode(code); err != nil || !strings.Contains(wsURL, "farm-austin-ideas-bizrate") {
		t.Fatalf("direct link does not point at the tunnel: %v %v", wsURL, err)
	}
	k := onlineLobbyKit(g)
	k.run(uiInput{X: -10, Y: -10})
	if it, _ := g.customUI.item("on.copybig"); it.disabled {
		t.Fatal("COPY LINK disabled for a listed OPEN Internet session")
	}
	g.drawCustomGameMenu(ebiten.NewImage(ScreenWidth, ScreenHeight))

	// No tunnel yet: nothing to copy.
	tun.publicReady.Store(false)
	if code, ready := g.currentHostDisplayJoinCode(); ready || code != "" {
		t.Fatalf("code before the tunnel is ready: %q", code)
	}
}
