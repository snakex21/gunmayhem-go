package game

import (
	"image/color"
	"math"
	"sync"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/colorm"
	ebitentext "github.com/hajimehoshi/ebiten/v2/text"
	"github.com/hajimehoshi/ebiten/v2/vector"
	"golang.org/x/image/font"
)

// Procedural art of the second added arsenal. Everything is drawn from
// synced Player / Bullet state; no image files.

var (
	arsenal2ArtMu      sync.Mutex
	arsenal2WeaponArt  = map[int]*SourceRaster{}
	arsenal2PowerupArt = map[int]*SourceRaster{}
	arsenal2NameArt    = map[string]*SourceRaster{} // by label: one per language
	harpoonBoltImage   *ebiten.Image
	nailImage          *ebiten.Image
	thermalShimmerBuf  *ebiten.Image
	thermalOutlineBuf  *ebiten.Image
)

// Grip (hand) pixel of the generated weapon canvases. The fit tables in
// developed_weapon_fit.go use the same values as fractions.
const (
	batArtW, batArtH         = 80, 16
	batGripX, batGripY       = 14.0, 8.0
	blowerArtW, blowerArtH   = 78, 34
	blowerGripX, blowerGripY = 17.5, 22.0
)

func proceduralWeaponRaster(number int) *SourceRaster {
	arsenal2ArtMu.Lock()
	defer arsenal2ArtMu.Unlock()
	if r, ok := arsenal2WeaponArt[number]; ok {
		return r
	}
	var r *SourceRaster
	switch number {
	case weaponBaseballBat:
		r = toonCanvasRaster("wpn.bat", batArt, 1, batGripX, batGripY)
	case weaponLeafBlower:
		r = toonCanvasRaster("wpn.blower", blowerArt, 1, blowerGripX, blowerGripY)
	}
	arsenal2WeaponArt[number] = r
	return r
}

// proceduralWeaponThumb is a 3x copy of the art for menus and the gun
// library (the gameplay raster would look blocky when scaled up there).
func proceduralWeaponThumb(number int) *SourceRaster {
	const k = 3
	arsenal2ArtMu.Lock()
	defer arsenal2ArtMu.Unlock()
	key := -number
	if r, ok := arsenal2WeaponArt[key]; ok {
		return r
	}
	var r *SourceRaster
	switch number {
	case weaponBaseballBat:
		r = toonCanvasRaster("wpn.bat", batArt, k, batGripX, batGripY)
	case weaponLeafBlower:
		r = toonCanvasRaster("wpn.blower", blowerArt, k, blowerGripX, blowerGripY)
	}
	arsenal2WeaponArt[key] = r
	return r
}

// ---------------------------------------------------------------------------
// Player-attached art

// meleeDrawRotation is the bat's angle (degrees, facing right): raised at
// rest, a fast sweep through the front after a swing.
func meleeDrawRotation(p *Player) float64 {
	const rest = -55.0
	if p.MeleeSwing <= 0 {
		return rest
	}
	t := float64(batSwingFrames-p.MeleeSwing) / batSwingFrames
	if t < 0 {
		t = 0
	}
	if t > 0.72 {
		// Recover to the raised rest pose over the last frames.
		k := (t - 0.72) / 0.28
		return 52 + (rest-52)*k
	}
	e := 1 - math.Pow(1-t/0.72, 3)
	return -115 + (52+115)*e
}

// gunDrawRotation is the rotation drawGun applies.
func gunDrawRotation(p *Player) float64 {
	if isMeleeWeapon(p.Weapon.Def.Number) {
		return meleeDrawRotation(p)
	}
	return p.VisualGunRotation
}

// akimboOffHandLocal is the player-local position of the off-hand gun (and
// the off hand holding it) during AKIMBO.
func akimboOffHandLocal(p *Player) (gunX, gunY, handX, handY float64) {
	bx, by := akimboOffHandBack/0.8, akimboOffHandDrop/0.8
	gunX = p.VisualHand1X + p.VisualGunX - bx
	gunY = p.VisualHand1Y + p.VisualGunY + by
	handX = p.VisualHand1X + p.VisualHand1ChildX - bx
	handY = p.VisualHand1Y + p.VisualHand1ChildY + by
	return
}

// drawAkimboOffHandGun draws the second handgun at the off hand.
func (g *Game) drawAkimboOffHandGun(screen *ebiten.Image, p *Player) {
	weaponColor := p.PlayerColor
	if source, useGM2 := resolvedPlayerColor(p.PlayerColor, p.UseGM2Cosmetics); useGM2 {
		weaponColor = -source
	}
	gun := g.assets.WeaponFrameForPlayer(p.Weapon.Def.Number, p.Weapon.Frame, weaponColor)
	if gun == nil {
		return
	}
	gx, gy, _, _ := akimboOffHandLocal(p)
	op := &ebiten.DrawImageOptions{}
	applySourceRenderQuality(op)
	op.GeoM.Translate(gun.Bounds.X, gun.Bounds.Y)
	op.GeoM.Rotate(p.VisualGunRotation * math.Pi / 180)
	op.GeoM.Translate(gx, gy)
	op.GeoM.Scale(float64(p.Facing), 1)
	scale := playerRenderScale(p)
	op.GeoM.Scale(scale, scale)
	op.GeoM.Translate(p.X, p.Y)
	op.ColorScale.Scale(0.86, 0.86, 0.86, 1) // a touch darker: it is behind
	if a := p.Alpha * p.Weapon.Alpha; a < 1 {
		op.ColorScale.ScaleAlpha(float32(a))
	}
	screen.DrawImage(gun.Image, op)
}

// Ballistic shield plate, player-local (facing right, before the 0.8 scale).
const (
	bShieldFrontX0, bShieldFrontX1 = 17.0, 31.0
	bShieldTop, bShieldBottom      = -78.0, -8.0
)

func ballisticShieldColors(alpha float64) (plate, rim, slit, shine color.NRGBA) {
	a := func(v uint8) uint8 { return uint8(float64(v) * math.Max(0, math.Min(1, alpha))) }
	return color.NRGBA{R: 0x4c, G: 0x58, B: 0x66, A: a(0xf2)},
		color.NRGBA{R: 0x1a, G: 0x1e, B: 0x24, A: a(0xff)},
		color.NRGBA{R: 0x9c, G: 0xc8, B: 0xe8, A: a(0xb0)},
		color.NRGBA{R: 0xb0, G: 0xc8, B: 0xe0, A: a(0x90)}
}

// playerLocalPlace maps player-local units (facing right, before the player
// scale) to the screen, like drawPlayerPart.
func playerLocalPlace(p *Player, m ebiten.GeoM) ebiten.GeoM {
	facing := float64(p.Facing)
	if facing == 0 {
		facing = 1
	}
	m.Scale(facing, 1)
	s := playerRenderScale(p)
	m.Scale(s, s)
	m.Translate(p.X, p.Y)
	return m
}

// drawBallisticShieldFront: the plate held in the off hand, in front.
func (g *Game) drawBallisticShieldFront(screen *ebiten.Image, p *Player) {
	bob := (p.VisualHand2Y + 25) * 0.4
	var m ebiten.GeoM
	m.Translate(bShieldFrontX0-1, bShieldTop-1+bob)
	drawToonAt(screen, "worn.shield.front", shieldFrontArt, 0, 0, playerLocalPlace(p, m), math.Min(1, p.Alpha))
	if p.ShieldGearSpark > 0 {
		x, y := playerPartWorld(p, bShieldFrontX1+2, (bShieldTop+bShieldBottom)/2+bob)
		g.drawBallisticShieldSpark(screen, p, float64(x), float64(y), float64(p.Facing))
	}
}

// drawBallisticShieldBack: the plate slung on the back (behind the body).
func (g *Game) drawBallisticShieldBack(screen *ebiten.Image, p *Player) {
	body := p.VisualBodyY + 60
	_, rim, _, _ := ballisticShieldColors(p.Alpha)
	// Sling strap across the torso (under the plate's top).
	s0x, s0y := playerPartWorld(p, -14, -70+body)
	s1x, s1y := playerPartWorld(p, 8, -30+body)
	vector.StrokeLine(screen, s0x, s0y, s1x, s1y, 2.6, rim, true)
	var m ebiten.GeoM
	m.Rotate(-0.0614)
	m.Translate(-22.5, -77.5+body)
	drawToonAt(screen, "worn.shield.back", shieldBackArt, 8, 1, playerLocalPlace(p, m), math.Min(1, p.Alpha))
	if p.ShieldGearSpark > 0 {
		x, y := playerPartWorld(p, -31, -44+body)
		g.drawBallisticShieldSpark(screen, p, float64(x), float64(y), -float64(p.Facing))
	}
}

func (g *Game) drawBallisticShieldSpark(screen *ebiten.Image, p *Player, fx, fy, dir float64) {
	k := float64(p.ShieldGearSpark) / ballisticShieldSparkFrames
	sy := fy + float64((p.ShieldGearSpark*13+p.ID*7)%24) - 12
	for i := -1; i <= 1; i++ {
		vector.StrokeLine(screen, float32(fx), float32(sy), float32(fx+dir*11*k), float32(sy+float64(i)*7*k), 1.6,
			color.NRGBA{R: 0xff, G: 0xe0, B: 0x60, A: uint8(255 * k)}, true)
	}
	vector.DrawFilledCircle(screen, float32(fx), float32(sy), float32(3*k+1), color.NRGBA{R: 0xff, G: 0xff, B: 0xc0, A: uint8(220 * k)}, true)
}

// drawLeafBlowerGust: streaks of air and a few leaves through the cone,
// phased by the shot counter so it animates identically online.
func (g *Game) drawLeafBlowerGust(screen *ebiten.Image, p *Player) {
	if p.BlowerTime <= 0 || !isLeafBlower(p.Weapon.Def.Number) {
		return
	}
	// p is the screen-space draw copy: the nozzle is in screen coordinates.
	ox, oy, f := blowerNozzle(p)
	fade := float64(p.BlowerTime) / blowerVisualTicks
	phase := p.ShotsFired
	// A faint air cone, brighter at the nozzle.
	for k := 0; k < 3; k++ {
		d := blowerRange * (0.45 + 0.27*float64(k))
		half := blowerNearHalfWidth*0.6 + d*blowerHalfAngleTan*0.85
		cone := [][2]float64{{ox, oy - 7}, {ox + d*f, oy - half}, {ox + d*f, oy + half}, {ox, oy + 7}}
		fillPolygon(screen, cone, color.NRGBA{R: 0xe8, G: 0xf4, B: 0xff, A: uint8(44 * fade)})
	}
	for i := 0; i < 14; i++ {
		d := float64((phase*19 + i*37) % int(blowerRange))
		spread := math.Sin(float64(i)*1.7+0.4) * (blowerNearHalfWidth*0.55 + d*blowerHalfAngleTan*0.8)
		x0 := ox + d*f
		y0 := oy + spread
		ln := 18 + 14*(1-d/blowerRange)
		a := uint8(220 * (1 - 0.7*d/blowerRange) * fade)
		vector.StrokeLine(screen, float32(x0), float32(y0), float32(x0+ln*f), float32(y0+spread*0.08), 2,
			color.NRGBA{R: 0xf4, G: 0xfa, B: 0xff, A: a}, true)
	}
	leaf := []color.NRGBA{{R: 0xd8, G: 0x8a, B: 0x2a, A: 0xff}, {R: 0x8a, G: 0xb0, B: 0x3a, A: 0xff}, {R: 0xc0, G: 0x4a, B: 0x22, A: 0xff}}
	for i := 0; i < 4; i++ {
		d := float64((phase*11 + i*53) % int(blowerRange))
		spread := math.Sin(float64(i)*2.3+float64(phase)*0.21) * (blowerNearHalfWidth*0.5 + d*blowerHalfAngleTan*0.7)
		cx, cy := ox+d*f, oy+spread
		ang := float64(phase*(i+1)) * 0.5
		c := leaf[i%len(leaf)]
		c.A = uint8(230 * (1 - d/blowerRange) * fade)
		pts := make([][2]float64, 0, 8)
		for k := 0; k < 8; k++ {
			a := float64(k) / 8 * 2 * math.Pi
			px, py := math.Cos(a)*5.5, math.Sin(a)*2.6
			pts = append(pts, [2]float64{cx + px*math.Cos(ang) - py*math.Sin(ang), cy + px*math.Sin(ang) + py*math.Cos(ang)})
		}
		fillPolygon(screen, pts, c)
	}
}

// drawWindBuffet: a player caught in a leaf blower stream gets air streaks
// sliding past the body and a couple of leaves, phased by WindTime and the
// body position so it animates identically online.
func (g *Game) drawWindBuffet(screen *ebiten.Image, p *Player) {
	if p.WindTime <= 0 || p.WindDir == 0 {
		return
	}
	s := playerRenderScale(p) / 0.8
	dir := float64(p.WindDir)
	fade := math.Min(1, float64(p.WindTime)/3)
	cx, top := p.X, p.Y-70*s
	phase := int(p.X*0.5) + p.WindTime*7
	for i := 0; i < 6; i++ {
		y := top + (float64(i)+0.5)*70*s/6
		t := float64((phase+i*13)%30) / 30
		x0 := cx - dir*30*s + dir*t*60*s
		ln := 16 * s
		vector.StrokeLine(screen, float32(x0), float32(y), float32(x0+dir*ln), float32(y), 2.2,
			color.NRGBA{R: 0xf4, G: 0xfa, B: 0xff, A: uint8(210 * (1 - t) * fade)}, true)
	}
	leaf := color.NRGBA{R: 0xd8, G: 0x8a, B: 0x2a, A: uint8(230 * fade)}
	for i := 0; i < 2; i++ {
		t := float64((phase+i*17)%24) / 24
		lx := cx + dir*(t*50-10)*s
		ly := top + (0.3+0.35*float64(i))*70*s - t*10
		vector.DrawFilledCircle(screen, float32(lx), float32(ly), float32(3.2*s), leaf, true)
	}
}

// drawHarpoonRopes: the rope from the shooter's gun to a harpoon in flight,
// and the taut rope to a hooked victim while it is being reeled in.
func (g *Game) drawHarpoonRopes(screen *ebiten.Image) {
	rope := color.NRGBA{R: 0x8a, G: 0x6a, B: 0x3c, A: 0xff}
	dark := color.NRGBA{R: 0x3a, G: 0x2a, B: 0x16, A: 0xff}
	for i := range g.bullets {
		b := &g.bullets[i]
		if b.Dead || b.DevelopedProjectile != DevelopedProjectileHarpoon {
			continue
		}
		shooter := g.playerByID(b.ShooterID)
		if shooter == nil || !shooter.Active {
			continue
		}
		sx, sy := harpoonRopeAnchor(shooter)
		tail := float64(b.Facing)
		if tail == 0 {
			tail = 1
		}
		drawRopeCurve(screen, g.worldX(sx), g.worldY(sy), g.worldX(b.X-16*tail), g.worldY(b.Y), 0.06, rope, dark, 1)
	}
	hooked := g.players
	if len(g.campaignEnemies) > 0 {
		// Campaign enemy bodies (shield-bearers) can be hooked too.
		hooked = append([]*Player(nil), g.players...)
		for _, e := range g.campaignEnemies {
			if e != nil && !e.Dead {
				hooked = append(hooked, &e.Body)
			}
		}
	}
	for _, t := range hooked {
		if t == nil || !t.Active || t.HarpoonTether <= 0 {
			continue
		}
		tx, ty := t.X, t.Y-36*playerRenderScale(t)/0.8
		if e := g.campaignEnemyForBody(t); e != nil {
			tx, ty = campaignEnemyRopePoint(e)
		}
		g.drawHookedRope(screen, t.HarpoonTetherID, t.HarpoonTether, tx, ty, rope, dark)
	}
	// Zombies (their bodies are host-only: the snapshot carries the rope).
	if g.zombie != nil {
		for _, z := range g.zombie.zombies {
			if z == nil || z.Dead || z.HarpoonTether <= 0 || !g.zombieInView(z.Zone) {
				continue
			}
			scale := z.kind().stats().Scale
			if scale <= 0 {
				scale = 1
			}
			g.drawHookedRope(screen, z.HarpoonTetherID, z.HarpoonTether, z.X, z.Y-36*scale, rope, dark)
		}
	}
}

// drawHookedRope draws the rope from shooterID's gun to the hook stuck at
// (tx, ty) (world space).
func (g *Game) drawHookedRope(screen *ebiten.Image, shooterID, tether int, tx, ty float64, rope, dark color.NRGBA) {
	shooter := g.playerByID(shooterID)
	if shooter == nil || !shooter.Active {
		return
	}
	sx, sy := harpoonRopeAnchor(shooter)
	a := math.Min(1, float64(tether)/4)
	drawRopeCurve(screen, g.worldX(sx), g.worldY(sy), g.worldX(tx), g.worldY(ty), 0.015, rope, dark, a)
	// The barbed head stuck in the victim.
	dir := sign(sx - tx)
	hx, hy := float32(g.worldX(tx)), float32(g.worldY(ty))
	vector.StrokeLine(screen, hx, hy, hx+float32(dir*9), hy, 2.4, color.NRGBA{R: 0x40, G: 0x44, B: 0x48, A: uint8(255 * a)}, true)
	vector.StrokeLine(screen, hx+float32(dir*3), hy, hx+float32(dir*7), hy-4, 1.6, color.NRGBA{R: 0x70, G: 0x74, B: 0x78, A: uint8(255 * a)}, true)
	vector.StrokeLine(screen, hx+float32(dir*3), hy, hx+float32(dir*7), hy+4, 1.6, color.NRGBA{R: 0x70, G: 0x74, B: 0x78, A: uint8(255 * a)}, true)
}

// harpoonRopeAnchor is the world point the rope leaves the shooter's gun.
func harpoonRopeAnchor(p *Player) (float64, float64) {
	s := playerRenderScale(p) / 0.8
	f := float64(p.Facing)
	if f == 0 {
		f = 1
	}
	return p.X + 34*s*f, p.Y - 38*s
}

// drawRopeCurve draws a slightly sagging rope (sag = fraction of length).
func drawRopeCurve(screen *ebiten.Image, x0, y0, x1, y1, sag float64, rope, dark color.NRGBA, alpha float64) {
	length := math.Hypot(x1-x0, y1-y0)
	if length < 1 {
		return
	}
	rope.A = uint8(float64(rope.A) * alpha)
	dark.A = uint8(float64(dark.A) * alpha)
	const segs = 12
	px, py := x0, y0
	for i := 1; i <= segs; i++ {
		t := float64(i) / segs
		x := x0 + (x1-x0)*t
		y := y0 + (y1-y0)*t + math.Sin(t*math.Pi)*length*sag
		vector.StrokeLine(screen, float32(px), float32(py+0.8), float32(x), float32(y+0.8), 2.4, dark, true)
		vector.StrokeLine(screen, float32(px), float32(py), float32(x), float32(y), 1.4, rope, true)
		px, py = x, y
	}
}

func harpoonProjectileImage() *ebiten.Image {
	arsenal2ArtMu.Lock()
	defer arsenal2ArtMu.Unlock()
	if harpoonBoltImage == nil {
		if r := renderToon("proj.harpoon", boltArt, 1); r != nil {
			harpoonBoltImage = r.Img
		}
	}
	return harpoonBoltImage
}

// nailArt is the Nail Gun's round: a short steel nail (flat head, shank,
// point), drawn tip-forward like the bolts.
var nailArt = &toonArt{W: 20, H: 7, Outline: 1.1, Draw: drawToonNail}

func drawToonNail(t *toon) {
	steel := color.NRGBA{R: 0xb4, G: 0xba, B: 0xc0, A: 0xff}
	shank := func(b *tpath) { b.Poly(3, 2.6, 14.5, 2.6, 19, 3.5, 14.5, 4.4, 3, 4.4) }
	t.Part(shank, steel, func() {
		t.Shade(shank, 0, -0.9, toonShadeOf(steel, 0.62))
		t.Stroke(func(b *tpath) { b.M(4, 2.9).L(14, 2.9) }, 0.5, toonA(toonLightOf(steel, 0.7), 0xe0))
	})
	head := func(b *tpath) { b.RRect(1, 0.6, 2.6, 5.8, 0.8) }
	t.Part(head, steel, func() { t.Shade(head, 0, -1, toonShadeOf(steel, 0.62)) })
}

func nailProjectileImage() *ebiten.Image {
	arsenal2ArtMu.Lock()
	defer arsenal2ArtMu.Unlock()
	if nailImage == nil {
		if r := renderToon("proj.nail", nailArt, 1.2); r != nil {
			nailImage = r.Img
		}
	}
	return nailImage
}

// ---------------------------------------------------------------------------
// Thermal goggles vs invisibility

// thermalViewer returns the screen's viewer when it wears thermal goggles.
func (g *Game) thermalViewer() *Player {
	v := g.playerByID(g.viewerPlayerID())
	if v == nil || !v.Active || v.AbilityNumber != abilityThermalGoggles {
		return nil
	}
	return v
}

// thermalSeesInvisible: on this screen, p (invisible) shows as a heat
// shimmer. Online and single-human screens are per viewer.
func (g *Game) thermalSeesInvisible(p *Player) bool {
	if p == nil || !p.Active || p.InvisibleTime <= 0 {
		return false
	}
	v := g.thermalViewer()
	return v != nil && v.ID != p.ID && v.scoreOwnerID() != p.scoreOwnerID()
}

// drawThermalInvisibleShimmer draws invisible players as a faint, wavering
// orange heat outline for a thermal-goggles viewer. On a shared local screen
// (no single viewer) a thermal wearer instead marks invisible enemies with a
// small heat ripple, like the smoke chevrons.
func (g *Game) drawThermalInvisibleShimmer(screen *ebiten.Image) {
	if g.thermalViewer() != nil {
		for _, p := range g.players {
			if !g.thermalSeesInvisible(p) {
				continue
			}
			drawP := g.worldDrawPlayer(p)
			drawP.Alpha = 1
			g.drawHeatOutline(screen, &drawP)
		}
		return
	}
	if g.viewerPlayerID() != 0 {
		return // a single viewer without goggles sees nothing
	}
	for _, wearer := range g.players {
		if wearer == nil || !wearer.Active || wearer.AbilityNumber != abilityThermalGoggles {
			continue
		}
		clr := developedPlayerColorSwatch(wearer.PlayerColor)
		for _, p := range g.players {
			if p == nil || !p.Active || p.InvisibleTime <= 0 || p.scoreOwnerID() == wearer.scoreOwnerID() {
				continue
			}
			mx := float32(g.worldX(p.X))
			my := float32(g.worldY(p.Y - 40*playerRenderScale(p)/0.8))
			for k := 0; k < 3; k++ {
				r := float32(6+k*5) + float32((p.InvisibleTime+k*7)%10)*0.6
				c := clr
				c.A = uint8(110 - k*30)
				vector.StrokeCircle(screen, mx, my, r, 1.6, c, true)
			}
		}
	}
}

// drawHeatOutline renders drawP's silhouette as an outline only (the body
// interior is cut out), tinted heat orange and jittered sideways.
func (g *Game) drawHeatOutline(screen *ebiten.Image, drawP *Player) {
	w, h := screen.Bounds().Dx(), screen.Bounds().Dy()
	if thermalShimmerBuf == nil || thermalShimmerBuf.Bounds().Dx() != w || thermalShimmerBuf.Bounds().Dy() != h {
		thermalShimmerBuf = ebiten.NewImage(w, h)
		thermalOutlineBuf = ebiten.NewImage(w, h)
	}
	thermalShimmerBuf.Clear()
	thermalOutlineBuf.Clear()
	g.drawPlayer(thermalShimmerBuf, drawP)
	// Dilate: four offset copies, then cut the original out of the middle.
	for _, o := range [4][2]float64{{-2, 0}, {2, 0}, {0, -2}, {0, 2}} {
		op := &ebiten.DrawImageOptions{}
		op.GeoM.Translate(o[0], o[1])
		thermalOutlineBuf.DrawImage(thermalShimmerBuf, op)
	}
	cut := &ebiten.DrawImageOptions{Blend: ebiten.BlendDestinationOut}
	thermalOutlineBuf.DrawImage(thermalShimmerBuf, cut)
	wave := math.Sin(float64(drawP.InvisibleTime)*0.7) * 1.5
	for i, a := range []float64{0.55, 0.22} {
		var cm colorm.ColorM
		cm.Scale(0, 0, 0, a)
		cm.Translate(1, 0.5, 0.12, 0)
		op := &colorm.DrawImageOptions{}
		op.GeoM.Translate(wave*float64(1-2*i), float64(i))
		colorm.DrawImage(screen, thermalOutlineBuf, cm, op)
	}
}

// ---------------------------------------------------------------------------
// Powerups and menu icons

// arsenal2PowerupIcon is the floating icon of the AKIMBO / BALLISTIC SHIELD /
// SLOW-MO powerups, in the source icons' yellow (#ffcc00), centred like
// Symbol 730.
func arsenal2PowerupIcon(kind int) *SourceRaster {
	if kind < powerupAkimbo || kind >= powerupKindCount {
		return nil
	}
	arsenal2ArtMu.Lock()
	defer arsenal2ArtMu.Unlock()
	if r, ok := arsenal2PowerupArt[kind]; ok {
		return r
	}
	id, art := powerupToon(kind)
	if art == nil {
		return nil
	}
	k := 46 / max(art.W, art.H)
	r := toonRaster(id, art, k, art.W/2, art.H/2)
	arsenal2PowerupArt[kind] = r
	return r
}

// arsenal2PowerupNameRaster mirrors fx_powerupname for the new kinds.
func arsenal2PowerupNameRaster(kind int) *SourceRaster {
	if kind < powerupAkimbo || kind >= powerupKindCount {
		return nil
	}
	arsenal2ArtMu.Lock()
	defer arsenal2ArtMu.Unlock()
	label := powerupName(kind)
	if r, ok := arsenal2NameArt[label]; ok {
		return r
	}
	face, err := sourceHUDFaceForText(22, label)
	if err != nil || face == nil {
		arsenal2NameArt[label] = nil
		return nil
	}
	w := font.MeasureString(face, label).Ceil() + 8
	h := face.Metrics().Height.Ceil() + 8
	// Scripts the HUD font lacks go through the localized UI font chain.
	localized := !sourceFaceCoversText(face, label)
	if localized {
		w = int(math.Ceil(i18nTextAdvance(true, 22, label))) + 8
	}
	img := ebiten.NewImage(w, h)
	base := 4 + face.Metrics().Ascent.Ceil()
	draw := func(x, y int, clr color.NRGBA) {
		if localized {
			i18nDrawText(img, label, true, 22, clr, float64(x), float64(y))
			return
		}
		ebitentext.Draw(img, label, face, x, y, clr)
	}
	for _, o := range [][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}, {1, 1}} {
		draw(4+o[0], base+o[1], color.NRGBA{A: 0xff})
	}
	draw(4, base, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff})
	r := &SourceRaster{Image: img, Bounds: Rect{X: -float64(w) / 2, Y: -float64(h) / 2, W: float64(w), H: float64(h)}}
	arsenal2NameArt[label] = r
	return r
}

// drawBallisticShieldIcon is the gear icon (s ~ 10 for menu tiles).
func drawBallisticShieldIcon(dst *ebiten.Image, cx, cy, s, alpha float64) {
	drawGearArt(dst, abilityBallisticShield, Rect{X: cx - 1.2*s, Y: cy - 1.2*s, W: 2.4 * s, H: 2.4 * s}, alpha)
}

// countBallisticShieldSparks counts fresh shield ricochets (sound cue).
func countBallisticShieldSparks(players []*Player) int {
	n := 0
	for _, p := range players {
		if p != nil && p.ShieldGearSpark == ballisticShieldSparkFrames {
			n++
		}
	}
	return n
}
