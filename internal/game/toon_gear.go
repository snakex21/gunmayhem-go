package game

import (
	"image/color"
	"math"

	"github.com/hajimehoshi/ebiten/v2"
)

// Toon art of the perk gear: menu icons (3/4 front views that fill a tile)
// and the models worn in game. Worn models are drawn in the coordinate space
// of the source head (head centre = origin, facing right, player-local units
// before the 0.8 player scale) or torso, through the same transform chain as
// those rasters, so they follow every head bob, jump/fall pose and facing.

var (
	gearRubber     = color.NRGBA{R: 0x2e, G: 0x30, B: 0x2c, A: 0xff}
	gearStrap      = color.NRGBA{R: 0x44, G: 0x47, B: 0x38, A: 0xff}
	gearLensDark   = color.NRGBA{R: 0x1d, G: 0x22, B: 0x30, A: 0xff}
	gearLensSheen  = color.NRGBA{R: 0x8c, G: 0xa8, B: 0xe8, A: 0xff}
	gearGlass      = color.NRGBA{R: 0xa4, G: 0xc8, B: 0xd2, A: 0xff}
	gearMaskRubber = color.NRGBA{R: 0x3b, G: 0x41, B: 0x34, A: 0xff}
	gearFilter     = color.NRGBA{R: 0x6a, G: 0x74, B: 0x42, A: 0xff}
	gearNVG        = color.NRGBA{R: 0x3c, G: 0x41, B: 0x3d, A: 0xff}
	gearGreenGlow  = color.NRGBA{R: 0x4c, G: 0xff, B: 0x6e, A: 0xff}
	gearVest       = color.NRGBA{R: 0x9a, G: 0x84, B: 0x58, A: 0xff}
	gearVestDark   = color.NRGBA{R: 0x6e, G: 0x5c, B: 0x3a, A: 0xff}
	gearShield     = color.NRGBA{R: 0x3f, G: 0x47, B: 0x52, A: 0xff}
	gearShieldGlas = color.NRGBA{R: 0x5d, G: 0x8c, B: 0xb4, A: 0xff}
	white          = color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
)

// ---------------------------------------------------------------------------
// Shared pieces

// gogglesLens draws one dark reflective lens.
func gogglesLens(t *toon, s Shape, w, h float64, lens color.NRGBA, x, y float64) {
	t.Part(s, lens, func() {
		t.Shade(s, w*0.18, h*0.22, toonLightOf(lens, 0.12))
		// Diagonal reflection streaks.
		t.Fill(func(b *tpath) {
			b.Poly(x-w*0.1, y-h*0.6, x+w*0.15, y-h*0.6, x-w*0.35, y+h*0.6, x-w*0.6, y+h*0.6)
		}, toonA(gearLensSheen, 0x70))
		t.Fill(func(b *tpath) {
			b.Poly(x+w*0.28, y-h*0.6, x+w*0.38, y-h*0.6, x-w*0.05, y+h*0.6, x-w*0.15, y+h*0.6)
		}, toonA(gearLensSheen, 0x50))
		t.Fill(func(b *tpath) { b.Ellipse(x-w*0.22, y-h*0.22, w*0.1, h*0.1) }, toonA(white, 0xd0))
	})
}

// glowLens draws a green night-vision lens: dark rim, glowing glass.
func glowLens(t *toon, x, y, r float64) {
	rim := func(b *tpath) { b.Circle(x, y, r) }
	t.Part(rim, gearNVG, func() {
		t.Shade(rim, -r*0.25, -r*0.25, toonShadeOf(gearNVG, 0.6))
	})
	glass := func(b *tpath) { b.Circle(x, y, r*0.66) }
	t.Part(glass, toonShadeOf(gearGreenGlow, 0.45), func() {
		t.Fill(func(b *tpath) { b.Circle(x+r*0.06, y+r*0.06, r*0.5) }, toonShadeOf(gearGreenGlow, 0.75))
		t.Fill(func(b *tpath) { b.Circle(x+r*0.1, y+r*0.1, r*0.3) }, gearGreenGlow)
		t.Fill(func(b *tpath) { b.Circle(x+r*0.12, y+r*0.12, r*0.13) }, color.NRGBA{R: 0xe0, G: 0xff, B: 0xe4, A: 0xff})
		t.Fill(func(b *tpath) { b.Ellipse(x-r*0.28, y-r*0.3, r*0.16, r*0.12) }, toonA(white, 0xe0))
	})
}

// maskLens draws a gas mask eye piece: metal rim, glass with a glint.
func maskLens(t *toon, x, y, r float64) {
	rim := func(b *tpath) { b.Circle(x, y, r) }
	t.Part(rim, toonMetalDark, func() {
		t.Shade(rim, -r*0.3, -r*0.3, toonShadeOf(toonMetalDark, 0.6))
		t.Fill(func(b *tpath) { b.Ellipse(x-r*0.45, y-r*0.5, r*0.25, r*0.2) }, toonA(toonMetalLight, 0xb0))
	})
	glass := func(b *tpath) { b.Circle(x, y, r*0.72) }
	t.Part(glass, gearGlass, func() {
		t.Shade(glass, -r*0.28, -r*0.28, toonShadeOf(gearGlass, 0.72))
		t.Fill(func(b *tpath) { b.Ellipse(x-r*0.25, y-r*0.25, r*0.22, r*0.16) }, toonA(white, 0xe8))
	})
}

// ---------------------------------------------------------------------------
// Menu icons

var gearIconArts = map[int]*toonArt{
	abilityFlashGoggles:    {W: 110, H: 66, Outline: 3.4, Draw: func(t *toon) { drawGogglesIcon(t, false) }},
	abilityThermalGoggles:  {W: 110, H: 92, Outline: 3.4, Draw: func(t *toon) { drawGogglesIcon(t, true) }},
	abilityGasMask:         {W: 100, H: 108, Outline: 3.4, Draw: drawGasMaskIcon},
	abilityKevlar:          {W: 100, H: 108, Outline: 3.4, Draw: drawKevlarIcon},
	abilityBallisticShield: {W: 78, H: 108, Outline: 3.4, Draw: drawShieldIcon},
}

func gearStrapBand(t *toon, y0, y1 float64, w float64) {
	band := func(b *tpath) {
		b.M(1, y0+5).Q(w/2, y0-3, w-1, y0+5).L(w-1, y1+5).Q(w/2, y1-3, 1, y1+5).Z()
	}
	t.Part(band, gearStrap, func() {
		t.Shade(band, 0, -4, toonShadeOf(gearStrap, 0.7))
		for _, x := range []float64{6, w - 6} {
			t.Stroke(func(b *tpath) { b.M(x, y0).L(x, y1+8) }, 1.2, toonA(toonLightOf(gearStrap, 0.4), 0xc0))
		}
		t.Stroke(func(b *tpath) { b.M(1, y0+8).Q(w/2, y0, w-1, y0+8) }, 1.2, toonA(toonLightOf(gearStrap, 0.35), 0xa0))
	})
}

func drawGogglesIcon(t *toon, thermal bool) {
	if thermal {
		// Head strap, NVG bridge and mount, two glowing tubes.
		gearStrapBand(t, 52, 66, 110)
		mount := func(b *tpath) { b.RRect(43, 3, 24, 22, 4) }
		t.Part(mount, toonMetal, func() {
			t.Shade(mount, -6, 0, toonMetalDark)
			t.Fill(func(b *tpath) { b.Rect(46, 6, 4, 16) }, toonA(toonMetalLight, 0xc0))
		})
		knob := func(b *tpath) { b.Circle(55, 13, 4.5) }
		t.Part(knob, toonMetalDark, nil)
		bridge := func(b *tpath) { b.RRect(24, 20, 62, 28, 9) }
		t.Part(bridge, gearNVG, func() {
			t.Shade(bridge, -10, -4, toonShadeOf(gearNVG, 0.62))
			t.Fill(func(b *tpath) { b.RRect(30, 24, 40, 4, 2) }, toonA(toonLightOf(gearNVG, 0.35), 0xc0))
		})
		led := func(b *tpath) { b.Circle(55, 38, 3) }
		t.Part(led, color.NRGBA{R: 0xff, G: 0x7a, B: 0x22, A: 0xff}, func() {
			t.Fill(func(b *tpath) { b.Circle(54, 37, 1.2) }, white)
		})
		for _, x := range []float64{27, 83} {
			tube := func(b *tpath) { b.Circle(x, 60, 24) }
			t.Part(tube, gearNVG, func() {
				t.Shade(tube, -6, -6, toonShadeOf(gearNVG, 0.6))
				t.Fill(func(b *tpath) { b.Ellipse(x-12, 48, 6, 4) }, toonA(toonLightOf(gearNVG, 0.4), 0xb0))
			})
			// Knurled focus ring.
			t.Ink(func(b *tpath) { b.Circle(x, 60, 19.5) }, 1.4)
			glowLens(t, x, 60, 15.5)
		}
		return
	}
	gearStrapBand(t, 20, 36, 110)
	frame := func(b *tpath) {
		b.M(18, 6).C(40, 2, 70, 2, 92, 6).C(104, 8, 108, 20, 106, 36).C(104, 52, 96, 60, 80, 60).
			C(70, 60, 64, 52, 55, 48).C(46, 52, 40, 60, 30, 60).C(14, 60, 6, 52, 4, 36).C(2, 20, 6, 8, 18, 6).Z()
	}
	t.Part(frame, gearRubber, func() {
		t.Shade(frame, -8, -6, toonShadeOf(gearRubber, 0.6))
		t.Fill(func(b *tpath) { b.M(20, 10).C(40, 6, 70, 6, 90, 10).L(90, 13).C(70, 9, 40, 9, 20, 13).Z() }, toonA(toonLightOf(gearRubber, 0.4), 0xc0))
	})
	// Top vents.
	for _, x := range []float64{36, 50, 60, 74} {
		t.Ink(func(b *tpath) { b.M(x, 8.5).L(x+5, 8.5) }, 1.8)
	}
	for _, side := range []float64{-1, 1} {
		cx := 55 + side*25
		lens := func(b *tpath) {
			if side < 0 {
				b.M(14, 18).C(26, 14, 44, 14, 50, 20).C(52, 30, 52, 38, 48, 42).C(42, 46, 36, 52, 30, 52).C(18, 52, 12, 44, 12, 32).C(12, 24, 12, 20, 14, 18).Z()
			} else {
				b.M(96, 18).C(84, 14, 66, 14, 60, 20).C(58, 30, 58, 38, 62, 42).C(68, 46, 74, 52, 80, 52).C(92, 52, 98, 44, 98, 32).C(98, 24, 98, 20, 96, 18).Z()
			}
		}
		gogglesLens(t, lens, 38, 36, gearLensDark, cx, 34)
	}
}

func drawGasMaskIcon(t *toon) {
	// Head straps behind the face piece.
	for _, s := range []Shape{
		func(b *tpath) { b.M(22, 26).L(6, 6) },
		func(b *tpath) { b.M(78, 26).L(94, 6) },
		func(b *tpath) { b.M(10, 58).L(1, 54) },
		func(b *tpath) { b.M(90, 58).L(99, 54) },
	} {
		t.Line(s, 6, gearStrap, color.NRGBA{})
	}
	face := func(b *tpath) {
		b.M(50, 8).C(78, 8, 92, 24, 92, 46).C(92, 68, 78, 88, 50, 94).C(22, 88, 8, 68, 8, 46).C(8, 24, 22, 8, 50, 8).Z()
	}
	t.Part(face, gearMaskRubber, func() {
		t.Shade(face, -10, -6, toonShadeOf(gearMaskRubber, 0.6))
		t.Fill(func(b *tpath) { b.Ellipse(26, 26, 8, 12) }, toonA(toonLightOf(gearMaskRubber, 0.35), 0xb0))
		// Moulded cheek seams.
		t.Ink(func(b *tpath) { b.M(20, 64).Q(32, 76, 36, 86) }, 1.6)
		t.Ink(func(b *tpath) { b.M(80, 64).Q(68, 76, 64, 86) }, 1.6)
	})
	maskLens(t, 31, 42, 15)
	maskLens(t, 69, 42, 15)
	// Speech diaphragm / filter canister at the chin.
	can := func(b *tpath) { b.Circle(50, 86, 19) }
	t.Part(can, gearFilter, func() {
		t.Shade(can, -6, -6, toonShadeOf(gearFilter, 0.62))
		t.Fill(func(b *tpath) { b.Ellipse(42, 77, 6, 4) }, toonA(toonLightOf(gearFilter, 0.45), 0xc0))
	})
	t.Ink(func(b *tpath) { b.Circle(50, 86, 13.5) }, 1.6)
	grill := func(b *tpath) { b.Circle(50, 86, 9) }
	t.Part(grill, toonShadeOf(gearFilter, 0.55), func() {
		for _, d := range [][2]float64{{-4, -4}, {4, -4}, {0, 0}, {-4, 4}, {4, 4}, {0, -7}, {0, 7}, {-7, 0}, {7, 0}} {
			t.Fill(func(b *tpath) { b.Circle(50+d[0], 86+d[1], 1.6) }, toonInk)
		}
	})
}

func drawKevlarIcon(t *toon) {
	// Shoulder straps.
	for _, x := range []float64{20, 64} {
		st := func(b *tpath) { b.RRect(x, 2, 16, 34, 4) }
		t.Part(st, gearVestDark, func() {
			t.Shade(st, -4, 0, toonShadeOf(gearVestDark, 0.7))
			t.Stroke(func(b *tpath) { b.M(x+3, 6).L(x+3, 32) }, 1, toonA(toonLightOf(gearVestDark, 0.4), 0xc0))
		})
	}
	vest := func(b *tpath) {
		b.M(10, 26).L(34, 26).Q(50, 44, 66, 26).L(90, 26).Q(95, 28, 95, 36).L(93, 96).Q(50, 106, 7, 96).L(5, 36).Q(5, 28, 10, 26).Z()
	}
	t.Part(vest, gearVest, func() {
		t.Shade(vest, -12, -2, toonShadeOf(gearVest, 0.68))
		t.Fill(func(b *tpath) { b.RRect(10, 34, 6, 56, 3) }, toonA(toonLightOf(gearVest, 0.4), 0xb0))
		// MOLLE webbing rows.
		for _, y := range []float64{46, 54} {
			t.Fill(func(b *tpath) { b.Rect(5, y, 90, 3.4) }, toonA(gearVestDark, 0xe0))
			for x := 12.0; x < 92; x += 10 {
				t.Ink(func(b *tpath) { b.M(x, y-0.2).L(x, y+3.6) }, 1.1)
			}
		}
	})
	// Name / patch panel.
	patch := func(b *tpath) { b.RRect(56, 32, 22, 11, 2) }
	t.Part(patch, gearVestDark, func() {
		t.Fill(func(b *tpath) { b.Rect(59, 35, 16, 2) }, toonA(toonLightOf(gearVestDark, 0.5), 0xd0))
		t.Fill(func(b *tpath) { b.Rect(59, 39, 10, 2) }, toonA(toonLightOf(gearVestDark, 0.5), 0xd0))
	})
	// Three magazine pouches with flaps.
	for i := 0; i < 3; i++ {
		x := 14 + float64(i)*25
		pouch := func(b *tpath) { b.RRect(x, 62, 22, 32, 3) }
		t.Part(pouch, gearVest, func() {
			t.Shade(pouch, -5, 0, toonShadeOf(gearVest, 0.7))
		})
		flap := func(b *tpath) { b.M(x-1, 61).L(x+23, 61).L(x+23, 70).Q(x+11, 75, x-1, 70).Z() }
		t.Part(flap, gearVestDark, func() {
			t.Fill(func(b *tpath) { b.Rect(x+2, 63, 18, 2) }, toonA(toonLightOf(gearVestDark, 0.45), 0xc0))
		})
		snap := func(b *tpath) { b.Circle(x+11, 69, 2.4) }
		t.Part(snap, toonMetal, nil)
	}
}

// ballisticShieldShape is the plate outline (design 78 x 108).
func ballisticShieldShape(b *tpath) {
	b.M(14, 2).L(64, 2).Q(76, 2, 76, 14).L(76, 92).Q(76, 98, 70, 101).L(44, 107).Q(39, 108, 34, 107).L(8, 101).Q(2, 98, 2, 92).L(2, 14).Q(2, 2, 14, 2).Z()
}

func drawShieldIcon(t *toon) {
	t.Part(ballisticShieldShape, gearShield, func() {
		t.Shade(ballisticShieldShape, -16, 0, toonShadeOf(gearShield, 0.62))
		t.Fill(func(b *tpath) { b.RRect(8, 10, 7, 84, 3.5) }, toonA(toonLightOf(gearShield, 0.4), 0xb0))
		// "POLICE"-style white band without lettering.
		t.Fill(func(b *tpath) { b.Rect(2, 54, 74, 9) }, color.NRGBA{R: 0xe8, G: 0xe8, B: 0xe0, A: 0xff})
		t.Shade(func(b *tpath) { b.Rect(2, 54, 74, 9) }, -16, 0, toonA(toonInk, 0x40))
		t.Ink(func(b *tpath) { b.M(2, 54).L(76, 54) }, 1.4)
		t.Ink(func(b *tpath) { b.M(2, 63).L(76, 63) }, 1.4)
	})
	view := func(b *tpath) { b.RRect(16, 14, 46, 18, 4) }
	t.Part(view, gearShieldGlas, func() {
		t.Shade(view, -8, -4, toonShadeOf(gearShieldGlas, 0.6))
		t.Fill(func(b *tpath) { b.Poly(22, 15, 30, 15, 24, 31, 16, 31) }, toonA(white, 0x90))
		t.Fill(func(b *tpath) { b.Poly(34, 15, 37, 15, 31, 31, 28, 31) }, toonA(white, 0x70))
	})
	for _, p := range [][2]float64{{10, 8}, {68, 8}, {10, 94}, {68, 94}, {10, 40}, {68, 40}} {
		r := func(b *tpath) { b.Circle(p[0], p[1], 2.6) }
		t.Part(r, toonMetal, func() { t.Fill(func(b *tpath) { b.Circle(p[0]-0.8, p[1]-0.8, 1) }, white) })
	}
}

// drawGearArt fits a gear icon into r; false when n has no gear icon.
func drawGearArt(dst *ebiten.Image, n int, r Rect, alpha float64) bool {
	art := gearIconArts[n]
	if art == nil {
		return false
	}
	drawToonFit(dst, gearIconID(n), art, r, alpha)
	return true
}

func gearIconID(n int) string { return "gear." + string(rune('A'+n)) }

// ---------------------------------------------------------------------------
// Worn models (head-local / torso-local units)

// headGearArt: box origin at head-local (-22, -22); 48 x 44 units.
const headGearOX, headGearOY = 22.0, 22.0

var headGearArts = map[int]*toonArt{
	abilityFlashGoggles:   {W: 48, H: 44, Outline: 1.7, Draw: func(t *toon) { drawWornGoggles(t, false) }},
	abilityThermalGoggles: {W: 48, H: 44, Outline: 1.7, Draw: func(t *toon) { drawWornGoggles(t, true) }},
	abilityGasMask:        {W: 48, H: 44, Outline: 1.7, Draw: drawWornGasMask},
}

// hp converts head-local coordinates into the worn art's box.
func hp(x, y float64) (float64, float64) { return x + headGearOX, y + headGearOY }

func headStrap(t *toon, y0 float64) {
	band := func(b *tpath) {
		x0, ya := hp(-19.5, y0)
		x1, yb := hp(-2, y0-1.5)
		_, yc := hp(0, y0+5.5)
		_, yd := hp(0, y0+7)
		b.M(x0, ya).Q(x0+8, ya-2.5, x1, yb).L(x1, yc).Q(x0+8, yd-1, x0+0.5, yd).Z()
	}
	t.Part(band, gearStrap, func() {
		t.Shade(band, 0, -1.6, toonShadeOf(gearStrap, 0.7))
	})
}

func drawWornGoggles(t *toon, thermal bool) {
	if thermal {
		// Crown strap up to the mount.
		t.Line(func(b *tpath) {
			x0, y0 := hp(-4, -19)
			x1, y1 := hp(6, -11)
			b.M(x0, y0).Q(x0+6, y0+1, x1, y1)
		}, 2.4, gearStrap, color.NRGBA{})
		headStrap(t, -5)
		mount := func(b *tpath) { x, y := hp(1, -13); b.RRect(x, y, 13, 7, 2) }
		t.Part(mount, gearNVG, func() {
			t.Shade(mount, -3, -1, toonShadeOf(gearNVG, 0.6))
		})
		led := func(b *tpath) { x, y := hp(8, -9.5); b.Circle(x, y, 1.3) }
		t.Part(led, color.NRGBA{R: 0xff, G: 0x7a, B: 0x22, A: 0xff}, nil)
		for _, ex := range []float64{0, 13.5} {
			x, y := hp(ex, -0.5)
			glowLens(t, x, y, 7.3)
		}
		return
	}
	headStrap(t, -5)
	frame := func(b *tpath) { x, y := hp(-6, -8.5); b.RRect(x, y, 28, 16, 6.5) }
	t.Part(frame, gearRubber, func() {
		t.Shade(frame, -3, -2, toonShadeOf(gearRubber, 0.6))
		x, y := hp(-3, -7.2)
		t.Fill(func(b *tpath) { b.RRect(x, y, 20, 1.6, 0.8) }, toonA(toonLightOf(gearRubber, 0.4), 0xc0))
	})
	for _, ex := range []float64{1, 14} {
		x, y := hp(ex, -0.3)
		lens := func(b *tpath) { b.Ellipse(x, y, 5.6, 5.4) }
		gogglesLens(t, lens, 11.2, 10.8, gearLensDark, x, y)
	}
}

func drawWornGasMask(t *toon) {
	for _, s := range []Shape{
		func(b *tpath) {
			x0, y0 := hp(-5, -9)
			x1, y1 := hp(-18.5, -9)
			b.M(x0, y0).Q((x0+x1)/2, y0-2.5, x1, y1)
		},
		func(b *tpath) { x0, y0 := hp(-5, 8); x1, y1 := hp(-17.5, 7); b.M(x0, y0).Q((x0+x1)/2, y0+1, x1, y1) },
	} {
		t.Line(s, 2.2, gearStrap, color.NRGBA{})
	}
	face := func(b *tpath) {
		x0, y0 := hp(-7, -11)
		b.M(x0, y0).Q(x0+18, y0-4, x0+27, y0+3).Q(x0+31, y0+14, x0+28, y0+23).Q(x0+21, y0+30, x0+9, y0+29).Q(x0-2, y0+26, x0-2, y0+13).Q(x0-2, y0+3, x0, y0).Z()
	}
	t.Part(face, gearMaskRubber, func() {
		t.Shade(face, -3.5, -2.5, toonShadeOf(gearMaskRubber, 0.6))
		x, y := hp(-4, -6)
		t.Fill(func(b *tpath) { b.Ellipse(x, y, 2, 4) }, toonA(toonLightOf(gearMaskRubber, 0.35), 0xb0))
	})
	for _, ex := range []float64{1.5, 13.5} {
		x, y := hp(ex, -1.5)
		maskLens(t, x, y, 5.4)
	}
	// Filter canister on the chin, angled forward and down.
	cx, cy := hp(19, 13)
	can := func(b *tpath) { b.Rotate(cx, cy, -0.55).RRect(cx-5, cy-6.5, 11, 13, 2.5) }
	t.Part(can, gearFilter, func() {
		t.Shade(can, -2.5, -1.5, toonShadeOf(gearFilter, 0.62))
		t.Stroke(func(b *tpath) { b.Rotate(cx, cy, -0.55).M(cx-1.5, cy-5.5).L(cx-1.5, cy+5.5) }, 0.8, toonInk)
		t.Stroke(func(b *tpath) { b.Rotate(cx, cy, -0.55).M(cx+2, cy-5.5).L(cx+2, cy+5.5) }, 0.8, toonInk)
	})
	cap := func(b *tpath) { b.Rotate(cx, cy, -0.55).RRect(cx+5, cy-7, 3, 14, 1.2) }
	t.Part(cap, toonShadeOf(gearFilter, 0.7), nil)
}

// Kevlar: torso-local box origin (-19, -22); 38 x 46 units.
const vestOX, vestOY = 19.0, 22.0

var vestArt = &toonArt{W: 38, H: 46, Outline: 1.7, Draw: drawWornVest}

func drawWornVest(t *toon) {
	vp := func(x, y float64) (float64, float64) { return x + vestOX, y + vestOY }
	vest := func(b *tpath) {
		x0, y0 := vp(-17, -13)
		b.M(x0, y0+3).Q(x0, y0, x0+4, y0).L(x0+30, y0).Q(x0+34, y0, x0+34, y0+3).L(x0+35, y0+32).Q(x0+17, y0+37, x0-1, y0+32).Z()
	}
	t.Part(vest, gearVest, func() {
		t.Shade(vest, -6, -1, toonShadeOf(gearVest, 0.68))
		x, y := vp(-14, -10)
		t.Fill(func(b *tpath) { b.RRect(x, y, 3, 22, 1.5) }, toonA(toonLightOf(gearVest, 0.4), 0xb0))
		for _, wy := range []float64{-4.5, -0.5} {
			x0, y0 := vp(-17, wy)
			t.Fill(func(b *tpath) { b.Rect(x0, y0, 35, 1.8) }, toonA(gearVestDark, 0xe0))
		}
	})
	px, py := vp(3, -10.5)
	patch := func(b *tpath) { b.RRect(px, py, 9, 4.5, 1) }
	t.Part(patch, gearVestDark, nil)
	for i := 0; i < 3; i++ {
		x, y := vp(-15+float64(i)*10.5, 5)
		pouch := func(b *tpath) { b.RRect(x, y, 9.5, 12, 1.5) }
		t.Part(pouch, gearVest, func() { t.Shade(pouch, -2.5, 0, toonShadeOf(gearVest, 0.7)) })
		flap := func(b *tpath) { b.M(x-0.5, y-0.5).L(x+10, y-0.5).L(x+10, y+4).Q(x+4.75, y+6, x-0.5, y+4).Z() }
		t.Part(flap, gearVestDark, nil)
	}
}

// Ballistic shield plates in player-local units.
var shieldFrontArt = &toonArt{W: 16, H: 74, Outline: 1.7, Draw: func(t *toon) { drawWornShield(t, true) }}
var shieldBackArt = &toonArt{W: 16, H: 68, Outline: 1.7, Draw: func(t *toon) { drawWornShield(t, false) }}

func drawWornShield(t *toon, front bool) {
	h := 72.0
	if !front {
		h = 66
	}
	plate := func(b *tpath) {
		if front {
			// Slight perspective: the far edge is shorter.
			b.M(2, 1).L(12, 4).Q(15, 5, 15, 8).L(15, h-4).Q(15, h-1, 12, h-1).L(2, h+1).Q(1, h+1, 1, h).L(1, 2).Q(1, 1, 2, 1).Z()
		} else {
			b.RRect(1, 1, 14, h, 3)
		}
	}
	t.Part(plate, gearShield, func() {
		t.Shade(plate, -4.5, 0, toonShadeOf(gearShield, 0.62))
		t.Fill(func(b *tpath) { b.RRect(2.5, 6, 2.4, h-12, 1.2) }, toonA(toonLightOf(gearShield, 0.4), 0xb0))
		by := h * 0.52
		t.Fill(func(b *tpath) { b.Rect(0, by, 16, 4) }, color.NRGBA{R: 0xe8, G: 0xe8, B: 0xe0, A: 0xff})
		t.Shade(func(b *tpath) { b.Rect(0, by, 16, 4) }, -4.5, 0, toonA(toonInk, 0x40))
	})
	if front {
		view := func(b *tpath) { b.RRect(3, 12, 10, 6, 1.5) }
		t.Part(view, gearShieldGlas, func() {
			t.Fill(func(b *tpath) { b.Poly(5, 12, 7, 12, 5.5, 18, 3.5, 18) }, toonA(white, 0x90))
		})
	} else {
		// Carry handle on the back face.
		t.Line(func(b *tpath) { b.M(5, h*0.4).L(11, h*0.4).L(11, h*0.62).L(5, h*0.62) }, 1.6, toonMetal, color.NRGBA{})
	}
}

// ---------------------------------------------------------------------------
// Placement

// headPlace maps head-local units (head raster origin) to the screen, the
// same chain drawPlayerBody uses for the head raster.
func (g *Game) headPlace(p *Player) ebiten.GeoM {
	var m ebiten.GeoM
	if g != nil && g.assets != nil {
		m.Concat(geoMFromXFL(g.assets.HeadInnerMatrix))
		if p.HeadFrame >= 0 && p.HeadFrame < len(g.assets.HeadTimeline) && g.assets.HeadTimeline[p.HeadFrame].Valid {
			m.Concat(geoMFromXFL(g.assets.HeadTimeline[p.HeadFrame].Matrix))
		}
	}
	m.Translate(9.4, p.VisualBodyY+4)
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

// torsoPlace maps torso-local units to the screen like drawPlayerPart does
// for the torso raster.
func torsoPlace(p *Player) ebiten.GeoM {
	var m ebiten.GeoM
	m.Translate(0, p.VisualBodyY+25.3)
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

func headGearID(n int) string { return "worn." + string(rune('A'+n)) }

// drawWornHeadgear draws goggles / gas mask on the head.
func (g *Game) drawWornHeadgear(screen *ebiten.Image, p *Player, perk int) {
	art := headGearArts[perk]
	if art == nil || p.Alpha <= 0 {
		return
	}
	place := g.headPlace(p)
	if perk == abilityThermalGoggles {
		for _, ex := range []float64{0, 13.5} {
			x, y := place.Apply(ex, -0.5)
			drawPuff(screen, x, y, 12*playerRenderScale(p), 0.3, 1, 0.4, float32(0.3*p.Alpha))
		}
	}
	drawToonAt(screen, headGearID(perk), art, headGearOX, headGearOY, place, math.Min(1, p.Alpha))
}

func (g *Game) drawWornVest(screen *ebiten.Image, p *Player) {
	if p == nil || p.AbilityNumber != abilityKevlar || p.Alpha <= 0 {
		return
	}
	drawToonAt(screen, "worn.vest", vestArt, vestOX, vestOY, torsoPlace(p), math.Min(1, p.Alpha))
}

// drawAbilityArt fills a tile with the ability / gear art.
func drawAbilityArt(dst *ebiten.Image, n int, r Rect, alpha float64) {
	if r.W > 40 && r.H > 40 {
		r = uiInset(r, 2)
	}
	if n == abilityGrenadier {
		drawGrenadierSprites(dst, r, alpha)
	}
	if !drawAbilityToon(dst, n, r, alpha) {
		drawGearArt(dst, n, r, alpha)
	}
}
