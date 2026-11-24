package game

import (
	"fmt"
	"strings"

	"github.com/hajimehoshi/ebiten/v2"
)

// Local Custom Game ("VERSUS"), rebuilt with the Mayhem UI kit: tabs MATCH /
// MAPS / PLAYERS, the modifiers and chaos setup as modals. Every action goes
// through the existing activation API (activateCustomV2Hit and friends), so
// the match state, CustomPlayerConfig and slot semantics are exactly the ones
// the online host setup shares. The online server browser, host setup and
// lobby (online_browser_menu.go, online_lobby_menu.go) reuse these builders.
//
// EDIT LOADOUT opens the full-screen Loadout screen (loadout_menu.go), which
// writes through the same player-editor activation codes.

// customLocalTabKeys are the tab widget ids (the old English labels, so the
// ids stay the same in every language); customLocalTabLabels are the texts.
var customLocalTabKeys = []string{"MATCH", "MAPS", "PLAYERS"}

func customLocalTabLabels() []string {
	return []string{tr("cust.tab.match"), tr("cust.tab.maps"), tr("cust.tab.players")}
}

var (
	customLocalTabPages = [3]int{customPageGame, customPageMaps, customPagePlayers}
	customLocalTabCodes = [3]int{menuHitCustomV2TabMatch, menuHitCustomV2TabPlaylist, menuHitCustomV2TabPlayers}
)

var (
	customLocalTabBarRect   = Rect{X: 470, Y: 30, W: 410, H: 40}
	customLocalModePanel    = Rect{X: uiMargin, Y: uiContentTop, W: 280, H: uiContentBottom - uiContentTop}
	customLocalSettingPanel = Rect{X: 316, Y: uiContentTop, W: 564, H: uiContentBottom - uiContentTop}
	customLocalRoundPanel   = Rect{X: uiMargin, Y: uiContentTop, W: 300, H: uiContentBottom - uiContentTop}
	customLocalRoundList    = Rect{X: 30, Y: 136, W: 280, H: 9 * 32}
	customLocalMapPanel     = Rect{X: 336, Y: uiContentTop, W: 544, H: uiContentBottom - uiContentTop}
	customLocalMapSetRect   = Rect{X: 350, Y: 136, W: 180, H: 34}
	customLocalApplyAllRect = Rect{X: 666, Y: 136, W: 200, H: 34}
	customLocalModalRect    = Rect{X: 30, Y: 26, W: 840, H: 548}
)

const (
	customLocalMapCols  = 5
	customLocalMapTileH = 92.0
)

func customLocalTabIndex(page int) int {
	for i, p := range customLocalTabPages {
		if p == page {
			return i
		}
	}
	return 0
}

func customLocalModeRect(i int) Rect {
	return Rect{X: customLocalModePanel.X + 14, Y: customLocalModePanel.Y + 48 + float64(i)*56, W: customLocalModePanel.W - 28, H: 48}
}

func customLocalSettingRow(i int) Rect {
	return Rect{X: customLocalSettingPanel.X + 14, Y: 196 + float64(i)*46, W: customLocalSettingPanel.W - 28, H: 40}
}

func customLocalMapTileRect(i int) Rect {
	w := (customLocalMapPanel.W - 28 - float64(customLocalMapCols-1)*8) / customLocalMapCols
	col, row := i%customLocalMapCols, i/customLocalMapCols
	return Rect{X: customLocalMapPanel.X + 14 + float64(col)*(w+8), Y: 182 + float64(row)*(customLocalMapTileH+8), W: w, H: customLocalMapTileH}
}

// customLocalCardRect is a PLAYERS column (the classic card's column,
// cardX = 20 + slot*220, 200 wide).
func customLocalCardRect(slot int) Rect {
	return Rect{X: 20 + float64(slot)*220, Y: uiContentTop, W: 200, H: uiContentBottom - uiContentTop}
}

func customLocalTypeIndex(t int) int {
	switch t {
	case 1:
		return 0
	case 2:
		return 1
	default:
		return 2
	}
}

var customLocalTypeActions = [3]int{playerSlotActionHuman, playerSlotActionAI, playerSlotActionClear}

// ---------------------------------------------------------------------------
// Update / draw entry points

func (g *Game) updateCustomLocalMenu() {
	g.updateCustomWarning()
	// A focused text field owns the keyboard for the whole frame, including
	// the Enter/Esc that ends the edit (typed Q/E must not switch tabs), so
	// the filter is decided before the text input can end the edit.
	textFocus := g.customLocalTextFocus()
	if g.customPage == customPageGame {
		g.updateCustomLivesInput()
	}
	if g.customPage == customPagePlayers {
		g.customMenuX = 0
		g.updateCustomNameInput()
	}
	g.updateCustomV2MapThumbPreload()
	in := g.readUIInput(&g.customUI)
	if textFocus {
		in = in.pointerOnly()
	}
	g.runCustomLocalUpdate(in)
}

func (g *Game) customLocalTextFocus() bool { return g.customNameFocus > 0 || g.customLivesFocus }

// runCustomLocalUpdate is one update pass for a frame of input (tests drive it).
func (g *Game) runCustomLocalUpdate(in uiInput) {
	ctx := g.customUI.begin(uiPassUpdate, nil, in)
	g.buildCustomLocal(ctx)
	ctx.end()
}

func (g *Game) drawCustomLocalMenu(screen *ebiten.Image) {
	ctx := g.customUI.begin(uiPassDraw, screen, uiInput{X: g.uiLastCursorX, Y: g.uiLastCursorY})
	g.buildCustomLocal(ctx)
	ctx.end()
}

// drawCustomGameMenu routes screenCustomGame drawing like updateCustomGameMenu.
func (g *Game) drawCustomGameMenu(screen *ebiten.Image) {
	if g.customOnlineMode || g.customNetworkOpen {
		g.drawOnlineCustomGame(screen)
		return
	}
	g.drawCustomLocalMenu(screen)
}

// customLocalActivate runs an existing Custom Game action and turns the
// source warnings (lives / player count) into toasts.
func (g *Game) customLocalActivate(code int) {
	if g.onlineLobbyIsClient() {
		// A guest only ever edits its own slot (the old client click path).
		g.onlineClientActivate(code)
		return
	}
	before := g.customWarningFrame
	g.activateCustomV2Hit(code)
	if g.customWarningFrame == 2 && before != 2 {
		switch g.customWarning {
		case 1:
			g.customUI.pushToast(tr("cust.warn.lives"), uiToastWarning)
		case 2:
			g.customUI.pushToast(tr("cust.warn.players"), uiToastWarning)
		}
	}
}

// ---------------------------------------------------------------------------
// Screen

func (g *Game) customLocalBreadcrumb() string {
	parts := []string{tr("cust.crumb.main_menu"), tr("cust.crumb.versus"), developedModeTitle(g.customMode)}
	if modeHasLives(g.customMode) {
		parts = append(parts, trn("cust.crumb.lives", g.customLives))
	}
	parts = append(parts, trn("cust.crumb.rounds", clampCustomSeriesRounds(g.customSeriesRounds)))
	return strings.Join(parts, "  /  ")
}

func (g *Game) buildCustomLocal(ctx *uiCtx) {
	ctx.Page(0.92)
	if g.customLoadoutSlot > 0 {
		if g.loadoutOpen() && !g.customRulesOpen {
			g.buildCustomLoadout(ctx)
			return
		}
		// The slot was emptied or the page changed under the loadout.
		g.customLoadoutSlot = 0
	}
	ctx.Header(tr("cust.title"), g.customLocalBreadcrumb())
	tab := customLocalTabIndex(g.customPage)
	if t := ctx.TabBarIDs("cust.tabs", customLocalTabBarRect, customLocalTabKeys, customLocalTabLabels(), tab); t != tab {
		g.closeCustomLoadout()
		g.customLivesFocus = false
		g.customLocalActivate(customLocalTabCodes[t])
	}

	switch g.customPage {
	case customPageMaps:
		g.buildCustomLocalMaps(ctx)
	case customPagePlayers:
		g.buildCustomLocalPlayers(ctx)
	default:
		g.buildCustomLocalMatch(ctx, false)
	}

	backLabel, nextLabel := tr("common.back"), tr("cust.start_match")
	switch g.customPage {
	case customPageGame:
		backLabel, nextLabel = tr("cust.crumb.main_menu"), tr("cust.next_maps")
	case customPageMaps:
		nextLabel = tr("cust.next_players")
	}
	if ctx.Button("cust.back", uiActionBackRect(), backLabel, uiButtonOpts{InfoTitle: backLabel}) {
		g.customLocalBack()
		return
	}
	if ctx.Button("cust.next", uiActionPrimaryRect(220), nextLabel, uiButtonOpts{Kind: uiButtonPrimary, InfoTitle: nextLabel}) {
		g.closeCustomLoadout()
		g.customLivesFocus = false
		g.customLocalActivate(menuHitCustomV2Start)
	}

	ctx.KeyHintBar([]uiKeyHint{{"ESC", tr("cust.key.back")}, {"UP/DOWN", tr("cust.key.move")}, {"LEFT/RIGHT", tr("cust.key.change")}, {"ENTER", tr("cust.key.select")}, {"Q", tr("cust.key.prev_tab")}, {"E", tr("cust.key.next_tab")}})
	ctx.Toasts()

	if g.customRulesOpen {
		if g.customChaosOpen {
			g.buildCustomLocalChaos(ctx)
		} else {
			g.buildCustomLocalModifiers(ctx)
		}
		return
	}
	if ctx.Back() {
		g.customLocalBack()
	}
}

func (g *Game) customLocalBack() {
	g.closeCustomLoadout()
	g.customLivesFocus = false
	if g.customPage == customPageGame {
		g.customUI.reset()
	}
	g.customLocalActivate(menuHitCustomV2Back)
}

// ---------------------------------------------------------------------------
// MATCH

func (g *Game) customRulesSummary() string {
	if g.customPerRoundRules {
		return trn("cust.rules.per_round", clampCustomSeriesRounds(g.customSeriesRounds))
	}
	if g.customRandomRules {
		return trf("cust.rules.random", "n", g.customRandomCountForEdit())
	}
	count := 0
	for id := 1; id <= customModifierJetpacks; id++ {
		if g.customModifierEnabledForEdit(id) {
			count++
		}
	}
	if count == 0 {
		return tr("common.none")
	}
	return trn("cust.rules.active", count)
}

func (g *Game) customChaosSummary() string {
	if !g.customChaosEnabled {
		return tr("common.off")
	}
	return trn("cust.chaos.summary", g.chaosSelectedCount(), "s", g.customChaosInterval)
}

// buildCustomLocalMatch is the MATCH tab. online adds the host's ONLINE
// RULES row (the online lobby uses ctx.readOnly for guests).
func (g *Game) buildCustomLocalMatch(ctx *uiCtx, online bool) {
	ctx.Panel(customLocalModePanel, tr("cust.game_mode"))
	for i, row := range customV2ModeRows {
		desc := strings.Join(developedModeDescription(row.mode), " ")
		label := developedModeTitle(row.mode)
		if ctx.Button(fmt.Sprintf("cust.mode.%d", row.mode), customLocalModeRect(i), label, uiButtonOpts{
			Selected: g.customMode == row.mode, InfoTitle: label, InfoBody: desc}) {
			g.customLocalActivate(menuHitModeBase + row.mode)
		}
	}

	panel := customLocalSettingPanel
	ctx.Panel(panel, "")
	if ctx.drawing() {
		uiText(ctx.dst, developedModeTitle(g.customMode), true, uiSizeSection, uiTextLight, panel.X+14, panel.Y+26, uiAlignLeft)
		uiParagraph(ctx.dst, strings.Join(developedModeDescription(g.customMode), " "), false, uiSizeBody, uiTextMuted, panel.X+14, panel.Y+56, panel.W-28, 20, 2)
	}

	// LIVES: stepper, the number itself is a typed field (source inputlives).
	ctrl := ctx.SettingRow(customLocalSettingRow(0), tr("cust.lives"), "cust.lives", 190)
	stepR := Rect{X: ctrl.X, Y: ctrl.Y, W: 200, H: ctrl.H}
	if modeHasLives(g.customMode) {
		value := fmt.Sprintf("%d", g.customLives)
		if g.customLivesFocus {
			value += "_"
		}
		if d := ctx.Stepper("cust.lives", stepR, value, g.customLives > 1, g.customLives < 99999, false,
			tr("cust.lives"), tr("cust.lives.info")); d != 0 {
			if d < 0 {
				g.customLocalActivate(menuHitModeLivesMinus)
			} else {
				g.customLocalActivate(menuHitModeLivesPlus)
			}
		}
		if x, y, ok := ctx.ClickedAt("cust.lives"); ok && (Rect{X: stepR.X + 40, Y: stepR.Y, W: stepR.W - 80, H: stepR.H}).Contains(x, y) {
			g.customLocalActivate(menuHitModeLives)
		}
		if g.customLivesFocus && ctx.PressedOutside("cust.lives") {
			g.customLivesFocus = false
		}
		if !ctx.readOnly {
			ctx.Label(tr("cust.lives.type_hint"), false, uiSizeHint, uiTextMuted, stepR.X+stepR.W+12, stepR.Y+stepR.H/2, uiAlignLeft)
		}
	} else {
		rule := tr("cust.set_by_mode")
		if g.customMode == SourceGameModeSurvival {
			rule = trf("cust.set_by_mode.n", "n", 10)
		}
		ctx.Label(rule, true, uiSizeBody, uiTextMuted, ctrl.X+4, ctrl.Y+ctrl.H/2, uiAlignLeft)
	}

	ctrl = ctx.SettingRow(customLocalSettingRow(1), tr("cust.rounds"), "cust.rounds", 190)
	stepR = Rect{X: ctrl.X, Y: ctrl.Y, W: 200, H: ctrl.H}
	rounds := clampCustomSeriesRounds(g.customSeriesRounds)
	if d := ctx.Stepper("cust.rounds", stepR, fmt.Sprintf("%d", rounds), rounds > 1, rounds < customSeriesMaxRounds, false,
		tr("cust.rounds"), tr("cust.rounds.info")); d != 0 {
		if d < 0 {
			g.customLocalActivate(menuHitModeRoundsMinus)
		} else {
			g.customLocalActivate(menuHitModeRoundsPlus)
		}
		g.ensureCustomPlaylistState()
	}
	ctx.Label(tr("cust.rounds.hint"), false, uiSizeHint, uiTextMuted, stepR.X+stepR.W+12, stepR.Y+stepR.H/2, uiAlignLeft)

	g.customLocalToggleRow(ctx, 2, tr("cust.crates"), "cust.crates", modeHasCrateToggle(g.customMode), g.CrateON, menuHitModeCrates,
		tr("cust.crates.info"), g.customMode == SourceGameModeSurvival)
	g.customLocalToggleRow(ctx, 3, tr("cust.pickups"), "cust.pickups", modeHasPickupToggle(g.customMode), g.PowerON, menuHitModePickups,
		tr("cust.pickups.info"), false)

	ctrl = ctx.SettingRow(customLocalSettingRow(4), tr("cust.modifiers"), "cust.modifiers", 190)
	ctx.Label(g.customRulesSummary(), true, uiSizeBody, uiTextLight, ctrl.X+4, ctrl.Y+ctrl.H/2, uiAlignLeft)
	if ctx.Button("cust.modifiers", Rect{X: ctrl.X + ctrl.W - 140, Y: ctrl.Y, W: 140, H: ctrl.H}, tr("cust.modifiers.configure"), uiButtonOpts{Size: uiSizeBody,
		InfoTitle: tr("cust.modifiers"), InfoBody: tr("cust.modifiers.info")}) {
		g.customLivesFocus = false
		g.customLocalActivate(menuHitCustomModifiersOpen)
	}

	ctrl = ctx.SettingRow(customLocalSettingRow(5), tr("cust.chaos"), "cust.chaos", 190)
	ctx.Label(g.customChaosSummary(), true, uiSizeBody, uiTextLight, ctrl.X+4, ctrl.Y+ctrl.H/2, uiAlignLeft)
	if ctx.Button("cust.chaos", Rect{X: ctrl.X + ctrl.W - 140, Y: ctrl.Y, W: 140, H: ctrl.H}, tr("cust.chaos.setup"), uiButtonOpts{Size: uiSizeBody,
		InfoTitle: tr("cust.chaos"), InfoBody: tr("cust.chaos.info")}) {
		g.customLivesFocus = false
		g.customLocalActivate(menuHitCustomModifiersOpen)
		g.customLocalActivate(menuHitChaosSetup)
	}

	if online {
		g.buildOnlineRulesRow(ctx, customLocalSettingRow(6))
		return
	}
	if ctx.drawing() {
		_, body := ctx.FocusInfo()
		if body != "" {
			uiParagraph(ctx.dst, body, false, uiSizeHint, uiTextMuted, panel.X+16, 484, panel.W-32, 17, 2)
		}
	}
}

func (g *Game) customLocalToggleRow(ctx *uiCtx, row int, label, id string, available, on bool, code int, info string, forcedOn bool) {
	ctrl := ctx.SettingRow(customLocalSettingRow(row), label, id, 190)
	if !available {
		state := tr("cust.off_by_mode")
		if forcedOn {
			state = tr("cust.on_by_mode")
		}
		ctx.Label(state, true, uiSizeBody, uiTextMuted, ctrl.X+4, ctrl.Y+ctrl.H/2, uiAlignLeft)
		return
	}
	if v := ctx.Toggle(id, Rect{X: ctrl.X, Y: ctrl.Y, W: 200, H: ctrl.H}, on, false, label, info); v != on {
		g.customLocalActivate(code)
	}
}

// ---------------------------------------------------------------------------
// MAPS

func customLocalMapTileLabel(choice customV2MapChoice) string {
	switch {
	case choice.value == 0 || choice.value == customGM2RandomNew || choice.value == customGM2RandomAll:
		return tr("common.random")
	case isGM2MapID(choice.value):
		n := gm2SourceMapNumber(choice.value)
		return fmt.Sprintf("%d %s", n, strings.ToUpper(gm2MapDisplayNames[n]))
	}
	return fmt.Sprintf("%d %s", choice.value, sourceMapDisplayNames[choice.value])
}

func (g *Game) buildCustomLocalMaps(ctx *uiCtx) {
	g.ensureCustomPlaylistState()
	rounds := clampCustomSeriesRounds(g.customSeriesRounds)

	ctx.Panel(customLocalRoundPanel, tr("cust.rounds"))
	rows := make([]string, rounds)
	for i := range rows {
		rows[i] = trf("cust.maps.round_row", "n", fmt.Sprintf("%02d", i+1), "map", customSeriesMapLabel(g.customSeriesMapForRound(i+1)))
	}
	if picked := ctx.List("cust.rounds.list", customLocalRoundList, rows, g.customPlaylistSelectedRound-1, &g.customPlaylistScroll); picked >= 0 {
		g.customLocalActivate(menuHitCustomV2RoundBase + picked + 1)
	}
	if ctx.drawing() {
		uiParagraph(ctx.dst, tr("cust.maps.help"), false, uiSizeHint, uiTextMuted,
			customLocalRoundPanel.X+14, customLocalRoundList.Y+customLocalRoundList.H+18, customLocalRoundPanel.W-28, 17, 3)
	}

	panel := customLocalMapPanel
	round := g.customPlaylistSelectedRound
	ctx.Panel(panel, trf("cust.maps.panel", "n", round))
	set := 0
	if g.customPlaylistGM2 {
		set = 1
	}
	gm2 := gm2MapAssetsAvailable()
	setInfo := tr("cust.mapset.info")
	if !gm2 {
		setInfo = tr("cust.mapset.missing")
	}
	if v := ctx.Segmented("cust.mapset", customLocalMapSetRect, []string{"GM1", "GM2"}, set, !gm2, tr("cust.mapset"), setInfo); v != set {
		if v == 1 {
			g.customLocalActivate(menuHitCustomV2PlaylistGM2)
		} else {
			g.customLocalActivate(menuHitCustomV2PlaylistGM1)
		}
	}
	if ctx.Button("cust.applyall", customLocalApplyAllRect, tr("cust.applyall"), uiButtonOpts{Size: uiSizeBody,
		InfoTitle: tr("cust.applyall"), InfoBody: trf("cust.applyall.info", "n", round)}) {
		g.customLocalActivate(menuHitCustomV2ApplyAll)
		g.customUI.pushToast(trf("cust.applyall.toast", "map", customSeriesMapLabel(g.customSeriesMapForRound(round))), uiToastOK)
	}

	selected := g.customSeriesMapForRound(round)
	choices := customV2MapChoices(g.customPlaylistGM2)
	for i, choice := range choices {
		value := choice.value
		if ctx.Tile(fmt.Sprintf("cust.map.%d", i), customLocalMapTileRect(i), customLocalMapTileLabel(choice), uiTileOpts{
			Selected:  value == selected,
			InfoTitle: choice.label,
			InfoBody:  trf("cust.map.info", "map", customSeriesMapLabel(value), "n", round),
			Art: func(dst *ebiten.Image, inner Rect) {
				g.drawOnlineMapThumbIfReady(dst, value, inner)
			},
		}) {
			g.customLocalActivate(menuHitCustomV2MapBase + i)
		}
	}
	if ctx.drawing() {
		// The strip names the focused map tile, else the round's map.
		title, _ := ctx.FocusInfo()
		mapTitle := false
		for _, choice := range choices {
			if title != "" && title == choice.label {
				mapTitle = true
				break
			}
		}
		if !mapTitle {
			title = customSeriesMapLabel(selected)
		}
		strip := Rect{X: panel.X + 14, Y: 474, W: panel.W - 28, H: 34}
		uiFillRound(ctx.dst, strip, 4, uiInk900)
		uiTextIn(ctx.dst, trf("cust.maps.strip", "n", round, "map", strings.ToUpper(title)), true, uiSizeBody, uiTextLight, strip, uiAlignLeft, 12)
	}
}

// ---------------------------------------------------------------------------
// PLAYERS

func customLocalControlsHint(c Controls) string {
	keys := []string{optionsKeyName(c.Up), optionsKeyName(c.Left), optionsKeyName(c.Down), optionsKeyName(c.Right)}
	return trf("cust.p.controls", "keys", strings.Join(keys, " "), "fire", optionsKeyName(c.Shoot))
}

func (g *Game) buildCustomLocalPlayers(ctx *uiCtx) {
	for slot := range g.customPlayers {
		g.buildCustomLocalPlayerCard(ctx, slot)
	}
	// Back from the loadout: the keyboard lands on the EDIT button it left.
	if ret := g.customLoadoutReturn; ret > 0 && ctx.pass == uiPassUpdate {
		g.customLoadoutReturn = 0
		ctx.st.focus = fmt.Sprintf("cust.p%d.edit", ret-1)
	}
}

func (g *Game) buildCustomLocalPlayerCard(ctx *uiCtx, slot int) {
	cfg := g.customPlayers[slot]
	r := customLocalCardRect(slot)
	x := r.X + 12
	w := r.W - 24
	empty := cfg.Type == 0
	kind := tr("cust.p.kind.empty")
	switch cfg.Type {
	case 1:
		kind = tr("cust.p.kind.human")
	case 2:
		kind = tr("cust.p.kind.ai")
	}
	ctx.PlayerCard(r, slot, cfg.Color, empty, kind)

	nameID := fmt.Sprintf("cust.p%d.name", slot)
	focused := g.customNameFocus == slot+1
	if ctx.TextField(nameID, Rect{X: x, Y: r.Y + 48, W: w, H: 32}, cfg.Name, trf("cust.p.name.placeholder", "n", slot+1), focused, empty,
		tr("cust.p.name"), tr("cust.p.name.info")) {
		g.customLocalActivate(menuHitPlayerColorBase + 500 + slot)
	}
	if focused && ctx.PressedOutside(nameID) {
		g.customNameFocus = 0
	}

	typeIdx := customLocalTypeIndex(cfg.Type)
	if v := ctx.Segmented(fmt.Sprintf("cust.p%d.type", slot), Rect{X: x, Y: r.Y + 88, W: w, H: 32}, []string{tr("cust.p.type.human"), tr("cust.p.type.ai"), tr("common.off")}, typeIdx, false,
		tr("cust.p.type"), tr("cust.p.type.info")); v != typeIdx {
		g.customLocalActivate(playerSlotHit(slot, customLocalTypeActions[v]))
	}

	if empty {
		if ctx.drawing() {
			uiText(ctx.dst, tr("cust.p.slot_empty"), true, uiSizeSection, uiTextDark, x, r.Y+160, uiAlignLeft)
			uiParagraph(ctx.dst, tr("cust.p.slot_empty.info"), false, uiSizeBody, uiTextMutedDk, x, r.Y+192, w, 19, 3)
		}
		if ctx.Button(fmt.Sprintf("cust.p%d.addhuman", slot), Rect{X: x, Y: r.Y + 318, W: w, H: 40}, tr("cust.p.add_human"), uiButtonOpts{Kind: uiButtonPrimary, Size: uiSizeBody}) {
			g.customLocalActivate(playerSlotHit(slot, playerSlotActionHuman))
		}
		if ctx.Button(fmt.Sprintf("cust.p%d.addai", slot), Rect{X: x, Y: r.Y + 366, W: w, H: 40}, tr("cust.p.add_ai"), uiButtonOpts{Size: uiSizeBody}) {
			g.customLocalActivate(playerSlotHit(slot, playerSlotActionAI))
		}
		return
	}

	if ctx.drawing() {
		preview := Rect{X: x, Y: r.Y + 128, W: w, H: 124}
		uiFillRound(ctx.dst, preview, 6, uiPaperShade)
		g.drawSetupPreviewIn(ctx.dst, cfg, uiInset(preview, 6), 1)
		cfgGear := migrateLegacyGearPerk(cfg)
		rows := [][2]string{
			{tr("cust.p.gun"), weaponDisplayName(cfg.Gun)},
			{tr("cust.p.perk"), onlinePerkName(cfgGear.Perk)},
			{tr("cust.p.ability"), abilityName(cfgGear.Ability)},
			{tr("cust.p.grenade"), strings.ToUpper(throwableName(cfg.Throwable))},
		}
		for i, row := range rows {
			mid := r.Y + 268 + float64(i)*20
			uiText(ctx.dst, row[0], true, uiSizeHint, uiTextMutedDk, x, mid, uiAlignLeft)
			uiText(ctx.dst, uiFit(strings.ToUpper(row[1]), true, uiSizeHint, w-62), true, uiSizeHint, uiTextDark, x+62, mid, uiAlignLeft)
		}
	}

	if g.customMode == SourceGameModeTeams {
		team := 0
		if cfg.Team == 2 {
			team = 1
		}
		if v := ctx.Segmented(fmt.Sprintf("cust.p%d.team", slot), Rect{X: x, Y: r.Y + 344, W: w, H: 28}, []string{tr("cust.p.team_a"), tr("cust.p.team_b")}, team, false,
			tr("cust.p.team"), tr("cust.p.team.info")); v != team {
			g.customLocalActivate(customTeamHit(slot, v+1))
		}
	} else if ctx.drawing() {
		hint := tr("cust.p.controlled_ai")
		if cfg.Type == 1 {
			hint = customLocalControlsHint(g.controlConfigs[slot])
		}
		uiText(ctx.dst, uiFit(hint, false, uiSizeHint, w), false, uiSizeHint, uiTextMutedDk, x, r.Y+358, uiAlignLeft)
	}

	if ctx.Button(fmt.Sprintf("cust.p%d.edit", slot), Rect{X: x, Y: r.Y + 378, W: w, H: 36}, tr("cust.p.edit"), uiButtonOpts{Size: uiSizeBody,
		InfoTitle: tr("cust.p.edit"), InfoBody: tr("cust.p.edit.info")}) {
		g.openCustomLoadout(slot)
	}
}

// ---------------------------------------------------------------------------
// Modifiers / chaos modals

func (g *Game) buildCustomLocalModifiers(ctx *uiCtx) {
	m := customLocalModalRect
	title := tr("cust.modifiers")
	if g.customPerRoundRules {
		title = trf("cust.mod.title_round", "n", g.customModifierEditRound(), "total", clampCustomSeriesRounds(g.customSeriesRounds))
	}
	ctx.BeginModal(m, title)
	if ctx.drawing() {
		uiText(ctx.dst, tr("cust.mod.help"), false, uiSizeBody, uiTextMutedDk, m.X+14, m.Y+52, uiAlignLeft)
	}
	colW := (m.W - 40 - 2*12) / 3
	for i, spec := range customModifierSpecs {
		col, row := i%3, i/3
		r := Rect{X: m.X + 20 + float64(col)*(colW+12), Y: m.Y + 72 + float64(row)*44, W: colW, H: 36}
		label := customModifierLabel(spec.ID)
		if ctx.Button(fmt.Sprintf("cust.mod.%d", spec.ID), r, label, uiButtonOpts{Selected: g.customModifierEnabledForEdit(spec.ID), Size: uiSizeBody,
			InfoTitle: label, InfoBody: customModifierHint(spec.ID)}) {
			g.customLocalActivate(menuHitCustomModifierBase + spec.ID)
		}
	}

	y := m.Y + 72 + 5*44 + 10
	if ctx.Button("cust.mod.random", Rect{X: m.X + 20, Y: y, W: colW, H: 36}, tr("cust.mod.random"), uiButtonOpts{Selected: g.customRandomRulesForEdit(), Size: uiSizeBody,
		InfoTitle: tr("cust.mod.random"), InfoBody: tr("cust.mod.random.info")}) {
		g.customLocalActivate(menuHitCustomModifiersRandom)
	}
	if ctx.drawing() {
		uiText(ctx.dst, tr("cust.mod.how_many"), true, uiSizeHint, uiTextMutedDk, m.X+32+colW, y+18, uiAlignLeft)
	}
	count := g.customRandomCountForEdit() - 1
	if v := ctx.Segmented("cust.mod.count", Rect{X: m.X + 20 + colW + 90, Y: y, W: colW - 90, H: 36}, []string{"1", "2", "3"}, count, false,
		tr("cust.mod.count"), tr("cust.mod.count.info")); v != count {
		g.customLocalActivate(menuHitCustomModifiersRandom1 + v)
	}

	y += 52
	scope := 0
	if g.customPerRoundRules {
		scope = 1
	}
	if v := ctx.Segmented("cust.mod.scope", Rect{X: m.X + 20, Y: y, W: 2*colW + 12, H: 36}, []string{tr("cust.mod.scope.series"), tr("cust.mod.scope.round")}, scope, false,
		tr("cust.mod.scope"), tr("cust.mod.scope.info")); v != scope {
		if v == 1 {
			g.customLocalActivate(menuHitCustomModifiersScopePerRound)
		} else {
			g.customLocalActivate(menuHitCustomModifiersScopeSeries)
		}
	}
	if g.customPerRoundRules {
		round := g.customModifierEditRound()
		rounds := clampCustomSeriesRounds(g.customSeriesRounds)
		if d := ctx.Stepper("cust.mod.round", Rect{X: m.X + 20 + 2*(colW+12), Y: y, W: colW, H: 36}, trf("cust.mod.round", "n", round, "total", rounds),
			round > 1, round < rounds, false, tr("cust.mod.editing_round"), tr("cust.mod.editing_round.info")); d != 0 {
			if d < 0 {
				g.customLocalActivate(menuHitCustomModifiersRoundPrev)
			} else {
				g.customLocalActivate(menuHitCustomModifiersRoundNext)
			}
		}
	}

	y += 52
	chaosLabel := tr("cust.mod.chaos_setup")
	if g.customChaosEnabled {
		chaosLabel = trn("cust.mod.chaos_on", g.chaosSelectedCount())
	}
	if ctx.Button("cust.mod.chaos", Rect{X: m.X + 20, Y: y, W: colW, H: 36}, chaosLabel, uiButtonOpts{Selected: g.customChaosEnabled, Size: uiSizeBody,
		InfoTitle: tr("cust.chaos"), InfoBody: tr("cust.mod.chaos.info")}) {
		g.customLocalActivate(menuHitChaosSetup)
	}

	if ctx.drawing() {
		title, body := ctx.FocusInfo()
		if body == "" {
			title, body = tr("cust.modifiers"), tr("cust.mod.focus_help")
		}
		uiText(ctx.dst, title, true, uiSizeBody, uiTextDark, m.X+20, m.Y+m.H-82, uiAlignLeft)
		uiParagraph(ctx.dst, body, false, uiSizeBody, uiTextMutedDk, m.X+20, m.Y+m.H-60, m.W-40-220, 19, 2)
	}
	if ctx.Button("cust.mod.done", Rect{X: m.X + m.W - 220, Y: m.Y + m.H - 64, W: 200, H: 44}, tr("common.done"), uiButtonOpts{Kind: uiButtonPrimary}) {
		g.customLocalActivate(menuHitCustomModifiersClose)
	}
	ctx.EndModal()
	if ctx.Back() {
		g.customLocalActivate(menuHitCustomModifiersClose)
	}
}

func (g *Game) buildCustomLocalChaos(ctx *uiCtx) {
	m := customLocalModalRect
	ctx.BeginModal(m, tr("cust.chaos"))
	if ctx.drawing() {
		uiText(ctx.dst, tr("cust.chaos.help"), false, uiSizeBody, uiTextMutedDk, m.X+14, m.Y+52, uiAlignLeft)
	}
	y := m.Y + 70
	on := 0
	if g.customChaosEnabled {
		on = 1
	}
	if v := ctx.Segmented("cust.chaos.on", Rect{X: m.X + 20, Y: y, W: 160, H: 36}, []string{tr("common.off"), tr("common.on")}, on, false,
		tr("cust.chaos"), tr("cust.chaos.toggle.info")); v != on {
		g.customLocalActivate(menuHitChaosToggle)
	}
	if d := ctx.Stepper("cust.chaos.every", Rect{X: m.X + 196, Y: y, W: 220, H: 36}, trf("cust.chaos.every", "s", g.customChaosInterval),
		g.customChaosInterval > 10, g.customChaosInterval < 90, false, tr("cust.chaos.interval"), tr("cust.chaos.interval.info")); d != 0 {
		if d < 0 {
			g.customLocalActivate(menuHitChaosIntervalMinus)
		} else {
			g.customLocalActivate(menuHitChaosIntervalPlus)
		}
	}
	if ctx.Button("cust.chaos.all", Rect{X: m.X + 432, Y: y, W: 140, H: 36}, tr("cust.chaos.select_all"), uiButtonOpts{Size: uiSizeBody}) {
		g.customLocalActivate(menuHitChaosSelectAll)
	}
	if ctx.Button("cust.chaos.clear", Rect{X: m.X + 582, Y: y, W: 110, H: 36}, tr("cust.chaos.clear"), uiButtonOpts{Size: uiSizeBody}) {
		g.customLocalActivate(menuHitChaosClear)
	}
	if ctx.drawing() {
		uiText(ctx.dst, trf("cust.chaos.pool_count", "n", g.chaosSelectedCount(), "total", len(chaosEffectSpecs)), true, uiSizeBody, uiTextDark, m.X+m.W-20, y+18, uiAlignRight)
	}

	const cols = 5
	colW := (m.W - 40 - (cols-1)*8) / cols
	for i, spec := range chaosEffectSpecs {
		col, row := i%cols, i/cols
		r := Rect{X: m.X + 20 + float64(col)*(colW+8), Y: y + 50 + float64(row)*34, W: colW, H: 30}
		label := spec.label()
		if ctx.Button(fmt.Sprintf("cust.chaos.%d", spec.ID), r, label, uiButtonOpts{Selected: g.customChaosSelected[spec.ID], Size: uiSizeHint,
			InfoTitle: label, InfoBody: spec.hint()}) {
			g.customLocalActivate(menuHitChaosEffectBase + spec.ID)
		}
	}

	if ctx.drawing() {
		title, body := ctx.FocusInfo()
		if body == "" {
			title, body = tr("cust.chaos.pool"), tr("cust.chaos.focus_help")
		}
		uiText(ctx.dst, title, true, uiSizeBody, uiTextDark, m.X+290, m.Y+m.H-54, uiAlignLeft)
		uiParagraph(ctx.dst, body, false, uiSizeHint, uiTextMutedDk, m.X+290, m.Y+m.H-34, m.W-290-240, 16, 2)
	}
	if ctx.Button("cust.chaos.back", Rect{X: m.X + 20, Y: m.Y + m.H - 64, W: 250, H: 44}, tr("cust.chaos.back"), uiButtonOpts{}) {
		g.customLocalActivate(menuHitChaosBack)
	}
	if ctx.Button("cust.chaos.done", Rect{X: m.X + m.W - 220, Y: m.Y + m.H - 64, W: 200, H: 44}, tr("common.done"), uiButtonOpts{Kind: uiButtonPrimary}) {
		g.customLocalActivate(menuHitCustomModifiersClose)
	}
	ctx.EndModal()
	if ctx.Back() {
		g.customLocalActivate(menuHitChaosBack)
	}
}
