package game

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/inpututil"
)

// Campaign screens rebuilt with the Mayhem UI kit (phase 6): one mission list
// per set (GM1 / GM2 / EXTRA tabs), the mission briefing with the P1 / P2
// cards and local co-op choice, the campaign Loadout (the Custom Game loadout
// screen bound to campaignPlayers) and a results modal after a mission.
//
// Every action runs the existing campaign code: the set switch and mission
// open replicate the old click handlers, the cards write through
// activateCampaignPlayerHit codes and START calls startCampaignMission /
// startGM2CampaignMission / startExtraCampaignMission, so progress, unlocks
// and the mission rules are untouched.

const (
	campaignSetGM1 = iota
	campaignSetGM2
	campaignSetExtra
)

var campaignSetLabels = []string{"GM1", "GM2", "EXTRA"}

var campaignSetNames = [3]string{"GUN MAYHEM", "GUN MAYHEM 2", "EXTRA"}

// campaignSetKeys name the sets in i18n ids (mission.<key>.<level>.title).
var campaignSetKeys = [3]string{"gm1", "gm2", "extra"}

var (
	campaignTabBarRect   = Rect{X: 470, Y: 30, W: 410, H: 40}
	campaignGridRect     = Rect{X: uiMargin, Y: uiContentTop, W: 590, H: uiContentBottom - uiContentTop}
	campaignInfoRect     = Rect{X: 622, Y: uiContentTop, W: 258, H: uiContentBottom - uiContentTop}
	campaignPageRect     = Rect{X: 300, Y: uiActionTop, W: 260, H: uiButtonH}
	campaignCoopRect     = Rect{X: 620, Y: 30, W: 260, H: 40}
	campaignBriefCard    = Rect{X: 444, Y: uiContentTop, W: 436, H: uiContentBottom - uiContentTop}
	campaignResultRect   = Rect{X: 190, Y: 110, W: 520, H: 380}
	campaignStartBtnRect = uiActionPrimaryRect(240)
	campaignHostBtnRect  = Rect{X: 232, Y: uiActionTop, W: 200, H: uiButtonH}
)

func campaignPlayerCardRect(slot int) Rect {
	return Rect{X: uiMargin + float64(slot)*210, Y: uiContentTop, W: 200, H: uiContentBottom - uiContentTop}
}

// campaignResultInfo is the outcome of the last campaign match, shown as a
// modal over the mission list (UI only; progress is saved by the existing
// complete*Level functions).
type campaignResultInfo struct {
	open   bool
	won    bool
	set    int
	level  int
	unlock [2]int // GM1 reward guns (0: none)
	lines  []string
}

// ---------------------------------------------------------------------------
// Set / mission state (existing rules)

func (g *Game) campaignSet() int {
	switch {
	case g.campaignSetExtra:
		return campaignSetExtra
	case g.campaignSetGM2:
		return campaignSetGM2
	}
	return campaignSetGM1
}

func campaignMissionCount(set int) int {
	switch set {
	case campaignSetGM2:
		return len(gm2CampaignMissions)
	case campaignSetExtra:
		return extraCampaignMissionCount
	}
	return len(gm1CampaignSpecs)
}

// campaignMissionState is 0 locked, 1 available, 2 completed.
func (g *Game) campaignMissionState(set, level int) int {
	if level < 1 || level > campaignMissionCount(set) {
		return 0
	}
	switch set {
	case campaignSetGM2:
		return g.gm2CampaignLevels[level-1]
	case campaignSetExtra:
		return g.extraCampaignLevels[level-1]
	}
	return g.campaignLevels[level-1]
}

func (g *Game) campaignCompletedCount(set int) int {
	n := 0
	for level := 1; level <= campaignMissionCount(set); level++ {
		if g.campaignMissionState(set, level) == 2 {
			n++
		}
	}
	return n
}

// selectCampaignSet is the old GM1 / GM2 / EXTRA tab click.
func (g *Game) selectCampaignSet(set int) {
	if set == g.campaignSet() {
		return
	}
	g.campaignSetGM2 = set == campaignSetGM2
	g.campaignSetExtra = set == campaignSetExtra
	g.campaignLevel = 0
	g.campaignPhase = 1
	if set == campaignSetExtra {
		g.extraCampaignPage = 0
	}
	g.playSourceSFX("menu.wav", false)
}

// openCampaignMission is the old mission-card click of the current set.
func (g *Game) openCampaignMission(level int) {
	set := g.campaignSet()
	if g.campaignMissionState(set, level) == 0 {
		return
	}
	switch set {
	case campaignSetGM2:
		g.openGM2CampaignMissionSetup(level)
	case campaignSetExtra:
		g.campaignLevel = level
		g.campaignPhase = 2
		g.campaignNameFocus = 0
	default:
		g.campaignLevel = level
		g.campaignPhase = 2
	}
	g.playSourceSFX("menu.wav", false)
	if set == campaignSetExtra {
		g.extraCampaignPage = (level - 1) / extraCampaignPageSize
	}
}

// startSelectedCampaignMission is the old START button of the current set.
func (g *Game) startSelectedCampaignMission() {
	g.playSourceSFX("menu.wav", false)
	switch g.campaignSet() {
	case campaignSetGM2:
		g.startGM2CampaignMission()
	case campaignSetExtra:
		g.startExtraCampaignMission()
	default:
		g.startCampaignMission()
	}
}

func (g *Game) campaignBriefingOpen() bool {
	return g.campaignPhase == 2 || g.campaignPhase == 3
}

// closeCampaignBriefing is the old briefing BACK (phase 3 -> 4 -> 1).
func (g *Game) closeCampaignBriefing() {
	g.closeCampaignLoadout()
	g.campaignLoadoutReturn = 0
	g.campaignPhase = 1
	g.campaignNameFocus = 0
}

// campaignCoopAllowed: GM2 missions 1 and 16 are solo
// (openGM2CampaignMissionSetup / startGM2CampaignMission).
func (g *Game) campaignCoopAllowed() bool {
	return !(g.campaignSet() == campaignSetGM2 && (g.campaignLevel == 1 || g.campaignLevel == 16))
}

func (g *Game) campaignNextMission(set int) int {
	for level := 1; level <= campaignMissionCount(set); level++ {
		if g.campaignMissionState(set, level) == 1 {
			return level
		}
	}
	return 0
}

// ---------------------------------------------------------------------------
// Mission descriptions

type campaignMissionInfo struct {
	title     string
	mapName   string
	mapID     int
	mode      string
	lives     string
	pickups   string
	rules     string
	opponents []string
	briefing  string
	returns   string // EXTRA: enemy respawns and non-player units
	boss      bool
	solo      bool
	rewards   []int
}

func (g *Game) campaignMission(set, level int) campaignMissionInfo {
	if level < 1 || level > campaignMissionCount(set) {
		return campaignMissionInfo{}
	}
	switch set {
	case campaignSetGM2:
		spec := gm2CampaignMissions[level-1]
		info := campaignMissionInfo{
			title: tr(campaignMissionTextID(set, level, "title")), mapName: gm2MapDisplayNames[spec.MapNumber], mapID: gm2MapID(spec.MapNumber),
			mode: tr("camp.mode.lms"), lives: fmt.Sprint(spec.Lives),
			pickups: campaignPickupsText(spec.Crates, spec.Powerups),
			solo:    level == 1 || level == 16, boss: level == 16,
		}
		if spec.Lives > 9999 {
			info.lives = tr("camp.lives.unlimited")
		}
		for _, e := range spec.Enemies {
			info.opponents = append(info.opponents, trf("camp.opponent", "name", e.Name, "gun", weaponDisplayName(e.Gun)))
		}
		if len(info.opponents) == 0 {
			info.opponents = []string{tr("camp.opponent.none")}
		}
		switch {
		case len(spec.Enemies) == 0:
			info.briefing = tr("camp.brief.training")
		case len(spec.Enemies) == 1:
			info.briefing = tr("camp.brief.one")
		default:
			info.briefing = trn("camp.brief.all", len(spec.Enemies))
		}
		return info
	case campaignSetExtra:
		spec := extraCampaignMissions[level-1]
		info := campaignMissionInfo{
			title: tr(campaignMissionTextID(set, level, "title")), mapName: sourceMapDisplayNames[spec.MapNumber], mapID: spec.MapNumber,
			mode: tr(campaignMissionTextID(set, level, "mode")), lives: fmt.Sprint(spec.PlayerLives),
			pickups:   campaignPickupsText(spec.Crates, spec.Powerups),
			opponents: extraCampaignOpponentLines(spec),
			briefing:  tr(campaignMissionTextID(set, level, "brief")),
			returns:   fmt.Sprint(extraCampaignEnemyRespawns(spec)),
		}
		if spec.RuleText != "" {
			info.rules = tr(campaignMissionTextID(set, level, "rules"))
		}
		if units := extraCampaignUnitCount(spec); units > 0 {
			info.returns = trn("camp.returns.units", units, "returns", info.returns)
		}
		for _, e := range spec.Enemies {
			info.boss = info.boss || e.Boss != nil
		}
		for _, u := range spec.Units {
			info.boss = info.boss || u.Title != ""
		}
		return info
	}
	spec := gm1CampaignSpecs[level-1]
	info := campaignMissionInfo{
		title: tr(campaignMissionTextID(set, level, "title")), mapName: strings.TrimPrefix(campaignMapTitles[level], "Map: "), mapID: spec.mapNumber,
		mode: trEnglish(developedModeTitle(spec.mode)), lives: fmt.Sprint(spec.lives),
		pickups:  campaignPickupsText(spec.crate, spec.power),
		briefing: tr(campaignMissionTextID(set, level, "brief")),
		boss:     strings.HasPrefix(campaignLevelTitles[level], "BOSS"),
	}
	gun := spec.gun
	if level == 10 {
		gun = 55 // playerAIboss overrides p4gun with the minigun
	}
	opponent := spec.name
	if gun > 0 {
		opponent = trf("camp.opponent", "name", spec.name, "gun", weaponDisplayName(gun))
	}
	info.opponents = []string{opponent}
	if level == 6 {
		info.opponents = append(info.opponents, trf("camp.opponent", "name", "Mafia Dude", "gun", weaponDisplayName(3)))
	}
	for _, idx := range gm1CampaignRewards[level-1] {
		info.rewards = append(info.rewards, idx+10)
	}
	return info
}

// campaignMissionTextID is the i18n id of a mission table text: mission.
// <gm1|gm2|extra>.<level>.<title|brief|mode|rules> (i18n/en.campaign.json).
func campaignMissionTextID(set, level int, field string) string {
	return "mission." + campaignSetKeys[set] + "." + strconv.Itoa(level) + "." + field
}

// campaignMissionTitleEnglish is the mission title in English, from the
// mission tables (the server browser's rules line goes over the network and
// stays language-independent).
func campaignMissionTitleEnglish(set, level int) string {
	if level < 1 || level > campaignMissionCount(set) {
		return ""
	}
	switch set {
	case campaignSetGM2:
		return strings.ToUpper(gm2CampaignTitles[level-1])
	case campaignSetExtra:
		return strings.ToUpper(extraCampaignTitles[level-1])
	}
	title := campaignLevelTitles[level]
	if i := strings.Index(title, ": "); i >= 0 {
		title = title[i+2:]
	}
	return strings.ToUpper(title)
}

func campaignPickupsText(crates, powerups bool) string {
	return trf("camp.pickups", "crates", campaignOnOff(crates), "powerups", campaignOnOff(powerups))
}

func campaignOnOff(v bool) string {
	if v {
		return tr("common.on")
	}
	return tr("common.off")
}

// campaignSetName is the set's display name (GUN MAYHEM / GUN MAYHEM 2 stay
// English: the game's name).
func campaignSetName(set int) string {
	if set == campaignSetExtra {
		return tr("camp.set.extra")
	}
	return campaignSetNames[set]
}

// campaignSetLabel is the set's short tab label (GM1 / GM2 / EXTRA).
func campaignSetLabel(set int) string {
	if set == campaignSetExtra {
		return tr("camp.set.extra")
	}
	return campaignSetLabels[set]
}

func campaignSetTabLabels() []string {
	out := make([]string, len(campaignSetLabels))
	for i := range out {
		out[i] = campaignSetLabel(i)
	}
	return out
}

func campaignStateLabel(state int) string {
	switch state {
	case 2:
		return tr("camp.state.completed")
	case 1:
		return tr("camp.state.available")
	}
	return tr("common.locked")
}

func campaignStateColor(state int) (fill, text color.NRGBA) {
	switch state {
	case 2:
		return uiOK, uiTextLight
	case 1:
		return uiOrange, uiTextDark
	}
	return uiInk500, uiTextLight
}

// ---------------------------------------------------------------------------
// Update / draw entry points

func (g *Game) updateCampaignMenu() {
	if g.allowCheats && inpututil.IsKeyJustPressed(ebiten.KeyF10) {
		switch g.campaignSet() {
		case campaignSetGM2:
			if g.campaignPhase == 1 {
				g.unlockAllGM2CampaignLevelsCheat()
				g.playSourceSFX("menu.wav", false)
			}
		case campaignSetExtra:
			if g.campaignPhase == 1 {
				g.unlockAllExtraCampaignLevelsCheat()
				g.playSourceSFX("menu.wav", false)
			}
		default:
			g.unlockAllCampaignLevelsCheat()
			g.playSourceSFX("menu.wav", false)
		}
	}
	// A focused name field owns the keyboard for the whole frame, including
	// the Enter/Esc that ends the edit.
	textFocus := g.campaignNameFocus > 0
	if g.campaignPhase != 1 {
		g.updateCampaignNameInput()
	}
	g.preloadCampaignMapThumbs()
	in := g.readUIInput(&g.campaignUI)
	if textFocus {
		in = in.pointerOnly()
	}
	g.runCampaignUpdate(in)
}

// runCampaignUpdate is one update pass for a frame of input (tests drive it).
func (g *Game) runCampaignUpdate(in uiInput) {
	ctx := g.campaignUI.begin(uiPassUpdate, nil, in)
	g.buildCampaign(ctx)
	ctx.end()
}

func (g *Game) drawCampaignMenu(screen *ebiten.Image) {
	ctx := g.campaignUI.begin(uiPassDraw, screen, uiInput{X: g.uiLastCursorX, Y: g.uiLastCursorY})
	g.buildCampaign(ctx)
	ctx.end()
}

func (g *Game) buildCampaign(ctx *uiCtx) {
	// The kit screen has no Flash cross-fade: the briefing opens and closes
	// at once (old phases 2 -> 3 and 4 -> 1).
	if ctx.pass == uiPassUpdate {
		switch g.campaignPhase {
		case 2:
			g.campaignPhase = 3
		case 4:
			g.campaignPhase = 1
		}
	}
	ctx.Page(0.9)
	if g.campaignLoadoutSlot > 0 {
		if g.campaignBriefingOpen() && g.campaignPlayers[g.campaignLoadoutSlot-1].Type != 0 {
			g.buildCampaignLoadout(ctx)
			return
		}
		g.campaignLoadoutSlot = 0
	}
	if g.campaignBriefingOpen() {
		g.buildCampaignBriefing(ctx)
		return
	}
	g.buildCampaignList(ctx)
}

// ---------------------------------------------------------------------------
// Mission list

func campaignGridLayout(set int) (cols, rows int) {
	switch set {
	case campaignSetGM2:
		return 4, 4
	case campaignSetExtra:
		return 4, 3
	}
	return 5, 2
}

func campaignTileRect(set, i int) Rect {
	cols, rows := campaignGridLayout(set)
	gap := 8.0
	w := (campaignGridRect.W - float64(cols-1)*gap) / float64(cols)
	h := (campaignGridRect.H - float64(rows-1)*gap) / float64(rows)
	return Rect{X: campaignGridRect.X + float64(i%cols)*(w+gap), Y: campaignGridRect.Y + float64(i/cols)*(h+gap), W: w, H: h}
}

// campaignPageRange is the mission range (1-based levels) shown on the list.
func (g *Game) campaignPageRange(set int) (first, last int) {
	if set != campaignSetExtra {
		return 1, campaignMissionCount(set)
	}
	if g.extraCampaignPage < 0 || g.extraCampaignPage >= extraCampaignPageCount() {
		g.extraCampaignPage = 0
	}
	start, end := extraCampaignPageRange(g.extraCampaignPage)
	return start + 1, end
}

func campaignMissionID(level int) string { return fmt.Sprintf("camp.m.%d", level) }

func (g *Game) buildCampaignList(ctx *uiCtx) {
	// The result modal blocks the list from its first frame (the registry of
	// the previous frame may not contain the modal yet).
	if g.campaignResultVisible() && ctx.topLayer < 1 {
		ctx.topLayer = 1
	}
	set := g.campaignSet()
	done := g.campaignCompletedCount(set)
	ctx.Header(tr("camp.title"), trf("camp.list.trail", "set", campaignSetName(set), "done", done, "total", campaignMissionCount(set)))
	if t := ctx.TabBarIDs("camp.set", campaignTabBarRect, campaignSetLabels, campaignSetTabLabels(), set); t != set {
		g.selectCampaignSet(t)
		return
	}

	first, last := g.campaignPageRange(set)
	infoLevel := 0
	infoID := ctx.InfoID()
	for level := first; level <= last; level++ {
		level := level
		info := g.campaignMission(set, level)
		state := g.campaignMissionState(set, level)
		id := campaignMissionID(level)
		body := trf("camp.tile.info", "map", info.mapName, "brief", info.briefing)
		if state == 0 {
			body = tr("camp.tile.locked")
		}
		if ctx.Tile(id, campaignTileRect(set, level-first), "", uiTileOpts{
			Selected: g.campaignLevel == level, Disabled: state == 0, Locked: state == 0,
			InfoTitle: trf("camp.mission_title", "n", level, "title", info.title), InfoBody: body,
			Art: func(dst *ebiten.Image, inner Rect) { g.drawCampaignMissionTile(dst, inner, set, level, info, state) },
		}) {
			g.openCampaignMission(level)
			g.campaignUI.focus = ""
			return
		}
		if id == infoID {
			infoLevel = level
		}
	}
	if infoLevel == 0 {
		infoLevel = g.campaignLevel
		if infoLevel < first || infoLevel > last {
			infoLevel = g.campaignNextMission(set)
		}
		if infoLevel == 0 {
			infoLevel = first
		}
	}
	g.drawCampaignListInfo(ctx, set, infoLevel)

	if ctx.Button("camp.back", uiActionBackRect(), tr("camp.main_menu"), uiButtonOpts{InfoTitle: tr("camp.main_menu")}) {
		g.campaignBackToMainMenu()
		return
	}
	if set == campaignSetExtra {
		pages := extraCampaignPageCount()
		page := g.extraCampaignPage
		if d := ctx.Stepper("camp.page", campaignPageRect, trf("camp.page", "page", page+1, "pages", pages), page > 0, page+1 < pages, false,
			tr("camp.page.title"), tr("camp.page.info")); d != 0 {
			g.extraCampaignPage = page + d
			g.playSourceSFX("menu.wav", false)
		}
	}
	next := g.campaignNextMission(set)
	nextLabel := tr("camp.all_completed")
	if next > 0 {
		nextLabel = trf("camp.next", "n", next)
	}
	if ctx.Button("camp.next", uiActionPrimaryRect(240), nextLabel, uiButtonOpts{Kind: uiButtonPrimary, Disabled: next == 0,
		InfoTitle: tr("camp.next_mission"), InfoBody: tr("camp.next.info")}) {
		g.openCampaignMission(next)
		g.campaignUI.focus = ""
		return
	}
	hints := []uiKeyHint{{"ESC", tr("camp.hint.main_menu")}, {"UP/DOWN", tr("camp.hint.move")}, {"LEFT/RIGHT", tr("camp.hint.move")},
		{"ENTER", tr("camp.hint.briefing")}, {"Q", tr("camp.hint.prev_set")}, {"E", tr("camp.hint.next_set")}}
	if g.allowCheats {
		hints = append(hints, uiKeyHint{"F10", tr("camp.hint.unlock_all")})
	}
	ctx.KeyHintBar(hints)

	if g.campaignResultVisible() {
		g.buildCampaignResult(ctx)
		return
	}
	if ctx.Back() {
		g.campaignBackToMainMenu()
	}
}

func (g *Game) campaignBackToMainMenu() {
	// Symbol948.btn_back plays menu.wav.
	g.playSourceSFX("menu.wav", false)
	g.campaignUI.reset()
	g.beginFade(screenMainMenu, fadePurposeScreen)
}

// drawCampaignMissionTile draws a mission tile's content: arena / level art,
// number, title and state.
func (g *Game) drawCampaignMissionTile(dst *ebiten.Image, r Rect, set, level int, info campaignMissionInfo, state int) {
	bandH := math.Min(r.H*0.5, 96)
	band := Rect{X: r.X, Y: r.Y, W: r.W, H: bandH}
	uiFillRound(dst, band, 4, uiInk700)
	g.drawCampaignMissionArt(dst, band, set, level, info.mapID)
	badge := Rect{X: r.X + 4, Y: r.Y + 4, W: uiMeasure(true, uiSizeHint, fmt.Sprint(level)) + 14, H: 20}
	uiFillRound(dst, badge, 3, uiInk900)
	uiTextIn(dst, fmt.Sprint(level), true, uiSizeHint, uiTextLight, badge, uiAlignCenter, 2)
	if info.boss {
		boss := tr("camp.boss")
		w := uiMeasure(true, uiSizeHint, boss) + 12
		b := Rect{X: r.X + r.W - w - 4, Y: r.Y + bandH - 24, W: w, H: 20}
		uiFillRound(dst, b, 3, uiDanger)
		uiTextIn(dst, boss, true, uiSizeHint, uiTextLight, b, uiAlignCenter, 2)
	}
	y := r.Y + bandH + 14
	lines := wrapTextToWidth(info.title, r.W-8, func(s string) float64 { return uiMeasure(true, uiSizeBody, s) })
	maxLines := 1
	if r.H-bandH > 90 {
		maxLines = 2
	}
	for i, line := range lines {
		if i >= maxLines {
			break
		}
		if i == maxLines-1 && len(lines) > maxLines {
			line = uiFit(line+" "+strings.Join(lines[i+1:], " "), true, uiSizeBody, r.W-8)
		}
		uiText(dst, line, true, uiSizeBody, uiTextDark, r.X+4, y, uiAlignLeft)
		y += 17
	}
	sub := strings.ToUpper(info.mapName)
	if set == campaignSetExtra {
		sub = info.mode
	}
	if r.Y+r.H-y > 30 {
		uiText(dst, uiFit(sub, false, uiSizeHint, r.W-8), false, uiSizeHint, uiTextMutedDk, r.X+4, y, uiAlignLeft)
	}
	drawCampaignStateChip(dst, r.X+4, r.Y+r.H-20, 18, state, false)
}

// drawCampaignMissionArt fills r with the GM1 level thumbnail (Symbol 52...)
// or the mission's arena preview.
func (g *Game) drawCampaignMissionArt(dst *ebiten.Image, r Rect, set, level, mapID int) {
	if g.assets == nil {
		return
	}
	var art *SourceRaster
	if set == campaignSetGM1 {
		art = g.assets.CampaignThumbs[level]
	}
	if art == nil {
		art = g.assets.MapPreviewImages[mapID]
	}
	if art == nil && g.customMapThumbCache != nil {
		if thumb := g.customMapThumbCache[mapID]; thumb != nil {
			art = &SourceRaster{Image: thumb}
		}
	}
	if art == nil {
		// GM2 arenas 10-21 have no preview bitmap: a rendered thumbnail
		// arrives over the next frames (preloadCampaignMapThumbs).
		uiTextIn(dst, strings.ToUpper(onlineMapNumberLabel(mapID)), true, uiSizeHint, uiTextMuted, r, uiAlignCenter, 4)
		return
	}
	drawRasterCover(dst, art, r)
}

// drawRasterCover scales raster to cover r (cropping the overflow).
func drawRasterCover(dst *ebiten.Image, raster *SourceRaster, r Rect) {
	if dst == nil || raster == nil || raster.Image == nil || r.W <= 0 || r.H <= 0 {
		return
	}
	b := raster.Image.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return
	}
	s := math.Max(r.W/float64(b.Dx()), r.H/float64(b.Dy()))
	clip := image.Rect(int(math.Ceil(r.X)), int(math.Ceil(r.Y)), int(math.Floor(r.X+r.W)), int(math.Floor(r.Y+r.H)))
	sub, ok := dst.SubImage(clip.Intersect(dst.Bounds())).(*ebiten.Image)
	if !ok {
		return
	}
	op := &ebiten.DrawImageOptions{}
	op.Filter = ebiten.FilterLinear
	op.GeoM.Translate(-float64(b.Min.X), -float64(b.Min.Y))
	op.GeoM.Scale(s, s)
	op.GeoM.Translate(r.X+(r.W-float64(b.Dx())*s)/2, r.Y+(r.H-float64(b.Dy())*s)/2)
	sub.DrawImage(raster.Image, op)
}

func (g *Game) drawCampaignListInfo(ctx *uiCtx, set, level int) {
	if !ctx.drawing() {
		return
	}
	r := campaignInfoRect
	uiFillRound(ctx.dst, r, 6, uiInk700)
	info := g.campaignMission(set, level)
	state := g.campaignMissionState(set, level)
	art := Rect{X: r.X + 10, Y: r.Y + 10, W: r.W - 20, H: 120}
	uiFillRound(ctx.dst, art, 4, uiInk900)
	g.drawCampaignMissionArt(ctx.dst, art, set, level, info.mapID)
	y := art.Y + art.H + 22
	uiText(ctx.dst, trf("camp.mission_n", "n", level), true, uiSizeHint, uiOrange, r.X+14, y, uiAlignLeft)
	drawCampaignStateChip(ctx.dst, r.X+r.W-14, y-10, 20, state, true)
	y += 24
	uiText(ctx.dst, uiFit(info.title, true, uiSizeSection, r.W-28), true, uiSizeSection, uiTextLight, r.X+14, y, uiAlignLeft)
	y += 24
	uiText(ctx.dst, uiFit(strings.ToUpper(info.mapName), true, uiSizeHint, r.W-28), true, uiSizeHint, uiTextMuted, r.X+14, y, uiAlignLeft)
	y += 24
	rows := [][2]string{{tr("camp.row.mode"), info.mode}, {tr("camp.row.lives"), info.lives}}
	for _, row := range rows {
		uiText(ctx.dst, row[0], true, uiSizeHint, uiTextMuted, r.X+14, y, uiAlignLeft)
		uiText(ctx.dst, uiFit(row[1], true, uiSizeHint, r.W-90), true, uiSizeHint, uiTextLight, r.X+76, y, uiAlignLeft)
		y += 19
	}
	y += 6
	uiText(ctx.dst, tr("camp.row.opponents"), true, uiSizeHint, uiOrange, r.X+14, y, uiAlignLeft)
	y += 19
	for i, line := range info.opponents {
		if i >= 4 {
			break
		}
		uiText(ctx.dst, uiFit(line, false, uiSizeHint, r.W-28), false, uiSizeHint, uiTextLight, r.X+14, y, uiAlignLeft)
		y += 18
	}
	if state == 0 {
		uiParagraph(ctx.dst, tr("camp.locked.info"), false, uiSizeHint, uiTextMuted, r.X+14, y+8, r.W-28, 17, 2)
		return
	}
	left := int((r.Y + r.H - 10 - y) / 17)
	uiParagraph(ctx.dst, info.briefing, false, uiSizeHint, uiTextMuted, r.X+14, y+8, r.W-28, 17, left)
}

// ---------------------------------------------------------------------------
// Briefing

func (g *Game) buildCampaignBriefing(ctx *uiCtx) {
	set := g.campaignSet()
	level := g.campaignLevel
	info := g.campaignMission(set, level)
	ctx.Header(info.title, trf("camp.trail", "set", campaignSetName(set), "n", level))

	coop := 0
	if g.campaignPlayers[1].Type != 0 {
		coop = 1
	}
	coopBody := tr("camp.coop.info")
	if !g.campaignCoopAllowed() {
		coopBody = tr("camp.coop.solo_info")
	}
	if v := ctx.Segmented("camp.coop", campaignCoopRect, []string{tr("camp.coop.solo"), tr("camp.coop.coop")}, coop, !g.campaignCoopAllowed(), tr("camp.row.players"), coopBody); v != coop {
		g.setCampaignCoop(v == 1)
	}

	for slot := range g.campaignPlayers {
		g.buildCampaignPlayerCard(ctx, slot)
	}
	g.drawCampaignBriefingCard(ctx, set, level, info)

	if ctx.Button("camp.brief.back", uiActionBackRect(), tr("camp.missions"), uiButtonOpts{InfoTitle: tr("common.back"), InfoBody: tr("camp.missions.info")}) {
		g.playSourceSFX("menu.wav", false)
		g.closeCampaignBriefing()
		return
	}
	hostBody := tr("camp.host.info")
	hostDisabled := g.campaignMissionState(set, level) == 0 || g.fadeActive
	if campaignMissionSolo(set, level) {
		hostDisabled, hostBody = true, tr("camp.host.solo_info")
	}
	if ctx.Button("camp.host", campaignHostBtnRect, tr("camp.host"), uiButtonOpts{Disabled: hostDisabled,
		InfoTitle: tr("camp.host"), InfoBody: hostBody}) {
		g.playSourceSFX("menu.wav", false)
		g.openCampaignOnlineHost()
		return
	}
	if ctx.Button("camp.start", campaignStartBtnRect, tr("camp.start"), uiButtonOpts{Kind: uiButtonPrimary,
		Disabled: g.campaignMissionState(set, level) == 0 || g.fadeActive, InfoTitle: tr("camp.start")}) {
		g.startSelectedCampaignMission()
		return
	}
	ctx.KeyHintBar([]uiKeyHint{{"ESC", tr("camp.hint.missions")}, {"UP/DOWN", tr("camp.hint.move")}, {"LEFT/RIGHT", tr("camp.hint.move")},
		{"ENTER", tr("camp.hint.select")}, {"TAB", tr("camp.hint.next_control")}})

	if ret := g.campaignLoadoutReturn; ret > 0 && ctx.pass == uiPassUpdate {
		g.campaignLoadoutReturn = 0
		ctx.st.focus = fmt.Sprintf("camp.p%d.edit", ret-1)
	}
	if ctx.Back() {
		g.playSourceSFX("menu.wav", false)
		g.closeCampaignBriefing()
	}
}

// setCampaignCoop is the old P2 HUMAN PLAYER / CLEAR SLOT card buttons.
func (g *Game) setCampaignCoop(on bool) {
	if on {
		if g.campaignCoopAllowed() {
			g.activateCampaignPlayerHit(campaignPlayerHitHumanBase + 1)
		}
		return
	}
	g.activateCampaignPlayerHit(campaignPlayerHitClearBase + 1)
}

func (g *Game) buildCampaignPlayerCard(ctx *uiCtx, slot int) {
	cfg := g.campaignPlayers[slot]
	if slot == 0 && cfg.Type == 0 {
		cfg.Type = 1 // P1 always plays (start*Mission forces it)
	}
	r := campaignPlayerCardRect(slot)
	x, w := r.X+12, r.W-24
	empty := cfg.Type == 0
	kind := tr("camp.card.human")
	if empty {
		kind = tr("camp.card.empty")
	}
	ctx.PlayerCard(r, slot, cfg.Color, empty, kind)
	if empty {
		allowed := g.campaignCoopAllowed()
		if ctx.drawing() {
			title, body := trf("common.player_n", "n", 2), tr("camp.card.p2.info")
			if !allowed {
				title, body = tr("camp.card.solo"), tr("camp.card.solo.info")
			}
			uiText(ctx.dst, title, true, uiSizeSection, uiTextDark, x, r.Y+70, uiAlignLeft)
			uiParagraph(ctx.dst, body, false, uiSizeBody, uiTextMutedDk, x, r.Y+102, w, 19, 5)
		}
		if ctx.Button("camp.p2.add", Rect{X: x, Y: r.Y + r.H - 56, W: w, H: 40}, tr("camp.card.add_p2"), uiButtonOpts{Kind: uiButtonPrimary, Size: uiSizeBody,
			Disabled: !allowed, InfoTitle: tr("camp.coop.coop"), InfoBody: tr("camp.card.add_p2.info")}) {
			g.setCampaignCoop(true)
		}
		return
	}
	if ctx.drawing() {
		name := strings.TrimSpace(cfg.Name)
		if name == "" {
			name = trf("common.player_n", "n", slot+1)
		}
		uiText(ctx.dst, uiFit(strings.ToUpper(name), true, uiSizeButton, w), true, uiSizeButton, uiTextDark, x, r.Y+62, uiAlignLeft)
		preview := Rect{X: x, Y: r.Y + 80, W: w, H: 120}
		uiFillRound(ctx.dst, preview, 6, uiPaperShade)
		g.drawLoadoutCharacterIn(ctx.dst, cfg, uiInset(preview, 4))
		drawLoadoutGearRows(ctx.dst, cfg, x, r.Y+220, w, 20, uiTextMutedDk, uiTextDark)
		uiText(ctx.dst, uiFit(customLocalControlsHint(g.controlConfigs[slot]), false, uiSizeHint, w), false, uiSizeHint, uiTextMutedDk, x, r.Y+306, uiAlignLeft)
	}
	editY := r.Y + r.H - 56
	if slot == 1 {
		editY = r.Y + r.H - 100
		if ctx.Button("camp.p2.remove", Rect{X: x, Y: r.Y + r.H - 52, W: w, H: 36}, tr("camp.card.remove_p2"), uiButtonOpts{Kind: uiButtonDanger, Size: uiSizeBody,
			InfoTitle: tr("camp.coop.solo"), InfoBody: tr("camp.card.remove_p2.info")}) {
			g.setCampaignCoop(false)
			return
		}
	}
	if ctx.Button(fmt.Sprintf("camp.p%d.edit", slot), Rect{X: x, Y: editY, W: w, H: 40}, tr("camp.card.edit"), uiButtonOpts{Size: uiSizeBody,
		InfoTitle: tr("camp.card.edit"), InfoBody: tr("camp.card.edit.info")}) {
		g.openCampaignLoadout(slot)
	}
}

func (g *Game) drawCampaignBriefingCard(ctx *uiCtx, set, level int, info campaignMissionInfo) {
	if !ctx.drawing() {
		return
	}
	r := campaignBriefCard
	ctx.Card(r, "")
	art := Rect{X: r.X + 10, Y: r.Y + 10, W: r.W - 20, H: 132}
	uiFillRound(ctx.dst, art, 4, uiInk900)
	g.drawCampaignMissionArt(ctx.dst, art, set, level, info.mapID)
	state := g.campaignMissionState(set, level)
	drawCampaignStateChip(ctx.dst, art.X+art.W-8, art.Y+8, 20, state, true)

	x, w := r.X+16, r.W-32
	y := art.Y + art.H + 22
	uiText(ctx.dst, trf("camp.brief.mission_map", "n", level, "map", strings.ToUpper(info.mapName)), true, uiSizeHint, uiTextMutedDk, x, y, uiAlignLeft)
	y += 24
	rows := [][2]string{{tr("camp.row.mode"), info.mode}, {tr("camp.row.your_lives"), info.lives}, {tr("camp.row.pickups"), info.pickups}}
	if info.rules != "" {
		rows = append(rows, [2]string{tr("camp.row.rules"), info.rules})
	}
	if info.returns != "" {
		rows = append(rows, [2]string{tr("camp.row.returns"), info.returns})
	}
	for _, row := range rows {
		uiText(ctx.dst, row[0], true, uiSizeHint, uiTextMutedDk, x, y, uiAlignLeft)
		uiText(ctx.dst, uiFit(row[1], true, uiSizeHint, w-96), true, uiSizeHint, uiTextDark, x+96, y, uiAlignLeft)
		y += 19
	}
	y += 6
	uiText(ctx.dst, tr("camp.row.opponents"), true, uiSizeHint, uiOrangePress, x, y, uiAlignLeft)
	y += 19
	for _, line := range info.opponents {
		uiText(ctx.dst, uiFit(line, true, uiSizeHint, w), true, uiSizeHint, uiTextDark, x, y, uiAlignLeft)
		y += 18
	}
	if len(info.rewards) > 0 {
		names := make([]string, 0, len(info.rewards))
		for _, gun := range info.rewards {
			names = append(names, weaponDisplayName(gun))
		}
		y += 4
		uiText(ctx.dst, tr("camp.row.reward"), true, uiSizeHint, uiOrangePress, x, y, uiAlignLeft)
		uiText(ctx.dst, uiFit(strings.ToUpper(strings.Join(names, " + ")), true, uiSizeHint, w-96), true, uiSizeHint, uiTextDark, x+96, y, uiAlignLeft)
		y += 18
	}
	left := int((r.Y + r.H - 10 - y) / 18)
	uiParagraph(ctx.dst, info.briefing, false, uiSizeBody, uiTextMutedDk, x, y+10, w, 18, left)
}

// ---------------------------------------------------------------------------
// Campaign loadout

func (g *Game) campaignLoadoutBinding(slot int) loadoutBinding {
	return loadoutBinding{
		slot: slot, cfg: g.campaignPlayers[slot],
		unlocked:  g.campaignSelectionUnlocked,
		activate:  func(code int) { g.activateCampaignPlayerHit(code) },
		selectHit: func(editor, n int) int { return campaignSelectHit(slot, editor, n) },
		colorHit:  func(n int) int { return campaignSelectHit(slot, customEditColor, n) },
		gunHit: func(n int) int {
			if n >= 98 {
				return campaignDevelopedGunHit(slot, n)
			}
			return campaignSelectHit(slot, customEditGun, n)
		},
		throwHit:  func(kind int) int { return campaignThrowableChoiceHit(slot, kind) },
		nameHit:   campaignPlayerHitNameBase + slot,
		nameFocus: &g.campaignNameFocus,
	}
}

func (g *Game) openCampaignLoadout(slot int) {
	if slot < 0 || slot >= len(g.campaignPlayers) {
		return
	}
	if slot == 0 && g.campaignPlayers[0].Type == 0 {
		g.campaignPlayers[0].Type = 1
	}
	if g.campaignPlayers[slot].Type == 0 {
		return
	}
	g.campaignLoadoutSlot = slot + 1
	g.campaignNameFocus = 0
	if g.customLoadoutTab < 0 || g.customLoadoutTab >= loadoutTabCount {
		g.customLoadoutTab = loadoutTabCharacter
	}
	g.customLoadoutFocusPending = true
}

func (g *Game) closeCampaignLoadout() {
	if g.campaignLoadoutSlot > 0 {
		g.campaignLoadoutReturn = g.campaignLoadoutSlot
	}
	g.campaignLoadoutSlot = 0
	g.campaignNameFocus = 0
	g.customLoadoutFocusPending = false
}

func (g *Game) buildCampaignLoadout(ctx *uiCtx) {
	slot := g.campaignLoadoutSlot - 1
	other := 1 - slot
	switchable := g.campaignPlayers[other].Type != 0 || other == 0
	g.buildLoadoutScreen(ctx, g.campaignLoadoutBinding(slot), loadoutScreenOpts{
		trail:      trf("camp.trail", "set", campaignSetName(g.campaignSet()), "n", g.campaignLevel),
		switchable: switchable,
		onSwitch: func(int) {
			g.campaignNameFocus = 0
			g.campaignLoadoutSlot = other + 1
		},
		onClose:  g.closeCampaignLoadout,
		doneInfo: tr("camp.loadout.done_info"),
	})
}

// ---------------------------------------------------------------------------
// Results

// recordCampaignResult remembers the outcome of a campaign match that ended
// by itself (not left through the pause menu) for the results modal.
func (g *Game) recordCampaignResult(won bool) {
	res := campaignResultInfo{open: true, won: won, set: g.campaignSet(), level: g.campaignLevel}
	if won && res.set == campaignSetGM1 && res.level >= 1 && res.level <= len(gm1CampaignRewards) {
		for i, idx := range gm1CampaignRewards[res.level-1] {
			res.unlock[i] = idx + 10
		}
	}
	for _, p := range g.players {
		if p == nil || p.AI || p.IsDouble {
			continue
		}
		acc := 0
		if p.ShotsFired > 0 {
			acc = int(math.Round(float64(p.HitsLanded) / float64(p.ShotsFired) * 100))
		}
		name := strings.TrimSpace(p.Name)
		if name == "" {
			name = fmt.Sprintf("Player %d", p.ID)
		}
		res.lines = append(res.lines, campaignResultLineWire(strings.ToUpper(name), p.Kills, p.Deaths, acc))
	}
	g.campaignResult = res
}

func (g *Game) campaignResultVisible() bool {
	return g.campaignResult.open || (g.campaignShowUnlock >= 1 && g.campaignShowUnlock <= 10)
}

func (g *Game) closeCampaignResult() {
	// Symbol947 Continue plays menu.wav after clearing the unlock popup.
	g.playSourceSFX("menu.wav", false)
	g.campaignResult.open = false
	g.campaignShowUnlock = 0
}

func (g *Game) buildCampaignResult(ctx *uiCtx) {
	res := g.campaignResult
	if !res.open {
		// GM1 unlock popup without a recorded match (old state only).
		res = campaignResultInfo{won: true, set: campaignSetGM1, level: g.campaignShowUnlock}
		for i, idx := range gm1CampaignRewards[res.level-1] {
			res.unlock[i] = idx + 10
		}
	}
	r := campaignResultRect
	ctx.BeginModal(r, campaignResultTitle(res.won))
	g.drawCampaignResultBody(ctx, r, res, false)
	bw := (r.W - 16*3) / 2
	if ctx.Button("camp.res.retry", Rect{X: r.X + 16, Y: r.Y + r.H - 60, W: bw, H: 44}, tr("camp.res.retry"), uiButtonOpts{
		InfoTitle: tr("camp.res.retry"), InfoBody: tr("camp.res.retry.info")}) {
		g.closeCampaignResult()
		g.campaignSetGM2 = res.set == campaignSetGM2
		g.campaignSetExtra = res.set == campaignSetExtra
		g.campaignLevel = res.level
		g.startSelectedCampaignMission()
		ctx.EndModal()
		return
	}
	if ctx.Button("camp.res.ok", Rect{X: r.X + 32 + bw, Y: r.Y + r.H - 60, W: bw, H: 44}, tr("common.continue"), uiButtonOpts{Kind: uiButtonPrimary}) {
		g.closeCampaignResult()
	}
	ctx.EndModal()
	if ctx.Back() {
		g.closeCampaignResult()
	}
}

// drawCampaignResultBody draws the result modal's content (local and online;
// an online guest gets the note that progress is the host's).
func (g *Game) drawCampaignResultBody(ctx *uiCtx, r Rect, res campaignResultInfo, guest bool) {
	info := g.campaignMission(res.set, res.level)
	if ctx.drawing() {
		accent := uiOK
		if !res.won {
			accent = uiDanger
		}
		uiFillRect(ctx.dst, Rect{X: r.X, Y: r.Y + 44, W: r.W, H: 4}, accent)
		uiText(ctx.dst, trf("camp.res.mission", "set", campaignSetName(res.set), "n", res.level, "title", info.title), true, uiSizeBody, uiTextMutedDk, r.X+16, r.Y+68, uiAlignLeft)
		y := r.Y + 100
		for _, line := range res.lines {
			uiText(ctx.dst, uiFit(campaignResultLineText(line), true, uiSizeBody, r.W-32), true, uiSizeBody, uiTextDark, r.X+16, y, uiAlignLeft)
			y += 22
		}
		if res.unlock[0] != 0 {
			y += 8
			label := tr("camp.res.unlocked")
			if guest {
				label = tr("camp.res.unlocked_host")
			}
			uiText(ctx.dst, label, true, uiSizeButton, uiOrangePress, r.X+16, y, uiAlignLeft)
			y += 18
			for i, gun := range res.unlock {
				g.assets.EnsureGunLibrary()
				cell := Rect{X: r.X + 16 + float64(i)*246, Y: y, W: 238, H: 92}
				uiFillRound(ctx.dst, cell, 5, uiPaperShade)
				drawSetupThumbFit(ctx.dst, g.gunLibraryRaster(gun), Rect{X: cell.X + 6, Y: cell.Y + 4, W: cell.W - 12, H: 60}, 1)
				uiTextIn(ctx.dst, strings.ToUpper(weaponDisplayName(gun)), true, uiSizeHint, uiTextDark, Rect{X: cell.X, Y: cell.Y + 66, W: cell.W, H: 22}, uiAlignCenter, 4)
			}
		} else if guest && res.won {
			uiParagraph(ctx.dst, tr("camp.res.host_saved"), false, uiSizeBody, uiTextMutedDk, r.X+16, y+10, r.W-32, 19, 2)
		} else if !res.won {
			uiParagraph(ctx.dst, tr("camp.res.lost"), false, uiSizeBody, uiTextMutedDk, r.X+16, y+10, r.W-32, 19, 3)
		} else if next := g.campaignNextMission(res.set); next > 0 {
			uiText(ctx.dst, trf("camp.res.next_available", "n", next), false, uiSizeBody, uiTextMutedDk, r.X+16, y+10, uiAlignLeft)
		}
	}
}

func campaignResultTitle(won bool) string {
	if won {
		return tr("camp.res.complete")
	}
	return tr("camp.res.failed")
}

// campaignResultLineWire is one player's result line as the host records it.
// The line goes to online guests (CampaignNetResult.Lines), so its format is
// part of the wire protocol and stays English; campaignResultLineText
// translates it for display.
func campaignResultLineWire(name string, kills, deaths, accuracy int) string {
	return fmt.Sprintf("%s:  %d KILLS  /  %d DEATHS  /  %d%% ACCURACY", name, kills, deaths, accuracy)
}

var campaignResultLineRe = regexp.MustCompile(`^(.*):  (-?\d+) KILLS  /  (-?\d+) DEATHS  /  (-?\d+)% ACCURACY$`)

func campaignResultLineText(line string) string {
	m := campaignResultLineRe.FindStringSubmatch(line)
	if m == nil {
		return line
	}
	return trf("camp.res.line", "name", m[1], "kills", m[2], "deaths", m[3], "accuracy", m[4])
}

// preloadCampaignMapThumbs renders at most one missing arena thumbnail per
// frame (GM2 arenas without a preview bitmap), like the Custom Game MAPS tab.
func (g *Game) preloadCampaignMapThumbs() {
	g.preloadCampaignSetThumbs(g.campaignSet())
}

// preloadCampaignSetThumbs is preloadCampaignMapThumbs for one set (the
// online campaign lobby shows the host's set).
func (g *Game) preloadCampaignSetThumbs(set int) {
	if g.assets == nil || set == campaignSetGM1 || set < campaignSetGM1 || set > campaignSetExtra {
		return
	}
	for level := 1; level <= campaignMissionCount(set); level++ {
		id := g.campaignMission(set, level).mapID
		if id <= 0 || g.assets.MapPreviewImages[id] != nil {
			continue
		}
		if g.customMapThumbCache != nil && g.customMapThumbCache[id] != nil {
			continue
		}
		g.ensureOnlineMapThumb(id)
		return
	}
}

// drawCampaignStateChip draws the LOCKED / AVAILABLE / COMPLETED chip with its
// left edge (or right edge when alignRight) at x.
func drawCampaignStateChip(dst *ebiten.Image, x, y, h float64, state int, alignRight bool) {
	fill, text := campaignStateColor(state)
	label := campaignStateLabel(state)
	w := uiMeasure(true, uiSizeHint, label) + 14
	if alignRight {
		x -= w
	}
	chip := Rect{X: x, Y: y, W: w, H: h}
	uiFillRound(dst, chip, 3, fill)
	uiTextIn(dst, label, true, uiSizeHint, text, chip, uiAlignCenter, 2)
}
