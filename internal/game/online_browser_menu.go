package game

import (
	"fmt"
	"image/color"
	"sort"
	"strings"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/inpututil"
)

// Online screens, rebuilt with the Mayhem UI kit (phase 5): the server
// browser, the host setup ("HOST A SESSION" / SESSION SETTINGS) and, in
// online_lobby_menu.go, the lobby shared by host and guests.
//
// The screens only draw and route input. Every action calls the existing
// online functions with their existing codes (activateCustomNetworkHit,
// activateCustomHostSetupHit, activateCustomV2Hit, activateOnlineLobbyHit,
// joinFromCustomSession, pasteIntoMultiplayerAddress, copyHostInviteCode...),
// so netcode, protocol, tunnel and validation behaviour is unchanged.

const (
	onlineScreenBrowser = iota
	onlineScreenHostSetup
	onlineScreenLobby
)

var (
	onlineBrowserRefreshRect  = Rect{X: 760, Y: 30, W: 120, H: 40}
	onlineBrowserListPanel    = Rect{X: uiMargin, Y: uiContentTop, W: 452, H: 288}
	onlineBrowserPreviewPanel = Rect{X: 484, Y: uiContentTop, W: 396, H: 288}
	onlineBrowserJoinPanel    = Rect{X: uiMargin, Y: 392, W: 860, H: 124}
	onlineBrowserAddressRect  = Rect{X: 34, Y: 436, W: 520, H: 36}
	onlineBrowserPasteRect    = Rect{X: 564, Y: 436, W: 120, H: 36}
	onlineBrowserJoinRect     = Rect{X: 694, Y: 436, W: 172, H: 36}
	onlineBrowserRetryRect    = Rect{X: 756, Y: 478, W: 110, H: 32}
	onlineBrowserLocalRect    = Rect{X: 232, Y: uiActionTop, W: 190, H: uiButtonH}

	onlineHostPanel      = Rect{X: uiMargin, Y: uiContentTop, W: 568, H: uiContentBottom - uiContentTop}
	onlineHostInfoRect   = Rect{X: 604, Y: uiContentTop, W: 276, H: uiContentBottom - uiContentTop}
	onlineHostNameRect   = Rect{X: 34, Y: 132, W: 540, H: 38}
	onlineHostReachRect  = [2]Rect{{X: 34, Y: 214, W: 265, H: 88}, {X: 309, Y: 214, W: 265, H: 88}}
	onlineHostAccessRect = [2]Rect{{X: 34, Y: 340, W: 265, H: 88}, {X: 309, Y: 340, W: 265, H: 88}}
	onlineHostCancelRect = Rect{X: 232, Y: uiActionTop, W: 190, H: uiButtonH}
)

const onlineBrowserRowH = 34.0

func onlineBrowserVisibleRows() int {
	return int((onlineBrowserListPanel.H - 62) / onlineBrowserRowH)
}

func onlineBrowserRowRect(row int) Rect {
	p := onlineBrowserListPanel
	return Rect{X: p.X + 10, Y: p.Y + 56 + float64(row)*onlineBrowserRowH, W: p.W - 20, H: onlineBrowserRowH - 4}
}

func onlineBrowserRowID(index int) string { return fmt.Sprintf("ob.srv.%d", index) }

// ---------------------------------------------------------------------------
// Routing

func (g *Game) onlineScreenKind() int {
	if g.customNetworkOpen {
		if g.customHostSetupOpen {
			return onlineScreenHostSetup
		}
		return onlineScreenBrowser
	}
	return onlineScreenLobby
}

// onlineEnterScreen resets the kit state whenever the online sub-screen
// changes, so focus / hover never leak from one screen into the next.
func (g *Game) onlineEnterScreen(kind int) {
	if g.onlineUIScreen == kind+1 {
		return
	}
	g.onlineUIScreen = kind + 1
	g.onlineUI.reset()
	g.onlineLeaveConfirm = false
	g.onlineLastMessage = ""
	if kind == onlineScreenLobby {
		g.customUI.reset()
		g.customLoadoutSlot = 0
	}
}

// updateOnlineCustomGame is the host / offline side (updateMenu). Guests run
// the lobby from updateNetClient -> updateOnlineClientCustomGame.
func (g *Game) updateOnlineCustomGame() {
	kind := g.onlineScreenKind()
	if kind == onlineScreenLobby && g.netplay == nil {
		// No session behind the lobby (it can only be left over from an old
		// flow): the server browser is the online entry point.
		g.returnToOnlineServerBrowser()
		kind = g.onlineScreenKind()
	}
	g.onlineEnterScreen(kind)
	switch kind {
	case onlineScreenBrowser:
		g.updateOnlineBrowser()
	case onlineScreenHostSetup:
		g.updateOnlineHostSetup()
	default:
		g.updateOnlineLobby()
	}
}

func (g *Game) drawOnlineCustomGame(screen *ebiten.Image) {
	in := uiInput{X: g.uiLastCursorX, Y: g.uiLastCursorY}
	switch g.onlineScreenKind() {
	case onlineScreenBrowser:
		ctx := g.onlineUI.begin(uiPassDraw, screen, in)
		g.buildOnlineBrowser(ctx)
		ctx.end()
	case onlineScreenHostSetup:
		ctx := g.onlineUI.begin(uiPassDraw, screen, in)
		g.buildOnlineHostSetup(ctx)
		ctx.end()
	default:
		ctx := g.customUI.begin(uiPassDraw, screen, in)
		g.buildOnlineLobby(ctx)
		ctx.end()
	}
}

// onlineMessageKind classifies a status / error line for its colour.
func onlineMessageKind(msg string) uiToastKind {
	upper := strings.ToUpper(msg)
	for _, bad := range []string{"ERROR", "FAILED", "DISCONNECTED", "MISMATCH", "FULL", "CANNOT", "UNABLE", "TIMEOUT", "REFUSED"} {
		if strings.Contains(upper, bad) {
			return uiToastError
		}
	}
	for _, good := range []string{"COPIED", "PASTED", "CONNECTED", "HOSTING", "JOINED"} {
		if strings.Contains(upper, good) {
			return uiToastOK
		}
	}
	if strings.Contains(upper, "UNAVAILABLE") {
		return uiToastWarning
	}
	return uiToastInfo
}

func uiToastAccent(kind uiToastKind) color.NRGBA {
	switch kind {
	case uiToastOK:
		return uiOK
	case uiToastWarning:
		return uiOrange
	case uiToastError:
		return uiDanger
	}
	return uiNetBlue
}

// drawOnlineStatusStrip draws a status / error message with a coloured
// accent, wrapped to at most maxLines lines.
func drawOnlineStatusStrip(dst *ebiten.Image, r Rect, msg string, maxLines int) {
	if dst == nil || strings.TrimSpace(msg) == "" {
		return
	}
	uiFillRound(dst, r, 4, uiInk900)
	uiFillRect(dst, Rect{X: r.X, Y: r.Y + 4, W: 4, H: r.H - 8}, uiToastAccent(onlineMessageKind(msg)))
	msg = trNetMessage(msg) // classified in English, shown in the active language
	lineH := 15.0
	lines := len(wrapTextToWidth(msg, r.W-24, func(v string) float64 { return uiMeasure(false, uiSizeHint, v) }))
	if lines > maxLines {
		lines = maxLines
	}
	first := r.Y + r.H/2 - float64(lines-1)*lineH/2
	uiParagraph(dst, msg, false, uiSizeHint, uiTextLight, r.X+14, first, r.W-24, lineH, maxLines)
}

// ---------------------------------------------------------------------------
// Server browser

func (g *Game) updateOnlineBrowser() {
	g.pollMultiplayerServerBrowser()
	// Typing and Ctrl+V / Shift+Insert paste into the join field.
	g.updateMultiplayerAddressInput()
	in := g.readUIInput(&g.onlineUI)
	if g.multiplayerFocus {
		// The field owns the keyboard: ENTER joins, ESC only leaves the field.
		enter, esc := in.Enter, in.Esc
		in = in.pointerOnly()
		g.runOnlineBrowserUpdate(in)
		switch {
		case enter && !inpututil.IsKeyJustPressed(ebiten.KeySpace):
			g.activateCustomNetworkHit(menuHitCustomNetworkJoin)
		case esc:
			g.multiplayerFocus = false
		}
		return
	}
	g.runOnlineBrowserUpdate(in)
}

// runOnlineBrowserUpdate is one update pass for a frame of input (tests drive it).
func (g *Game) runOnlineBrowserUpdate(in uiInput) {
	ctx := g.onlineUI.begin(uiPassUpdate, nil, in)
	g.buildOnlineBrowser(ctx)
	ctx.end()
	g.onlineBrowserLastFocus = g.onlineUI.focus
}

func (g *Game) onlineBrowserStatusText() string {
	switch {
	case len(g.multiplayerServers) > 0:
		return trn("ob.status.found", len(g.multiplayerServers))
	case g.onlineBrowserInternetUnavailable():
		return tr("ob.status.no_lan")
	case g.multiplayerDiscoveryDone && g.multiplayerDiscoveryCh == nil:
		return tr("ob.status.no_open")
	}
	return tr("ob.status.searching")
}

// onlineBrowserInternetUnavailable: the last finished search could not reach
// the public DHT list (blocked UDP, VPN). LAN and invite codes still work.
func (g *Game) onlineBrowserInternetUnavailable() bool {
	return g.multiplayerInternetUnavailable && g.multiplayerDiscoveryDone && g.multiplayerDiscoveryCh == nil
}

// onlineGoLocal is the old LOCAL toggle of the network page: close any
// session and show the local Custom Game.
func (g *Game) onlineGoLocal() {
	_ = g.CloseNetplay()
	g.customOnlineMode = false
	g.customNetworkOpen = false
	g.customHostSetupOpen = false
	g.onlineMatchSetup = false
	g.multiplayerFocus = false
	g.multiplayerMessage = netMsgEN("net.msg.local_custom_game")
	g.customUI.reset()
	g.onlineUIScreen = 0
}

func (g *Game) buildOnlineBrowser(ctx *uiCtx) {
	ctx.Page(0.94)
	title := tr("ob.title")
	ctx.Header(title, tr("ob.breadcrumb"))
	ctx.Badge(Rect{X: uiMargin + uiMeasure(true, uiSizeTitle, title) + 14, Y: 31, W: 44, H: 22}, tr("ob.badge.net"), uiNetBlue)
	ctx.Label(g.onlineBrowserStatusText(), true, uiSizeBody, uiTextMuted, onlineBrowserRefreshRect.X-16, 50, uiAlignRight)
	if ctx.Button("ob.refresh", onlineBrowserRefreshRect, tr("ob.refresh"), uiButtonOpts{Size: uiSizeBody,
		InfoTitle: tr("ob.refresh"), InfoBody: tr("ob.refresh.info")}) {
		g.activateCustomNetworkHit(menuHitCustomNetworkRefresh)
	}

	g.buildOnlineBrowserList(ctx)
	g.buildOnlineBrowserPreview(ctx)
	g.buildOnlineBrowserJoin(ctx)

	if ctx.Button("ob.back", uiActionBackRect(), tr("ob.main_menu"), uiButtonOpts{InfoTitle: tr("ob.main_menu")}) {
		g.activateCustomNetworkHit(menuHitCustomNetworkMainMenu)
		return
	}
	if ctx.Button("ob.local", onlineBrowserLocalRect, tr("ob.local"), uiButtonOpts{
		InfoTitle: tr("ob.local"), InfoBody: tr("ob.local.info")}) {
		g.onlineGoLocal()
		return
	}
	if ctx.Button("ob.host", uiActionPrimaryRect(220), tr("ob.host"), uiButtonOpts{Kind: uiButtonPrimary,
		InfoTitle: tr("ob.host"), InfoBody: tr("ob.host.info")}) {
		g.activateCustomNetworkHit(menuHitCustomNetworkCreateSetup)
		return
	}
	ctx.KeyHintBar([]uiKeyHint{{"ESC", tr("ob.hint.main_menu")}, {"UP/DOWN", tr("ob.hint.move")}, {"ENTER", tr("ob.hint.select_join")}, {"CTRL+V", tr("ob.hint.paste")}})
	ctx.Toasts()

	if g.pendingNetJoin != nil {
		g.buildOnlineConnectingModal(ctx)
		return
	}
	if ctx.Back() {
		g.activateCustomNetworkHit(menuHitCustomNetworkMainMenu)
	}
}

func (g *Game) clampOnlineBrowserScroll() {
	maxScroll := len(g.multiplayerServers) - onlineBrowserVisibleRows()
	if maxScroll < 0 {
		maxScroll = 0
	}
	if g.multiplayerServerScroll > maxScroll {
		g.multiplayerServerScroll = maxScroll
	}
	if g.multiplayerServerScroll < 0 {
		g.multiplayerServerScroll = 0
	}
}

func onlineServerPlayers(s multiplayerServerInfo) string {
	if s.Players < 0 {
		return fmt.Sprintf("?/%d", s.MaxPlayers)
	}
	return fmt.Sprintf("%d/%d", s.Players, s.MaxPlayers)
}

func onlineServerSource(s multiplayerServerInfo) string {
	if s.NeedsUpdate {
		return "UPDATE"
	}
	source := strings.ToUpper(strings.TrimSpace(s.Sources))
	if source == "" {
		source = "NETWORK"
	}
	// Fixed order (LAN, DHT, MQTT, HTTPS), written compactly to fit the row
	// badge: "DHT+HTTPS" whichever list answered first. MQTT and HTTPS are
	// both Internet-service lists; when both carry a session only "MQTT" is
	// shown, so the badge never needs three names.
	parts := strings.Split(source, " + ")
	hasMQTT := false
	for _, p := range parts {
		if strings.TrimSpace(p) == "MQTT" {
			hasMQTT = true
		}
	}
	if hasMQTT {
		kept := parts[:0]
		for _, p := range parts {
			if strings.TrimSpace(p) != "HTTPS" {
				kept = append(kept, p)
			}
		}
		parts = kept
	}
	rank := func(s string) int {
		switch strings.TrimSpace(s) {
		case "LAN":
			return 0
		case "DHT", "GLOBAL":
			return 1
		case "MQTT":
			return 2
		case "HTTPS":
			return 3
		}
		return 4
	}
	sort.SliceStable(parts, func(i, j int) bool { return rank(parts[i]) < rank(parts[j]) })
	return strings.Join(parts, "+")
}

// onlineServerSourceLabel is onlineServerSource for display: the list names
// (LAN, DHT, MQTT, HTTPS) stay, the words are translated.
func onlineServerSourceLabel(s multiplayerServerInfo) string {
	switch source := onlineServerSource(s); source {
	case "UPDATE":
		return tr("ob.source.update")
	case "NETWORK":
		return tr("ob.source.network")
	default:
		return source
	}
}

func (g *Game) buildOnlineBrowserList(ctx *uiCtx) {
	p := onlineBrowserListPanel
	ctx.Panel(p, tr("ob.list.title"))
	ctx.Block("ob.list", p)
	g.clampOnlineBrowserScroll()
	visible := onlineBrowserVisibleRows()

	// Keyboard scrolling: Up / Down past the visible rows moves the window.
	// The kit has already moved focus for this frame, so decide from the row
	// that was focused before the key (onlineBrowserLastFocus).
	if ctx.pass == uiPassUpdate && ctx.live("ob.list") {
		was := g.onlineBrowserLastFocus
		if ctx.in.Up && was == onlineBrowserRowID(g.multiplayerServerScroll) && g.multiplayerServerScroll > 0 {
			g.multiplayerServerScroll--
			ctx.st.focus = onlineBrowserRowID(g.multiplayerServerScroll)
		}
		last := g.multiplayerServerScroll + visible - 1
		if ctx.in.DownKey && was == onlineBrowserRowID(last) && last+1 < len(g.multiplayerServers) {
			g.multiplayerServerScroll++
			ctx.st.focus = onlineBrowserRowID(last + 1)
		}
		hot := ctx.st.hot
		if ctx.in.Wheel != 0 && (hot == "ob.list" || strings.HasPrefix(hot, "ob.srv.")) {
			if ctx.in.Wheel > 0 {
				g.multiplayerServerScroll--
			} else {
				g.multiplayerServerScroll++
			}
			g.clampOnlineBrowserScroll()
		}
	}

	if len(g.multiplayerServers) == 0 {
		if ctx.drawing() {
			key := "ob.list.searching"
			switch {
			case g.onlineBrowserInternetUnavailable():
				key = "ob.list.no_lan"
			case g.multiplayerDiscoveryDone && g.multiplayerDiscoveryCh == nil:
				key = "ob.list.no_open"
			}
			title, body := tr(key), tr(key+".info")
			uiText(ctx.dst, title, true, uiSizeButton, uiTextLight, p.X+18, p.Y+92, uiAlignLeft)
			uiParagraph(ctx.dst, body, false, uiSizeBody, uiTextMuted, p.X+18, p.Y+122, p.W-36, 20, 3)
		}
		return
	}
	if ctx.drawing() {
		uiText(ctx.dst, tr("ob.col.name"), true, uiSizeHint, uiTextMuted, p.X+22, p.Y+46, uiAlignLeft)
		uiText(ctx.dst, tr("ob.col.source"), true, uiSizeHint, uiTextMuted, p.X+p.W-150, p.Y+46, uiAlignLeft)
		uiText(ctx.dst, tr("ob.col.players"), true, uiSizeHint, uiTextMuted, p.X+p.W-22, p.Y+46, uiAlignRight)
	}
	for row := 0; row < visible; row++ {
		index := g.multiplayerServerScroll + row
		if index >= len(g.multiplayerServers) {
			break
		}
		server := g.multiplayerServers[index]
		id := onlineBrowserRowID(index)
		selected := index == g.multiplayerSelectedServer
		sentences := []string{trf("ob.row.info", "name", server.Name, "source", onlineServerSourceLabel(server), "players", onlineServerPlayers(server))}
		if onlineServerIsZombie(server) {
			sentences = append(sentences, tr("ob.row.zombie"))
		}
		if onlineServerIsCampaign(server) {
			sentences = append(sentences, tr("ob.row.campaign"))
		}
		if server.Full() {
			sentences = append(sentences, tr("ob.row.full"))
		}
		if server.NeedsUpdate {
			sentences = append(sentences, tr("ob.row.update"))
		}
		sentences = append(sentences, tr("ob.row.enter_joins"))
		keyboardJoin := ctx.pass == uiPassUpdate && ctx.activate == id && selected
		if ctx.Row(id, onlineBrowserRowRect(row), uiRowOpts{Selected: selected, InfoTitle: server.Name, InfoBody: strings.Join(sentences, " "),
			Draw: func(dst *ebiten.Image, r Rect, fg color.NRGBA, alpha float64) {
				name := server.Name
				nameClr := fg
				if server.Full() && !selected {
					nameClr = uiTextMuted
				}
				nameW := r.W - 160
				if onlineServerIsZombie(server) {
					// Zombie co-op sessions carry a badge with a zombie head.
					nameW = r.W - 252
					drawZombieSessionBadge(dst, Rect{X: r.X + r.W - 228, Y: r.Y + 6, W: 82, H: r.H - 12}, alpha)
				}
				if onlineServerIsCampaign(server) {
					// Campaign co-op sessions carry an orange CAMPAIGN badge.
					nameW = r.W - 252
					drawCampaignSessionBadge(dst, Rect{X: r.X + r.W - 228, Y: r.Y + 6, W: 82, H: r.H - 12}, alpha)
				}
				uiTextIn(dst, name, true, uiSizeBody, uiWithAlpha(nameClr, alpha), Rect{X: r.X, Y: r.Y, W: nameW, H: r.H}, uiAlignLeft, 12)
				badge := Rect{X: r.X + r.W - 140, Y: r.Y + 6, W: 70, H: r.H - 12}
				badgeFill := uiInk900
				if strings.Contains(onlineServerSource(server), "LAN") {
					badgeFill = uiNetBlue
				}
				if server.NeedsUpdate {
					badgeFill = campaignTagColor
				}
				uiFillRound(dst, badge, 3, uiWithAlpha(badgeFill, alpha))
				uiTextIn(dst, onlineServerSourceLabel(server), true, uiSizeHint, uiWithAlpha(uiTextLight, alpha), badge, uiAlignCenter, 4)
				players := onlineServerPlayers(server)
				if server.Full() {
					players = tr("ob.full")
				}
				uiText(dst, players, true, uiSizeBody, uiWithAlpha(fg, alpha), r.X+r.W-12, r.Y+r.H/2, uiAlignRight)
			}}) {
			if keyboardJoin {
				g.activateCustomNetworkHit(menuHitCustomNetworkJoinSelected)
			} else {
				g.activateCustomNetworkHit(menuHitCustomNetworkServerBase + index)
			}
		}
	}
	if ctx.drawing() && len(g.multiplayerServers) > visible {
		maxScroll := len(g.multiplayerServers) - visible
		track := Rect{X: p.X + p.W - 7, Y: p.Y + 56, W: 3, H: float64(visible) * onlineBrowserRowH}
		barH := track.H * float64(visible) / float64(len(g.multiplayerServers))
		barY := track.Y + (track.H-barH)*float64(g.multiplayerServerScroll)/float64(maxScroll)
		uiFillRound(ctx.dst, Rect{X: track.X, Y: barY, W: 3, H: barH}, 1.5, uiInk500)
	}
}

func (g *Game) onlineSelectedServer() (multiplayerServerInfo, bool) {
	if g.multiplayerSelectedServer < 0 || g.multiplayerSelectedServer >= len(g.multiplayerServers) {
		return multiplayerServerInfo{}, false
	}
	return g.multiplayerServers[g.multiplayerSelectedServer], true
}

func (g *Game) buildOnlineBrowserPreview(ctx *uiCtx) {
	p := onlineBrowserPreviewPanel
	ctx.Panel(p, tr("ob.details"))
	server, ok := g.onlineSelectedServer()
	joinRect := Rect{X: p.X + 14, Y: p.Y + p.H - 56, W: p.W - 28, H: 44}
	if !ok {
		if ctx.drawing() {
			uiText(ctx.dst, tr("ob.select"), true, uiSizeButton, uiTextLight, p.X+14, p.Y+62, uiAlignLeft)
			uiParagraph(ctx.dst, tr("ob.select.info"), false, uiSizeBody, uiTextMuted, p.X+14, p.Y+92, p.W-28, 20, 4)
		}
		ctx.Button("ob.joinsel", joinRect, tr("ob.join_session"), uiButtonOpts{Kind: uiButtonPrimary, Disabled: true,
			InfoTitle: tr("ob.join_session"), InfoBody: tr("ob.join_session.select_first")})
		return
	}
	if ctx.drawing() {
		x, w := p.X+14, p.W-28
		uiText(ctx.dst, uiFit(server.Name, true, uiSizeButton, w), true, uiSizeButton, uiTextLight, x, p.Y+60, uiAlignLeft)
		uiText(ctx.dst, trf("ob.preview.source_players", "source", onlineServerSourceLabel(server), "players", onlineServerPlayers(server)), true, uiSizeHint, uiNetBlue, x, p.Y+82, uiAlignLeft)
		if !server.HasRulePreview() {
			key := "ob.preview.unavailable"
			if server.Players < 0 {
				key = "ob.preview.unverified"
			}
			label, detail := tr(key), tr(key+".info")
			uiText(ctx.dst, label, true, uiSizeBody, uiTextLight, x, p.Y+116, uiAlignLeft)
			uiParagraph(ctx.dst, detail, false, uiSizeBody, uiTextMuted, x, p.Y+140, w, 20, 3)
		} else {
			title := developedModeTitle(server.GameMode)
			stats := trf("ob.preview.stats", "lives", server.Lives, "rounds", server.Rounds, "crates", onOff(server.Crates), "pickups", onOff(server.Pickups))
			if onlineServerIsZombie(server) {
				title = tr("ob.preview.zombie")
				stats = tr("ob.preview.zombie.stats")
				drawZombieSessionBadge(ctx.dst, Rect{X: x + w - 82, Y: p.Y + 98, W: 82, H: 24}, 1)
			}
			if onlineServerIsCampaign(server) {
				title = tr("ob.preview.campaign")
				stats = tr("ob.preview.campaign.stats")
				drawCampaignSessionBadge(ctx.dst, Rect{X: x + w - 82, Y: p.Y + 98, W: 82, H: 24}, 1)
			}
			uiText(ctx.dst, title, true, uiSizeButton, uiTextLight, x, p.Y+110, uiAlignLeft)
			uiText(ctx.dst, uiFit(stats, false, uiSizeHint, w), false, uiSizeHint, uiTextMuted, x, p.Y+132, uiAlignLeft)
			rules := strings.TrimSpace(server.RuleSummary)
			if rules == "" {
				rules = tr("ob.preview.no_modifiers")
			}
			uiText(ctx.dst, uiFit(strings.ToUpper(rules), true, uiSizeHint, w), true, uiSizeHint, uiOrange, x, p.Y+152, uiAlignLeft)
			shown := server.Rounds
			if shown > 3 {
				shown = 3
			}
			if onlineServerIsCampaign(server) {
				shown = 0 // the rules line names the mission; no playlist
			}
			for i := 0; i < shown; i++ {
				thumb := Rect{X: x + float64(i)*118, Y: p.Y + 166, W: 110, H: 52}
				uiFillRound(ctx.dst, thumb, 4, uiInk900)
				g.drawOnlineMapThumb(ctx.dst, server.Maps[i], uiInset(thumb, 2))
				ctx.Badge(Rect{X: thumb.X + 4, Y: thumb.Y + thumb.H - 20, W: 26, H: 16}, trf("ob.preview.round_badge", "n", i+1), uiInk900)
			}
			if server.Rounds > 3 && shown > 0 {
				uiText(ctx.dst, fmt.Sprintf("+%d", server.Rounds-3), true, uiSizeBody, uiTextMuted, x+w, p.Y+192, uiAlignRight)
			}
		}
	}
	label, info := tr("ob.join_session"), trf("ob.join_session.info", "name", server.Name)
	if server.Full() {
		label, info = tr("ob.session_full"), tr("ob.session_full.info")
	}
	if ctx.Button("ob.joinsel", joinRect, label, uiButtonOpts{Kind: uiButtonPrimary, Disabled: server.Full(), InfoTitle: tr("ob.join_session"), InfoBody: info}) {
		g.activateCustomNetworkHit(menuHitCustomNetworkJoinSelected)
	}
}

func (g *Game) buildOnlineBrowserJoin(ctx *uiCtx) {
	p := onlineBrowserJoinPanel
	ctx.Panel(p, tr("ob.join_panel"))
	if ctx.TextField("ob.addr", onlineBrowserAddressRect, g.multiplayerAddress, tr("ob.addr.placeholder"), g.multiplayerFocus, false,
		tr("ob.addr"), tr("ob.addr.info")) {
		g.multiplayerFocus = true
		g.multiplayerNameFocus = false
	}
	if g.multiplayerFocus && ctx.PressedOutside("ob.addr") {
		g.multiplayerFocus = false
	}
	if ctx.Button("ob.paste", onlineBrowserPasteRect, tr("ob.paste"), uiButtonOpts{Size: uiSizeBody,
		InfoTitle: tr("ob.paste"), InfoBody: tr("ob.paste.info")}) {
		g.pasteIntoMultiplayerAddress()
	}
	internetDown := g.onlineBrowserInternetUnavailable()
	joinKind := uiButtonSecondary
	if internetDown {
		// Invite codes go over HTTPS/WSS and work where the DHT list does not:
		// make JOIN the obvious next step.
		joinKind = uiButtonPrimary
	}
	if ctx.Button("ob.join", onlineBrowserJoinRect, tr("ob.join"), uiButtonOpts{Kind: joinKind, Disabled: strings.TrimSpace(g.multiplayerAddress) == "",
		InfoTitle: tr("ob.join"), InfoBody: tr("ob.join.info")}) {
		g.activateCustomNetworkHit(menuHitCustomNetworkJoin)
	}
	strip := Rect{X: p.X + 14, Y: p.Y + 86, W: p.W - 28, H: 32}
	if internetDown {
		strip.W = onlineBrowserRetryRect.X - strip.X - 10
		if ctx.Button("ob.retry", onlineBrowserRetryRect, tr("ob.retry"), uiButtonOpts{Size: uiSizeBody,
			InfoTitle: tr("ob.retry"), InfoBody: tr("ob.retry.info")}) {
			g.activateCustomNetworkHit(menuHitCustomNetworkRefresh)
		}
	}
	if ctx.drawing() {
		msg := g.multiplayerMessage
		if msg == "" {
			msg = tr("ob.join_panel.default")
		}
		drawOnlineStatusStrip(ctx.dst, strip, msg, 2)
	}
}

func (g *Game) buildOnlineConnectingModal(ctx *uiCtx) {
	m := Rect{X: 230, Y: 210, W: 440, H: 170}
	ctx.BeginModal(m, tr("ob.connecting"))
	if ctx.drawing() {
		target := ""
		elapsed := 0
		if job := g.pendingNetJoin; job != nil {
			target = job.target
			elapsed = int(time.Since(job.started).Seconds())
		}
		uiText(ctx.dst, uiFit(strings.ToUpper(target), true, uiSizeButton, m.W-28), true, uiSizeButton, uiTextDark, m.X+14, m.Y+60, uiAlignLeft)
		dots := strings.Repeat(".", 1+(ctx.st.frame/20)%3)
		uiText(ctx.dst, trf("ob.connecting.body", "dots", dots, "s", elapsed), false, uiSizeBody, uiTextMutedDk, m.X+14, m.Y+90, uiAlignLeft)
		uiText(ctx.dst, tr("ob.connecting.cancel"), true, uiSizeBody, uiTextDark, m.X+14, m.Y+130, uiAlignLeft)
	}
	ctx.EndModal()
}

// ---------------------------------------------------------------------------
// Host setup (create a session / edit the running one)

func (g *Game) onlineHostEditing() bool {
	return g.netplay != nil && g.netplay.mode == netplayHost
}

func (g *Game) updateOnlineHostSetup() {
	in := g.readUIInput(&g.onlineUI)
	if g.multiplayerNameFocus {
		g.updateMultiplayerSessionNameInput()
		enterOrEsc := in.Esc || (in.Enter && !inpututil.IsKeyJustPressed(ebiten.KeySpace))
		in = in.pointerOnly()
		if enterOrEsc {
			g.multiplayerNameFocus = false
		}
	}
	g.runOnlineHostSetupUpdate(in)
}

// runOnlineHostSetupUpdate is one update pass for a frame of input (tests drive it).
func (g *Game) runOnlineHostSetupUpdate(in uiInput) {
	ctx := g.onlineUI.begin(uiPassUpdate, nil, in)
	g.buildOnlineHostSetup(ctx)
	ctx.end()
}

// onlineHostSetupAction runs a host setup code; afterwards a running host is
// shown its lobby's SESSION tab.
func (g *Game) onlineHostSetupAction(code int) {
	g.activateCustomHostSetupHit(code)
	if g.onlineHostEditing() && !g.customNetworkOpen {
		g.onlineSessionTab = true
	}
}

func onlineOptionArt(title, subtitle string, disabled bool) func(dst *ebiten.Image, inner Rect) {
	return func(dst *ebiten.Image, inner Rect) {
		uiText(dst, title, true, uiSizeButton, uiTextDark, inner.X+10, inner.Y+20, uiAlignLeft)
		uiParagraph(dst, subtitle, false, uiSizeHint, uiTextMutedDk, inner.X+10, inner.Y+44, inner.W-20, 16, 2)
	}
}

func (g *Game) buildOnlineHostSetup(ctx *uiCtx) {
	editing := g.onlineHostEditing()
	title := tr("oh.title")
	if editing {
		title = tr("oh.title.editing")
	}
	ctx.Page(0.94)
	ctx.Header(title, tr("oh.breadcrumb"))

	p := onlineHostPanel
	ctx.Panel(p, "")
	ctx.Label(tr("oh.name"), true, uiSizeBody, uiTextLight, p.X+14, 116, uiAlignLeft)
	if ctx.TextField("oh.name", onlineHostNameRect, g.multiplayerSessionName, defaultPublicServerName(), g.multiplayerNameFocus, editing,
		tr("oh.name"), tr("oh.name.info")) {
		g.multiplayerNameFocus = true
		g.multiplayerFocus = false
	}
	if g.multiplayerNameFocus && ctx.PressedOutside("oh.name") {
		g.multiplayerNameFocus = false
	}

	reachInfo := tr("oh.fixed.info")
	ctx.Label(tr("oh.reach"), true, uiSizeBody, uiTextLight, p.X+14, 200, uiAlignLeft)
	// key: oh.reach.<key> title, .sub subtitle, .info description.
	reach := []struct {
		code, scope int
		key         string
	}{
		{menuHitCustomHostScopeLAN, onlineSessionScopeLAN, "oh.reach.lan"},
		{menuHitCustomHostScopeInternet, onlineSessionScopeInternet, "oh.reach.internet"},
	}
	for i, o := range reach {
		title, info := tr(o.key), tr(o.key+".info")
		if editing {
			info = reachInfo
		}
		if ctx.Tile(fmt.Sprintf("oh.reach.%d", i), onlineHostReachRect[i], "", uiTileOpts{Selected: g.customHostScope == o.scope, Disabled: editing,
			InfoTitle: title, InfoBody: info, Art: onlineOptionArt(title, tr(o.key+".sub"), editing)}) {
			g.onlineHostSetupAction(o.code)
		}
	}
	ctx.Label(tr("oh.access"), true, uiSizeBody, uiTextLight, p.X+14, 326, uiAlignLeft)
	access := []struct {
		code, access int
		key          string
	}{
		{menuHitCustomHostAccessOpen, onlineSessionOpen, "oh.access.open"},
		{menuHitCustomHostAccessInvite, onlineSessionInviteOnly, "oh.access.invite"},
	}
	for i, o := range access {
		title, info := tr(o.key), tr(o.key+".info")
		if editing {
			info = reachInfo
		}
		if ctx.Tile(fmt.Sprintf("oh.access.%d", i), onlineHostAccessRect[i], "", uiTileOpts{Selected: g.customHostAccess == o.access, Disabled: editing,
			InfoTitle: title, InfoBody: info, Art: onlineOptionArt(title, tr(o.key+".sub"), editing)}) {
			g.onlineHostSetupAction(o.code)
		}
	}
	if ctx.drawing() {
		note := tr("oh.note")
		if editing {
			note = tr("oh.note.editing")
		}
		uiParagraph(ctx.dst, note, false, uiSizeHint, uiTextMuted, p.X+14, 466, p.W-28, 17, 2)
	}

	title2, body := ctx.FocusInfo()
	if title2 == "" {
		title2, body = tr("oh.info"), tr("oh.info.body")
	}
	info := onlineHostInfoRect
	errMsg := ""
	if strings.HasPrefix(g.multiplayerMessage, "HOST ERROR") {
		errMsg = trNetMessage(g.multiplayerMessage)
		info.H -= 132
	}
	ctx.InfoPanel(info, title2, body)
	if ctx.drawing() && errMsg != "" {
		r := Rect{X: info.X, Y: info.Y + info.H + 8, W: info.W, H: 124}
		uiFillRound(ctx.dst, r, 6, uiInk700)
		uiFillRect(ctx.dst, Rect{X: r.X, Y: r.Y + 8, W: 4, H: r.H - 16}, uiDanger)
		uiParagraph(ctx.dst, errMsg, false, uiSizeHint, uiTextLight, r.X+16, r.Y+18, r.W-28, 16, 6)
	}

	if editing {
		if ctx.Button("oh.leave", uiActionBackRect(), tr("oh.leave"), uiButtonOpts{Kind: uiButtonDanger,
			InfoTitle: tr("oh.leave"), InfoBody: tr("oh.leave.info")}) {
			g.onlineHostSetupAction(menuHitCustomHostLeave)
			return
		}
		if ctx.Button("oh.cancel", onlineHostCancelRect, tr("common.cancel"), uiButtonOpts{InfoTitle: tr("common.cancel"), InfoBody: tr("oh.cancel.info")}) {
			g.onlineHostSetupAction(menuHitCustomHostBack)
			return
		}
		if ctx.Button("oh.create", uiActionPrimaryRect(220), tr("oh.apply"), uiButtonOpts{Kind: uiButtonPrimary,
			InfoTitle: tr("oh.apply"), InfoBody: tr("oh.apply.info")}) {
			g.onlineHostSetupAction(menuHitCustomHostCreate)
			return
		}
	} else {
		if ctx.Button("oh.back", uiActionBackRect(), tr("oh.back"), uiButtonOpts{InfoTitle: tr("oh.back")}) {
			g.onlineHostSetupAction(menuHitCustomHostBack)
			return
		}
		if ctx.Button("oh.create", uiActionPrimaryRect(220), tr("oh.create"), uiButtonOpts{Kind: uiButtonPrimary,
			InfoTitle: tr("oh.create"), InfoBody: tr("oh.create.info")}) {
			g.onlineHostSetupAction(menuHitCustomHostCreate)
			return
		}
	}
	ctx.KeyHintBar([]uiKeyHint{{"ESC", tr("oh.hint.back")}, {"UP/DOWN", tr("oh.hint.move")}, {"LEFT/RIGHT", tr("oh.hint.move")}, {"ENTER", tr("oh.hint.select")}})
	ctx.Toasts()
	if ctx.Back() {
		// ESC never closes a running host here: it is CANCEL while editing.
		g.onlineHostSetupAction(menuHitCustomHostBack)
	}
}

// Text input for the browser join field and the host session name.

func validNetAddressRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune(".:-_[]", r)
}

func (g *Game) updateMultiplayerSessionNameInput() {
	if !g.multiplayerNameFocus || g.netplay != nil {
		return
	}
	if textEraseRepeated() {
		r := []rune(g.multiplayerSessionName)
		if len(r) > 0 {
			g.multiplayerSessionName = string(r[:len(r)-1])
		}
	}
	for _, ch := range ebiten.AppendInputChars(nil) {
		if len([]rune(g.multiplayerSessionName)) >= 24 || ch < 32 || ch == 127 {
			continue
		}
		g.multiplayerSessionName += string(ch)
	}
}

func (g *Game) updateMultiplayerAddressInput() {
	// Ctrl+V / Shift+Insert works whenever the join field is on screen; long
	// GMT1 invite codes are impractical to type.
	if isPasteShortcutJustPressed() {
		g.pasteIntoMultiplayerAddress()
		return
	}
	if !g.multiplayerFocus {
		return
	}
	if textEraseRepeated() {
		r := []rune(g.multiplayerAddress)
		if len(r) > 0 {
			g.multiplayerAddress = string(r[:len(r)-1])
		}
	}
	for _, ch := range ebiten.AppendInputChars(nil) {
		if !validNetAddressRune(ch) || len([]rune(g.multiplayerAddress)) >= cloudflareTunnelURLMaxLen {
			continue
		}
		g.multiplayerAddress += string(ch)
	}
}
