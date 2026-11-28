package game

import (
	"image/color"
	"strconv"

	"github.com/hajimehoshi/ebiten/v2"
)

// zombie_shop_ui.go: the shop panels (Mayhem UI kit). The shop is open for
// the whole break and never traps a player: it is browsed by HOLDING the
// player's own ABILITY key. While ABILITY is held the movement and action
// keys drive the panel (UP/DOWN pick an item, LEFT/RIGHT switch the tab,
// SHOOT buys, GRENADE toggles READY) and that player stands still; releasing
// ABILITY gives the keys back to the player at once. Every player keeps
// moving, using the box and the doors while the others shop. On a shared
// local screen each browsing human gets an own panel (one panel takes the
// half of the screen away from its player, 2 side by side, 3-4 in a grid);
// the mouse works on every panel. Online each guest browses on its own
// screen; its purchases are requests the host validates (zombie_net.go),
// and the guest masks its own input while it browses (the host does not).

type zombieShopUI struct {
	st     uiState
	tab    int
	sel    int
	scroll int
	prev   PlayerInputState
	// browsing: ABILITY is held during the break; the keys drive the panel.
	browsing bool
	// holdKeys: browsing just ended; SHOOT / GRENADE / ABILITY stay masked
	// until released so the last shop key does not also shoot or throw.
	holdKeys bool
}

// holdingKeys reports (and ends) the post-browse key hold.
func (ui *zombieShopUI) holdingKeys(cur PlayerInputState) bool {
	if ui == nil || !ui.holdKeys {
		return false
	}
	if cur.Shoot || cur.Grenade || cur.Ability {
		return true
	}
	ui.holdKeys = false
	return false
}

// zombieShopKeys are this frame's shop key edges of one player.
type zombieShopKeys struct {
	up, down, left, right, buy, ready bool
}

func zombieShopEdges(cur, prev PlayerInputState) zombieShopKeys {
	return zombieShopKeys{
		up: cur.Up && !prev.Up, down: cur.Down && !prev.Down,
		left: cur.Left && !prev.Left, right: cur.Right && !prev.Right,
		buy: cur.Shoot && !prev.Shoot, ready: cur.Grenade && !prev.Grenade,
	}
}

// zombieShopRects lays out n panels.
func zombieShopRects(n int) []Rect {
	switch {
	case n <= 1:
		return []Rect{{X: 170, Y: 88, W: 560, H: 410}}
	case n == 2:
		return []Rect{{X: 14, Y: 88, W: 430, H: 410}, {X: 456, Y: 88, W: 430, H: 410}}
	}
	return []Rect{
		{X: 14, Y: 66, W: 430, H: 226}, {X: 456, Y: 66, W: 430, H: 226},
		{X: 14, Y: 300, W: 430, H: 226}, {X: 456, Y: 300, W: 430, H: 226},
	}
}

// zombieShopPanelRects places the panels of the browsing players: a single
// panel takes the half of the screen away from its player, so the player
// and the arena around them stay visible.
func (g *Game) zombieShopPanelRects(players []*Player) map[int]Rect {
	var open []*Player
	for _, p := range players {
		if g.zombieShopBrowsing(p) {
			open = append(open, p)
		}
	}
	out := make(map[int]Rect, len(open))
	if len(open) == 1 {
		halves := zombieShopRects(2)
		r := halves[1]
		if g.worldX(open[0].X) >= ScreenWidth/2 {
			r = halves[0]
		}
		out[open[0].ID] = r
		return out
	}
	rects := zombieShopRects(len(open))
	for i, p := range open {
		out[p.ID] = rects[min(i, len(rects)-1)]
	}
	return out
}

// zombieLocalShopPlayers: the humans whose shop is shown on this screen.
func (g *Game) zombieLocalShopPlayers() []*Player {
	m := g.zombie
	if m == nil {
		return nil
	}
	out := make([]*Player, 0, 4)
	if !m.host {
		if p := g.playerByID(g.onlineLocalPlayerID()); p != nil {
			out = append(out, p)
		}
		return out
	}
	for _, p := range g.players {
		if p == nil || p.IsDouble || p.AI || p.ID < 1 || p.ID > 4 {
			continue
		}
		if hp := m.hostPlayer(p.ID); hp != nil && hp.remote {
			continue
		}
		out = append(out, p)
	}
	return out
}

// zombieLocalShopPlayer: p shops on this screen (its keys are read here).
func (g *Game) zombieLocalShopPlayer(p *Player) bool {
	for _, o := range g.zombieLocalShopPlayers() {
		if o.ID == p.ID {
			return true
		}
	}
	return false
}

// zombieShopAction applies (local / host) or requests (guest) a shop action.
func (g *Game) zombieShopAction(p *Player, action, item int) {
	if g.zombie == nil || p == nil {
		return
	}
	if !g.zombie.host {
		g.queueZombieRequest(action, item)
		return
	}
	switch action {
	case netZombieReqBuy:
		g.zombieBuy(p, item)
	case netZombieReqClose:
		g.zombieSetShopOpen(p, false)
	case netZombieReqOpen:
		g.zombieSetShopOpen(p, true)
	}
}

// zombieToggleReady: READY (GRENADE while browsing, or the button) votes
// for the next wave; pressed again it takes the vote back.
func (g *Game) zombieToggleReady(p *Player, zp *ZombiePlayerState) {
	if zp.Ready {
		g.zombieShopAction(p, netZombieReqOpen, 0)
	} else {
		g.zombieShopAction(p, netZombieReqClose, 0)
	}
}

// updateZombieShopUI runs the local panels (local match and the host's own
// player) once per gameplay tick.
func (g *Game) updateZombieShopUI() {
	if !g.zombieSimulating() {
		return
	}
	players := g.zombieLocalShopPlayers()
	if len(players) == 0 {
		return
	}
	inputs := make([]PlayerInputState, len(players))
	for i, p := range players {
		inputs[i] = capturePlayerInput(p.Controls)
		g.zombieShopBrowse(p, inputs[i])
	}
	pointer := g.readUIInput(&g.zombieUI).pointerOnly()
	rects := g.zombieShopPanelRects(players)
	for i, p := range players {
		g.runZombieShopPanel(p, inputs[i], pointer, rects[p.ID])
	}
}

// updateZombieGuestShop runs a guest's own panel; true while the guest
// browses it (its game input is then masked).
func (g *Game) updateZombieGuestShop() bool {
	m := g.zombie
	if m == nil || m.host {
		return false
	}
	p := g.playerByID(g.onlineLocalPlayerID())
	if p == nil {
		return false
	}
	cur := capturePlayerInput(g.controlConfigs[0])
	g.zombieShopBrowse(p, cur)
	pointer := g.readUIInput(&g.zombieUI).pointerOnly()
	g.runZombieShopPanel(p, cur, pointer, g.zombieShopPanelRects([]*Player{p})[p.ID])
	return g.zombieShopBrowsing(p)
}

// zombieGuestInputMask clears the keys a guest's shop still holds.
func (g *Game) zombieGuestInputMask(in PlayerInputState) PlayerInputState {
	m := g.zombie
	if m == nil || m.host {
		return in
	}
	id := g.onlineLocalPlayerID()
	if id < 1 || id > 4 || !m.shop[id-1].holdingKeys(in) {
		return in
	}
	in.Shoot, in.Grenade, in.Ability = false, false, false
	return in
}

// zombieShopAvailable: the break is on and p stands, so p may buy.
func (g *Game) zombieShopAvailable(p *Player) bool {
	zp := g.zombie.playerState(p.ID)
	return zp != nil && zp.State == zombiePlayerAlive && g.zombie.hud.Phase == zombiePhaseBreak
}

// zombieShopBrowsing: p holds ABILITY during the break on this machine.
func (g *Game) zombieShopBrowsing(p *Player) bool {
	if p == nil || p.ID < 1 || p.ID > 4 || g.zombie == nil {
		return false
	}
	return g.zombie.shop[p.ID-1].browsing && g.zombieShopAvailable(p)
}

// zombieShopBrowse updates whether p browses the shop this tick.
func (g *Game) zombieShopBrowse(p *Player, cur PlayerInputState) {
	ui := &g.zombie.shop[p.ID-1]
	browsing := g.zombieShopAvailable(p) && cur.Ability
	if ui.browsing && !browsing {
		ui.holdKeys = true
	}
	if browsing && !ui.browsing {
		ui.prev = cur // keys held when browsing starts (walking, shooting) do nothing
		ui.st.reset()
	}
	ui.browsing = browsing
}

func (g *Game) runZombieShopPanel(p *Player, cur PlayerInputState, pointer uiInput, r Rect) {
	m := g.zombie
	ui := &m.shop[p.ID-1]
	zp := m.playerState(p.ID)
	if zp == nil {
		return
	}
	keys := zombieShopEdges(cur, ui.prev)
	ui.prev = cur
	if !g.zombieShopBrowsing(p) {
		return
	}
	items := zombieShopTab(ui.tab)
	switch {
	case keys.left:
		ui.tab = (ui.tab + zombieTabCount - 1) % zombieTabCount
		ui.sel, ui.scroll = 0, 0
	case keys.right:
		ui.tab = (ui.tab + 1) % zombieTabCount
		ui.sel, ui.scroll = 0, 0
	case keys.up:
		ui.sel = max(0, ui.sel-1)
	case keys.down:
		ui.sel = min(len(items)-1, ui.sel+1)
	case keys.buy && ui.sel >= 0 && ui.sel < len(items):
		g.zombieShopAction(p, netZombieReqBuy, items[ui.sel].ID)
	case keys.ready:
		g.zombieToggleReady(p, zp)
	}
	ctx := ui.st.begin(uiPassUpdate, nil, pointer)
	g.buildZombieShopPanel(ctx, p, zp, ui, r)
	ctx.end()
}

// drawZombieShops draws the panels of the players browsing on this screen.
func (g *Game) drawZombieShops(screen *ebiten.Image) {
	if !g.zombieActive() {
		return
	}
	players := g.zombieLocalShopPlayers()
	rects := g.zombieShopPanelRects(players)
	for _, p := range players {
		r, ok := rects[p.ID]
		if !ok {
			continue
		}
		ui := &g.zombie.shop[p.ID-1]
		ctx := ui.st.begin(uiPassDraw, screen, uiInput{X: g.uiLastCursorX, Y: g.uiLastCursorY})
		g.buildZombieShopPanel(ctx, p, g.zombie.playerState(p.ID), ui, r)
		ctx.end()
	}
}

// zombieShopFooterH: big panels show a key-hint line, the small 2x2 ones
// only the info line next to READY.
func zombieShopFooterH(r Rect) float64 {
	if r.H < 300 {
		return 44
	}
	return 62
}

func zombieShopRowsVisible(r Rect) int {
	listH := r.H - 74 - zombieShopFooterH(r)
	return max(1, int(listH/30))
}

func (g *Game) buildZombieShopPanel(ctx *uiCtx, p *Player, zp *ZombiePlayerState, ui *zombieShopUI, r Rect) {
	if zp == nil {
		return
	}
	prefix := "zs.p" + strconv.Itoa(p.ID)
	col := developedPlayerColorSwatch(p.PlayerColor)
	if ctx.drawing() {
		uiFillRound(ctx.dst, Rect{X: r.X + 3, Y: r.Y + 4, W: r.W, H: r.H}, 8, color.NRGBA{A: 0x70})
		uiFillRound(ctx.dst, r, 8, uiWithAlpha(uiInk900, 0.92))
		uiFillRound(ctx.dst, Rect{X: r.X, Y: r.Y, W: r.W, H: 34}, 8, uiInk700)
		uiFillRect(ctx.dst, Rect{X: r.X + 10, Y: r.Y + 8, W: 5, H: 18}, col)
		uiTextFit(ctx.dst, trf("zshop.title", "name", p.Name), true, uiSizeButton, r.W-170, uiTextLight, r.X+22, r.Y+17, uiAlignLeft)
		uiText(ctx.dst, strconv.Itoa(zp.Points), true, 20, color.NRGBA{R: 0xff, G: 0xd8, B: 0x40, A: 0xff}, r.X+r.W-44, r.Y+17, uiAlignRight)
		uiText(ctx.dst, tr("zombie.pts"), false, uiSizeHint, uiTextMuted, r.X+r.W-12, r.Y+18, uiAlignRight)
	}
	ctx.Block(prefix+".bg", r)
	if t := ctx.TabBarIDs(prefix+".tabs", Rect{X: r.X + 10, Y: r.Y + 40, W: r.W - 20, H: 28}, zombieTabLabels, zombieTabDisplayLabels(), ui.tab); t != ui.tab {
		ui.tab, ui.sel, ui.scroll = t, 0, 0
	}
	items := zombieShopTab(ui.tab)
	if ui.sel >= len(items) {
		ui.sel = max(0, len(items)-1)
	}
	visible := zombieShopRowsVisible(r)
	if ctx.pass == uiPassUpdate && ctx.in.Wheel != 0 && r.Contains(ctx.in.X, ctx.in.Y) {
		if ctx.in.Wheel > 0 {
			ui.scroll--
		} else {
			ui.scroll++
		}
	}
	if ui.sel < ui.scroll {
		ui.scroll = ui.sel
	}
	if ui.sel >= ui.scroll+visible && ctx.in.Wheel == 0 {
		ui.scroll = ui.sel - visible + 1
	}
	ui.scroll = max(0, min(ui.scroll, len(items)-visible))
	listY := r.Y + 74
	for row := 0; row < visible; row++ {
		i := ui.scroll + row
		if i >= len(items) {
			break
		}
		it := items[i]
		price := it.priceFor(zp)
		status := g.zombieCheckBuy(p, it)
		rr := Rect{X: r.X + 10, Y: listY + float64(row)*30, W: r.W - 20, H: 27}
		id := prefix + ".item." + strconv.Itoa(it.ID)
		selected := i == ui.sel
		name := it.displayName()
		if ctx.Row(id, rr, uiRowOpts{Selected: selected, InfoTitle: name, InfoBody: it.displayInfo(),
			Draw: func(dst *ebiten.Image, r Rect, fg color.NRGBA, alpha float64) {
				uiTextFit(dst, name, true, uiSizeBody, r.W-150, uiWithAlpha(fg, alpha), r.X+10, r.Y+r.H/2, uiAlignLeft)
				priceText := strconv.Itoa(price)
				priceCol := color.NRGBA{R: 0xff, G: 0xd8, B: 0x40, A: 0xff}
				if selected {
					priceCol = uiTextDark
				}
				switch status {
				case zombieMsgOwned:
					priceText, priceCol = tr("zshop.owned"), uiOK
				case zombieMsgFull:
					priceText, priceCol = tr("zshop.full"), uiTextMuted
				case zombieMsgNoGun:
					priceText, priceCol = tr("zshop.no_gun"), uiTextMuted
				case zombieMsgNoPoints:
					priceCol = uiDanger
				}
				uiText(dst, priceText, true, uiSizeBody, uiWithAlpha(priceCol, alpha), r.X+r.W-10, r.Y+r.H/2, uiAlignRight)
			}}) {
			ui.sel = i
			g.zombieShopAction(p, netZombieReqBuy, it.ID)
		}
	}
	if ctx.drawing() && len(items) > visible {
		// Scroll bar.
		track := Rect{X: r.X + r.W - 6, Y: listY, W: 3, H: float64(visible) * 30}
		uiFillRect(ctx.dst, track, uiInk600)
		h := track.H * float64(visible) / float64(len(items))
		y := track.Y + (track.H-h)*float64(ui.scroll)/float64(max(1, len(items)-visible))
		uiFillRect(ctx.dst, Rect{X: track.X, Y: y, W: 3, H: h}, uiOrange)
	}

	// Footer: item info or the last purchase result, then READY.
	small := r.H < 300
	footY := r.Y + r.H - zombieShopFooterH(r) + 4
	secs := (g.zombie.hud.PhaseTimer + TicksPerSecond - 1) / TicksPerSecond
	readyRect := Rect{X: r.X + r.W - 128, Y: footY + 14, W: 118, H: 36}
	if small {
		readyRect = Rect{X: r.X + r.W - 128, Y: footY, W: 118, H: 32}
	}
	if ctx.drawing() {
		info := ""
		infoCol := uiTextMuted
		if zp.MsgTimer > 0 && zp.Msg != zombieMsgNone {
			info = zombieMsgDisplay(zp.Msg)
			infoCol = uiDanger
			if zp.Msg == zombieMsgBought || zp.Msg == zombieMsgTaken {
				infoCol = uiOK
			}
		} else if ui.sel >= 0 && ui.sel < len(items) {
			info = items[ui.sel].displayInfo()
		}
		if small {
			uiTextFit(ctx.dst, info, false, uiSizeHint, r.W-150, infoCol, r.X+12, footY+16, uiAlignLeft)
		} else {
			uiTextFit(ctx.dst, info, false, uiSizeHint, r.W-150, infoCol, r.X+12, footY+10, uiAlignLeft)
			hint := tr("zshop.hint")
			uiTextFit(ctx.dst, hint, false, uiSizeHint, r.W-150, uiTextMuted, r.X+12, footY+34, uiAlignLeft)
		}
	}
	if ctx.Button(prefix+".ready", readyRect, trf("zshop.ready_timer", "s", secs), uiButtonOpts{Kind: uiButtonPrimary,
		Selected: zp.Ready, InfoTitle: tr("common.ready"), InfoBody: tr("zshop.ready.info")}) {
		g.zombieToggleReady(p, zp)
	}
}
