package game

import (
	"math"
	"strings"
	"testing"
	"time"
)

// Online co-op campaign (campaign_online.go): a real host and a real guest
// Game talk over a loopback session and play missions start -> win / lose,
// RETRY / NEXT, a guest leaves mid-mission; plus the rules (limits, enemy
// slots, progress on the host only, co-op HP), the snapshot of every
// campaign enemy kind, validation, the lobby UI and prediction under latency.

type onlinePair struct {
	t     *testing.T
	host  *Game
	guest *Game
	hs    *netplaySession
	cs    *netplaySession
}

// newOnlinePair connects a guest to a host session (guest = player 2). The
// host Game sits in the lobby of a campaign session (or zombie: setup).
func newOnlinePair(t *testing.T, setup func(h *Game)) *onlinePair {
	t.Helper()
	hs, err := newHostNetplay("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h := New()
	h.fadeActive, h.fadeFrame = false, 0
	h.netplay = hs
	h.customOnlineMode = true
	h.onlineMatchSetup = true
	h.customNetworkOpen = false
	h.screen = screenCustomGame
	h.setCustomV2Page(customPageGame)
	h.customPlayers[1].Type = 1
	h.customPlayers[2].Type = 0
	h.customPlayers[3].Type = 0
	h.customPlayers[1].Name = "Guest"
	setup(h)
	cs, err := newClientNetplay(hs.listener.Addr().String())
	if err != nil {
		hs.Close()
		t.Fatal(err)
	}
	c := New()
	c.fadeActive, c.fadeFrame = false, 0
	c.netplay = cs
	c.customOnlineMode = true
	c.onlineMatchSetup = true
	c.screen = screenCustomGame
	pair := &onlinePair{t: t, host: h, guest: c, hs: hs, cs: cs}
	t.Cleanup(func() {
		h.netplay, c.netplay = nil, nil
		cs.Close()
		hs.Close()
	})
	waitFor(t, "guest slot", func() bool { return cs.assignedPlayer() == 2 })
	pair.pump("guest in the lobby", 300, func() bool {
		return h.onlinePlayerSlots[1] && c.screen == screenCustomGame && c.onlineMatchSetup
	})
	return pair
}

// pump runs host and guest frames until cond holds. Frames are paced (about
// 100 host ticks per second, the guest every other one) so the guest stays
// under the host's message rate limit (maxClientMessagesPS).
func (p *onlinePair) pump(what string, maxFrames int, cond func() bool) {
	p.t.Helper()
	for i := 0; i < maxFrames; i++ {
		if err := p.host.Update(); err != nil {
			p.t.Fatal(err)
		}
		if p.guest.netplay != nil && i%2 == 1 {
			if err := p.guest.Update(); err != nil {
				p.t.Fatal(err)
			}
		}
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	h, c := p.host, p.guest
	p.t.Fatalf("timed out waiting for %s: host screen=%d fade=%v/%d mode=%v win=%v/%v res=%v; guest screen=%d mode=%v res=%v online=%v err=%v hostErr=%v",
		what, h.screen, h.fadeActive, h.fadeTarget, h.campaignMode, h.GameWin, h.teamGameWin, h.campaignResult.open,
		c.screen, c.campaignMode, c.campaignResult.open, c.onlineCampaign, p.cs.LastError(), p.hs.LastError())
}

func newCampaignPair(t *testing.T, set, level int) *onlinePair {
	return newOnlinePair(t, func(h *Game) {
		h.onlineCampaign = true
		h.onlineCampaignSet, h.onlineCampaignLevel = set, level
		h.extraCampaignLevels[25] = 1 // mission 26 (mech) open on the host
	})
}

func (p *onlinePair) startMission(set, level int) {
	p.t.Helper()
	if !p.host.startOnlineCampaignMission(set, level) {
		p.t.Fatalf("mission %d/%d did not start", set, level)
	}
	p.pump("mission on both screens", 400, func() bool {
		return !p.host.fadeActive && p.host.screen == screenGameplay && p.guest.screen == screenGameplay &&
			p.guest.campaignMode && p.guest.campaignLevel == level && p.guest.playerByID(2) != nil
	})
}

func campaignBots(g *Game) []*Player {
	var out []*Player
	for _, pl := range g.players {
		if pl.AI && !pl.IsDouble {
			out = append(out, pl)
		}
	}
	return out
}

// skipWinCountdown shortens the 100-tick wait after a decided mission.
func skipWinCountdown(g *Game) {
	if (g.GameWin || g.teamGameWin) && g.matchWinCountdown < 95 {
		g.matchWinCountdown = 95
	}
}

func knockOut(pl *Player) {
	pl.Lives = 0
	pl.Active = false
}

// --- start -> win, NEXT, progress on the host only ---------------------------------

func TestOnlineCampaignWinNextAndHostOnlyProgress(t *testing.T) {
	p := newCampaignPair(t, campaignSetGM1, 2)
	h, c := p.host, p.guest
	guestLevels := c.campaignLevels
	p.startMission(campaignSetGM1, 2)
	if !h.TeamGame || len(h.players) != 3 {
		t.Fatalf("co-op mission: team=%v players=%d", h.TeamGame, len(h.players))
	}
	gp := h.playerByID(2)
	if gp == nil || !gp.RemoteControlled || gp.AI || gp.Team != 1 || gp.Name != "Guest" {
		t.Fatalf("guest player on the host: %+v", gp)
	}
	bots := campaignBots(h)
	if len(bots) != 1 || bots[0].ID != 4 || bots[0].Name != "Caveman Johnson" {
		t.Fatalf("mission bot: %+v", bots)
	}
	// The host's input path never turns the bot into a network slot.
	for i := 0; i < 5; i++ {
		h.applyHostRemoteInput()
	}
	if !bots[0].AI || bots[0].RemoteControlled {
		t.Fatal("the mission bot became a network player")
	}

	p.pump("mission won and both in the lobby", 600, func() bool {
		for _, b := range campaignBots(h) {
			knockOut(b)
		}
		skipWinCountdown(h)
		return h.screen == screenCustomGame && !h.fadeActive && c.screen == screenCustomGame && c.campaignResult.open
	})
	if h.campaignMode || !h.campaignResult.open || !h.campaignResult.won || h.campaignResult.level != 2 {
		t.Fatalf("host result: mode=%v %+v", h.campaignMode, h.campaignResult)
	}
	if h.campaignLevels[1] != 2 || h.campaignLevels[2] != 1 || !h.campaignGuns[gm1CampaignRewards[1][0]] {
		t.Fatalf("host progress: %v", h.campaignLevels)
	}
	if c.campaignLevels != guestLevels || c.campaignGuns[gm1CampaignRewards[1][0]] {
		t.Fatal("the guest's save changed")
	}
	if !c.campaignResult.won || c.campaignResult.level != 2 || c.campaignResult.unlock[0] == 0 || len(c.campaignResult.lines) != 2 {
		t.Fatalf("guest result: %+v", c.campaignResult)
	}
	// The guest's modal: no RETRY / NEXT, only waiting and LEAVE.
	gk := kitScreen{t: t, st: &c.customUI, run: c.runOnlineLobbyUpdate}
	gk.idle()
	if gk.has("on.camp.res.next") || gk.has("on.camp.res.retry") || !gk.item("on.camp.res.wait").disabled || !gk.has("on.camp.res.leave") {
		t.Fatal("guest result modal controls")
	}
	// The host picks NEXT MISSION: mission 3 starts for both.
	hk := kitScreen{t: t, st: &h.customUI, run: h.runOnlineLobbyUpdate}
	hk.idle()
	hk.click("on.camp.res.next")
	if !h.fadeActive || h.campaignLevel != 3 || h.campaignResult.open {
		t.Fatalf("NEXT: fade=%v level=%d", h.fadeActive, h.campaignLevel)
	}
	p.pump("mission 3 on both screens", 400, func() bool {
		return h.screen == screenGameplay && !h.fadeActive && c.screen == screenGameplay && c.campaignLevel == 3 && !c.campaignResult.open
	})
	if len(campaignBots(h)) != 1 || campaignBots(h)[0].Name != "Santa" {
		t.Fatal("mission 3 bots")
	}
}

// --- start -> lose, RETRY, the EXTRA HUD and enemies on the guest ---------------------

func TestOnlineCampaignLoseAndRetryWithEnemiesOnTheGuest(t *testing.T) {
	p := newCampaignPair(t, campaignSetExtra, 26)
	h, c := p.host, p.guest
	p.startMission(campaignSetExtra, 26)
	// The mech arrives after 60 ticks; the guest draws it from the snapshot.
	p.pump("the mech on the guest", 400, func() bool {
		for _, e := range c.campaignEnemies {
			if e.Kind == int(campaignEnemyMech) {
				return true
			}
		}
		return false
	})
	var mech *CampaignEnemy
	for _, e := range h.campaignEnemies {
		if e.Kind == int(campaignEnemyMech) {
			mech = e
		}
	}
	// Co-op HP: one guest adds 60 % to the elite mech.
	if mech == nil || mech.MaxHP != int(math.Round(70*(1+bigEnemyCoopHPStep))) {
		t.Fatalf("mech co-op HP: %+v", mech)
	}
	if !c.campaignSetExtra || c.campaignSetGM2 || c.campaignLevel != 26 || c.activeExtraCampaignMission() == nil {
		t.Fatal("the guest does not know the running EXTRA mission (HUD)")
	}
	h.extraHazardFrame = 17
	p.pump("hazard timer on the guest", 100, func() bool { return c.extraHazardFrame >= 17 })

	// Everybody of the human side is knocked out: MISSION FAILED.
	p.pump("mission lost", 600, func() bool {
		for _, pl := range h.players {
			if !pl.AI {
				knockOut(pl)
			}
		}
		skipWinCountdown(h)
		return h.screen == screenCustomGame && !h.fadeActive && c.campaignResult.open
	})
	if h.campaignResult.won || c.campaignResult.won || h.extraCampaignLevels[25] != 1 {
		t.Fatalf("lost mission: host %+v", h.campaignResult)
	}
	hk := kitScreen{t: t, st: &h.customUI, run: h.runOnlineLobbyUpdate}
	hk.idle()
	if !hk.item("on.camp.res.next").disabled {
		t.Fatal("NEXT MISSION after a lost mission")
	}
	hk.click("on.camp.res.retry")
	p.pump("RETRY on both screens", 400, func() bool {
		return h.screen == screenGameplay && !h.fadeActive && c.screen == screenGameplay && c.campaignMode && !c.campaignResult.open &&
			c.playerByID(2) != nil && c.playerByID(2).Active
	})
	if h.campaignLevel != 26 || !h.campaignSetExtra {
		t.Fatal("RETRY started another mission")
	}
}

// --- leaving and joining mid-mission ------------------------------------------------

func TestOnlineCampaignGuestLeavesMidMission(t *testing.T) {
	p := newCampaignPair(t, campaignSetGM1, 2)
	h := p.host
	p.startMission(campaignSetGM1, 2)
	p.cs.Close()
	p.guest.netplay = nil
	p.pump("the host notices the guest left", 1500, func() bool { return h.netplay.connectedCount() == 0 })
	p.pump("the host drops the guest's player", 200, func() bool { return h.playerByID(2) == nil })
	for i := 0; i < 10; i++ {
		_ = h.Update()
	}
	if h.screen != screenGameplay || !h.campaignMode || h.fadeActive || len(campaignBots(h)) != 1 || h.playerByID(1) == nil {
		t.Fatalf("the mission did not go on: screen=%d mode=%v", h.screen, h.campaignMode)
	}
}

func TestOnlineCampaignLateGuestSpectatesUntilNextMission(t *testing.T) {
	g := newCampaignHostGame(t, map[int]*netplayPeer{})
	if !g.startOnlineCampaignMission(campaignSetGM1, 2) {
		t.Fatal("solo host could not start")
	}
	finishFade(g)
	if len(g.players) != 2 {
		t.Fatalf("solo host mission players %d", len(g.players))
	}
	// A guest connects during the mission: it gets no player.
	g.netplay.peers[2] = &netplayPeer{playerID: 2}
	g.customPlayers[1].Type = 1
	g.syncOnlineHostState()
	if g.playerByID(2) != nil {
		t.Fatal("a late guest got a player mid-mission")
	}
	// Its screen shows the spectator banner.
	c := New()
	c.netplay = &netplaySession{mode: netplayClient}
	c.netplay.assignedPlayerID.Store(2)
	defer func() { c.netplay = nil }()
	c.applyNetSnapshot(g.makeNetSnapshot())
	if !c.onlineCampaignSpectating() {
		t.Fatal("the late guest is not spectating")
	}
	c.drawOnlineCampaignSpectator(newTestImage())
	// The next mission takes it in.
	g.screen = screenCustomGame
	g.campaignMode = false
	if !g.startOnlineCampaignMission(campaignSetGM1, 2) {
		t.Fatal("restart with the guest")
	}
	finishFade(g)
	if gp := g.playerByID(2); gp == nil || !gp.RemoteControlled {
		t.Fatal("the guest did not join the next mission")
	}
}

// --- rules ---------------------------------------------------------------------------

// newCampaignHostGame: a hosting Game (no sockets) with fake connected peers.
func newCampaignHostGame(t *testing.T, peers map[int]*netplayPeer) *Game {
	t.Helper()
	g := New()
	g.fadeActive, g.fadeFrame = false, 0
	g.netplay = &netplaySession{mode: netplayHost, peers: peers}
	t.Cleanup(func() { g.netplay = nil })
	g.customOnlineMode, g.onlineMatchSetup, g.onlineCampaign = true, true, true
	g.screen = screenCustomGame
	for id := 2; id <= maxOnlinePlayers; id++ {
		g.customPlayers[id-1].Type = 0
		if peers[id] != nil {
			g.customPlayers[id-1].Type = 1
		}
	}
	g.extraCampaignLevels = [extraCampaignMissionCount]int{}
	for i := range g.extraCampaignLevels {
		g.extraCampaignLevels[i] = 1
	}
	for i := range g.gm2CampaignLevels {
		g.gm2CampaignLevels[i] = 1
	}
	for i := range g.campaignLevels {
		g.campaignLevels[i] = 1
	}
	return g
}

func finishFade(g *Game) {
	for i := 0; i < 30 && g.fadeActive; i++ {
		g.updateFade()
	}
}

func TestOnlineCampaignPlayerLimitsAndEnemySlots(t *testing.T) {
	if campaignMissionPlayerLimit(campaignSetGM1, 1) != 3 || campaignMissionPlayerLimit(campaignSetGM1, 6) != 2 ||
		campaignMissionPlayerLimit(campaignSetGM2, 1) != 1 || campaignMissionPlayerLimit(campaignSetGM2, 16) != 1 ||
		campaignMissionPlayerLimit(campaignSetGM2, 3) != 2 || campaignMissionPlayerLimit(campaignSetExtra, 28) != 4 {
		t.Fatal("mission player limits")
	}
	peers := map[int]*netplayPeer{2: {playerID: 2}, 3: {playerID: 3}}
	g := newCampaignHostGame(t, peers)
	if p := g.onlineCampaignMissionProblem(campaignSetGM2, 16); !strings.Contains(p, "SOLO") {
		t.Fatalf("solo mission: %q", p)
	}
	if p := g.onlineCampaignMissionProblem(campaignSetGM1, 6); !strings.Contains(p, "TAKES 2 PLAYERS") {
		t.Fatalf("three humans on a two-player mission: %q", p)
	}
	if g.startOnlineCampaignMission(campaignSetGM1, 6) {
		t.Fatal("an over-full mission started")
	}
	g.extraCampaignLevels[3] = 0
	if p := g.onlineCampaignMissionProblem(campaignSetExtra, 4); !strings.Contains(p, "LOCKED") {
		t.Fatalf("locked mission: %q", p)
	}
	// Guests 2 and 3 on an EXTRA boss mission whose bot is mission ID 3:
	// the bot takes slot 4 and keeps its boss data.
	level := 0
	for i, m := range extraCampaignMissions {
		if len(m.Enemies) == 1 && m.Enemies[0].ID == 3 && m.Enemies[0].Boss != nil {
			level = i + 1
			break
		}
	}
	if level == 0 {
		t.Fatal("no single-boss EXTRA mission")
	}
	g.extraCampaignLevels[level-1] = 1
	if !g.startOnlineCampaignMission(campaignSetExtra, level) {
		t.Fatalf("boss mission %d did not start: %s", level, g.onlineCampaignMissionProblem(campaignSetExtra, level))
	}
	finishFade(g)
	bots := campaignBots(g)
	if len(bots) != 1 || bots[0].ID != 4 || g.extraBossSpec(bots[0]) == nil {
		t.Fatalf("remapped boss: %+v", bots)
	}
	for _, id := range []int{1, 2, 3} {
		if pl := g.playerByID(id); pl == nil || pl.AI || pl.Team != 1 {
			t.Fatalf("human %d", id)
		}
	}
	// The guest's boss bar uses the same map from the snapshot.
	c := New()
	c.netplay = &netplaySession{mode: netplayClient}
	defer func() { c.netplay = nil }()
	c.applyNetSnapshot(g.makeNetSnapshot())
	if cb := c.playerByID(4); cb == nil || c.extraBossSpec(cb) == nil {
		t.Fatal("guest boss bar data")
	}
	// Local campaigns keep the mission IDs.
	l := New()
	l.campaignLevel = 6
	l.startCampaignMission()
	if b := campaignBots(l); len(b) != 2 || b[0].ID != 3 || b[1].ID != 4 {
		t.Fatal("local GM1 mission 6 bot IDs")
	}
}

func TestOnlineCampaignGuestRulesAndLoadout(t *testing.T) {
	g := newCampaignHostGame(t, map[int]*netplayPeer{2: {playerID: 2}})
	g.customPlayers[1] = CustomPlayerConfig{Name: "", Color: 3, Gun: 55, Perk: 999, Ability: abilityCount + 4, Throwable: 99, Type: 1}
	if !g.startOnlineCampaignMission(campaignSetGM2, 2) {
		t.Fatal("GM2 mission 2 did not start")
	}
	finishFade(g)
	gp := g.playerByID(2)
	if gp == nil || !isStarterHandgunNumber(gp.DefaultWeapon) || gp.Name != "Player 2" || !isSelectablePerk(gp.PerkNumber) {
		t.Fatalf("guest loadout not under campaign rules: %+v", gp)
	}
	// No AI teammates in a campaign session.
	g.activateCustomPlayerSlot(playerSlotHit(2, playerSlotActionAI))
	if g.customPlayers[2].Type == 2 {
		t.Fatal("an AI bot slot in a campaign session")
	}
}

func TestOnlineCampaignGuestCannotChooseOrStart(t *testing.T) {
	c := newOnlineGuestLobby(t)
	c.onlineCampaign = true
	c.onlineCampaignSet, c.onlineCampaignLevel = campaignSetGM1, 2
	c.onlineCampaignStates[0], c.onlineCampaignStates[1], c.onlineCampaignStates[2] = 2, 1, 1
	c.setOnlineLobbyTab(onlineLobbyTabMatch)
	k := kitScreen{t: t, st: &c.customUI, run: c.runOnlineLobbyUpdate}
	k.idle()
	k.uniqueIDs("guest campaign lobby")
	k.click("on.camp.m.3")
	k.click("on.camp.set")
	if c.onlineCampaignLevel != 2 || c.onlineCampaignSet != campaignSetGM1 {
		t.Fatal("a guest changed the mission")
	}
	if k.has("on.start") || !k.has("on.ready") {
		t.Fatal("guest action bar: START present or READY missing")
	}
	c.onlineLobbyStart()
	c.startOnlineCampaignMission(campaignSetGM1, 2)
	if c.fadeActive || c.campaignMode {
		t.Fatal("a guest started a mission")
	}
	// READY goes to the host as the existing ready message.
	k.click("on.ready")
	if !c.postGameReady[1] {
		t.Fatal("READY not shown")
	}
	// A guest has no message to pick a mission: the host rejects unknown types.
	if validateNetMessageForHost(netWireMessage{Type: 99, Protocol: netplayProtocolVersion}) == nil {
		t.Fatal("unknown guest message accepted")
	}
	// The host's snapshot always wins.
	h := newCampaignHostGame(t, map[int]*netplayPeer{2: {playerID: 2}})
	h.onlineCampaignSet, h.onlineCampaignLevel = campaignSetExtra, 26
	c.applyNetSnapshot(h.makeNetSnapshot())
	if c.onlineCampaignSet != campaignSetExtra || c.onlineCampaignLevel != 26 || c.onlineCampaignMissionState(campaignSetExtra, 26) != 1 {
		t.Fatal("guest lobby does not follow the host")
	}
}

func TestOnlineCampaignHostLobbyAndReady(t *testing.T) {
	peer := &netplayPeer{playerID: 2}
	g := newCampaignHostGame(t, map[int]*netplayPeer{2: peer})
	g.onlineCampaignSet, g.onlineCampaignLevel = campaignSetGM1, 1
	g.syncOnlineHostState()
	k := kitScreen{t: t, st: &g.customUI, run: g.runOnlineLobbyUpdate}
	k.idle()
	k.uniqueIDs("host campaign lobby")
	if !k.has("on.camp.m.1") || !k.has("on.camp.set") {
		t.Fatal("campaign settings missing in the lobby")
	}
	k.click("on.camp.m.3")
	if g.onlineCampaignLevel != 3 {
		t.Fatal("the host could not pick a mission")
	}
	if !k.item("on.start").disabled {
		t.Fatal("START with a guest that is not READY")
	}
	peer.postGameReady.Store(true)
	k.idle()
	if k.item("on.start").disabled {
		t.Fatal("START disabled with everyone ready")
	}
	k.click("on.start")
	if !g.fadeActive || !g.campaignMode || g.campaignLevel != 3 || g.netplay.postGameReadyFor(2) {
		t.Fatal("START MISSION")
	}
	// EXTRA page stepper and set switch.
	g2 := newCampaignHostGame(t, nil)
	g2.onlineCampaignSet, g2.onlineCampaignLevel = campaignSetGM1, 1
	k2 := kitScreen{t: t, st: &g2.customUI, run: g2.runOnlineLobbyUpdate}
	k2.idle()
	k2.run(uiInput{X: -10, Y: -10})
	g2.onlineCampaignSet = campaignSetExtra
	k2.idle()
	if !k2.has("on.camp.page") || !k2.has("on.camp.m.12") || k2.has("on.camp.m.13") {
		t.Fatal("EXTRA page 1")
	}
	k2.click("on.camp.page")
	g2.drawOnlineLobbyForTest()
}

func (g *Game) drawOnlineLobbyForTest() {
	ctx := g.customUI.begin(uiPassDraw, newTestImage(), uiInput{})
	g.buildOnlineLobby(ctx)
	ctx.end()
}

func TestOnlineCampaignHostingFromTheBriefing(t *testing.T) {
	g, k := newCampaignUIGame(t, campaignSetGM2)
	g.openCampaignMission(1)
	k.idle()
	if !k.item("camp.host").disabled {
		t.Fatal("HOST ONLINE on a solo mission")
	}
	g.closeCampaignBriefing()
	g.openCampaignMission(2)
	k.idle()
	g.customPlayers[2].Type = 2
	k.click("camp.host")
	if !g.onlineCampaign || g.onlineCampaignSet != campaignSetGM2 || g.onlineCampaignLevel != 2 || !g.customHostSetupOpen || g.fadeTarget != screenCustomGame {
		t.Fatal("HOST ONLINE did not open the campaign session setup")
	}
	if g.customPlayers[2].Type == 2 || g.customPlayers[1].Type != 1 {
		t.Fatal("campaign session slots")
	}
	if s := g.onlineRuleSummary(); !strings.HasPrefix(s, "CAMPAIGN CO-OP - GM2 - MISSION 2") || len(s) > 128 {
		t.Fatalf("browser rules line %q", s)
	}
	if !onlineServerIsCampaign(multiplayerServerInfo{RuleSummary: g.onlineRuleSummary()}) || onlineServerIsZombie(multiplayerServerInfo{RuleSummary: g.onlineRuleSummary()}) {
		t.Fatal("browser badge detection")
	}
	drawCampaignSessionBadge(newTestImage(), Rect{X: 10, Y: 10, W: 82, H: 24}, 1)
	// Leaving to the browser forgets the campaign session.
	g.returnToOnlineServerBrowser()
	if g.onlineCampaign {
		t.Fatal("campaign flag survived leaving")
	}
}

// --- snapshot -------------------------------------------------------------------------

func TestOnlineCampaignSnapshotRoundTripEveryEnemyKind(t *testing.T) {
	g := newCampaignHostGame(t, map[int]*netplayPeer{2: {playerID: 2}})
	if !g.startOnlineCampaignMission(campaignSetExtra, 28) {
		t.Fatal("mission 28")
	}
	finishFade(g)
	g.resetCampaignEnemies()
	for kind := campaignEnemyDrone; kind < campaignEnemyKindCount; kind++ {
		e := g.spawnCampaignEnemy(extraCampaignUnit{Kind: kind, HP: 20, Title: "T"}, 1, g.arena)
		e.Body.X, e.Body.Y = 100+float64(kind)*120, 200
	}
	g.extraHazardFrame, g.extraWindDir, g.extraWindTime = 33, -1, 5
	g.bossBanner, g.bossBannerFrame = "BANNER", 20
	g.campaignResult = campaignResultInfo{open: true, won: true, set: campaignSetExtra, level: 27, lines: []string{"A", "B"}}
	state := g.makeNetSnapshot()
	var enc netHostEncoder
	frame := enc.encodeViews([]netSnapshot{state}, nil, nil)
	payload, rawLen, err := newNetPeerStream().message(frame, 2)
	if err != nil {
		t.Fatal(err)
	}
	dec, err := newNetClientStream().decode(payload, rawLen)
	if err != nil {
		t.Fatal(err)
	}
	if err := validateNetSnapshot(dec.state); err != nil {
		t.Fatal(err)
	}
	c := New()
	c.netplay = &netplaySession{mode: netplayClient}
	c.netplay.assignedPlayerID.Store(2)
	defer func() { c.netplay = nil }()
	c.applyNetSnapshot(dec.state)
	if len(c.campaignEnemies) != int(campaignEnemyKindCount)-1 {
		t.Fatalf("guest has %d campaign enemies", len(c.campaignEnemies))
	}
	for i, e := range c.campaignEnemies {
		src := g.campaignEnemies[i]
		if e.Kind != src.Kind || e.Body.ID != src.Body.ID || e.HP != src.HP || e.MaxHP != src.MaxHP || e.Body.X != src.Body.X || e.Body.Y != src.Body.Y {
			t.Fatalf("enemy %d: %+v vs %+v", i, e.Kind, src.Kind)
		}
	}
	if !c.campaignMode || !c.campaignSetExtra || c.campaignLevel != 28 || c.extraHazardFrame != 33 || c.extraWindDir != -1 || c.extraWindTime != 5 ||
		c.bossBanner != "BANNER" || !c.onlineCampaign || !c.campaignResult.open || c.campaignResult.level != 27 || len(c.campaignResult.lines) != 2 {
		t.Fatal("campaign HUD state on the guest")
	}
	// The guest draws the mission (enemies, boss bars, hazard HUD, result).
	img := newTestImage()
	c.screen = screenGameplay
	c.drawCampaignEnemies(img)
	c.drawExtraCampaignBossHUD(img)
	c.drawExtraCampaignHazardHUD(img)
}

func TestOnlineCampaignSnapshotValidation(t *testing.T) {
	// Every non-campaign session sends the zero value.
	if err := validateCampaignNetState(CampaignNetState{}); err != nil {
		t.Fatalf("zero campaign state rejected: %v", err)
	}
	if err := validateCampaignNetState(New().campaignNetSnapshot()); err != nil {
		t.Fatalf("idle game's campaign state rejected: %v", err)
	}
	good := CampaignNetState{Online: true, Set: campaignSetGM2, Level: 3, Running: campaignSetGM2}
	if err := validateCampaignNetState(good); err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]func(*CampaignNetState){
		"set":        func(s *CampaignNetState) { s.Set = 3 },
		"level":      func(s *CampaignNetState) { s.Level = 17 },
		"running":    func(s *CampaignNetState) { s.Running = -1 },
		"state":      func(s *CampaignNetState) { s.States[4] = 3 },
		"enemy slot": func(s *CampaignNetState) { s.EnemySpec[2] = 9 },
		"hazard":     func(s *CampaignNetState) { s.HazardFrame = -1 },
		"wind":       func(s *CampaignNetState) { s.WindDir = 4 },
		"result":     func(s *CampaignNetState) { s.Result.Level = 99 },
		"reward":     func(s *CampaignNetState) { s.Result.Unlock[0] = 100000 },
		"line":       func(s *CampaignNetState) { s.Result.Lines[0] = strings.Repeat("x", 400) },
		"utf8":       func(s *CampaignNetState) { s.Result.Lines[1] = string([]byte{0xff, 0xfe}) },
	} {
		s := good
		bad(&s)
		if validateCampaignNetState(s) == nil {
			t.Fatalf("bad %s accepted", name)
		}
		if validateNetSnapshot(netSnapshot{Campaign: s}) == nil {
			t.Fatalf("snapshot with bad %s accepted", name)
		}
	}
}

// --- prediction under latency in a campaign mission ----------------------------------

func TestOnlineCampaignPredictionUnderLatency(t *testing.T) {
	const ticks = 600
	newHost := func() *Game {
		g := newCampaignHostGame(t, map[int]*netplayPeer{2: {playerID: 2}})
		if !g.startOnlineCampaignMission(campaignSetExtra, 28) {
			t.Fatal("mission 28")
		}
		finishFade(g)
		g.screen = screenGameplay
		g.CrateON, g.PowerON = false, false
		floor := g.arena.Platforms[0]
		for _, pf := range g.arena.Platforms {
			if pf.W > floor.W {
				floor = pf
			}
		}
		for i, pl := range g.players[:2] {
			pl.RemoteControlled = true
			pl.Lives, pl.TotalLives = 99, 99
			pl.X, pl.Y, pl.VX, pl.VY = floor.X+120+float64(i)*120, floor.Y-1, 0, 0
			pl.ShieldTime = 0
		}
		// The gunship stays queued (the mission stays undecided) but never
		// arrives: this measures the guest's own movement on a campaign host.
		g.setupCampaignEnemyWaves([]extraCampaignUnit{{Kind: campaignEnemyHelicopter, Name: "Black Kite", Count: 1, HP: 90, Delay: 1 << 30}})
		// The simulated pipes carry the inputs (no session on this host).
		g.netplay = nil
		return g
	}
	r := runPredictionSim(t, predSimConfig{rttMS: 80, jitterMS: 30, seed: 11, ticks: ticks, newHost: newHost,
		script: walkScript(ticks, false)})
	t.Logf("campaign: blended max %.2f px, snaps %d, backward %d, final diff %.3f px", r.smoothMaxErr, r.snaps, r.backwardSteady, r.finalDiff)
	if r.finalDiff > 0.5 || r.backwardSteady > 0 || r.snaps > 0 || r.smoothMaxErr > 4 {
		t.Fatalf("campaign prediction: %+v", r)
	}
}

// --- review fixes ----------------------------------------------------------------------

// A guest joining mid-mission must never get the slot ID a mission bot
// holds (GM1 mission 6: bots 3 and 4; an EXTRA boss on 3).
func TestOnlineCampaignLateJoinerNeverGetsABotSlot(t *testing.T) {
	g := newCampaignHostGame(t, map[int]*netplayPeer{2: {playerID: 2}})
	g.customPlayers[2].Type, g.customPlayers[3].Type = 1, 1 // open, nobody yet
	if !g.startOnlineCampaignMission(campaignSetGM1, 6) {
		t.Fatal(g.onlineCampaignMissionProblem(campaignSetGM1, 6))
	}
	finishFade(g)
	g.syncOnlineHostState()
	if b := campaignBots(g); len(b) != 2 || b[0].ID != 3 || b[1].ID != 4 {
		t.Fatalf("mission 6 bots %+v", b)
	}
	if g.netplay.allowedRemote[3].Load() || g.netplay.allowedRemote[4].Load() || !g.netplay.allowedRemote[2].Load() {
		t.Fatal("a bot's slot is open for joining")
	}
	// Back in the lobby (waiting slots are closed there, as after any
	// online match) a reopened slot takes guests again.
	g.returnOnlineCampaignToLobby()
	g.customPlayers[2].Type, g.customPlayers[3].Type = 1, 1
	g.syncOnlineHostState()
	if !g.netplay.allowedRemote[3].Load() || !g.netplay.allowedRemote[4].Load() {
		t.Fatal("slots stay closed after the mission")
	}

	// EXTRA boss on mission ID 3, guest 2: slot 3 closed, slot 4 free.
	level := 0
	for i, m := range extraCampaignMissions {
		if len(m.Enemies) == 1 && m.Enemies[0].ID == 3 && m.Enemies[0].Boss != nil {
			level = i + 1
			break
		}
	}
	if !g.startOnlineCampaignMission(campaignSetExtra, level) {
		t.Fatal(g.onlineCampaignMissionProblem(campaignSetExtra, level))
	}
	finishFade(g)
	g.syncOnlineHostState()
	if b := campaignBots(g); len(b) != 1 || b[0].ID != 3 || g.extraBossSpec(b[0]) == nil {
		t.Fatal("boss slot")
	}
	if g.netplay.allowedRemote[3].Load() || !g.netplay.allowedRemote[4].Load() {
		t.Fatal("boss slot open / free slot closed")
	}
	// Even if a guest's ID matched a bot (an older host), the guest never
	// predicts or claims the bot: it spectates.
	snap := g.makeNetSnapshot()
	c := New()
	c.netplay = &netplaySession{mode: netplayClient}
	c.netplay.assignedPlayerID.Store(3)
	defer func() { c.netplay = nil }()
	c.applyNetSnapshot(snap)
	if !c.onlineCampaignSpectating() {
		t.Fatal("guest 3 took the boss as its own player")
	}
	c.netplay.state, c.netplay.stateTick = snap, 1
	c.netplay.hasState.Store(true)
	if _, _, _, _, _, ok := c.netplay.predictionBase(3); ok {
		t.Fatal("guest 3 predicts the boss")
	}
	if _, _, _, _, _, ok := c.netplay.predictionBase(2); !ok {
		t.Fatal("guest 2 lost its prediction base")
	}
}

func TestOnlineCampaignPauseRestartKeepsTheOnlineRules(t *testing.T) {
	peers := map[int]*netplayPeer{2: {playerID: 2}}
	g := newCampaignHostGame(t, peers)
	if !g.startOnlineCampaignMission(campaignSetGM1, 6) {
		t.Fatal("mission 6")
	}
	finishFade(g)
	// Another guest gets in on a free slot during the mission (spectator):
	// mission 6 takes 2 players, so RESTART must refuse, not misplace bots.
	g.customPlayers[2].Type = 1
	peers[3] = &netplayPeer{playerID: 3}
	g.paused = true
	g.restartFromPause()
	if g.fadeActive || !g.paused {
		t.Fatal("restart started an over-full mission")
	}
	if b := campaignBots(g); len(b) != 2 || b[0].ID != 3 || b[1].ID != 4 || g.campaignSpecIDOf(4) != 4 {
		t.Fatal("refused restart changed the running mission")
	}
	// Failed enemy placement leaves the slot map alone.
	before := g.campaignEnemySpecIDs
	if _, ok := g.campaignEnemyIDs([]int{3, 4}, []campaignHuman{{id: 1}, {id: 2}, {id: 3}}); ok || g.campaignEnemySpecIDs != before {
		t.Fatal("failed campaignEnemyIDs changed the map")
	}
	delete(peers, 3)
	g.customPlayers[2].Type = 0
	g.restartFromPause()
	if !g.fadeActive {
		t.Fatal("restart with the original players")
	}
}

func TestOnlineCampaignNextFailureKeepsTheResult(t *testing.T) {
	peers := map[int]*netplayPeer{2: {playerID: 2}, 3: {playerID: 3}}
	g := newCampaignHostGame(t, peers)
	g.screen = screenCustomGame
	// Mission 5 won; mission 6 takes only 2 players and 3 are here.
	g.campaignResult = campaignResultInfo{open: true, won: true, set: campaignSetGM1, level: 5, lines: []string{"A", "B", "C"}}
	if g.startOnlineCampaignMission(campaignSetGM1, 6) {
		t.Fatal("over-full NEXT started")
	}
	if r := g.campaignResult; !r.open || !r.won || r.level != 5 || len(r.lines) != 3 {
		t.Fatalf("result lost: %+v", r)
	}
	k := kitScreen{t: t, st: &g.customUI, run: g.runOnlineLobbyUpdate}
	k.idle()
	if !k.item("on.camp.res.next").disabled {
		t.Fatal("NEXT enabled for an over-full mission")
	}
	k.click("on.camp.res.retry")
	if !g.fadeActive || g.campaignResult.open {
		t.Fatal("RETRY did not start / close the result")
	}
}

func TestOnlineCampaignGuestSelectionIsRestored(t *testing.T) {
	c := New()
	c.netplay = &netplaySession{mode: netplayClient}
	c.netplay.assignedPlayerID.Store(2)
	c.campaignSetGM2, c.campaignSetExtra, c.campaignLevel = true, false, 7
	h := newCampaignHostGame(t, map[int]*netplayPeer{2: {playerID: 2}})
	if !h.startOnlineCampaignMission(campaignSetExtra, 26) {
		t.Fatal("mission 26")
	}
	finishFade(h)
	c.applyNetSnapshot(h.makeNetSnapshot())
	c.applyNetSnapshot(h.makeNetSnapshot())
	if !c.campaignSetExtra || c.campaignLevel != 26 {
		t.Fatal("guest does not mirror the running mission")
	}
	_ = c.CloseNetplay()
	c.beginMultiplayerServerBrowser()
	if !c.campaignSetGM2 || c.campaignSetExtra || c.campaignLevel != 7 || c.campaignMode || c.onlineCampaign {
		t.Fatalf("guest selection not restored: gm2=%v extra=%v level=%d", c.campaignSetGM2, c.campaignSetExtra, c.campaignLevel)
	}
}
