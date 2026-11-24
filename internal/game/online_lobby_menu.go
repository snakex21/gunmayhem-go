package game

import (
	"fmt"
	"image/color"
	"strings"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
)

// Online lobby (Mayhem UI, phase 5), shared by the host and the guests.
//
// Tabs: SESSION (host steps: host started -> invite link ready with a big
// COPY LINK -> waiting for players; a guest sees its connection), MATCH and
// MAPS (the local Custom Game builders; guests get them read-only through
// uiCtx.readOnly) and PLAYERS (online slot cards; EDIT LOADOUT opens the
// phase-4 loadout screen).
//
// Permissions are the existing ones: match edits go through
// customLocalActivate -> activateCustomV2Hit (customModifierEditingAllowed),
// character edits through activateCustomPlayerEditorHit
// (onlineMayEditCustomCharacterSlot), and a guest's activations are filtered
// by onlineClientActivate to its own slot exactly like the old client click
// path; the host still validates every received config (netwire_secure.go).

const (
	onlineLobbyTabSession = iota
	onlineLobbyTabMatch
	onlineLobbyTabMaps
	onlineLobbyTabPlayers
)

var (
	// onlineLobbyTabLabels are the language-independent tab keys (widget ids
	// "on.tabs/SESSION", ...); onlineLobbyTabIDs their display text.
	onlineLobbyTabLabels  = []string{"SESSION", "MATCH", "MAPS", "PLAYERS"}
	onlineLobbyTabIDs     = []string{"lobby.tab.session", "lobby.tab.match", "lobby.tab.maps", "lobby.tab.players"}
	onlineLobbyTabBarRect = Rect{X: 380, Y: 30, W: 500, H: 40}

	onlineSessionStatusPanel  = Rect{X: uiMargin, Y: uiContentTop, W: 540, H: uiContentBottom - uiContentTop}
	onlineSessionPlayersPanel = Rect{X: 576, Y: uiContentTop, W: 304, H: uiContentBottom - uiContentTop}
	onlineSessionCodeRect     = Rect{X: 34, Y: 318, W: 512, H: 62}
	onlineSessionCopyRect     = Rect{X: 34, Y: 390, W: 512, H: 52}
	onlineLobbyCopyRect       = Rect{X: 232, Y: uiActionTop, W: 180, H: uiButtonH}
	onlineLobbyConfirmRect    = Rect{X: 250, Y: 200, W: 400, H: 190}
	onlineRulesModalRect      = Rect{X: 30, Y: 26, W: 840, H: 548}
)

func (g *Game) onlineLobbyIsHost() bool {
	return g != nil && g.customOnlineMode && g.netplay != nil && g.netplay.mode == netplayHost
}

func (g *Game) onlineLobbyIsClient() bool {
	return g != nil && g.customOnlineMode && g.netplay != nil && g.netplay.mode == netplayClient
}

// onlineClientActivate is the guest's only write path: an editor code for
// its own slot, then the config is sent to the host (old client click path).
func (g *Game) onlineClientActivate(code int) {
	slot := g.onlineLocalPlayerID() - 1
	if slot < 1 || slot >= len(g.customPlayers) {
		return
	}
	target, ok := customPlayerEditorHitSlot(code)
	if !ok || target != slot {
		return
	}
	if g.activateCustomPlayerEditorHit(code) {
		g.customPlayers[slot].Type = 1
		g.sendOnlineLocalConfigIfChanged()
	}
}

func (g *Game) onlineLobbyTab() int {
	if g.onlineLobbyIsClient() {
		if !g.onlineClientTabSet {
			return onlineLobbyTabPlayers
		}
		return g.onlineClientTab
	}
	if g.onlineSessionTab {
		return onlineLobbyTabSession
	}
	switch g.customPage {
	case customPageMaps:
		return onlineLobbyTabMaps
	case customPagePlayers:
		return onlineLobbyTabPlayers
	}
	return onlineLobbyTabMatch
}

// setOnlineLobbyTab switches the visible tab. A guest's tab is view-only
// state (its page is pinned to PLAYERS by the host snapshot); the host's
// MATCH / MAPS / PLAYERS tabs are the existing wizard page codes.
func (g *Game) setOnlineLobbyTab(tab int) {
	g.closeCustomLoadout()
	g.customLivesFocus = false
	if g.onlineLobbyIsClient() {
		g.onlineClientTab = tab
		g.onlineClientTabSet = true
		return
	}
	if tab == onlineLobbyTabSession {
		g.onlineSessionTab = true
		return
	}
	g.onlineSessionTab = false
	g.customLocalActivate(customLocalTabCodes[tab-1])
}

// ---------------------------------------------------------------------------
// Update entry points

// updateOnlineLobby is the host's lobby frame (updateMenu).
func (g *Game) updateOnlineLobby() {
	g.updateCustomWarning()
	textFocus := g.customLocalTextFocus()
	if g.customPage == customPageGame && !g.onlineSessionTab {
		g.updateCustomLivesInput()
	}
	if g.customPage == customPagePlayers {
		g.customMenuX = 0
		g.updateCustomNameInput()
	}
	g.preloadOnlineLobbyThumbs()
	in := g.readUIInput(&g.customUI)
	if textFocus {
		in = in.pointerOnly()
	}
	g.runOnlineLobbyUpdate(in)
}

// updateOnlineClientCustomGame is the guest's lobby frame (updateNetClient).
func (g *Game) updateOnlineClientCustomGame() {
	g.customOnlineMode = true
	g.onlineMatchSetup = true
	id := g.onlineLocalPlayerID()
	if id < 2 || id > maxOnlinePlayers {
		return
	}
	g.onlineEnterScreen(onlineScreenLobby)
	textFocus := g.customLocalTextFocus()
	if g.customPage == customPagePlayers {
		g.updateCustomNameInput()
	}
	g.preloadOnlineLobbyThumbs()
	in := g.readUIInput(&g.customUI)
	if textFocus {
		in = in.pointerOnly()
	}
	g.runOnlineLobbyUpdate(in)
}

// preloadOnlineLobbyThumbs renders missing map thumbnails of the visible
// tab, one per frame (MAPS: the playlist; campaign: the host's set).
func (g *Game) preloadOnlineLobbyThumbs() {
	tab := g.onlineLobbyTab()
	switch {
	case g.onlineCampaign && (tab == onlineLobbyTabMatch || tab == onlineLobbyTabMaps):
		g.preloadCampaignSetThumbs(g.onlineCampaignSet)
	case tab == onlineLobbyTabMaps:
		g.preloadCustomMapThumbs()
	}
}

// runOnlineLobbyUpdate is one update pass for a frame of input (tests drive it).
func (g *Game) runOnlineLobbyUpdate(in uiInput) {
	ctx := g.customUI.begin(uiPassUpdate, nil, in)
	g.buildOnlineLobby(ctx)
	ctx.end()
	if msg := g.multiplayerMessage; msg != g.onlineLastMessage {
		g.onlineLastMessage = msg
		if strings.TrimSpace(msg) != "" && g.onlineScreenKind() == onlineScreenLobby {
			g.customUI.pushToast(trEnglish(msg), onlineMessageKind(msg))
		}
	}
}

// onlineLeave leaves the session: a host closes it for everyone, a guest
// disconnects (both land on the server browser, as before).
func (g *Game) onlineLeave() {
	g.onlineLeaveConfirm = false
	g.closeCustomLoadout()
	if g.onlineLobbyIsClient() {
		_ = g.CloseNetplay()
		g.returnToOnlineServerBrowser()
		g.multiplayerMessage = "DISCONNECTED"
		return
	}
	g.returnToOnlineServerBrowser()
}

// onlineLobbyStart is the host's START MATCH (the old SLOTS-step checks).
func (g *Game) onlineLobbyStart() {
	g.closeCustomLoadout()
	g.customLivesFocus = false
	if g.netplay == nil {
		g.returnToOnlineServerBrowser()
		return
	}
	if !g.onlineLobbyIsHost() {
		return
	}
	if g.onlineZombie {
		// Zombie co-op: the host may start alone; guests join in progress.
		g.startZombieMatch()
		return
	}
	if g.onlineCampaign {
		g.startOnlineCampaignMission(g.onlineCampaignSet, g.onlineCampaignLevel)
		return
	}
	if g.onlineActiveParticipantCount() < 2 {
		g.multiplayerMessage = "WAITING FOR ANOTHER PLAYER OR AI BOT"
		return
	}
	if modeHasLives(g.customMode) && g.customLives <= 0 {
		g.playCustomWarning(1)
		g.onlineSessionTab = false
		g.setCustomV2Page(customPageGame)
		g.customUI.pushToast(tr("lobby.toast.lives_min"), uiToastWarning)
		return
	}
	g.startCustomGame()
}

func (g *Game) onlineCopyLink() {
	if g.copyHostInviteCode() {
		g.customUI.pushToast(tr("lobby.toast.link_copied"), uiToastOK)
		return
	}
	g.customUI.pushToast(trEnglish(g.inviteCopyFeedback), uiToastWarning)
}

// ---------------------------------------------------------------------------
// Screen

func (g *Game) onlineLobbyBreadcrumb() string {
	name := strings.TrimSpace(g.multiplayerSessionName)
	parts := []string{tr("lobby.crumb.online")}
	if g.onlineLobbyIsHost() {
		if name == "" {
			name = defaultPublicServerName()
		}
		parts = append(parts, strings.ToUpper(name), tr("lobby.crumb.host"))
	} else {
		parts = append(parts, trf("lobby.crumb.guest", "n", g.onlineLocalPlayerID()))
	}
	// The tab bar starts at x=380: keep the trail short enough to fit.
	return uiFit(strings.Join(parts, "  /  "), false, uiSizeHint, onlineLobbyTabBarRect.X-uiMargin-16)
}

func (g *Game) buildOnlineLobby(ctx *uiCtx) {
	ctx.Page(0.92)
	if g.onlineCampaign && g.campaignResult.open {
		// The mission result modal blocks the lobby from its first frame.
		g.customLoadoutSlot = 0
		if ctx.topLayer < 1 {
			ctx.topLayer = 1
		}
	}
	if g.customLoadoutSlot > 0 {
		if g.loadoutOpen() && !g.customRulesOpen {
			g.buildCustomLoadout(ctx)
			return
		}
		g.customLoadoutSlot = 0
	}
	host := g.onlineLobbyIsHost()
	client := g.onlineLobbyIsClient()
	title := tr("lobby.title")
	ctx.Header(title, g.onlineLobbyBreadcrumb())
	titleW := uiMeasure(true, uiSizeTitle, title)
	ctx.Badge(Rect{X: uiMargin + titleW + 14, Y: 31, W: 44, H: 22}, tr("lobby.badge.net"), uiNetBlue)
	if g.onlineZombie {
		ctx.Badge(Rect{X: uiMargin + titleW + 64, Y: 31, W: 70, H: 22}, tr("lobby.badge.zombie"), zombieTagColor)
	}
	if g.onlineCampaign {
		ctx.Badge(Rect{X: uiMargin + titleW + 64, Y: 31, W: 84, H: 22}, tr("lobby.badge.campaign"), campaignTagColor)
	}

	tab := g.onlineLobbyTab()
	tabLabels := make([]string, len(onlineLobbyTabIDs))
	for i, id := range onlineLobbyTabIDs {
		tabLabels[i] = tr(id)
	}
	if t := ctx.TabBarIDs("on.tabs", onlineLobbyTabBarRect, onlineLobbyTabLabels, tabLabels, tab); t != tab {
		g.setOnlineLobbyTab(t)
		tab = g.onlineLobbyTab()
	}

	readOnly := !g.customModifierEditingAllowed()
	switch tab {
	case onlineLobbyTabSession:
		g.buildOnlineSessionTab(ctx)
	case onlineLobbyTabMatch, onlineLobbyTabMaps:
		ctx.readOnly = readOnly
		switch {
		case g.onlineCampaign:
			g.buildCampaignOnlineSettings(ctx)
		case g.onlineZombie:
			g.buildZombieOnlineSettings(ctx)
		case tab == onlineLobbyTabMatch:
			g.buildCustomLocalMatch(ctx, true)
		default:
			g.buildCustomLocalMaps(ctx)
		}
		ctx.readOnly = false
	default:
		g.buildOnlinePlayers(ctx)
	}

	leaveLabel := tr("lobby.leave_session")
	leaveInfo := tr("lobby.leave_session.info")
	if client {
		leaveLabel, leaveInfo = tr("common.leave"), tr("lobby.leave.info")
	}
	if ctx.Button("on.leave", uiActionBackRect(), leaveLabel, uiButtonOpts{Kind: uiButtonDanger, InfoTitle: leaveLabel, InfoBody: leaveInfo}) {
		g.onlineLeaveConfirm = true
	}
	if host && tab != onlineLobbyTabSession {
		code, ready := g.currentHostDisplayJoinCode()
		invite := g.onlineSessionVisibility == onlineSessionInviteOnly
		copyInfo := tr("lobby.copy.info")
		if !invite && ready && code != "" {
			copyInfo = tr("lobby.copy.info_direct")
		} else if !invite {
			copyInfo = tr("lobby.copy.info_open")
		} else if !ready {
			copyInfo = tr("lobby.copy.info_not_ready")
		}
		if ctx.Button("on.copy", onlineLobbyCopyRect, tr("lobby.copy_link"), uiButtonOpts{Disabled: !ready || code == "", InfoTitle: tr("lobby.copy_link"), InfoBody: copyInfo}) {
			g.onlineCopyLink()
		}
	}
	if g.onlineCampaign {
		if g.buildOnlineCampaignActions(ctx, host) {
			return
		}
		if !host {
			g.drawOnlineGuestNote(ctx, readOnly && (tab == onlineLobbyTabMatch || tab == onlineLobbyTabMaps))
		}
	} else if host {
		startInfo := tr("lobby.start.info")
		waiting := g.onlineActiveParticipantCount() < 2 && !g.onlineZombie
		if waiting {
			startInfo = tr("lobby.start.info_waiting")
		}
		if ctx.Button("on.start", uiActionPrimaryRect(220), tr("lobby.start_match"), uiButtonOpts{Kind: uiButtonPrimary, Disabled: waiting, InfoTitle: tr("lobby.start_match"), InfoBody: startInfo}) {
			g.onlineLobbyStart()
			return
		}
		if waiting && ctx.drawing() && tab != onlineLobbyTabSession {
			uiText(ctx.dst, tr("lobby.start.waiting"), true, uiSizeHint, uiTextMuted, uiActionPrimaryRect(220).X-12, uiActionTop+uiButtonH/2, uiAlignRight)
		}
	} else {
		ctx.Button("on.start", uiActionPrimaryRect(220), tr("lobby.waiting_host"), uiButtonOpts{Kind: uiButtonPrimary, Disabled: true,
			InfoTitle: tr("lobby.waiting_host"), InfoBody: tr("lobby.waiting_host.info")})
		g.drawOnlineGuestNote(ctx, readOnly && (tab == onlineLobbyTabMatch || tab == onlineLobbyTabMaps))
	}

	hints := []uiKeyHint{{"ESC", tr("lobby.hint.leave")}, {"UP/DOWN", tr("lobby.hint.move")}, {"LEFT/RIGHT", tr("lobby.hint.change")},
		{"ENTER", tr("lobby.hint.select")}, {"Q", tr("lobby.hint.prev_tab")}, {"E", tr("lobby.hint.next_tab")}}
	if host {
		hints = append(hints, uiKeyHint{"CTRL+C", tr("lobby.hint.copy_link")})
	}
	ctx.KeyHintBar(hints)
	ctx.Toasts()

	switch {
	case g.onlineLeaveConfirm:
		g.buildOnlineLeaveConfirm(ctx)
		return
	case g.onlineCampaign && g.campaignResult.open:
		g.buildOnlineCampaignResult(ctx)
		return
	case host && g.customRulesOpen:
		if g.customChaosOpen {
			g.buildCustomLocalChaos(ctx)
		} else {
			g.buildCustomLocalModifiers(ctx)
		}
		return
	case host && g.onlineVisualPicker != onlineVisualNone:
		g.buildOnlinePickerModal(ctx)
		return
	case host && g.onlinePerkBlocklistOpen:
		g.buildOnlinePerkBlocklistModal(ctx)
		return
	case host && g.onlineBlocklistOpen:
		g.buildOnlineWeaponBlocklistModal(ctx)
		return
	case host && g.onlineRulesOpen:
		g.buildOnlineRulesModal(ctx)
		return
	}
	if ctx.Back() {
		g.onlineLeaveConfirm = true
	}
}

// drawOnlineGuestNote fills the guest's action bar: the match settings are
// the host's (read-only on MATCH / MAPS) and the host starts the match.
func (g *Game) drawOnlineGuestNote(ctx *uiCtx, readOnlyTab bool) {
	if !ctx.drawing() {
		return
	}
	text, fill := tr("lobby.guest_note.host_starts"), uiInk700
	if readOnlyTab {
		text, fill = tr("lobby.guest_note.read_only"), uiNetBlue
	}
	w := uiMeasure(true, uiSizeHint, text) + 24
	r := Rect{X: 232, Y: uiActionTop + 11, W: w, H: 22}
	uiFillRound(ctx.dst, r, 4, fill)
	uiTextIn(ctx.dst, text, true, uiSizeHint, uiTextLight, r, uiAlignCenter, 6)
}

func (g *Game) buildOnlineLeaveConfirm(ctx *uiCtx) {
	m := onlineLobbyConfirmRect
	host := g.onlineLobbyIsHost()
	title, body, action := tr("lobby.confirm.leave.title"), tr("lobby.confirm.leave.body"), tr("common.leave")
	if host {
		title, body, action = tr("lobby.confirm.close.title"), tr("lobby.confirm.close.body"), tr("lobby.confirm.close")
		if g.netplay != nil && g.netplay.connectedCount() == 0 {
			body = tr("lobby.confirm.close.body_empty")
		}
	}
	ctx.BeginModal(m, title)
	if ctx.drawing() {
		uiParagraph(ctx.dst, body, false, uiSizeBody, uiTextMutedDk, m.X+14, m.Y+60, m.W-28, 20, 3)
	}
	if ctx.Button("on.confirm.stay", Rect{X: m.X + 14, Y: m.Y + m.H - 58, W: 170, H: 44}, tr("lobby.confirm.stay"), uiButtonOpts{Kind: uiButtonPaper}) {
		g.onlineLeaveConfirm = false
	}
	if ctx.Button("on.confirm.leave", Rect{X: m.X + m.W - 14 - 200, Y: m.Y + m.H - 58, W: 200, H: 44}, action, uiButtonOpts{Kind: uiButtonDanger}) {
		g.onlineLeave()
		ctx.EndModal()
		return
	}
	ctx.EndModal()
	if ctx.Back() {
		g.onlineLeaveConfirm = false
	}
}

// ---------------------------------------------------------------------------
// SESSION tab

type onlineStepState int

const (
	onlineStepPending onlineStepState = iota
	onlineStepActive
	onlineStepDone
	onlineStepError
)

type onlineHostStep struct {
	title  string
	detail string
	state  onlineStepState
}

func (g *Game) onlineSessionScopeText() string {
	scope := tr("lobby.scope.lan")
	if g.onlineSessionScope == onlineSessionScopeInternet {
		scope = tr("lobby.scope.internet")
	}
	access := tr("lobby.access.open")
	if g.onlineSessionVisibility == onlineSessionInviteOnly {
		access = tr("lobby.access.invite")
	}
	return trf("lobby.scope_access", "scope", scope, "access", access)
}

// onlineHostTunnelError is the tunnel's user-visible error, if any.
func (g *Game) onlineHostTunnelError() error {
	if g.onlineSessionScope != onlineSessionScopeInternet || g.cloudflareTunnel == nil {
		return nil
	}
	_, _, _, err := g.cloudflareTunnel.Status()
	return err
}

// onlineHostSteps derives the host flow from the existing session status:
// 1 host started, 2 invite link (tunnel) or browser visibility, 3 players.
func (g *Game) onlineHostSteps() [3]onlineHostStep {
	var steps [3]onlineHostStep
	steps[0] = onlineHostStep{title: tr("lobby.step.host_started"), detail: trf("lobby.step.host_started.detail", "scope", g.onlineSessionScopeText()), state: onlineStepDone}
	label := g.currentHostDisplayJoinCodeLabel()
	codeStatus := trEnglish(strings.TrimPrefix(label, "INVITE CODE: "))
	if g.onlineSessionVisibility == onlineSessionInviteOnly {
		code, ready := g.currentHostDisplayJoinCode()
		switch {
		case ready && code != "":
			steps[1] = onlineHostStep{title: tr("lobby.step.invite_ready"), detail: tr("lobby.step.invite_ready.detail"), state: onlineStepDone}
		case g.onlineHostTunnelError() != nil:
			steps[1] = onlineHostStep{title: tr("lobby.step.tunnel_error"), detail: codeStatus, state: onlineStepError}
		case g.onlineSessionScope == onlineSessionScopeInternet:
			steps[1] = onlineHostStep{title: tr("lobby.step.starting_tunnel"), detail: codeStatus, state: onlineStepActive}
		default:
			steps[1] = onlineHostStep{title: tr("lobby.step.preparing_code"), detail: codeStatus, state: onlineStepActive}
		}
	} else if g.currentHostOpenListingFailed() {
		steps[1] = onlineHostStep{title: tr("lobby.step.listing_failed"), detail: tr("lobby.step.listing_failed.detail"), state: onlineStepError}
	} else {
		steps[1] = onlineHostStep{title: tr("lobby.step.listed"), detail: trEnglish(label), state: onlineStepDone}
	}
	joined := 0
	if g.netplay != nil {
		joined = g.netplay.connectedCount()
	}
	switch {
	case joined >= 1:
		steps[2] = onlineHostStep{title: trn("lobby.step.players_joined", joined), detail: tr("lobby.step.players_joined.detail"), state: onlineStepDone}
	case steps[1].state == onlineStepDone:
		steps[2] = onlineHostStep{title: tr("lobby.step.waiting_players"), detail: tr("lobby.step.waiting_players.detail_listed"), state: onlineStepActive}
	case g.currentHostOpenListingFailed():
		steps[2] = onlineHostStep{title: tr("lobby.step.waiting_players"), detail: tr("lobby.step.waiting_players.detail_link"), state: onlineStepActive}
	default:
		steps[2] = onlineHostStep{title: tr("lobby.step.waiting_players"), detail: tr("lobby.step.waiting_players.detail_pending"), state: onlineStepPending}
	}
	return steps
}

func drawOnlineStep(ctx *uiCtx, r Rect, number int, step onlineHostStep) {
	if !ctx.drawing() {
		return
	}
	uiFillRound(ctx.dst, r, 5, uiWithAlpha(uiInk600, 0.55))
	circle := Rect{X: r.X + 12, Y: r.Y + r.H/2 - 15, W: 30, H: 30}
	fill, text, mark := uiInk500, uiTextMuted, fmt.Sprint(number)
	switch step.state {
	case onlineStepActive:
		fill, text = uiOrange, uiTextDark
		mark = []string{".", "..", "..."}[(ctx.st.frame/15)%3]
	case onlineStepDone:
		fill, text, mark = uiOK, uiTextLight, tr("common.ok")
	case onlineStepError:
		fill, text, mark = uiDanger, uiTextLight, "!"
	}
	uiFillRound(ctx.dst, circle, 15, fill)
	uiTextIn(ctx.dst, mark, true, uiSizeHint, text, circle, uiAlignCenter, 2)
	titleClr := uiTextLight
	if step.state == onlineStepPending {
		titleClr = uiTextMuted
	}
	uiText(ctx.dst, step.title, true, uiSizeButton, titleClr, r.X+54, r.Y+17, uiAlignLeft)
	uiText(ctx.dst, uiFit(step.detail, false, uiSizeHint, r.W-66), false, uiSizeHint, uiTextMuted, r.X+54, r.Y+37, uiAlignLeft)
}

func (g *Game) buildOnlineSessionTab(ctx *uiCtx) {
	if g.onlineLobbyIsClient() {
		g.buildOnlineClientSessionTab(ctx)
	} else {
		g.buildOnlineHostSessionTab(ctx)
	}
	g.buildOnlineSessionPlayers(ctx)
}

func (g *Game) buildOnlineHostSessionTab(ctx *uiCtx) {
	p := onlineSessionStatusPanel
	ctx.Panel(p, tr("lobby.panel.host_status"))
	steps := g.onlineHostSteps()
	for i, step := range steps {
		drawOnlineStep(ctx, Rect{X: p.X + 14, Y: p.Y + 48 + float64(i)*58, W: p.W - 28, H: 50}, i+1, step)
	}

	listingFailed := g.currentHostOpenListingFailed()
	code, ready := g.currentHostDisplayJoinCode()
	// An OPEN Internet session also offers its direct link: guests whose
	// network blocks UDP never see it in the browser.
	openLink := g.onlineSessionVisibility == onlineSessionOpen && ready && code != ""
	invite := g.onlineSessionVisibility == onlineSessionInviteOnly || listingFailed || openLink
	tunnelErr := g.onlineHostTunnelError()
	box := onlineSessionCodeRect
	if ctx.drawing() {
		uiFillRound(ctx.dst, box, 5, uiInk900)
		switch {
		case tunnelErr != nil && !ready:
			uiFillRect(ctx.dst, Rect{X: box.X, Y: box.Y + 6, W: 4, H: box.H - 12}, uiDanger)
			uiParagraph(ctx.dst, trf("lobby.code.tunnel_error", "error", tunnelErr.Error()), false, uiSizeHint, uiTextLight, box.X+14, box.Y+16, box.W-26, 15, 3)
		case invite:
			title := tr("lobby.code.invite_link")
			if listingFailed {
				uiFillRect(ctx.dst, Rect{X: box.X, Y: box.Y + 6, W: 4, H: box.H - 12}, uiOrange)
				title = tr("lobby.code.invite_link_failed")
			} else if openLink {
				title = tr("lobby.code.direct_link")
			}
			uiText(ctx.dst, title, true, uiSizeHint, uiTextMuted, box.X+14, box.Y+16, uiAlignLeft)
			shown, clr := code, uiTextLight
			if !ready || code == "" {
				shown, clr = trEnglish(strings.TrimPrefix(g.currentHostDisplayJoinCodeLabel(), "INVITE CODE: ")), uiTextMuted
			}
			uiText(ctx.dst, uiFit(shown, true, uiSizeButton, box.W-28), true, uiSizeButton, clr, box.X+14, box.Y+42, uiAlignLeft)
		default:
			uiText(ctx.dst, tr("lobby.code.open_session"), true, uiSizeHint, uiTextMuted, box.X+14, box.Y+16, uiAlignLeft)
			uiText(ctx.dst, uiFit(trEnglish(g.currentHostDisplayJoinCodeLabel()), true, uiSizeBody, box.W-28), true, uiSizeBody, uiTextLight, box.X+14, box.Y+42, uiAlignLeft)
		}
	}

	if tunnelErr != nil && !ready {
		if ctx.Button("on.restart", onlineSessionCopyRect, tr("lobby.restart"), uiButtonOpts{Kind: uiButtonPrimary, Size: 22,
			InfoTitle: tr("lobby.restart"), InfoBody: tr("lobby.restart.info")}) {
			g.createConfiguredOnlineSession()
			g.onlineSessionTab = true
		}
	} else {
		info := tr("lobby.copy.info")
		if !invite {
			info = tr("lobby.copy.info_open")
		} else if !ready {
			info = tr("lobby.copy.info_tunnel")
		}
		if ctx.Button("on.copybig", onlineSessionCopyRect, tr("lobby.copy_link"), uiButtonOpts{Kind: uiButtonPrimary, Size: 24, Disabled: !ready || code == "",
			InfoTitle: tr("lobby.copy_link"), InfoBody: info}) {
			g.onlineCopyLink()
		}
	}
	if ctx.drawing() {
		hint := tr("lobby.session_hint.invite")
		clr := uiTextMuted
		switch {
		case tunnelErr != nil && !ready:
			hint = tr("lobby.session_hint.tunnel_error")
		case listingFailed:
			hint = tr("lobby.session_hint.listing_failed")
		case openLink:
			hint = tr("lobby.session_hint.open_link")
		case !invite:
			hint = tr("lobby.session_hint.open")
		}
		if g.inviteCopyFeedback != "" && time.Now().Before(g.inviteCopyFeedbackUntil) {
			hint, clr = trEnglish(g.inviteCopyFeedback), uiOK
		}
		uiParagraph(ctx.dst, hint, true, uiSizeBody, clr, p.X+16, 462, p.W-32, 19, 2)
	}
}

func (g *Game) buildOnlineClientSessionTab(ctx *uiCtx) {
	p := onlineSessionStatusPanel
	ctx.Panel(p, tr("lobby.panel.connection"))
	id := g.onlineLocalPlayerID()
	ping := tr("lobby.ping.measuring")
	if g.netplay != nil {
		if rtt, ok := g.netplay.hostRTTMillis(); ok {
			ping = fmt.Sprintf("%d ms", rtt)
		}
	}
	steps := []onlineHostStep{
		{title: tr("lobby.client.connected"), detail: trf("lobby.client.connected.detail", "n", id, "status", trEnglish(g.customSessionStatus())), state: onlineStepDone},
		{title: trf("lobby.client.ping", "ping", ping), detail: tr("lobby.client.ping.detail"), state: onlineStepDone},
		{title: tr("lobby.client.waiting_host"), detail: tr("lobby.client.waiting_host.detail"), state: onlineStepActive},
	}
	for i, step := range steps {
		drawOnlineStep(ctx, Rect{X: p.X + 14, Y: p.Y + 48 + float64(i)*58, W: p.W - 28, H: 50}, i+1, step)
	}
	if ctx.drawing() {
		uiParagraph(ctx.dst, tr("lobby.client.setup_note"),
			false, uiSizeBody, uiTextMuted, p.X+16, 336, p.W-32, 20, 3)
	}
	slot := id - 1
	if ctx.Button("on.myloadout", onlineSessionCopyRect, tr("lobby.edit_my_loadout"), uiButtonOpts{Kind: uiButtonPrimary, Size: 22,
		Disabled:  slot < 1 || slot >= len(g.customPlayers) || g.customPlayers[slot].Type == 0,
		InfoTitle: tr("lobby.edit_my_loadout"), InfoBody: tr("lobby.edit_my_loadout.info")}) {
		g.onlineClientTab = onlineLobbyTabPlayers
		g.onlineClientTabSet = true
		g.openCustomLoadout(slot)
	}
}

// onlineSlotStatus describes a slot for the lobby: label, colour, ping text.
func (g *Game) onlineSlotStatus(slot int) (string, color.NRGBA, string) {
	cfg := g.customPlayers[slot]
	host := g.onlineLobbyIsHost()
	ping := ""
	switch {
	case slot == 0:
		if !host && g.netplay != nil {
			if rtt, ok := g.netplay.hostRTTMillis(); ok {
				ping = fmt.Sprintf("%d ms", rtt)
			}
		}
		return tr("lobby.slot.host"), uiNetBlue, ping
	case cfg.Type == 2:
		return tr("lobby.slot.ai_bot"), uiInk500, ""
	case cfg.Type == 1 && g.onlinePlayerSlots[slot]:
		if host && g.netplay != nil {
			if rtt, ok := g.netplay.peerRTTMillis(slot + 1); ok {
				ping = fmt.Sprintf("%d ms", rtt)
			} else {
				ping = "..."
			}
		}
		return tr("lobby.slot.connected"), uiOK, ping
	case cfg.Type == 1:
		return tr("lobby.slot.waiting"), uiOrangePress, ""
	}
	return tr("lobby.slot.empty"), uiInk500, ""
}

func onlinePingColor(ping string) color.NRGBA {
	var ms int
	if _, err := fmt.Sscanf(ping, "%d ms", &ms); err != nil {
		return uiTextMuted
	}
	switch {
	case ms < 90:
		return uiOK
	case ms < 180:
		return uiOrange
	}
	return uiDanger
}

func (g *Game) onlineSlotName(slot int) string {
	name := strings.TrimSpace(g.customPlayers[slot].Name)
	if name == "" {
		name = trf("common.player_n", "n", slot+1)
	}
	return strings.ToUpper(name)
}

func (g *Game) buildOnlineSessionPlayers(ctx *uiCtx) {
	p := onlineSessionPlayersPanel
	ctx.Panel(p, tr("lobby.panel.players"))
	if ctx.drawing() {
		localID := g.onlineLocalPlayerID()
		for slot := range g.customPlayers {
			r := Rect{X: p.X + 14, Y: p.Y + 48 + float64(slot)*58, W: p.W - 28, H: 50}
			uiFillRound(ctx.dst, r, 5, uiWithAlpha(uiInk600, 0.55))
			ctx.Badge(Rect{X: r.X + 10, Y: r.Y + 13, W: 30, H: 24}, trf("lobby.slot_badge", "n", slot+1), uiInk900)
			status, clr, ping := g.onlineSlotStatus(slot)
			name := g.onlineSlotName(slot)
			cfg := g.customPlayers[slot]
			if cfg.Type == 0 || (slot > 0 && cfg.Type == 1 && !g.onlinePlayerSlots[slot]) {
				name = "-"
			}
			if localID == slot+1 {
				name = trf("lobby.name_you", "name", name)
			}
			uiText(ctx.dst, uiFit(name, true, uiSizeBody, r.W-120), true, uiSizeBody, uiTextLight, r.X+50, r.Y+17, uiAlignLeft)
			uiFillRound(ctx.dst, Rect{X: r.X + 50, Y: r.Y + 31, W: 8, H: 8}, 4, clr)
			uiText(ctx.dst, status, true, uiSizeHint, uiTextMuted, r.X+64, r.Y+36, uiAlignLeft)
			if ping != "" {
				uiText(ctx.dst, ping, true, uiSizeBody, onlinePingColor(ping), r.X+r.W-10, r.Y+r.H/2, uiAlignRight)
			}
		}
	}
	if g.onlineLobbyIsHost() {
		if ctx.Button("on.settings", Rect{X: p.X + 14, Y: p.Y + p.H - 56, W: p.W - 28, H: 42}, tr("lobby.session_settings"), uiButtonOpts{Size: uiSizeBody,
			InfoTitle: tr("lobby.session_settings"), InfoBody: tr("lobby.session_settings.info")}) {
			g.closeCustomLoadout()
			g.customLocalActivate(menuHitCustomV2TabSession)
		}
	}
}

// ---------------------------------------------------------------------------
// MATCH: online rules row

func (g *Game) onlineRulesShortSummary() string {
	weapon := onlineWeaponModeLabel(g.onlineWeaponMode)
	switch g.onlineWeaponMode {
	case onlineWeaponsOnlyOne:
		weapon = trf("rules.summary.only", "weapon", strings.ToUpper(weaponDisplayName(g.onlineOnlyWeapon)))
	case onlineWeaponsBlocklist:
		weapon = trn("rules.summary.weapons_blocked", g.blockedOnlineWeaponCount())
	}
	perks := tr("rules.summary.perks_on")
	if !g.onlinePerksEnabled {
		perks = tr("rules.summary.perks_off")
	}
	return trf("rules.summary", "weapon", weapon, "perks", perks)
}

func (g *Game) buildOnlineRulesRow(ctx *uiCtx, row Rect) {
	ctrl := ctx.SettingRow(row, tr("rules.title"), "on.rules", 190)
	ctx.Label(uiFit(g.onlineRulesShortSummary(), true, uiSizeBody, ctrl.W-160), true, uiSizeBody, uiTextLight, ctrl.X+4, ctrl.Y+ctrl.H/2, uiAlignLeft)
	if ctx.Button("on.rules", Rect{X: ctrl.X + ctrl.W - 140, Y: ctrl.Y, W: 140, H: ctrl.H}, tr("rules.configure"), uiButtonOpts{Size: uiSizeBody,
		InfoTitle: tr("rules.title"), InfoBody: tr("rules.configure.info")}) {
		g.customLivesFocus = false
		g.customLocalActivate(menuHitCustomSessionRules)
	}
}

// ---------------------------------------------------------------------------
// PLAYERS (online slot cards)

func (g *Game) buildOnlinePlayers(ctx *uiCtx) {
	for slot := range g.customPlayers {
		g.buildOnlinePlayerCard(ctx, slot)
	}
	if ret := g.customLoadoutReturn; ret > 0 && ctx.pass == uiPassUpdate {
		g.customLoadoutReturn = 0
		ctx.st.focus = fmt.Sprintf("on.p%d.edit", ret-1)
	}
}

func (g *Game) buildOnlinePlayerCard(ctx *uiCtx, slot int) {
	cfg := g.customPlayers[slot]
	r := customLocalCardRect(slot)
	x, w := r.X+12, r.W-24
	host := g.onlineLobbyIsHost()
	mine := g.onlineLocalPlayerID() == slot+1
	editable := g.onlineMayEditCustomCharacterSlot(slot) && cfg.Type != 0
	status, statusClr, ping := g.onlineSlotStatus(slot)
	waiting := cfg.Type == 1 && slot > 0 && !g.onlinePlayerSlots[slot]
	empty := cfg.Type == 0

	ctx.PlayerCard(r, slot, cfg.Color, empty || waiting, "")
	if ctx.drawing() {
		if mine {
			ctx.Badge(Rect{X: x + 40, Y: r.Y + 16, W: 40, H: 24}, tr("lobby.you"), uiOrangePress)
		}
		if ping != "" {
			uiText(ctx.dst, ping, true, uiSizeHint, onlinePingColor(ping), r.X+r.W-12, r.Y+28, uiAlignRight)
		}
		// Status pill.
		pill := Rect{X: x, Y: r.Y + 88, W: w, H: 28}
		uiFillRound(ctx.dst, pill, 4, uiPaperShade)
		uiFillRound(ctx.dst, Rect{X: pill.X + 10, Y: pill.Y + 10, W: 8, H: 8}, 4, statusClr)
		uiTextIn(ctx.dst, status, true, uiSizeHint, uiTextDark, Rect{X: pill.X + 24, Y: pill.Y, W: pill.W - 28, H: pill.H}, uiAlignLeft, 0)
	}

	nameID := fmt.Sprintf("on.p%d.name", slot)
	focused := g.customNameFocus == slot+1
	placeholder := trf("lobby.card.name_placeholder", "n", slot+1)
	if waiting {
		placeholder = tr("lobby.card.waiting_placeholder")
	}
	if ctx.TextField(nameID, Rect{X: x, Y: r.Y + 48, W: w, H: 32}, cfg.Name, placeholder, focused, !editable,
		tr("lobby.card.name"), tr("lobby.card.name.info")) {
		g.customLocalActivate(menuHitPlayerColorBase + 500 + slot)
	}
	if focused && ctx.PressedOutside(nameID) {
		g.customNameFocus = 0
	}

	if empty {
		if ctx.drawing() {
			uiText(ctx.dst, tr("lobby.card.slot_empty"), true, uiSizeSection, uiTextDark, x, r.Y+160, uiAlignLeft)
			body := tr("lobby.card.empty_guest")
			if host {
				body = tr("lobby.card.empty_host")
			}
			if g.onlineCampaign {
				body = tr("lobby.card.empty_campaign")
			}
			uiParagraph(ctx.dst, body, false, uiSizeBody, uiTextMutedDk, x, r.Y+192, w, 19, 4)
		}
		if host && slot > 0 {
			if ctx.Button(fmt.Sprintf("on.p%d.open", slot), Rect{X: x, Y: r.Y + 318, W: w, H: 40}, tr("lobby.card.open_slot"), uiButtonOpts{Kind: uiButtonPrimary, Size: uiSizeBody,
				InfoTitle: tr("lobby.card.open_slot"), InfoBody: tr("lobby.card.open_slot.info")}) {
				g.customLocalActivate(playerSlotHit(slot, playerSlotActionHuman))
			}
			if !g.onlineCampaign && ctx.Button(fmt.Sprintf("on.p%d.addai", slot), Rect{X: x, Y: r.Y + 366, W: w, H: 40}, tr("lobby.card.add_ai"), uiButtonOpts{Size: uiSizeBody,
				InfoTitle: tr("lobby.card.add_ai"), InfoBody: tr("lobby.card.add_ai.info")}) {
				g.customLocalActivate(playerSlotHit(slot, playerSlotActionAI))
			}
		}
		return
	}

	if ctx.drawing() {
		preview := Rect{X: x, Y: r.Y + 124, W: w, H: 100}
		uiFillRound(ctx.dst, preview, 6, uiPaperShade)
		if waiting {
			uiParagraph(ctx.dst, tr("lobby.card.waiting_join"), true, uiSizeBody, uiTextMutedDk, preview.X+12, preview.Y+34, preview.W-24, 19, 3)
		} else {
			g.drawSetupPreviewIn(ctx.dst, cfg, uiInset(preview, 6), 1)
			gear := migrateLegacyGearPerk(cfg)
			rows := [][2]string{
				{tr("lobby.card.gun"), weaponDisplayName(cfg.Gun)},
				{tr("lobby.card.perk"), onlinePerkName(gear.Perk)},
				{tr("lobby.card.ability"), abilityName(gear.Ability)},
				{tr("lobby.card.grenade"), strings.ToUpper(throwableName(cfg.Throwable))},
			}
			for i, row := range rows {
				mid := r.Y + 240 + float64(i)*18
				uiText(ctx.dst, row[0], true, uiSizeHint, uiTextMutedDk, x, mid, uiAlignLeft)
				uiText(ctx.dst, uiFit(strings.ToUpper(row[1]), true, uiSizeHint, w-62), true, uiSizeHint, uiTextDark, x+62, mid, uiAlignLeft)
			}
		}
	}

	if g.customMode == SourceGameModeTeams && !waiting {
		team := 0
		if cfg.Team == 2 {
			team = 1
		}
		if v := ctx.Segmented(fmt.Sprintf("on.p%d.team", slot), Rect{X: x, Y: r.Y + 310, W: w, H: 28}, []string{tr("lobby.card.team_a"), tr("lobby.card.team_b")}, team, !editable,
			tr("lobby.card.team"), tr("lobby.card.team.info")); v != team {
			g.customLocalActivate(customTeamHit(slot, v+1))
		}
	} else if ctx.drawing() && !waiting {
		hint := tr("lobby.card.read_only")
		switch {
		case editable && mine:
			hint = tr("lobby.card.your_character")
		case editable:
			hint = tr("lobby.card.you_control")
		case cfg.Type == 2:
			hint = tr("lobby.card.bot_loadout")
		}
		uiText(ctx.dst, hint, true, uiSizeHint, uiTextMutedDk, x, r.Y+324, uiAlignLeft)
	}

	editInfo := tr("lobby.card.edit.info")
	if !editable {
		editInfo = tr("lobby.card.edit.info_locked")
	}
	if ctx.Button(fmt.Sprintf("on.p%d.edit", slot), Rect{X: x, Y: r.Y + 346, W: w, H: 34}, tr("lobby.card.edit"), uiButtonOpts{Size: uiSizeBody, Disabled: !editable || waiting,
		InfoTitle: tr("lobby.card.edit"), InfoBody: editInfo}) {
		g.openCustomLoadout(slot)
	}
	if host && slot > 0 {
		label, info := tr("lobby.card.close_slot"), tr("lobby.card.close_slot.info")
		switch {
		case cfg.Type == 2:
			label, info = tr("lobby.card.remove_bot"), tr("lobby.card.remove_bot.info")
		case g.onlinePlayerSlots[slot]:
			label, info = tr("lobby.card.kick"), tr("lobby.card.kick.info")
		}
		if ctx.Button(fmt.Sprintf("on.p%d.remove", slot), Rect{X: x, Y: r.Y + 386, W: w, H: 32}, label, uiButtonOpts{Kind: uiButtonDanger, Size: uiSizeBody,
			InfoTitle: label, InfoBody: info}) {
			g.closeCustomLoadout()
			g.customLocalActivate(menuHitCustomV2SlotRemoveBase + slot)
		}
	}
}

// ---------------------------------------------------------------------------
// Online rules modals (host). Every control sends the old overlay's code
// through activateOnlineLobbyHit.

// onlineBlockedShade tints a blocklist tile's art red when it is blocked.
func onlineBlockedShade(dst *ebiten.Image, r Rect, blocked bool) {
	if blocked {
		uiFillRound(dst, r, 4, uiWithAlpha(uiDanger, 0.22))
	}
}

func onlineBoolIndex(v bool) int {
	if v {
		return 1
	}
	return 0
}

func onlineFixedMapLabel(mapValue int) string {
	if mapValue == 0 {
		return tr("common.random")
	}
	return strings.ToUpper(onlineMapNumberLabel(mapValue))
}

var onlineMapRotationLabels = []string{"rules.maprot.fixed", "rules.maprot.random_gm1", "rules.maprot.random_gm2", "rules.maprot.random_all"}
var onlineWeaponModeLabels = []string{"rules.weapon.all", "rules.weapon.only_one", "rules.weapon.blocklist"}

// trList translates a list of ids (segment labels).
func trList(ids []string) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = tr(id)
	}
	return out
}

func (g *Game) buildOnlineRulesModal(ctx *uiCtx) {
	m := onlineRulesModalRect
	ctx.BeginModal(m, tr("rules.title"))
	if ctx.drawing() {
		uiText(ctx.dst, tr("rules.intro"), false, uiSizeBody, uiTextMutedDk, m.X+14, m.Y+52, uiAlignLeft)
	}
	labelX, ctrlX := m.X+20, m.X+220
	row := func(i int) float64 { return m.Y + 78 + float64(i)*56 }
	label := func(i int, s string) {
		if ctx.drawing() {
			uiText(ctx.dst, s, true, uiSizeButton, uiTextDark, labelX, row(i)+18, uiAlignLeft)
		}
	}

	label(0, tr("rules.maprot"))
	if v := ctx.Segmented("on.rules.maprot", Rect{X: ctrlX, Y: row(0), W: 440, H: 36}, trList(onlineMapRotationLabels), g.onlineMapRotation, false,
		tr("rules.maprot"), tr("rules.maprot.info")); v != g.onlineMapRotation {
		g.activateOnlineLobbyHit(menuHitOnlineRuleMapChoiceBase + v)
	}
	if g.onlineMapRotation == onlineMapFixed {
		if ctx.Button("on.rules.fixedmap", Rect{X: ctrlX + 452, Y: row(0), W: m.X + m.W - 20 - (ctrlX + 452), H: 36}, trf("rules.fixed_map.button", "map", onlineFixedMapLabel(g.customMap)), uiButtonOpts{Size: uiSizeBody,
			InfoTitle: tr("rules.fixed_map"), InfoBody: tr("rules.fixed_map.info")}) {
			g.activateOnlineLobbyHit(menuHitOnlineRuleFixedMapPicker)
		}
	}
	if ctx.drawing() && g.customSeriesPlaylistConfigured {
		uiText(ctx.dst, tr("rules.playlist_note"), false, uiSizeHint, uiTextMutedDk, ctrlX, row(0)+46, uiAlignLeft)
	}

	label(1, tr("rules.weapon"))
	if v := ctx.Segmented("on.rules.weapon", Rect{X: ctrlX, Y: row(1), W: 440, H: 36}, trList(onlineWeaponModeLabels), g.onlineWeaponMode, false,
		tr("rules.weapon"), tr("rules.weapon.info")); v != g.onlineWeaponMode {
		g.activateOnlineLobbyHit(menuHitOnlineRuleWeaponChoiceBase + v)
	}
	sideR := Rect{X: ctrlX + 452, Y: row(1), W: m.X + m.W - 20 - (ctrlX + 452), H: 36}
	switch g.onlineWeaponMode {
	case onlineWeaponsOnlyOne:
		if ctx.Button("on.rules.onlyweapon", sideR, strings.ToUpper(weaponDisplayName(g.onlineOnlyWeapon)), uiButtonOpts{Size: uiSizeBody,
			InfoTitle: tr("rules.only_weapon"), InfoBody: tr("rules.only_weapon.info")}) {
			g.activateOnlineLobbyHit(menuHitOnlineRuleOnlyWeaponPicker)
		}
	case onlineWeaponsBlocklist:
		if ctx.Button("on.rules.blocklist", sideR, trf("rules.weapon_blocklist.button", "n", g.blockedOnlineWeaponCount()), uiButtonOpts{Size: uiSizeBody,
			InfoTitle: tr("rules.weapon_blocklist"), InfoBody: tr("rules.weapon_blocklist.info")}) {
			g.activateOnlineLobbyHit(menuHitOnlineRuleBlocklist)
		}
	}

	label(2, tr("rules.perks"))
	// Segmented OFF / ON: the Toggle pill is made for ink, the modal is paper.
	if v := ctx.Segmented("on.rules.perks", Rect{X: ctrlX, Y: row(2), W: 200, H: 36}, []string{tr("common.off"), tr("common.on")}, onlineBoolIndex(g.onlinePerksEnabled), false,
		tr("rules.perks"), tr("rules.perks.info")); v != onlineBoolIndex(g.onlinePerksEnabled) {
		g.activateOnlineLobbyHit(menuHitOnlineRulePerks)
	}
	if ctx.Button("on.rules.perkblock", Rect{X: ctrlX + 220, Y: row(2), W: 300, H: 36},
		trf("rules.perk_blocklist.button", "n", g.blockedOnlinePerkCount()+g.blockedOnlineAbilityCount()), uiButtonOpts{Size: uiSizeBody,
			InfoTitle: tr("rules.perk_blocklist"), InfoBody: tr("rules.perk_blocklist.info")}) {
		g.activateOnlineLobbyHit(menuHitOnlineRulePerkBlocklist)
	}

	label(3, tr("rules.powerups"))
	if v := ctx.Segmented("on.rules.powerups", Rect{X: ctrlX, Y: row(3), W: 200, H: 36}, []string{tr("common.off"), tr("common.on")}, onlineBoolIndex(g.onlinePowerupsEnabled), false,
		tr("rules.powerups"), tr("rules.powerups.info")); v != onlineBoolIndex(g.onlinePowerupsEnabled) {
		g.activateOnlineLobbyHit(menuHitOnlineRulePowerups)
	}

	if ctx.drawing() {
		title, body := ctx.FocusInfo()
		if body == "" {
			title, body = tr("rules.title"), tr("rules.focus_hint")
		}
		uiText(ctx.dst, title, true, uiSizeBody, uiTextDark, m.X+20, m.Y+m.H-82, uiAlignLeft)
		uiParagraph(ctx.dst, body, false, uiSizeBody, uiTextMutedDk, m.X+20, m.Y+m.H-60, m.W-40-220, 19, 2)
	}
	if ctx.Button("on.rules.done", Rect{X: m.X + m.W - 220, Y: m.Y + m.H - 64, W: 200, H: 44}, tr("common.done"), uiButtonOpts{Kind: uiButtonPrimary}) {
		g.activateOnlineLobbyHit(menuHitOnlineOverlayBack)
	}
	ctx.EndModal()
	if ctx.Back() {
		g.activateOnlineLobbyHit(menuHitOnlineOverlayBack)
	}
}

// buildOnlinePagedGrid lays one page of tiles out and wires PREV / NEXT.
func buildOnlinePagedGrid(ctx *uiCtx, m Rect, count, page, maxPage, cols, rows int, prevCode, nextCode int, act func(code int), tile func(i int, r Rect)) {
	area := Rect{X: m.X + 20, Y: m.Y + 70, W: m.W - 40, H: m.H - 70 - 80}
	const gap = 8.0
	w := (area.W - float64(cols-1)*gap) / float64(cols)
	h := (area.H - float64(rows-1)*gap) / float64(rows)
	for i := 0; i < count; i++ {
		tile(i, Rect{X: area.X + float64(i%cols)*(w+gap), Y: area.Y + float64(i/cols)*(h+gap), W: w, H: h})
	}
	if maxPage <= 0 {
		return
	}
	y := m.Y + m.H - 64
	if ctx.Button("on.page.prev", Rect{X: m.X + 20, Y: y, W: 150, H: 44}, tr("rules.page.prev"), uiButtonOpts{Size: uiSizeBody, Disabled: page <= 0}) {
		act(prevCode)
	}
	if ctx.drawing() {
		uiText(ctx.dst, trf("rules.page", "page", page+1, "pages", maxPage+1), true, uiSizeBody, uiTextDark, m.X+250, y+22, uiAlignCenter)
	}
	if ctx.Button("on.page.next", Rect{X: m.X + 330, Y: y, W: 150, H: 44}, tr("rules.page.next"), uiButtonOpts{Size: uiSizeBody, Disabled: page >= maxPage}) {
		act(nextCode)
	}
}

func (g *Game) buildOnlinePickerModal(ctx *uiCtx) {
	m := onlineRulesModalRect
	picker := g.onlineVisualPicker
	ctx.BeginModal(m, onlineVisualPickerTitle(picker))
	items := g.onlineVisualPagedItems()
	pageSize := g.onlineVisualPageSize()
	start := g.onlineVisualPage * pageSize
	count := len(items) - start
	if count > pageSize {
		count = pageSize
	}
	if count < 0 {
		count = 0
	}
	cols, rows := 6, 4
	if picker == onlineVisualFixedMap {
		cols, rows = 4, 3
	}
	buildOnlinePagedGrid(ctx, m, count, g.onlineVisualPage, g.onlineVisualMaxPage(), cols, rows, menuHitOnlineVisualPrevPage, menuHitOnlineVisualNextPage, g.activateOnlineLobbyHit,
		func(i int, r Rect) {
			n := items[start+i]
			label := strings.ToUpper(weaponDisplayName(n))
			selected := g.onlineOnlyWeapon == n
			art := func(dst *ebiten.Image, inner Rect) { g.drawOnlineWeaponThumb(dst, n, inner) }
			if picker == onlineVisualFixedMap {
				label = strings.ToUpper(onlineMapNumberLabel(n))
				selected = g.customMap == n
				art = func(dst *ebiten.Image, inner Rect) { g.drawOnlineMapThumb(dst, n, inner) }
			}
			if ctx.Tile(fmt.Sprintf("on.pick.%d", n), r, label, uiTileOpts{Selected: selected, InfoTitle: label, Art: art}) {
				g.activateOnlineLobbyHit(onlineVisualChoiceHit(i))
			}
		})
	if ctx.Button("on.pick.back", Rect{X: m.X + m.W - 220, Y: m.Y + m.H - 64, W: 200, H: 44}, tr("rules.back_to_rules"), uiButtonOpts{Kind: uiButtonPrimary}) {
		g.activateOnlineLobbyHit(menuHitOnlineOverlayBack)
	}
	ctx.EndModal()
	if ctx.Back() {
		g.activateOnlineLobbyHit(menuHitOnlineOverlayBack)
	}
}

func (g *Game) buildOnlineWeaponBlocklistModal(ctx *uiCtx) {
	m := onlineRulesModalRect
	ctx.BeginModal(m, trf("rules.weapon_blocklist.title", "n", g.blockedOnlineWeaponCount()))
	if ctx.drawing() {
		uiText(ctx.dst, tr("rules.weapon_blocklist.intro"), false, uiSizeBody, uiTextMutedDk, m.X+14, m.Y+52, uiAlignLeft)
	}
	weapons := onlineAllWeaponNumbers()
	start := g.onlineBlocklistPage * 24
	count := len(weapons) - start
	if count > 24 {
		count = 24
	}
	if count < 0 {
		count = 0
	}
	buildOnlinePagedGrid(ctx, m, count, g.onlineBlocklistPage, g.onlineBlocklistMaxPage(), 6, 4, menuHitOnlineBlockPrevPage, menuHitOnlineBlockNextPage, g.activateOnlineLobbyHit,
		func(i int, r Rect) {
			n := weapons[start+i]
			blocked := n > 0 && n < len(g.onlineBlockedWeapons) && g.onlineBlockedWeapons[n]
			label := strings.ToUpper(weaponDisplayName(n))
			info := tr("rules.block.allowed")
			if blocked {
				info = tr("rules.block.blocked")
			}
			if ctx.Tile(fmt.Sprintf("on.block.%d", n), r, label, uiTileOpts{Locked: blocked, InfoTitle: label, InfoBody: info,
				Art: func(dst *ebiten.Image, inner Rect) {
					g.drawOnlineWeaponThumb(dst, n, inner)
					onlineBlockedShade(dst, inner, blocked)
				}}) {
				g.activateOnlineLobbyHit(menuHitOnlineBlockBase + start + i)
			}
		})
	if ctx.Button("on.block.back", Rect{X: m.X + m.W - 220, Y: m.Y + m.H - 64, W: 200, H: 44}, tr("rules.back_to_rules"), uiButtonOpts{Kind: uiButtonPrimary}) {
		g.activateOnlineLobbyHit(menuHitOnlineOverlayBack)
	}
	ctx.EndModal()
	if ctx.Back() {
		g.activateOnlineLobbyHit(menuHitOnlineOverlayBack)
	}
}

func (g *Game) buildOnlinePerkBlocklistModal(ctx *uiCtx) {
	m := onlineRulesModalRect
	ctx.BeginModal(m, trf("rules.perk_blocklist.title", "n", g.blockedOnlinePerkCount()+g.blockedOnlineAbilityCount()))
	if ctx.drawing() {
		uiText(ctx.dst, tr("rules.perk_blocklist.intro"), false, uiSizeBody, uiTextMutedDk, m.X+14, m.Y+52, uiAlignLeft)
		uiText(ctx.dst, tr("rules.perk_blocklist.perks"), true, uiSizeButton, uiTextDark, m.X+20, m.Y+82, uiAlignLeft)
	}
	const gap = 8.0
	perks := selectablePerkNumbers()
	cols := 5
	w := (m.W - 40 - float64(cols-1)*gap) / float64(cols)
	for i, perk := range perks {
		r := Rect{X: m.X + 20 + float64(i%cols)*(w+gap), Y: m.Y + 98 + float64(i/cols)*(72+gap), W: w, H: 72}
		blocked := perk < len(g.onlineBlockedPerks) && g.onlineBlockedPerks[perk]
		label := strings.ToUpper(onlinePerkName(perk))
		if ctx.Tile(fmt.Sprintf("on.perkblock.%d", perk), r, label, uiTileOpts{Locked: blocked, InfoTitle: label, InfoBody: loadoutPerkInfo[perk],
			Art: func(dst *ebiten.Image, inner Rect) {
				g.drawLoadoutPerkArt(dst, perk, inner)
				onlineBlockedShade(dst, inner, blocked)
			}}) {
			g.activateOnlineLobbyHit(menuHitOnlinePerkBase + perk)
		}
	}
	perkRows := (len(perks) + cols - 1) / cols
	y := m.Y + 98 + float64(perkRows)*(72+gap) + 8
	if ctx.drawing() {
		uiText(ctx.dst, tr("rules.perk_blocklist.abilities"), true, uiSizeButton, uiTextDark, m.X+20, y, uiAlignLeft)
	}
	abilities := realAbilityNumbers()
	acols := 7
	aw := (m.W - 40 - float64(acols-1)*gap) / float64(acols)
	for i, ability := range abilities {
		r := Rect{X: m.X + 20 + float64(i%acols)*(aw+gap), Y: y + 16 + float64(i/acols)*(56+gap), W: aw, H: 56}
		blocked := ability < len(g.onlineBlockedAbilities) && g.onlineBlockedAbilities[ability]
		label := strings.ToUpper(abilityName(ability))
		if ctx.Tile(fmt.Sprintf("on.abilityblock.%d", ability), r, label, uiTileOpts{Locked: blocked, InfoTitle: label,
			Art: func(dst *ebiten.Image, inner Rect) {
				drawAbilityIcon(dst, ability, inner.X+inner.W/2, inner.Y+inner.H/2, 10, 1)
				onlineBlockedShade(dst, inner, blocked)
			}}) {
			g.activateOnlineLobbyHit(menuHitOnlineAbilityBase + ability)
		}
	}
	if ctx.Button("on.perkblock.back", Rect{X: m.X + m.W - 220, Y: m.Y + m.H - 64, W: 200, H: 44}, tr("rules.back_to_rules"), uiButtonOpts{Kind: uiButtonPrimary}) {
		g.activateOnlineLobbyHit(menuHitOnlineOverlayBack)
	}
	ctx.EndModal()
	if ctx.Back() {
		g.activateOnlineLobbyHit(menuHitOnlineOverlayBack)
	}
}
