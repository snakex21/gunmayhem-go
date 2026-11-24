package game

import (
	"errors"
	"fmt"
	"image/color"
	"strings"
	"unicode/utf8"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/ebitenutil"
)

// campaign_online.go: online co-op campaign (protocol 28).
//
// The host opens a session from the mission briefing (HOST ONLINE). The lobby
// MATCH / MAPS tabs show the campaign set and mission (guests read-only); the
// PLAYERS tab is the usual online slot list, guests edit only their own
// loadout and press READY. START MISSION runs the same start*Mission code as
// the local campaign: the humans are the host (P1) and every connected guest,
// the mission's enemy bots take the player IDs no human uses
// (campaignEnemyIDs), and everything else (enemies, waves, hazards, bosses,
// the win check, unlocks) runs on the host only. Progress is saved on the
// host's game; a guest's save never changes.
//
// After a mission every screen returns to the lobby with the result modal:
// the host chooses RETRY / NEXT MISSION / BACK TO LOBBY and the guests follow
// (they see the modal from the snapshot). A guest that joins during a mission
// watches (no player) until the next mission starts; a guest that leaves
// loses its player and the mission goes on.

var campaignTagColor = color.NRGBA{R: 0xd8, G: 0x6a, B: 0x1c, A: 0xff}

// CampaignNetState is the campaign part of a host snapshot (protocol 28).
type CampaignNetState struct {
	Online bool // the lobby is a campaign co-op session
	// Lobby selection and the host's mission states of that set (tiles).
	Set    int
	Level  int
	States [extraCampaignMissionCount]int
	// Running mission: its set (CampaignLevel is sent separately), the
	// runtime player ID -> mission enemy ID map (boss bars) and the hazard
	// HUD timers.
	Running     int
	EnemySpec   [maxOnlinePlayers + 1]int
	HazardFrame int
	WindDir     int
	WindTime    int
	Result      CampaignNetResult
}

// CampaignNetResult is the mission result modal shown on every screen.
type CampaignNetResult struct {
	Open   bool
	Won    bool
	Set    int
	Level  int
	Unlock [2]int
	Lines  [maxOnlinePlayers]string
}

// campaignSelection is a guest's own campaign tab and mission, kept while
// the host's mission state overwrites them (leaveOnlineCampaign restores).
type campaignSelection struct {
	saved      bool
	gm2, extra bool
	level      int
}

// rememberGuestCampaignSelection runs before a snapshot is applied: the
// first campaign snapshot of a session saves the guest's own selection.
func (g *Game) rememberGuestCampaignSelection(online bool) {
	if online && !g.onlineCampaign && !g.campaignGuestSaved.saved {
		g.campaignGuestSaved = campaignSelection{saved: true, gm2: g.campaignSetGM2, extra: g.campaignSetExtra, level: g.campaignLevel}
	}
}

type campaignHuman struct {
	id     int
	cfg    CustomPlayerConfig
	remote bool
}

func (g *Game) onlineCampaignHosting() bool {
	return g != nil && g.onlineCampaign && g.netplay != nil && g.netplay.mode == netplayHost
}

func (g *Game) onlineCampaignGuest() bool {
	return g != nil && g.onlineCampaign && g.netplay != nil && g.netplay.mode == netplayClient
}

// campaignMissionSolo: GM2 missions 1 (tutorial) and 16 (final test).
func campaignMissionSolo(set, level int) bool {
	return set == campaignSetGM2 && (level == 1 || level == 16)
}

// campaignMissionEnemyIDs are the mission's enemy bot slots (player IDs in
// the mission data), in spawn order.
func campaignMissionEnemyIDs(set, level int) []int {
	if level < 1 || level > campaignMissionCount(set) {
		return nil
	}
	switch set {
	case campaignSetGM2:
		ids := make([]int, 0, 3)
		for _, e := range gm2CampaignMissions[level-1].Enemies {
			ids = append(ids, e.ID)
		}
		return ids
	case campaignSetExtra:
		ids := make([]int, 0, 2)
		for _, e := range extraCampaignMissions[level-1].Enemies {
			ids = append(ids, e.ID)
		}
		return ids
	}
	if level == 6 {
		return []int{3, 4}
	}
	return []int{4}
}

// campaignMissionPlayerLimit is the largest number of humans a mission can
// take: the player IDs its enemy bots leave free (4 in all), 1 for a solo
// mission.
func campaignMissionPlayerLimit(set, level int) int {
	if campaignMissionSolo(set, level) {
		return 1
	}
	return min(max(maxOnlinePlayers-len(campaignMissionEnemyIDs(set, level)), 1), maxOnlinePlayers)
}

// campaignHumans are the mission's human players: P1 / P2 of the local
// briefing or, when hosting online, the host and every connected guest.
func (g *Game) campaignHumans(allowCoop bool) []campaignHuman {
	if g.onlineCampaignHosting() {
		return g.onlineCampaignHumans(allowCoop)
	}
	out := make([]campaignHuman, 0, len(g.campaignPlayers))
	for slot, cfg := range g.campaignPlayers {
		if slot == 0 && cfg.Type == 0 {
			cfg.Type = 1
		}
		if slot > 0 && !allowCoop {
			continue
		}
		if cfg.Type == 0 {
			continue
		}
		out = append(out, campaignHuman{id: slot + 1, cfg: cfg})
	}
	return out
}

func (g *Game) onlineConnectedIDs() [maxOnlinePlayers + 1]bool {
	var connected [maxOnlinePlayers + 1]bool
	if g.netplay == nil {
		return connected
	}
	for _, id := range g.netplay.connectedPlayerIDs() {
		if id >= 2 && id <= maxOnlinePlayers {
			connected[id] = true
		}
	}
	return connected
}

func (g *Game) onlineCampaignHumans(allowCoop bool) []campaignHuman {
	out := []campaignHuman{{id: 1, cfg: g.campaignOnlineConfig(g.customPlayers[0], 1)}}
	if !allowCoop {
		return out
	}
	connected := g.onlineConnectedIDs()
	for id := 2; id <= maxOnlinePlayers; id++ {
		cfg := g.customPlayers[id-1]
		if cfg.Type == 1 && connected[id] {
			out = append(out, campaignHuman{id: id, cfg: g.campaignOnlineConfig(cfg, id), remote: true})
		}
	}
	return out
}

// campaignOnlineConfig applies the campaign loadout rules to a lobby
// character: a starter handgun, a campaign perk (EXTRA: every perk) and a
// valid ability and throwable. Guest configs were sanitized on arrival
// (netwire_secure.go); this is the campaign's own rule on top.
func (g *Game) campaignOnlineConfig(cfg CustomPlayerConfig, id int) CustomPlayerConfig {
	cfg.Type = 1
	if strings.TrimSpace(cfg.Name) == "" {
		cfg.Name = fmt.Sprintf("Player %d", id)
	}
	if !isStarterHandgunNumber(cfg.Gun) {
		cfg.Gun = 1
	}
	cfg = migrateLegacyGearPerk(cfg)
	if !g.campaignSelectionUnlocked(customEditPerk, cfg.Perk) {
		cfg.Perk = 1
	}
	if !isSelectableAbility(cfg.Ability) {
		cfg.Ability = abilityNone
	}
	cfg.Throwable = normalizedThrowableType(cfg.Throwable)
	return cfg
}

// newCampaignHumanPlayer builds one human of a mission (the common part of
// the three start*Mission functions).
func (g *Game) newCampaignHumanPlayer(h campaignHuman, arena Map, mode, lives int) *Player {
	cfg := h.cfg
	p := NewPlayer(h.id, arena)
	p.Controls = g.controlConfigs[h.id-1]
	p.Name = cfg.Name
	p.PlayerColor = cfg.Color
	p.ShirtNumber = cfg.Shirt
	p.HatNumber = cfg.Hat
	p.EyeNumber = cfg.Eyes
	p.DefaultWeapon = cfg.Gun
	cfg = migrateLegacyGearPerk(cfg)
	p.PerkNumber = cfg.Perk
	p.AbilityNumber = resolveConfigAbility(cfg.Ability, nil)
	p.Team = 1
	p.configureSourceGameMode(mode, lives, arena)
	p.ThrowableType = normalizedThrowableType(cfg.Throwable)
	p.RemoteControlled = h.remote
	return p
}

// campaignEnemyIDs maps the mission's enemy slots onto player IDs no human
// uses. Locally (P1 / P2) the mission IDs are kept; online a guest may hold
// a mission ID, and that enemy takes a free ID instead. The map runtime ID ->
// mission ID is kept for the boss data (extraBossSpec) and sent to guests.
func (g *Game) campaignEnemyIDs(spec []int, humans []campaignHuman) ([]int, bool) {
	var used [maxOnlinePlayers + 1]bool
	for _, h := range humans {
		if h.id >= 1 && h.id <= maxOnlinePlayers {
			used[h.id] = true
		}
	}
	out := make([]int, len(spec))
	for i, id := range spec {
		if id >= 1 && id <= maxOnlinePlayers && !used[id] {
			out[i] = id
			used[id] = true
		}
	}
	next := 1
	for i := range spec {
		if out[i] != 0 {
			continue
		}
		for next <= maxOnlinePlayers && used[next] {
			next++
		}
		if next > maxOnlinePlayers {
			return nil, false
		}
		out[i] = next
		used[next] = true
	}
	var specIDs [maxOnlinePlayers + 1]int
	for i, id := range out {
		specIDs[id] = spec[i]
	}
	g.campaignEnemySpecIDs = specIDs
	return out, true
}

// campaignSpecIDOf is the mission enemy ID of the bot with player ID id.
func (g *Game) campaignSpecIDOf(id int) int {
	if id >= 1 && id <= maxOnlinePlayers && g.campaignEnemySpecIDs[id] != 0 {
		return g.campaignEnemySpecIDs[id]
	}
	return id
}

// campaignEnemyBot: a mission enemy bot (never a network-controlled slot).
func (g *Game) campaignEnemyBot(p *Player) bool {
	return g.campaignMode && p != nil && p.Team == campaignEnemyTeam && !p.IsDouble
}

// afterCampaignMissionStart finishes an online mission start on the host.
func (g *Game) afterCampaignMissionStart() {
	if !g.onlineCampaignHosting() {
		return
	}
	g.onlineMatchSetup = true
	// Doubles (GM1 mission 4) must never reuse a player slot ID.
	g.nextEntityID = max(g.nextEntityID, maxOnlinePlayers+1)
	g.campaignResult = campaignResultInfo{}
	g.campaignShowUnlock = 0
	g.resetOnlinePostGameReady()
}

// ---------------------------------------------------------------------------
// Hosting and starting

// openCampaignOnlineHost opens the online host setup for a campaign co-op
// session with the briefing's set and mission.
func (g *Game) openCampaignOnlineHost() {
	set, level := g.campaignSet(), g.campaignLevel
	if campaignMissionSolo(set, level) || g.campaignMissionState(set, level) == 0 {
		return
	}
	g.closeCampaignBriefing()
	g.customPage = customPageGame
	g.customMenuX = customPageTargetX(customPageGame)
	g.customLoadoutSlot = 0
	g.returnToOnlineServerBrowser()
	g.onlineCampaign = true
	g.onlineCampaignSet, g.onlineCampaignLevel = set, level
	// The campaign has no AI teammates: bot slots become empty and one slot
	// is open for a friend.
	for slot := 1; slot < len(g.customPlayers); slot++ {
		if g.customPlayers[slot].Type == 2 {
			g.customPlayers[slot].Type = 0
		}
	}
	if g.customPlayers[1].Type == 0 {
		g.customPlayers[1].Type = 1
	}
	g.customHostSetupOpen = true
	// English status text, translated where it is shown (trEnglish; id
	// camp.on.configure).
	g.multiplayerMessage = "CONFIGURE THE CAMPAIGN CO-OP SESSION"
	g.beginFade(screenCustomGame, fadePurposeScreen)
}

// onlineCampaignHumanCount: the host and every connected guest in a slot.
func (g *Game) onlineCampaignHumanCount() int {
	if !g.onlineCampaignHosting() {
		n := 0
		for i, present := range g.onlinePlayerSlots {
			if present || i == 0 {
				n++
			}
		}
		return n
	}
	return len(g.onlineCampaignHumans(true))
}

// onlineCampaignMissionProblem explains why a mission cannot start online
// ("" when it can). Guests see the same text from the snapshot's states.
func (g *Game) onlineCampaignMissionProblem(set, level int) string {
	if set < campaignSetGM1 || set > campaignSetExtra || level < 1 || level > campaignMissionCount(set) {
		return tr("camp.on.choose")
	}
	if g.onlineCampaignMissionState(set, level) == 0 {
		return tr("camp.on.locked")
	}
	if campaignMissionSolo(set, level) {
		return tr("camp.on.solo")
	}
	if limit, n := campaignMissionPlayerLimit(set, level), g.onlineCampaignHumanCount(); n > limit {
		return trf("camp.on.too_many", "limit", limit, "n", n)
	}
	return ""
}

// onlineCampaignMissionState: the host's save (a guest reads the host's
// states from the snapshot).
func (g *Game) onlineCampaignMissionState(set, level int) int {
	if g.netplay != nil && g.netplay.mode == netplayClient {
		if set != g.onlineCampaignSet || level < 1 || level > len(g.onlineCampaignStates) {
			return 0
		}
		return g.onlineCampaignStates[level-1]
	}
	return g.campaignMissionState(set, level)
}

// onlineCampaignReady: every connected guest pressed READY.
func (g *Game) onlineCampaignReady() (ready, total int) {
	ready, total = 1, 1
	if g.netplay == nil || g.netplay.mode != netplayHost {
		for i, present := range g.onlinePlayerSlots {
			if i > 0 && present {
				total++
				if g.postGameReady[i] {
					ready++
				}
			}
		}
		return ready, total
	}
	connected := g.onlineConnectedIDs()
	for id := 2; id <= maxOnlinePlayers; id++ {
		if connected[id] && g.customPlayers[id-1].Type == 1 {
			total++
			if g.netplay.postGameReadyFor(id) {
				ready++
			}
		}
	}
	return ready, total
}

// startOnlineCampaignMission starts the lobby's mission (or another one, for
// NEXT MISSION) for the host and every connected guest.
func (g *Game) startOnlineCampaignMission(set, level int) bool {
	if !g.onlineCampaignHosting() || g.fadeActive {
		return false
	}
	if problem := g.onlineCampaignMissionProblem(set, level); problem != "" {
		g.customUI.pushToast(problem, uiToastWarning)
		return false
	}
	g.closeCustomLoadout()
	g.onlineCampaignSet, g.onlineCampaignLevel = set, level
	g.campaignSetGM2 = set == campaignSetGM2
	g.campaignSetExtra = set == campaignSetExtra
	g.campaignLevel = level
	// The result modal stays until the start succeeds
	// (afterCampaignMissionStart clears it).
	g.startSelectedCampaignMission()
	return g.fadeActive && g.campaignMode
}

// campaignExitScreen is where a finished campaign mission goes: the mission
// list, or the session lobby when hosting online.
func (g *Game) campaignExitScreen() gameScreen {
	if g.onlineCampaignHosting() {
		return screenCustomGame
	}
	return screenCampaign
}

// returnOnlineCampaignToLobby runs on the host when a mission's fade reaches
// the lobby (the result modal is already recorded).
func (g *Game) returnOnlineCampaignToLobby() {
	g.campaignMode = false
	g.campaignShowUnlock = 0
	g.campaignEnemySpecIDs = [maxOnlinePlayers + 1]int{}
	g.resetOnlinePostGameReady()
	g.clearDisconnectedOnlineHumanSlots()
	g.openOnlineCustomSlots("MISSION OVER") // English status (id camp.on.mission_over)
	g.setCustomV2Page(customPageGame)
}

// syncOnlineCampaignPlayers keeps the running mission's players in step with
// the session: a guest that left loses its player (the mission goes on), a
// guest that joined watches until the next mission. Mission bots stay.
func (g *Game) syncOnlineCampaignPlayers() {
	connected := g.onlineConnectedIDs()
	kept := g.players[:0]
	for _, p := range g.players {
		if p == nil {
			continue
		}
		if p.RemoteControlled && !g.campaignEnemyBot(p) && p.ID >= 2 && p.ID <= maxOnlinePlayers &&
			(!connected[p.ID] || g.customPlayers[p.ID-1].Type != 1) {
			continue
		}
		kept = append(kept, p)
	}
	g.players = kept
}

// ---------------------------------------------------------------------------
// Snapshot

func (g *Game) campaignNetSnapshot() CampaignNetState {
	s := CampaignNetState{
		Online:      g.onlineCampaign,
		Set:         g.onlineCampaignSet,
		Level:       g.onlineCampaignLevel,
		Running:     g.campaignSet(),
		EnemySpec:   g.campaignEnemySpecIDs,
		HazardFrame: g.extraHazardFrame,
		WindDir:     g.extraWindDir,
		WindTime:    g.extraWindTime,
	}
	if g.onlineCampaign && s.Set >= campaignSetGM1 && s.Set <= campaignSetExtra {
		for level := 1; level <= campaignMissionCount(s.Set); level++ {
			s.States[level-1] = g.campaignMissionState(s.Set, level)
		}
	}
	if res := g.campaignResult; g.onlineCampaign && res.open {
		s.Result = CampaignNetResult{Open: true, Won: res.won, Set: res.set, Level: res.level, Unlock: res.unlock}
		for i, line := range res.lines {
			if i >= len(s.Result.Lines) {
				break
			}
			s.Result.Lines[i] = line
		}
	}
	return s
}

func (g *Game) applyCampaignNetSnapshot(s CampaignNetState, running bool) {
	wasOnline := g.onlineCampaign
	g.onlineCampaign = s.Online
	g.onlineCampaignSet, g.onlineCampaignLevel = s.Set, s.Level
	g.onlineCampaignStates = s.States
	g.campaignEnemySpecIDs = s.EnemySpec
	if running {
		g.campaignSetGM2 = s.Running == campaignSetGM2
		g.campaignSetExtra = s.Running == campaignSetExtra
		g.extraHazardFrame, g.extraWindDir, g.extraWindTime = s.HazardFrame, s.WindDir, s.WindTime
	}
	if s.Online || wasOnline {
		res := campaignResultInfo{open: s.Result.Open, won: s.Result.Won, set: s.Result.Set, level: s.Result.Level, unlock: s.Result.Unlock}
		for _, line := range s.Result.Lines {
			if line != "" {
				res.lines = append(res.lines, line)
			}
		}
		g.campaignResult = res
	}
}

func validateCampaignNetState(s CampaignNetState) error {
	validSet := func(set int) bool { return set >= campaignSetGM1 && set <= campaignSetExtra }
	if !validSet(s.Set) || !validSet(s.Running) || s.Level < 0 || s.Level > campaignMissionCount(s.Set) {
		return errors.New("invalid campaign selection in host snapshot")
	}
	for _, st := range s.States {
		if st < 0 || st > 2 {
			return errors.New("invalid campaign mission state in host snapshot")
		}
	}
	for _, id := range s.EnemySpec {
		if id < 0 || id > maxOnlinePlayers {
			return errors.New("invalid campaign enemy slot in host snapshot")
		}
	}
	if s.HazardFrame < 0 || s.HazardFrame > 100000 || s.WindDir < -1 || s.WindDir > 1 || s.WindTime < 0 || s.WindTime > 100000 {
		return errors.New("invalid campaign hazard timer in host snapshot")
	}
	r := s.Result
	if !validSet(r.Set) || r.Level < 0 || r.Level > campaignMissionCount(r.Set) {
		return errors.New("invalid campaign result in host snapshot")
	}
	for _, gun := range r.Unlock {
		if gun != 0 {
			if _, ok := WeaponByNumber(gun); !ok {
				return errors.New("invalid campaign reward in host snapshot")
			}
		}
	}
	for _, line := range r.Lines {
		if len(line) > 160 || !utf8.ValidString(line) {
			return errors.New("invalid campaign result line in host snapshot")
		}
	}
	return nil
}

// onlineCampaignRuleSummary is the server browser's rules line. It goes over
// the network (and onlineServerIsCampaign reads its prefix), so it stays
// English whatever the host's language.
func (g *Game) onlineCampaignRuleSummary() string {
	set, level := g.onlineCampaignSet, g.onlineCampaignLevel
	if set < campaignSetGM1 || set > campaignSetExtra {
		set = campaignSetGM1
	}
	s := "CAMPAIGN CO-OP - " + campaignSetLabels[set]
	if level >= 1 && level <= campaignMissionCount(set) {
		s += fmt.Sprintf(" - MISSION %d: %s", level, campaignMissionTitleEnglish(set, level))
	}
	if len(s) > 120 {
		s = s[:120]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	return s
}

func onlineServerIsCampaign(s multiplayerServerInfo) bool {
	return strings.HasPrefix(strings.ToUpper(strings.TrimSpace(s.RuleSummary)), "CAMPAIGN CO-OP")
}

// drawCampaignSessionBadge: an orange badge with a star and "CAMPAIGN".
func drawCampaignSessionBadge(dst *ebiten.Image, r Rect, alpha float64) {
	uiFillRound(dst, r, 3, uiWithAlpha(campaignTagColor, alpha))
	uiTextIn(dst, tr("camp.title"), true, uiSizeHint, uiWithAlpha(uiTextLight, alpha), r, uiAlignCenter, 2)
}

// ---------------------------------------------------------------------------
// Lobby (MATCH / MAPS tabs; read-only for guests through ctx.readOnly)

var (
	campaignOnlinePanel    = Rect{X: uiMargin, Y: uiContentTop, W: ScreenWidth - 2*uiMargin, H: uiContentBottom - uiContentTop}
	campaignOnlineSetRect  = Rect{X: 34, Y: 140, W: 300, H: 36}
	campaignOnlinePageRect = Rect{X: 350, Y: 140, W: 244, H: 36}
	campaignOnlineGridRect = Rect{X: 34, Y: 188, W: 560, H: 316}
	campaignOnlineInfoRect = Rect{X: 608, Y: 140, W: 258, H: 364}
)

func campaignOnlineTileRect(set, i int) Rect {
	cols, rows := campaignGridLayout(set)
	gap := 6.0
	w := (campaignOnlineGridRect.W - float64(cols-1)*gap) / float64(cols)
	h := (campaignOnlineGridRect.H - float64(rows-1)*gap) / float64(rows)
	return Rect{X: campaignOnlineGridRect.X + float64(i%cols)*(w+gap), Y: campaignOnlineGridRect.Y + float64(i/cols)*(h+gap), W: w, H: h}
}

func (g *Game) buildCampaignOnlineSettings(ctx *uiCtx) {
	ctx.Panel(campaignOnlinePanel, tr("camp.on.panel"))
	set := g.onlineCampaignSet
	if set < campaignSetGM1 || set > campaignSetExtra {
		set = campaignSetGM1
		g.onlineCampaignSet = set
	}
	if v := ctx.Segmented("on.camp.set", campaignOnlineSetRect, campaignSetTabLabels(), set, false,
		tr("camp.title"), tr("camp.on.set.info")); v != set {
		g.onlineCampaignSet = v
		g.onlineCampaignLevel = g.campaignNextMission(v)
		if g.onlineCampaignLevel == 0 {
			g.onlineCampaignLevel = 1
		}
		g.onlineCampaignPage = (g.onlineCampaignLevel - 1) / extraCampaignPageSize
		return
	}
	first, last := 1, campaignMissionCount(set)
	if set == campaignSetExtra {
		pages := extraCampaignPageCount()
		if g.onlineCampaignPage < 0 || g.onlineCampaignPage >= pages {
			g.onlineCampaignPage = 0
		}
		// A guest follows the host's mission page.
		if ctx.readOnly && g.onlineCampaignLevel >= 1 {
			g.onlineCampaignPage = (g.onlineCampaignLevel - 1) / extraCampaignPageSize
		}
		page := g.onlineCampaignPage
		if d := ctx.Stepper("on.camp.page", campaignOnlinePageRect, trf("camp.page", "page", page+1, "pages", pages), page > 0, page+1 < pages, false,
			tr("camp.page.title"), tr("camp.on.page.info")); d != 0 {
			g.onlineCampaignPage = page + d
		}
		start, end := extraCampaignPageRange(g.onlineCampaignPage)
		first, last = start+1, end
	}
	for level := first; level <= last; level++ {
		level := level
		info := g.campaignMission(set, level)
		state := g.onlineCampaignMissionState(set, level)
		body := trf("camp.tile.info", "map", info.mapName, "brief", info.briefing)
		switch {
		case state == 0:
			body = tr("camp.on.locked.info")
		case campaignMissionSolo(set, level):
			body = tr("camp.on.solo.info")
		}
		if ctx.Tile(fmt.Sprintf("on.camp.m.%d", level), campaignOnlineTileRect(set, level-first), "", uiTileOpts{
			Selected: g.onlineCampaignLevel == level, Disabled: state == 0, Locked: state == 0,
			InfoTitle: trf("camp.mission_title", "n", level, "title", info.title), InfoBody: body,
			Art: func(dst *ebiten.Image, inner Rect) { g.drawCampaignMissionTile(dst, inner, set, level, info, state) },
		}) {
			g.onlineCampaignLevel = level
		}
	}
	g.drawCampaignOnlineInfo(ctx, set, g.onlineCampaignLevel)
}

func (g *Game) drawCampaignOnlineInfo(ctx *uiCtx, set, level int) {
	if !ctx.drawing() {
		return
	}
	r := campaignOnlineInfoRect
	uiFillRound(ctx.dst, r, 6, uiInk700)
	if level < 1 || level > campaignMissionCount(set) {
		uiText(ctx.dst, tr("camp.on.choose"), true, uiSizeButton, uiTextLight, r.X+14, r.Y+30, uiAlignLeft)
		return
	}
	info := g.campaignMission(set, level)
	x, w := r.X+14, r.W-28
	art := Rect{X: r.X + 10, Y: r.Y + 10, W: r.W - 20, H: 96}
	uiFillRound(ctx.dst, art, 4, uiInk900)
	g.drawCampaignMissionArt(ctx.dst, art, set, level, info.mapID)
	y := art.Y + art.H + 20
	uiText(ctx.dst, trf("camp.on.set_mission", "set", campaignSetLabel(set), "n", level), true, uiSizeHint, uiOrange, x, y, uiAlignLeft)
	y += 22
	uiText(ctx.dst, uiFit(info.title, true, uiSizeSection, w), true, uiSizeSection, uiTextLight, x, y, uiAlignLeft)
	y += 24
	limit := campaignMissionPlayerLimit(set, level)
	players := trf("camp.on.up_to", "n", limit)
	if limit == 1 {
		players = tr("camp.on.solo_only")
	}
	rows := [][2]string{{tr("camp.row.map"), strings.ToUpper(info.mapName)}, {tr("camp.row.mode"), info.mode}, {tr("camp.row.lives"), info.lives}, {tr("camp.row.players"), players}}
	for _, row := range rows {
		uiText(ctx.dst, row[0], true, uiSizeHint, uiTextMuted, x, y, uiAlignLeft)
		uiText(ctx.dst, uiFit(row[1], true, uiSizeHint, w-70), true, uiSizeHint, uiTextLight, x+70, y, uiAlignLeft)
		y += 19
	}
	y += 4
	uiText(ctx.dst, tr("camp.row.opponents"), true, uiSizeHint, uiOrange, x, y, uiAlignLeft)
	y += 19
	for i, line := range info.opponents {
		if i >= 3 {
			break
		}
		uiText(ctx.dst, uiFit(line, false, uiSizeHint, w), false, uiSizeHint, uiTextLight, x, y, uiAlignLeft)
		y += 17
	}
	note := tr("camp.on.note")
	clr := uiTextMuted
	if problem := g.onlineCampaignMissionProblem(set, level); problem != "" {
		note, clr = problem, uiOrange
	}
	uiParagraph(ctx.dst, note, true, uiSizeHint, clr, x, r.Y+r.H-44, w, 17, 2)
}

// buildOnlineCampaignActions is the lobby's action bar in a campaign
// session: START MISSION (host) or READY (guest).
func (g *Game) buildOnlineCampaignActions(ctx *uiCtx, host bool) bool {
	ready, total := g.onlineCampaignReady()
	if host {
		problem := g.onlineCampaignMissionProblem(g.onlineCampaignSet, g.onlineCampaignLevel)
		info := tr("camp.on.start.info")
		switch {
		case problem != "":
			info = problem
		case ready < total:
			info = trf("camp.on.waiting", "ready", ready, "total", total)
		}
		if ctx.Button("on.start", uiActionPrimaryRect(220), tr("camp.start"), uiButtonOpts{Kind: uiButtonPrimary,
			Disabled: problem != "" || ready < total, InfoTitle: tr("camp.start"), InfoBody: info}) {
			g.startOnlineCampaignMission(g.onlineCampaignSet, g.onlineCampaignLevel)
			return true
		}
		if ctx.drawing() && total > 1 {
			uiText(ctx.dst, trf("camp.on.ready_count", "ready", ready, "total", total), true, uiSizeHint, uiTextMuted, uiActionPrimaryRect(220).X-12, uiActionTop+uiButtonH/2, uiAlignRight)
		}
		return false
	}
	mine := g.localPostGameReady()
	label, kind := tr("common.ready"), uiButtonPrimary
	if mine {
		label, kind = tr("camp.on.not_ready"), uiButtonPaper
	}
	if ctx.Button("on.ready", uiActionPrimaryRect(220), label, uiButtonOpts{Kind: kind,
		InfoTitle: tr("common.ready"), InfoBody: tr("camp.on.ready.info")}) && g.netplay != nil {
		g.netplay.queuePostGameReady(!mine)
		id := g.onlineLocalPlayerID()
		if id >= 1 && id <= len(g.postGameReady) {
			g.postGameReady[id-1] = !mine // shown at once; the host's snapshot confirms it
		}
	}
	if ctx.drawing() {
		uiText(ctx.dst, trf("camp.on.ready_count", "ready", ready, "total", total), true, uiSizeHint, uiTextMuted, uiActionPrimaryRect(220).X-12, uiActionTop+uiButtonH/2, uiAlignRight)
	}
	return false
}

// ---------------------------------------------------------------------------
// Result modal (every screen; the host decides what happens next)

func (g *Game) onlineCampaignNextLevel(res campaignResultInfo) int {
	if !res.won || res.level < 1 || res.level >= campaignMissionCount(res.set) {
		return 0
	}
	return res.level + 1
}

func (g *Game) buildOnlineCampaignResult(ctx *uiCtx) {
	res := g.campaignResult
	r := campaignResultRect
	host := g.onlineLobbyIsHost()
	ctx.BeginModal(r, campaignResultTitle(res.won))
	g.drawCampaignResultBody(ctx, r, res, !host)
	bw := (r.W - 16*4) / 3
	row := Rect{X: r.X + 16, Y: r.Y + r.H - 60, W: bw, H: 44}
	if host {
		if ctx.Button("on.camp.res.retry", row, tr("camp.res.retry"), uiButtonOpts{InfoTitle: tr("camp.res.retry"), InfoBody: tr("camp.on.retry.info")}) {
			g.startOnlineCampaignMission(res.set, res.level)
			ctx.EndModal()
			return
		}
		next := g.onlineCampaignNextLevel(res)
		nextInfo := tr("camp.on.next.info")
		problem := ""
		if next == 0 {
			problem = tr("camp.on.no_next")
			if !res.won {
				problem = tr("camp.on.win_first")
			}
		} else if p := g.onlineCampaignMissionProblem(res.set, next); p != "" {
			problem = p
		}
		if problem != "" {
			nextInfo = problem
		}
		row.X += bw + 16
		if ctx.Button("on.camp.res.next", row, tr("camp.next_mission"), uiButtonOpts{Kind: uiButtonPrimary, Disabled: problem != "",
			InfoTitle: tr("camp.next_mission"), InfoBody: nextInfo}) {
			g.startOnlineCampaignMission(res.set, next)
			ctx.EndModal()
			return
		}
		row.X += bw + 16
		if ctx.Button("on.camp.res.lobby", row, tr("camp.on.lobby"), uiButtonOpts{InfoTitle: tr("camp.on.lobby"), InfoBody: tr("camp.on.lobby.info")}) || ctx.Back() {
			if next > 0 && g.onlineCampaignMissionState(res.set, next) != 0 {
				g.onlineCampaignLevel = next
			}
			g.campaignResult.open = false
		}
		ctx.EndModal()
		return
	}
	ctx.Button("on.camp.res.wait", Rect{X: r.X + 16, Y: row.Y, W: (r.W - 48) / 2, H: 44}, tr("camp.on.wait_host"), uiButtonOpts{Disabled: true,
		InfoTitle: tr("camp.on.wait_host"), InfoBody: trf("camp.on.wait_host.info", "retry", tr("camp.res.retry"), "next", tr("camp.next_mission"), "lobby", tr("camp.on.lobby"))})
	if ctx.Button("on.camp.res.leave", Rect{X: r.X + 32 + (r.W-48)/2, Y: row.Y, W: (r.W - 48) / 2, H: 44}, tr("common.leave"), uiButtonOpts{Kind: uiButtonDanger,
		InfoTitle: tr("common.leave"), InfoBody: tr("camp.on.leave.info")}) {
		ctx.EndModal()
		g.onlineLeave()
		return
	}
	ctx.EndModal()
}

// leaveOnlineCampaign forgets the campaign session state (leaving the
// session, hosting something else). A guest's result modal and mission flag
// came from the host and go with it.
func (g *Game) leaveOnlineCampaign() {
	if g.onlineCampaign {
		g.campaignResult = campaignResultInfo{}
		g.campaignMode = false
	}
	if sel := g.campaignGuestSaved; sel.saved {
		g.campaignSetGM2, g.campaignSetExtra, g.campaignLevel = sel.gm2, sel.extra, sel.level
		g.campaignGuestSaved = campaignSelection{}
	}
	g.onlineCampaign = false
	g.campaignEnemySpecIDs = [maxOnlinePlayers + 1]int{}
}

// onlineCampaignSpectating: a guest without a player in the running mission
// (it joined after the start, or its slot was closed).
func (g *Game) onlineCampaignSpectating() bool {
	if !g.campaignMode || g.netplay == nil || g.netplay.mode != netplayClient {
		return false
	}
	id := g.netplay.assignedPlayer()
	for _, p := range g.players {
		if p != nil && p.ID == id && !p.IsDouble && !p.AI && p.Team != campaignEnemyTeam {
			return false
		}
	}
	return true
}

// campaignBotSlots are the player IDs the running mission's bots hold: no
// guest may join into them (syncOnlineHostState).
func (g *Game) campaignBotSlots() [maxOnlinePlayers + 1]bool {
	var held [maxOnlinePlayers + 1]bool
	if !g.campaignMode {
		return held
	}
	for _, p := range g.players {
		if g.campaignEnemyBot(p) && p.ID >= 1 && p.ID <= maxOnlinePlayers {
			held[p.ID] = true
		}
	}
	return held
}

func (g *Game) drawOnlineCampaignSpectator(screen *ebiten.Image) {
	if !g.onlineCampaignSpectating() || g.teamGameWin {
		return
	}
	text := tr("camp.on.spectating")
	w := measureMenuText(menuFontCondensedExtraBold, 18, text)
	x := (ScreenWidth - w) / 2
	ebitenutil.DrawRect(screen, x-16, 118, w+32, 32, color.NRGBA{R: 0x10, G: 0x14, B: 0x1c, A: 0xd8})
	drawSourceMenuText(screen, text, menuFontCondensedExtraBold, 18, color.NRGBA{R: 0xff, G: 0xd0, B: 0x60, A: 0xff}, x, 124)
}
