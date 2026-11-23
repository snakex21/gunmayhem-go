package game

import (
	"image/color"
	"math"

	"github.com/hajimehoshi/ebiten/v2"
)

// Toon art of the procedural weapons (baseball bat, leaf blower, harpoon
// bolt) and of the added powerups (AKIMBO, BALLISTIC SHIELD, SLOW-MO).
// Weapon art uses gameplay pixels as design units (k = 1 in game).

var (
	batArt    = &toonArt{W: batArtW, H: batArtH, Outline: 1.6, Draw: drawToonBat}
	blowerArt = &toonArt{W: blowerArtW, H: blowerArtH, Outline: 1.6, Draw: drawToonBlower}
	boltArt   = &toonArt{W: 44, H: 14, Outline: 1.3, Draw: drawToonHarpoonBolt}

	akimboArt    = &toonArt{W: 100, H: 100, Outline: 4, Draw: drawAkimboIcon}
	hourglassArt = &toonArt{W: 70, H: 100, Outline: 4, Draw: drawHourglassIcon}
)

// toonRaster renders art at k and wraps it as a SourceRaster whose local
// origin is design point (ax, ay).
func toonRaster(id string, art *toonArt, k, ax, ay float64) *SourceRaster {
	ti := renderToon(id, art, k)
	if ti == nil {
		return nil
	}
	b := ti.Img.Bounds()
	return &SourceRaster{Image: ti.Img, Bounds: Rect{X: -(ti.OX + ax*ti.K), Y: -(ti.OY + ay*ti.K), W: float64(b.Dx()), H: float64(b.Dy())}}
}

func drawToonBat(t *toon) {
	cy := float64(batArtH) / 2
	wood := color.NRGBA{R: 0xd8, G: 0xa1, B: 0x5c, A: 0xff}
	body := func(b *tpath) {
		b.M(7, cy-2.3).L(30, cy-2.6).Q(48, cy-3.6, 60, cy-5.2).L(71, cy-5.6).Q(77, cy-5.6, 77, cy).Q(77, cy+5.6, 71, cy+5.6).
			L(60, cy+5.2).Q(48, cy+3.6, 30, cy+2.6).L(7, cy+2.3).Z()
	}
	t.Part(body, wood, func() {
		t.Shade(body, 0, -2.2, toonShadeOf(wood, 0.72))
		t.Stroke(func(b *tpath) { b.M(32, cy-1.4).Q(50, cy-2.6, 72, cy-3.6) }, 1.3, toonA(toonLightOf(wood, 0.6), 0xe0))
		t.Stroke(func(b *tpath) { b.M(40, cy+1.6).Q(56, cy+2.4, 70, cy+2.8) }, 0.7, toonA(toonShadeOf(wood, 0.6), 0xb0))
	})
	knob := func(b *tpath) { b.Ellipse(5.5, cy, 3.4, 4.4) }
	t.Part(knob, wood, func() { t.Shade(knob, 0, -1.5, toonShadeOf(wood, 0.72)) })
	tape := func(b *tpath) { b.Rect(9, cy-2.5, 18, 5) }
	tapeC := color.NRGBA{R: 0x2b, G: 0x2b, B: 0x30, A: 0xff}
	t.Part(tape, tapeC, func() {
		for x := 9.0; x < 27; x += 3.4 {
			t.Stroke(func(b *tpath) { b.M(x, cy+2.5).L(x+2.4, cy-2.5) }, 0.7, color.NRGBA{R: 0x60, G: 0x60, B: 0x68, A: 0xff})
		}
	})
}

func drawToonBlower(t *toon) {
	orange := color.NRGBA{R: 0xf0, G: 0x84, B: 0x1e, A: 0xff}
	plastic := color.NRGBA{R: 0x33, G: 0x34, B: 0x38, A: 0xff}
	tube := color.NRGBA{R: 0x58, G: 0x5d, B: 0x63, A: 0xff}
	tank := func(b *tpath) { b.RRect(1, 8, 12, 14, 2.5) }
	t.Part(tank, plastic, func() {
		t.Shade(tank, -3, 0, toonShadeOf(plastic, 0.6))
		t.Fill(func(b *tpath) { b.Rect(2.5, 10, 2, 10) }, toonA(toonLightOf(plastic, 0.4), 0xc0))
	})
	capp := func(b *tpath) { b.RRect(3, 5.5, 6, 3.5, 1) }
	t.Part(capp, orange, nil)
	grip := func(b *tpath) { b.Poly(14.5, 19.5, 21.5, 19.5, 20.2, 32.5, 15, 32.5) }
	t.Part(grip, plastic, func() { t.Shade(grip, -2, 0, toonShadeOf(plastic, 0.6)) })
	t.Line(func(b *tpath) { b.M(21.5, 22).L(24, 25.5) }, 1, plastic, color.NRGBA{})
	tb := func(b *tpath) { b.RRect(26, 9, 41, 8, 2) }
	t.Part(tb, tube, func() {
		t.Shade(tb, 0, -2.4, toonShadeOf(tube, 0.65))
		t.Fill(func(b *tpath) { b.Rect(28, 10.3, 37, 1.4) }, toonA(toonLightOf(tube, 0.6), 0xd0))
	})
	ring := func(b *tpath) { b.RRect(27, 7.5, 4, 11, 1) }
	t.Part(ring, orange, nil)
	nozzle := func(b *tpath) { b.Poly(64, 8, 76.5, 5.5, 76.5, 20.5, 64, 18) }
	t.Part(nozzle, orange, func() { t.Shade(nozzle, 0, -3, toonShadeOf(orange, 0.7)) })
	house := func(b *tpath) { b.Circle(19, 13, 11.3) }
	t.Part(house, orange, func() {
		t.Shade(house, -3, -3, toonShadeOf(orange, 0.68))
		t.Fill(func(b *tpath) { b.Ellipse(14, 7.5, 4, 2.2) }, toonA(toonLightOf(orange, 0.6), 0xd0))
	})
	t.Ink(func(b *tpath) { b.Circle(19, 13, 6.6) }, 1)
	hub := func(b *tpath) { b.Circle(19, 13, 2.8) }
	t.Part(hub, plastic, nil)
}

func drawToonHarpoonBolt(t *toon) {
	metal := color.NRGBA{R: 0x9a, G: 0xa0, B: 0xa6, A: 0xff}
	t.Line(func(b *tpath) { b.M(4, 7).L(31, 7) }, 1.8, color.NRGBA{R: 0x60, G: 0x65, B: 0x6a, A: 0xff}, color.NRGBA{})
	for _, sgn := range []float64{-1, 1} {
		t.Line(func(b *tpath) { b.M(30, 7).L(26, 7+sgn*4.5) }, 1.1, metal, color.NRGBA{})
	}
	head := func(b *tpath) { b.Poly(31, 2.5, 43, 7, 31, 11.5, 33.5, 7) }
	t.Part(head, metal, func() { t.Shade(head, 0, -1.5, toonShadeOf(metal, 0.65)) })
	eye := func(b *tpath) { b.Circle(3.5, 7, 2.2) }
	t.Part(eye, color.NRGBA{R: 0x9a, G: 0x74, B: 0x40, A: 0xff}, nil)
}

// drawToonPistol draws a pistol pointing along ang (radians) around its
// grip (cx, cy), sc times its base size; side -1 mirrors it.
func drawToonPistol(t *toon, cx, cy, ang, side, sc float64) {
	steel := color.NRGBA{R: 0x4a, G: 0x50, B: 0x58, A: 0xff}
	grip := color.NRGBA{R: 0x8a, G: 0x56, B: 0x2c, A: 0xff}
	m := func(x float64) float64 { return cx + side*x*sc }
	v := func(y float64) float64 { return cy + y*sc }
	gp := func(b *tpath) {
		b.Rotate(cx, cy, ang).Poly(m(-12), v(-2), m(1), v(-2), m(-2), v(22), m(-15), v(22))
	}
	t.Part(gp, grip, func() {
		t.Shade(gp, 2*side*sc, -2*sc, toonShadeOf(grip, 0.65))
		for i := 0; i < 3; i++ {
			y := v(6 + float64(i)*5)
			t.Stroke(func(b *tpath) { b.Rotate(cx, cy, ang).M(m(-11), y).L(m(-3), y) }, 1.2*sc, toonShadeOf(grip, 0.55))
		}
	})
	guard := func(b *tpath) { b.Rotate(cx, cy, ang).M(m(1), v(0)).Q(m(4), v(10), m(10), v(1)) }
	t.Line(guard, 2.4*sc, steel, color.NRGBA{})
	frame := func(b *tpath) { b.Rotate(cx, cy, ang).Poly(m(-14), v(-6), m(34), v(-6), m(34), v(1), m(-14), v(1)) }
	t.Part(frame, toonShadeOf(steel, 0.8), nil)
	slide := func(b *tpath) { b.Rotate(cx, cy, ang).RRect(minF(m(-16), m(38)), v(-17), 54*sc, 12*sc, 2.5*sc) }
	t.Part(slide, steel, func() {
		t.Shade(slide, 0, -4*sc, toonShadeOf(steel, 0.6))
		t.Fill(func(b *tpath) { b.Rotate(cx, cy, ang).Rect(minF(m(-12), m(34)), v(-15), 46*sc, 2.4*sc) }, toonA(toonLightOf(steel, 0.55), 0xd0))
		for i := 0; i < 4; i++ {
			x := m(-12 + float64(i)*3)
			t.Stroke(func(b *tpath) { b.Rotate(cx, cy, ang).M(x, v(-12)).L(x, v(-6)) }, 1*sc, toonShadeOf(steel, 0.5))
		}
	})
}

func minF(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

func drawAkimboIcon(t *toon) {
	drawToonPistol(t, 26, 76, -0.8, 1, 1.4)
	drawToonPistol(t, 74, 76, 0.8, -1, 1.4)
}

func drawHourglassIcon(t *toon) {
	wood := color.NRGBA{R: 0xa8, G: 0x6a, B: 0x34, A: 0xff}
	glass := color.NRGBA{R: 0xd4, G: 0xee, B: 0xf8, A: 0xff}
	sand := color.NRGBA{R: 0xf2, G: 0xc4, B: 0x42, A: 0xff}
	for _, x := range []float64{12, 54} {
		post := func(b *tpath) { b.RRect(x, 10, 5, 80, 2.5) }
		t.Part(post, wood, func() { t.Shade(post, -2, 0, toonShadeOf(wood, 0.65)) })
	}
	bulbs := func(b *tpath) {
		b.M(16, 14).L(54, 14).C(54, 34, 40, 42, 37, 50).C(40, 58, 54, 66, 54, 86).L(16, 86).C(16, 66, 30, 58, 33, 50).C(30, 42, 16, 34, 16, 14).Z()
	}
	t.Part(bulbs, toonA(glass, 0xf0), func() {
		t.Fill(func(b *tpath) { b.M(22, 26).L(48, 26).C(46, 36, 38, 42, 35, 48).C(32, 42, 24, 36, 22, 26).Z() }, sand)
		t.Fill(func(b *tpath) {
			b.M(35, 50).L(35, 86).L(18, 86).C(20, 76, 28, 72, 35, 70).C(42, 72, 50, 76, 52, 86).L(35, 86).Z()
		}, sand)
		t.Stroke(func(b *tpath) { b.M(35, 50).L(35, 78) }, 1.6, sand)
		t.Shade(bulbs, -6, 0, toonA(toonShadeOf(glass, 0.75), 0xa0))
		t.Fill(func(b *tpath) { b.RRect(21, 18, 4, 18, 2) }, toonA(white, 0xd0))
		t.Fill(func(b *tpath) { b.RRect(21, 64, 4, 16, 2) }, toonA(white, 0xb0))
	})
	for _, y := range []float64{4, 86} {
		plate := func(b *tpath) { b.RRect(4, y, 62, 10, 3) }
		t.Part(plate, wood, func() {
			t.Shade(plate, 0, -3, toonShadeOf(wood, 0.65))
			t.Fill(func(b *tpath) { b.Rect(8, y+2, 50, 2) }, toonA(toonLightOf(wood, 0.5), 0xc0))
		})
	}
}

// powerupToon returns the art of an added powerup kind.
func powerupToon(kind int) (string, *toonArt) {
	switch kind {
	case powerupAkimbo:
		return "pu.akimbo", akimboArt
	case powerupBallisticShield:
		return gearIconID(abilityBallisticShield), gearIconArts[abilityBallisticShield]
	case powerupSlowMo:
		return "pu.slowmo", hourglassArt
	}
	return "", nil
}

// drawPowerupToonFit draws an added powerup's art into r (menus).
func drawPowerupToonFit(dst *ebiten.Image, kind int, r Rect) bool {
	id, art := powerupToon(kind)
	if art == nil {
		return false
	}
	drawToonFit(dst, id, art, r, 1)
	return true
}

// toonCanvasRaster renders art at k into an image of exactly the design box
// (W*k x H*k, the art must keep its outline inside the box) with its local
// origin at design point (ax, ay). The weapon grip tables are fractions of
// that canvas.
func toonCanvasRaster(id string, art *toonArt, k, ax, ay float64) *SourceRaster {
	ti := renderToon(id, art, k)
	if ti == nil {
		return nil
	}
	w, h := int(math.Round(art.W*ti.K)), int(math.Round(art.H*ti.K))
	img := ebiten.NewImage(w, h)
	op := &ebiten.DrawImageOptions{}
	op.GeoM.Translate(-ti.OX, -ti.OY)
	img.DrawImage(ti.Img, op)
	return &SourceRaster{Image: img, Bounds: Rect{X: -ax * ti.K, Y: -ay * ti.K, W: float64(w), H: float64(h)}}
}
