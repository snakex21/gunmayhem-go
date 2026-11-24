package game

import (
	"fmt"
	"image/color"
	"strings"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/inpututil"
)

// Options, rebuilt with the Mayhem UI kit (ui_kit_*.go): tabs GAME / DISPLAY /
// AUDIO / CONTROLS. One build function serves the update and draw passes, so
// every control's drawn rect is also its hit rect.

const (
	optionsTabGame = iota
	optionsTabDisplay
	optionsTabAudio
	optionsTabControls
	optionsTabCount
)

// optionsTabLabels are the language-independent tab keys (widget ids
// "opt.tabs/GAME", ...); optionsTabTitles is the shown text.
var optionsTabLabels = []string{"GAME", "DISPLAY", "AUDIO", "CONTROLS"}

func optionsTabTitles() []string {
	return []string{tr("opt.tab.game"), tr("opt.tab.display"), tr("opt.tab.audio"), tr("opt.tab.controls")}
}

var (
	optionsTabBarRect = Rect{X: 440, Y: 30, W: 440, H: 40}
	optionsInfoRect   = Rect{X: 640, Y: uiContentTop + 4, W: 240, H: 408}
	optionsModalRect  = Rect{X: 250, Y: 205, W: 400, H: 190}
)

// optionsRowRect is setting row i (label left, control right) on the
// GAME / DISPLAY / AUDIO tabs.
// The DISPLAY tab has ten rows, so rows are 42 px apart (38 px tall).
func optionsRowRect(i int) Rect {
	return Rect{X: uiMargin, Y: uiContentTop + 4 + float64(i)*42, W: 604, H: 38}
}

func optionsControlRect(i int) Rect {
	row := optionsRowRect(i)
	return Rect{X: 232, Y: row.Y + 3, W: 380, H: 32}
}

// optionControlLabels are the text IDs of the bindable actions (in the
// controlByIndex order); <id>.lower is the action inside a sentence.
var optionControlLabels = [...]string{"ctl.jump", "ctl.left", "ctl.down", "ctl.right", "ctl.shoot", "ctl.bomb", "ctl.ability"}

func optionsPlayerCardRect(player int) Rect {
	return Rect{X: uiMargin + float64(player)*217, Y: uiContentTop + 4, W: 209, H: 408}
}

// optionsControlKeyRect is the rebinding button of one player's key.
func optionsControlKeyRect(player, index int) Rect {
	card := optionsPlayerCardRect(player)
	return Rect{X: card.X + 104, Y: card.Y + 52 + float64(index)*48, W: 92, H: 40}
}

func (g *Game) updateOptionsMenu() {
	in := g.readUIInput(&g.optionsUI)
	if g.optionsKeyCapturePlayer > 0 {
		// The capture modal swallows the keyboard: ESC cancels, any valid key is
		// bound (Enter/Space/arrows included, as in the original Symbol965).
		if inpututil.IsKeyJustPressed(ebiten.KeyEscape) {
			g.cancelOptionsKeyCapture()
			return
		}
		for _, key := range inpututil.AppendJustPressedKeys(nil) {
			vk, ok := ebitenKeyToSourceVK(key)
			if !ok || !sourceOptionValidVK(vk) {
				continue
			}
			g.assignOptionsKey(vk)
			return
		}
		in = uiInput{X: in.X, Y: in.Y, Moved: in.Moved, Down: in.Down, Pressed: in.Pressed, Released: in.Released}
	}
	g.runOptionsUpdate(in)
}

// runOptionsUpdate is the update pass for one frame of input (tests drive it
// directly).
func (g *Game) runOptionsUpdate(in uiInput) {
	ctx := g.optionsUI.begin(uiPassUpdate, nil, in)
	g.buildOptions(ctx)
	ctx.end()
}

func (g *Game) drawOptionsMenu(screen *ebiten.Image) {
	ctx := g.optionsUI.begin(uiPassDraw, screen, uiInput{X: g.uiLastCursorX, Y: g.uiLastCursorY})
	g.buildOptions(ctx)
	ctx.end()
}

func (g *Game) leaveOptionsMenu() {
	// DefineSprite_991.btn_back is the only Options control that plays menu.wav.
	g.playSourceSFX("menu.wav", false)
	g.optionsKeyCapturePlayer = 0
	g.optionsKeyCaptureIndex = 0
	g.optionsUI.reset()
	g.beginFade(screenMainMenu, fadePurposeScreen)
}

func (g *Game) cancelOptionsKeyCapture() {
	g.optionsKeyCapturePlayer = 0
	g.optionsKeyCaptureIndex = 0
}

func (g *Game) assignOptionsKey(vk int) {
	player := g.optionsKeyCapturePlayer - 1
	index := g.optionsKeyCaptureIndex
	if player < 0 || player >= len(g.controlConfigs) || index < 0 || index >= len(optionControlLabels) {
		g.cancelOptionsKeyCapture()
		return
	}
	setControlByIndex(&g.controlConfigs[player], index, vk)
	if player < len(g.players) && g.players[player] != nil {
		g.players[player].Controls = g.controlConfigs[player]
	}
	_ = g.saveConfig()
	g.optionsUI.pushToast(trf("opt.key.toast", "n", player+1, "action", tr(optionControlLabels[index]), "key", optionsKeyName(vk)), uiToastOK)
	g.cancelOptionsKeyCapture()
}

func (g *Game) buildOptions(ctx *uiCtx) {
	ctx.Page(0.9)
	ctx.Header(tr("main.options"), tr("opt.trail"))
	if tab := ctx.TabBarIDs("opt.tabs", optionsTabBarRect, optionsTabLabels, optionsTabTitles(), g.optionsTab); tab != g.optionsTab {
		g.optionsTab = tab
	}

	switch g.optionsTab {
	case optionsTabDisplay:
		g.buildOptionsDisplay(ctx)
	case optionsTabAudio:
		g.buildOptionsAudio(ctx)
	case optionsTabControls:
		g.buildOptionsControls(ctx)
	default:
		g.buildOptionsGame(ctx)
	}

	if ctx.Button("opt.back", uiActionBackRect(), tr("common.back"), uiButtonOpts{InfoTitle: tr("common.back"), InfoBody: tr("opt.back.info")}) {
		g.leaveOptionsMenu()
		return
	}
	resetLabel, resetInfo := tr("opt.reset_all"), tr("opt.reset_all.info")
	switch g.optionsTab {
	case optionsTabDisplay:
		resetLabel, resetInfo = tr("opt.reset_display"), tr("opt.reset_display.info")
	case optionsTabAudio:
		resetLabel, resetInfo = tr("opt.reset_audio"), tr("opt.reset_audio.info")
	case optionsTabControls:
		resetLabel, resetInfo = tr("opt.reset_controls"), tr("opt.reset_controls.info")
	}
	if ctx.Button("opt.reset", uiActionPrimaryRect(230), resetLabel, uiButtonOpts{Kind: uiButtonDanger, InfoTitle: resetLabel, InfoBody: resetInfo}) {
		switch g.optionsTab {
		case optionsTabDisplay:
			g.resetDisplaySettings()
			g.optionsUI.pushToast(tr("opt.toast.display_reset"), uiToastOK)
		case optionsTabAudio:
			g.resetAudioSettings()
			g.optionsUI.pushToast(tr("opt.toast.audio_reset"), uiToastOK)
		case optionsTabControls:
			g.resetOptionControls()
			g.optionsUI.pushToast(tr("opt.toast.controls_reset"), uiToastOK)
		default:
			g.resetOptionSettings()
			g.optionsUI.pushToast(tr("opt.toast.all_reset"), uiToastOK)
		}
		_ = g.saveConfig()
	}
	ctx.KeyHintBar([]uiKeyHint{
		{"ESC", tr("ctl.hint.back")}, {"UP/DOWN", tr("ctl.hint.move")}, {"LEFT/RIGHT", tr("ctl.hint.change")}, {"ENTER", tr("ctl.hint.select")},
		{"Q", tr("ctl.hint.prev_tab")}, {"E", tr("ctl.hint.next_tab")}, {"F11", tr("ctl.hint.fullscreen")},
	})
	ctx.Toasts()

	if g.optionsKeyCapturePlayer > 0 {
		g.buildOptionsKeyCapture(ctx)
		return
	}
	if ctx.Back() {
		g.leaveOptionsMenu()
	}
}

// optionsRow draws a setting row's background and label; the row whose
// control is hovered or keyboard-focused gets the orange marker.
func (g *Game) optionsRow(ctx *uiCtx, i int, label, controlID string) Rect {
	row := optionsRowRect(i)
	if ctx.drawing() {
		fill := uiWithAlpha(uiInk700, 0.75)
		active := controlID != "" && (ctx.st.hot == controlID || (ctx.st.focus == controlID && ctx.st.keyboard))
		if active {
			fill = uiInk700
		}
		uiFillRound(ctx.dst, row, 5, fill)
		if active {
			uiFillRect(ctx.dst, Rect{X: row.X, Y: row.Y + 6, W: 4, H: row.H - 12}, uiOrange)
		}
		uiTextFit(ctx.dst, label, true, uiSizeButton, optionsControlRect(i).X-row.X-24, uiTextLight, row.X+16, row.Y+row.H/2, uiAlignLeft)
	}
	return optionsControlRect(i)
}

func (g *Game) optionsInfo(ctx *uiCtx, fallbackTitle, fallbackBody string) {
	title, body := ctx.FocusInfo()
	if title == "" {
		title, body = fallbackTitle, fallbackBody
	}
	ctx.InfoPanel(optionsInfoRect, title, body)
}

func (g *Game) buildOptionsGame(ctx *uiCtx) {
	g.buildOptionsLanguage(ctx, 0)
	r := g.optionsRow(ctx, 1, tr("opt.cheats"), "opt.cheats")
	if on := ctx.Toggle("opt.cheats", r, g.allowCheats, false, tr("opt.cheats"),
		tr("opt.cheats.info")); on != g.allowCheats {
		g.allowCheats = on
		if !on {
			g.showCollisions = false
			g.menuDebug = false
		}
		_ = g.saveConfig()
	}

	r = g.optionsRow(ctx, 2, tr("opt.publist"), "opt.publist")
	if on := ctx.Toggle("opt.publist", r, g.publicListHTTPS, false, tr("opt.publist.title"),
		tr("opt.publist.info")); on != g.publicListHTTPS {
		g.publicListHTTPS = on
		g.syncPublicListAnnouncer()
		_ = g.saveConfig()
	}
	if ctx.drawing() {
		uiText(ctx.dst, "MQTT + NTFY.SH", true, uiSizeHint, uiTextMuted, r.X+120, r.Y+r.H/2, uiAlignLeft)
	}

	r = g.optionsRow(ctx, 3, tr("opt.version"), "")
	ctx.Label(currentUpdateVersionLabel(), true, uiSizeButton, uiOrange, r.X+4, r.Y+r.H/2, uiAlignLeft)

	r = g.optionsRow(ctx, 4, tr("opt.updates"), "opt.check")
	checkLabel := tr("opt.check")
	switch g.updateRuntime.phase {
	case updatePhaseChecking:
		checkLabel = tr("opt.check.checking")
	case updatePhaseDownloading:
		checkLabel = tr("opt.check.downloading")
	}
	busy := g.updateRuntime.phase == updatePhaseChecking || g.updateRuntime.phase == updatePhaseDownloading
	if ctx.Button("opt.check", Rect{X: r.X, Y: r.Y, W: 186, H: r.H}, checkLabel, uiButtonOpts{Disabled: busy, Size: uiSizeBody,
		InfoTitle: tr("opt.check"), InfoBody: tr("opt.check.info")}) {
		g.beginManualUpdateCheck()
	}
	available := g.settingsUpdateActionAvailable()
	updateLabel := tr("opt.update_now")
	if g.updateRuntime.phase == updatePhaseDownloading {
		updateLabel = tr("opt.update_now.installing")
	}
	if ctx.Button("opt.update", Rect{X: r.X + 194, Y: r.Y, W: 186, H: r.H}, updateLabel, uiButtonOpts{Kind: uiButtonPrimary, Disabled: !available, Size: uiSizeBody,
		InfoTitle: tr("opt.update_now"), InfoBody: tr("opt.update_now.info")}) {
		g.beginUpdateDownload()
	}

	row := optionsRowRect(5)
	statusRow := Rect{X: row.X, Y: row.Y, W: row.W, H: 86}
	if ctx.drawing() {
		uiFillRound(ctx.dst, statusRow, 5, uiWithAlpha(uiInk700, 0.75))
		uiText(ctx.dst, tr("opt.update_status"), true, uiSizeHint, uiTextMuted, row.X+16, row.Y+18, uiAlignLeft)
		uiParagraph(ctx.dst, g.settingsUpdateStatus(), false, uiSizeBody, uiTextLight, row.X+16, row.Y+42, statusRow.W-32, 20, 2)
	}

	g.optionsInfo(ctx, tr("opt.tab.game"), tr("opt.game.info"))
}

// buildOptionsLanguage is the LANGUAGE row: a stepper through every shipped
// language, each shown by its own name (keyboard LEFT/RIGHT or the arrows).
func (g *Game) buildOptionsLanguage(ctx *uiCtx, row int) {
	r := g.optionsRow(ctx, row, tr("opt.language"), "opt.lang")
	cur := i18nLanguageIndex(currentLanguage())
	lang := i18nLanguages[cur]
	value := lang.Native
	if lang.Code != "en" {
		value += "  ·  " + lang.English
	}
	if d := ctx.Stepper("opt.lang", r, value, true, true, false, tr("opt.language"), tr("opt.language.info")); d != 0 {
		next := (cur + d + len(i18nLanguages)) % len(i18nLanguages)
		setLanguage(i18nLanguages[next].Code)
		_ = g.saveConfig()
	}
}

func (g *Game) buildOptionsDisplay(ctx *uiCtx) {
	fullscreen := ebiten.IsFullscreen()
	r := g.optionsRow(ctx, 0, tr("opt.mode"), "opt.mode")
	mode := 0
	if fullscreen {
		mode = 1
	}
	if v := ctx.Segmented("opt.mode", r, []string{tr("opt.mode.windowed"), tr("opt.mode.fullscreen")}, mode, false, tr("opt.mode"),
		tr("opt.mode.info")); v != mode {
		g.setFullscreen(v == 1)
		_ = g.saveConfig()
	}

	// Window size presets that fit on this monitor, plus CUSTOM.
	var labels []string
	var presetOf []int
	selected := -1
	current := g.displayPresetIndex()
	for i, p := range displayWindowPresets {
		if !g.displayPresetAvailable(i) {
			continue
		}
		if i == current {
			selected = len(labels)
		}
		labels = append(labels, p.label)
		presetOf = append(presetOf, i)
	}
	labels = append(labels, tr("opt.size.custom"))
	presetOf = append(presetOf, -1)
	if selected < 0 {
		selected = len(labels) - 1
	}
	sizeInfo := trf("opt.size.info", "size", g.displaySizeLabel(g.windowedWidth, g.windowedHeight))
	if fullscreen {
		sizeInfo = tr("opt.size.info.fullscreen") + " " + sizeInfo
	}
	r = g.optionsRow(ctx, 1, tr("opt.size"), "opt.size")
	if v := ctx.Segmented("opt.size", r, labels, selected, fullscreen, tr("opt.size"), sizeInfo); v != selected {
		if p := presetOf[v]; p >= 0 {
			w, h := displayPresetSize(p)
			g.applyWindowSize(w, h)
		} else if g.displayCustomW > 0 {
			g.applyWindowSize(g.displayCustomW, g.displayCustomH)
		}
		_ = g.saveConfig()
	}

	r = g.optionsRow(ctx, 2, tr("opt.scaling"), "opt.scaling")
	if v := ctx.Segmented("opt.scaling", r, coreTrList(displayScalingLabels), g.displayScaling, false, tr("opt.scaling"),
		tr("opt.scaling.info")); v != g.displayScaling {
		g.displayScaling = v
		_ = g.saveConfig()
	}

	r = g.optionsRow(ctx, 3, tr("opt.filter"), "opt.filter")
	if v := ctx.Segmented("opt.filter", r, coreTrList(displayFilterLabels), g.displayFilter, false, tr("opt.filter"),
		tr("opt.filter.info")); v != g.displayFilter {
		g.displayFilter = v
		_ = g.saveConfig()
	}

	r = g.optionsRow(ctx, 4, tr("opt.quality"), "opt.quality")
	if v := ctx.Segmented("opt.quality", r, coreTrList(displayQualityLabels), g.quality-1, false, tr("opt.quality"),
		tr("opt.quality.info")); v != g.quality-1 {
		g.setQuality(v + 1)
		_ = g.saveConfig()
	}

	fpsLabels := make([]string, len(displayFrameRateLabels))
	for i, s := range displayFrameRateLabels {
		// render_interp.go keeps the English labels ("VSYNC", "UNLIMITED").
		fpsLabels[i] = trEnglish(s)
	}
	r = g.optionsRow(ctx, 5, tr("opt.fps"), "opt.fps")
	if v := ctx.Segmented("opt.fps", r, fpsLabels, g.displayFrameRate, false, tr("opt.fps"),
		tr("opt.fps.info")); v != g.displayFrameRate {
		g.setFrameRate(v)
		_ = g.saveConfig()
	}

	r = g.optionsRow(ctx, 6, tr("opt.smooth"), "opt.smooth")
	if on := ctx.Toggle("opt.smooth", r, g.displaySmoothMotion, false, tr("opt.smooth"),
		tr("opt.smooth.info")); on != g.displaySmoothMotion {
		g.displaySmoothMotion = on
		_ = g.saveConfig()
	}

	r = g.optionsRow(ctx, 7, tr("opt.shake"), "opt.shake")
	if on := ctx.Toggle("opt.shake", r, g.displayScreenShake, false, tr("opt.shake"),
		tr("opt.shake.info")); on != g.displayScreenShake {
		g.displayScreenShake = on
		_ = g.saveConfig()
	}

	r = g.optionsRow(ctx, 8, tr("opt.power"), "opt.power")
	if on := ctx.Toggle("opt.power", r, g.displayPowerSave, false, tr("opt.power"),
		tr("opt.power.info")); on != g.displayPowerSave {
		g.setPowerSave(on)
		_ = g.saveConfig()
	}

	monitors := g.displayMonitors()
	r = g.optionsRow(ctx, 9, tr("opt.monitor"), "opt.monitor")
	monitorLabel := tr("opt.monitor.primary")
	if len(monitors) > 0 {
		i := g.displayMonitor
		if i < 0 || i >= len(monitors) {
			i = 0
		}
		w, h := monitors[i].Size()
		monitorLabel = fmt.Sprintf("%d / %d   %d x %d", i+1, len(monitors), w, h)
	}
	if d := ctx.Stepper("opt.monitor", r, monitorLabel, g.displayMonitor > 0, g.displayMonitor < len(monitors)-1, len(monitors) < 2,
		tr("opt.monitor"), tr("opt.monitor.info")); d != 0 {
		g.setDisplayMonitor(g.displayMonitor + d)
		_ = g.saveConfig()
	}

	g.optionsInfo(ctx, tr("opt.tab.display"), trf("opt.display.info", "size", g.displaySizeLabel(g.windowedWidth, g.windowedHeight)))
}

func (g *Game) buildOptionsAudio(ctx *uiCtx) {
	r := g.optionsRow(ctx, 0, tr("opt.music"), "opt.music")
	slider := Rect{X: r.X, Y: r.Y, W: r.W - 70, H: r.H}
	if v, changed, done := ctx.Slider("opt.music", slider, g.musicVolume, false, tr("opt.music.title"), tr("opt.slider.info")); changed || done {
		g.setMusicVolume(v)
		if done {
			_ = g.saveConfig()
		}
	}
	ctx.Label(fmt.Sprintf("%d%%", int(g.musicVolume*100+0.5)), true, uiSizeButton, uiTextLight, r.X+r.W, r.Y+r.H/2, uiAlignRight)

	r = g.optionsRow(ctx, 1, tr("opt.sfx"), "opt.sfx")
	slider = Rect{X: r.X, Y: r.Y, W: r.W - 70, H: r.H}
	if v, changed, done := ctx.Slider("opt.sfx", slider, g.soundVolume, false, tr("opt.sfx.title"), tr("opt.slider.info")); changed || done {
		g.setSoundVolume(v)
		if done {
			_ = g.saveConfig()
		}
	}
	ctx.Label(fmt.Sprintf("%d%%", int(g.soundVolume*100+0.5)), true, uiSizeButton, uiTextLight, r.X+r.W, r.Y+r.H/2, uiAlignRight)

	r = g.optionsRow(ctx, 2, tr("opt.eq"), "opt.eq")
	if on := ctx.Toggle("opt.eq", r, g.loudnessEQ, false, tr("opt.eq"),
		tr("opt.eq.info")); on != g.loudnessEQ {
		g.loudnessEQ = on
		_ = g.saveConfig()
	}

	g.optionsInfo(ctx, tr("opt.tab.audio"), tr("opt.audio.info"))
}

func (g *Game) buildOptionsControls(ctx *uiCtx) {
	uses := map[int]int{}
	for p := range g.controlConfigs {
		for i := range optionControlLabels {
			uses[controlByIndex(g.controlConfigs[p], i)]++
		}
	}
	for p := 0; p < 4; p++ {
		card := optionsPlayerCardRect(p)
		ctx.Card(card, trf("common.player_n", "n", p+1))
		for i, labelID := range optionControlLabels {
			label := tr(labelID)
			kr := optionsControlKeyRect(p, i)
			ctx.Label(label, true, uiSizeBody, uiTextDark, card.X+16, kr.Y+kr.H/2, uiAlignLeft)
			vk := controlByIndex(g.controlConfigs[p], i)
			id := fmt.Sprintf("opt.key.%d.%d", p, i)
			info := trf("opt.key.info", "n", p+1, "action", tr(labelID+".lower"), "key", optionsKeyName(vk))
			if uses[vk] > 1 {
				info += " " + tr("opt.key.info.shared")
			}
			if ctx.Button(id, kr, "", uiButtonOpts{InfoTitle: trf("opt.key.title", "n", p+1, "action", label), InfoBody: info}) {
				g.optionsKeyCapturePlayer = p + 1
				g.optionsKeyCaptureIndex = i
			}
			if ctx.drawing() {
				clr := uiTextLight
				if uses[vk] > 1 {
					clr = uiOrange
				}
				drawOptionsKeyGlyph(ctx.dst, kr, vk, clr)
			}
		}
	}
}

func (g *Game) buildOptionsKeyCapture(ctx *uiCtx) {
	p, i := g.optionsKeyCapturePlayer-1, g.optionsKeyCaptureIndex
	if p < 0 || p >= len(g.controlConfigs) || i < 0 || i >= len(optionControlLabels) {
		g.cancelOptionsKeyCapture()
		return
	}
	m := optionsModalRect
	ctx.BeginModal(m, trf("opt.capture.title", "n", p+1, "action", tr(optionControlLabels[i])))
	ctx.Label(tr("opt.capture.prompt"), false, uiSizeButton, uiTextDark, m.X+16, m.Y+66, uiAlignLeft)
	ctx.Label(trf("opt.capture.current", "key", optionsKeyName(controlByIndex(g.controlConfigs[p], i))), false, uiSizeBody, uiTextMutedDk, m.X+16, m.Y+96, uiAlignLeft)
	if ctx.Button("opt.capture.cancel", Rect{X: m.X + m.W - 156, Y: m.Y + m.H - 56, W: 140, H: 40}, tr("common.cancel"), uiButtonOpts{}) {
		g.cancelOptionsKeyCapture()
	}
	ctx.EndModal()
}

// optionsKeyName is the display name of a Flash key code.
func optionsKeyName(vk int) string {
	switch vk {
	case 37:
		return "LEFT"
	case 38:
		return "UP"
	case 39:
		return "RIGHT"
	case 40:
		return "DOWN"
	}
	name := strings.ToUpper(sourceVKName(vk))
	if name == "" {
		return "?"
	}
	return name
}

// drawOptionsKeyGlyph draws a key name, using arrow glyphs for arrow keys.
func drawOptionsKeyGlyph(dst *ebiten.Image, r Rect, vk int, clr color.NRGBA) {
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	switch vk {
	case 37:
		uiDrawArrow(dst, cx, cy, 18, uiArrowLeft, clr)
	case 38:
		uiDrawArrow(dst, cx, cy, 18, uiArrowUp, clr)
	case 39:
		uiDrawArrow(dst, cx, cy, 18, uiArrowRight, clr)
	case 40:
		uiDrawArrow(dst, cx, cy, 18, uiArrowDown, clr)
	default:
		uiTextIn(dst, optionsKeyName(vk), true, uiSizeButton, clr, r, uiAlignCenter, 6)
	}
}

func clampOptionVolume(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func optionSliderValueFromX(r Rect, x float64) float64 {
	if r.W <= 0 {
		return 0
	}
	return clampOptionVolume((x - r.X) / r.W)
}

func (g *Game) setMusicVolume(v float64) {
	g.musicVolume = clampOptionVolume(v)
	g.musicOn = g.musicVolume > 0
	if g.audioStarted {
		g.syncSourceMusic()
	}
}

func (g *Game) setSoundVolume(v float64) {
	g.soundVolume = clampOptionVolume(v)
	g.soundOn = g.soundVolume > 0
}

func (g *Game) toggleOptionsFullscreen() {
	if ebiten.IsFullscreen() {
		ebiten.SetFullscreen(false)
		if g.windowedWidth >= displayMinWindowW && g.windowedHeight >= displayMinWindowH {
			ebiten.SetWindowSize(g.windowedWidth, g.windowedHeight)
		}
		if g.windowPositionSaved {
			ebiten.SetWindowPosition(g.windowedX, g.windowedY)
		}
		return
	}
	g.captureWindowedState()
	ebiten.SetFullscreen(true)
}

func (g *Game) resetOptionControls() {
	for i := range g.controlConfigs {
		g.controlConfigs[i] = OriginalControls(i + 1)
	}
	for i, p := range g.players {
		if p != nil && i < len(g.controlConfigs) {
			p.Controls = g.controlConfigs[i]
		}
	}
	g.optionsKeyCapturePlayer = 0
	g.optionsKeyCaptureIndex = 0
}

func (g *Game) resetAudioSettings() {
	defaults := DefaultAppConfig()
	g.loudnessEQ = defaults.LoudnessEQ
	g.setSoundVolume(defaults.SoundVolume)
	g.setMusicVolume(defaults.MusicVolume)
}

func (g *Game) resetDisplaySettings() {
	defaults := DefaultAppConfig()
	g.setQuality(defaults.Quality)
	g.displayScaling = defaults.ScalingMode
	g.displayFilter = defaults.ScalingFilter
	g.displayScreenShake = defaults.ScreenShake
	g.setFrameRate(defaults.FrameRate)
	g.displaySmoothMotion = defaults.SmoothMotion
	g.setPowerSave(defaults.PowerSave)
	if g.persistent {
		ebiten.SetFullscreen(false)
		ebiten.SetWindowSize(defaults.WindowWidth, defaults.WindowHeight)
	}
	g.windowedWidth = defaults.WindowWidth
	g.windowedHeight = defaults.WindowHeight
	g.windowPositionSaved = false
}

// resetOptionSettings restores every setting except key bindings.
func (g *Game) resetOptionSettings() {
	defaults := DefaultAppConfig()
	g.allowCheats = defaults.AllowCheats
	g.publicListHTTPS = defaults.PublicListHTTPS
	g.syncPublicListAnnouncer()
	g.showCollisions = false
	g.menuDebug = false
	g.resetAudioSettings()
	g.resetDisplaySettings()
}

func controlByIndex(c Controls, index int) int {
	switch index {
	case 0:
		return c.Up
	case 1:
		return c.Left
	case 2:
		return c.Down
	case 3:
		return c.Right
	case 4:
		return c.Shoot
	case 5:
		return c.Grenade
	case 6:
		return c.Ability
	}
	return 0
}

func setControlByIndex(c *Controls, index, value int) {
	switch index {
	case 0:
		c.Up = value
	case 1:
		c.Left = value
	case 2:
		c.Down = value
	case 3:
		c.Right = value
	case 4:
		c.Shoot = value
	case 5:
		c.Grenade = value
	case 6:
		c.Ability = value
	}
}

func sourceOptionValidVK(v int) bool {
	if (v >= 65 && v <= 90) || (v >= 48 && v <= 57) {
		return true
	}
	switch v {
	case 8, 13, 16, 17, 20, 33, 34, 35, 36, 37, 38, 39, 40, 45, 46, 145,
		96, 97, 98, 99, 100, 101, 102, 103, 104, 105, 106, 107, 109, 110, 111,
		113, 115, 118, 119, 120, 121, 123, 186, 187, 188, 189, 190, 191, 192, 219, 220, 221, 222:
		return true
	}
	return false
}

func ebitenKeyToSourceVK(k ebiten.Key) (int, bool) {
	if k >= ebiten.KeyA && k <= ebiten.KeyZ {
		return 65 + int(k-ebiten.KeyA), true
	}
	if k >= ebiten.KeyDigit0 && k <= ebiten.KeyDigit9 {
		return 48 + int(k-ebiten.KeyDigit0), true
	}
	switch k {
	case ebiten.KeyBackspace:
		return 8, true
	case ebiten.KeyEnter:
		return 13, true
	case ebiten.KeyShiftLeft, ebiten.KeyShiftRight:
		return 16, true
	case ebiten.KeyControlLeft, ebiten.KeyControlRight:
		return 17, true
	case ebiten.KeyCapsLock:
		return 20, true
	case ebiten.KeyPageUp:
		return 33, true
	case ebiten.KeyPageDown:
		return 34, true
	case ebiten.KeyEnd:
		return 35, true
	case ebiten.KeyHome:
		return 36, true
	case ebiten.KeyArrowLeft:
		return 37, true
	case ebiten.KeyArrowUp:
		return 38, true
	case ebiten.KeyArrowRight:
		return 39, true
	case ebiten.KeyArrowDown:
		return 40, true
	case ebiten.KeyInsert:
		return 45, true
	case ebiten.KeyDelete:
		return 46, true
	case ebiten.KeyScrollLock:
		return 145, true
	case ebiten.KeyNumpad0:
		return 96, true
	case ebiten.KeyNumpad1:
		return 97, true
	case ebiten.KeyNumpad2:
		return 98, true
	case ebiten.KeyNumpad3:
		return 99, true
	case ebiten.KeyNumpad4:
		return 100, true
	case ebiten.KeyNumpad5:
		return 101, true
	case ebiten.KeyNumpad6:
		return 102, true
	case ebiten.KeyNumpad7:
		return 103, true
	case ebiten.KeyNumpad8:
		return 104, true
	case ebiten.KeyNumpad9:
		return 105, true
	case ebiten.KeyNumpadMultiply:
		return 106, true
	case ebiten.KeyNumpadAdd:
		return 107, true
	case ebiten.KeyNumpadSubtract:
		return 109, true
	case ebiten.KeyNumpadDecimal:
		return 110, true
	case ebiten.KeyNumpadDivide:
		return 111, true
	case ebiten.KeyF2:
		return 113, true
	case ebiten.KeyF4:
		return 115, true
	case ebiten.KeyF7:
		return 118, true
	case ebiten.KeyF8:
		return 119, true
	case ebiten.KeyF9:
		return 120, true
	case ebiten.KeyF10:
		return 121, true
	case ebiten.KeyF12:
		return 123, true
	case ebiten.KeySemicolon:
		return 186, true
	case ebiten.KeyEqual:
		return 187, true
	case ebiten.KeyComma:
		return 188, true
	case ebiten.KeyMinus:
		return 189, true
	case ebiten.KeyPeriod:
		return 190, true
	case ebiten.KeySlash:
		return 191, true
	case ebiten.KeyBackquote:
		return 192, true
	case ebiten.KeyBracketLeft:
		return 219, true
	case ebiten.KeyBackslash:
		return 220, true
	case ebiten.KeyBracketRight:
		return 221, true
	case ebiten.KeyQuote:
		return 222, true
	}
	return 0, false
}

func sourceVKName(v int) string {
	if (v >= 65 && v <= 90) || (v >= 48 && v <= 57) {
		return string(rune(v))
	}
	names := map[int]string{
		8: "BS", 13: "Entr", 16: "Shft", 17: "Ctrl", 20: "Cpsl", 33: "PgU", 34: "PgD", 35: "End", 36: "Hom",
		37: "←", 38: "↑", 39: "→", 40: "↓", 45: "Ins", 46: "Del", 145: "Scrl",
		96: "np0", 97: "np1", 98: "np2", 99: "np3", 100: "np4", 101: "np5", 102: "np6", 103: "np7", 104: "np8", 105: "np9",
		106: "np*", 107: "np+", 109: "np-", 110: "np.", 111: "np/", 113: "F2", 115: "F4", 118: "F7", 119: "F8", 120: "F9", 121: "F10", 123: "F12",
		186: ";", 187: "=", 188: ",", 189: "-", 190: ".", 191: "/", 192: "`", 219: "[", 220: "\\", 221: "]", 222: "'",
	}
	return names[v]
}
