package game

import (
	"image/color"
	"math"

	"github.com/hajimehoshi/ebiten/v2"
)

// Toon icons of the movement / utility abilities (design 100 x 100), in the
// same outlined, shaded style as the gear icons.

var abilityIconArts = map[int]*toonArt{
	abilityNone:       {W: 100, H: 100, Outline: 4, Draw: drawNoneIcon},
	abilityDash:       {W: 100, H: 100, Outline: 4, Draw: drawDashIcon},
	abilityAnchor:     {W: 100, H: 100, Outline: 4, Draw: drawAnchorIcon},
	abilityTripleJump: {W: 100, H: 100, Outline: 4, Draw: drawTripleJumpIcon},
	abilityHeavy:      {W: 100, H: 100, Outline: 4, Draw: drawHeavyIcon},
	abilityLight:      {W: 100, H: 100, Outline: 4, Draw: drawLightIcon},
	abilityShield:     {W: 100, H: 100, Outline: 4, Draw: drawShieldBubbleIcon},
	abilityGrenadier:  {W: 100, H: 100, Outline: 4, Draw: drawGrenadierIcon},
	abilityScavenger:  {W: 100, H: 100, Outline: 4, Draw: drawScavengerIcon},
	abilityRandom:     {W: 100, H: 100, Outline: 4, Draw: drawRandomIcon},
}

func abilityIconID(n int) string { return "ability." + string(rune('A'+n)) }

// drawAbilityToon fits the ability icon into r; false when n has none.
func drawAbilityToon(dst *ebiten.Image, n int, r Rect, alpha float64) bool {
	art := abilityIconArts[n]
	if art == nil {
		return false
	}
	drawToonFit(dst, abilityIconID(n), art, r, alpha)
	return true
}

// part fills a shape with base colour, a lower-right shade and an upper-left
// highlight blob (the common case).
func (t *toon) shadedPart(s Shape, base color.NRGBA, dx, dy float64, hl Shape) {
	t.Part(s, base, func() {
		t.Shade(s, dx, dy, toonShadeOf(base, 0.66))
		if hl != nil {
			t.Fill(hl, toonA(toonLightOf(base, 0.55), 0xc8))
		}
	})
}

func drawNoneIcon(t *toon) {
	grey := color.NRGBA{R: 0x9a, G: 0x9e, B: 0xa4, A: 0xff}
	t.Line(func(b *tpath) { b.Circle(50, 50, 36) }, 11, grey, toonA(toonLightOf(grey, 0.5), 0xa0))
	t.Line(func(b *tpath) { b.M(26, 74).L(74, 26) }, 11, grey, toonA(toonLightOf(grey, 0.5), 0xa0))
}

func drawDashIcon(t *toon) {
	blue := color.NRGBA{R: 0x33, G: 0xc4, B: 0xff, A: 0xff}
	for i, y := range []float64{30, 50, 70} {
		x0 := 4 + float64(i%2)*10
		t.Line(func(b *tpath) { b.M(x0, y).L(x0+30, y) }, 7, toonLightOf(blue, 0.3), color.NRGBA{})
	}
	arrow := func(b *tpath) { b.Poly(40, 30, 62, 30, 62, 14, 96, 50, 62, 86, 62, 70, 40, 70) }
	t.shadedPart(arrow, blue, -6, -6, func(b *tpath) { b.Poly(44, 34, 66, 34, 66, 24, 72, 30, 64, 38, 44, 38) })
}

func drawAnchorIcon(t *toon) {
	steel := color.NRGBA{R: 0x8a, G: 0x9b, B: 0xb0, A: 0xff}
	shine := toonA(toonLightOf(steel, 0.6), 0xc0)
	// Arms first so the shank sits in front.
	t.Line(func(b *tpath) { b.M(16, 56).Q(18, 88, 50, 90).Q(82, 88, 84, 56) }, 9, steel, shine)
	for _, side := range []float64{-1, 1} {
		x := 50 + side*34
		fluke := func(b *tpath) { b.Poly(x-side*1, 44, x+side*9, 62, x-side*9, 60) }
		t.shadedPart(fluke, steel, -2, -2, nil)
	}
	shank := func(b *tpath) { b.RRect(44, 22, 12, 68, 4) }
	t.shadedPart(shank, steel, -4, 0, func(b *tpath) { b.RRect(46, 26, 3, 56, 1.5) })
	stock := func(b *tpath) { b.RRect(26, 30, 48, 11, 5) }
	t.shadedPart(stock, steel, 0, -4, func(b *tpath) { b.RRect(30, 32, 30, 3, 1.5) })
	t.Line(func(b *tpath) { b.Circle(50, 14, 9) }, 6, steel, shine)
}

func drawTripleJumpIcon(t *toon) {
	pink := color.NRGBA{R: 0xff, G: 0x55, B: 0xaa, A: 0xff}
	for i := 2; i >= 0; i-- {
		y := 70 - float64(i)*24
		w := 34 - float64(i)*4
		chev := func(b *tpath) { b.Poly(50-w, y+14, 50, y-6, 50+w, y+14, 50+w, y+28, 50, y+8, 50-w, y+28) }
		t.shadedPart(chev, toonShadeOf(pink, 1-0.08*float64(i)), 0, -5, nil)
	}
}

func drawHeavyIcon(t *toon) {
	iron := color.NRGBA{R: 0x55, G: 0x59, B: 0x60, A: 0xff}
	t.Line(func(b *tpath) { b.M(30, 44).Q(28, 10, 50, 10).Q(72, 10, 70, 44) }, 10, iron, toonA(toonLightOf(iron, 0.5), 0xb0))
	bell := func(b *tpath) {
		b.M(50, 30).C(78, 30, 92, 50, 90, 70).C(88, 88, 74, 94, 50, 94).C(26, 94, 12, 88, 10, 70).C(8, 50, 22, 30, 50, 30).Z()
	}
	t.shadedPart(bell, iron, -12, -8, func(b *tpath) { b.Ellipse(30, 50, 8, 11) })
	plate := func(b *tpath) { b.RRect(34, 58, 32, 18, 4) }
	t.Part(plate, color.NRGBA{R: 0xe8, G: 0xc0, B: 0x3a, A: 0xff}, nil)
	t.Ink(func(b *tpath) { b.M(42, 62).L(42, 72).M(42, 67).L(48, 62).M(44, 66).L(48, 72) }, 2.4)
	t.Ink(func(b *tpath) { b.M(60, 63).Q(52, 60, 53, 67).Q(54, 73, 60, 71).L(60, 67).L(57, 67) }, 2.4)
}

func drawLightIcon(t *toon) {
	green := color.NRGBA{R: 0xc0, G: 0xf2, B: 0x7a, A: 0xff}
	vane := func(b *tpath) {
		b.M(18, 86).C(14, 54, 40, 18, 86, 10).C(84, 40, 62, 74, 24, 84).Z()
	}
	t.Part(vane, green, func() {
		t.Shade(vane, -6, -6, toonShadeOf(green, 0.72))
		for i := 0; i < 6; i++ {
			f := float64(i) / 6
			x, y := 26+f*52, 80-f*62
			t.Stroke(func(b *tpath) { b.M(x, y).L(x-10+f*4, y-14+f*4) }, 2, toonShadeOf(green, 0.6))
			t.Stroke(func(b *tpath) { b.M(x, y).L(x+12, y+4) }, 2, toonShadeOf(green, 0.6))
		}
	})
	t.Line(func(b *tpath) { b.M(10, 92).Q(40, 60, 82, 14) }, 3.4, color.NRGBA{R: 0xf4, G: 0xf4, B: 0xe8, A: 0xff}, color.NRGBA{})
}

func drawShieldBubbleIcon(t *toon) {
	blue := color.NRGBA{R: 0x7c, G: 0xd6, B: 0xff, A: 0xff}
	bubble := func(b *tpath) { b.Circle(50, 50, 42) }
	t.Part(bubble, blue, func() {
		t.Fill(func(b *tpath) { b.Circle(50, 50, 34) }, toonLightOf(blue, 0.35))
		t.Shade(bubble, -10, -10, toonShadeOf(blue, 0.78))
		t.Fill(func(b *tpath) { b.Ellipse(34, 32, 12, 8) }, toonA(white, 0xe8))
		t.Fill(func(b *tpath) { b.Circle(52, 24, 4) }, toonA(white, 0xc0))
	})
}

func drawScavengerIcon(t *toon) {
	wood := color.NRGBA{R: 0xb0, G: 0x7a, B: 0x3c, A: 0xff}
	crate := func(b *tpath) { b.RRect(6, 34, 60, 58, 4) }
	t.Part(crate, wood, func() {
		t.Shade(crate, -10, -6, toonShadeOf(wood, 0.66))
		for _, y := range []float64{53, 72} {
			t.Ink(func(b *tpath) { b.M(6, y).L(66, y) }, 2)
		}
		t.Ink(func(b *tpath) { b.M(12, 40).L(60, 86) }, 2)
		t.Fill(func(b *tpath) { b.RRect(10, 38, 50, 3, 1.5) }, toonA(toonLightOf(wood, 0.5), 0xb0))
	})
	gold := color.NRGBA{R: 0xff, G: 0xcc, B: 0x33, A: 0xff}
	t.Line(func(b *tpath) { b.M(78, 58).L(94, 80) }, 9, color.NRGBA{R: 0x5a, G: 0x3a, B: 0x22, A: 0xff}, color.NRGBA{})
	t.Line(func(b *tpath) { b.Circle(64, 38, 20) }, 8, gold, toonA(toonLightOf(gold, 0.6), 0xc0))
	glass := func(b *tpath) { b.Circle(64, 38, 16) }
	t.Part(glass, toonA(color.NRGBA{R: 0xd8, G: 0xf0, B: 0xff, A: 0xff}, 0xb8), func() {
		t.Fill(func(b *tpath) { b.Ellipse(58, 31, 6, 4) }, toonA(white, 0xe0))
	})
}

func drawRandomIcon(t *toon) {
	purple := color.NRGBA{R: 0xc8, G: 0x8c, B: 0xff, A: 0xff}
	bubble := func(b *tpath) { b.Circle(50, 50, 42) }
	t.shadedPart(bubble, purple, -10, -10, func(b *tpath) { b.Ellipse(32, 28, 11, 7) })
	q := func(b *tpath) { b.M(36, 38).Q(36, 22, 51, 22).Q(66, 22, 66, 36).Q(66, 46, 54, 50).Q(50, 52, 50, 60) }
	t.Line(q, 9, white, color.NRGBA{})
	dot := func(b *tpath) { b.Circle(50, 76, 6.5) }
	t.Part(dot, white, nil)
}

// drawGrenadierIcon: two of the original Mk 2 grenade sprites and a plus,
// drawn by drawAbilityArt / drawAbilityIcon (the sprite is not vector).
func drawGrenadierIcon(t *toon) {
	orange := color.NRGBA{R: 0xff, G: 0x77, B: 0x22, A: 0xff}
	plus := func(b *tpath) {
		b.Poly(78, 4, 88, 4, 88, 14, 98, 14, 98, 24, 88, 24, 88, 34, 78, 34, 78, 24, 68, 24, 68, 14, 78, 14)
	}
	t.shadedPart(plus, orange, -3, -3, nil)
}

func drawGrenadierSprites(dst *ebiten.Image, r Rect, alpha float64) {
	if alpha < 1 {
		return
	}
	s := math.Min(r.W, r.H)
	x0, y0 := r.X+(r.W-s)/2, r.Y+(r.H-s)/2
	var g *Game
	g.drawThrowableArt(dst, ThrowableMk2, Rect{X: x0 + s*0.02, Y: y0 + s*0.22, W: s * 0.44, H: s * 0.76})
	g.drawThrowableArt(dst, ThrowableMk2, Rect{X: x0 + s*0.38, Y: y0 + s*0.26, W: s * 0.44, H: s * 0.72})
}
