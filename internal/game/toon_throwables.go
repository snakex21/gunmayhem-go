package game

import (
	"fmt"
	"image/color"
	"math"
)

// Toon art of the utility throwables (shock, flashbang, smoke, tear gas):
// cylindrical canisters with the same fuse, spoon lever and pull ring as the
// generated Mk 2 / F-1 / RGD-5 sprites. Design box 72 x 100, fuse at the top.

const (
	utilCanW, utilCanH = 72.0, 100.0
	// Body cylinder.
	utilBodyX, utilBodyY = 8.0, 34.0
	utilBodyW, utilBodyH = 40.0, 63.0
)

var (
	toonMetal      = color.NRGBA{R: 0x8e, G: 0x91, B: 0x8c, A: 0xff}
	toonMetalDark  = color.NRGBA{R: 0x5a, G: 0x5d, B: 0x59, A: 0xff}
	toonMetalLight = color.NRGBA{R: 0xd0, G: 0xd3, B: 0xcc, A: 0xff}
)

type utilCanStyle struct {
	body, band color.NRGBA
	bandY      float64 // band top (0 = no band)
	bandH      float64
	cap        color.NRGBA
}

func utilCanStyleFor(kind int) utilCanStyle {
	switch kind {
	case ThrowableShock:
		return utilCanStyle{
			body: color.NRGBA{R: 0x2a, G: 0x4e, B: 0x7a, A: 0xff}, band: color.NRGBA{R: 0x5c, G: 0xe6, B: 0xff, A: 0xff},
			bandY: 56, bandH: 17, cap: color.NRGBA{R: 0x1f, G: 0x2c, B: 0x3c, A: 0xff},
		}
	case ThrowableFlashbang:
		return utilCanStyle{body: color.NRGBA{R: 0x6c, G: 0x72, B: 0x55, A: 0xff}, cap: color.NRGBA{R: 0x4a, G: 0x4e, B: 0x3b, A: 0xff}}
	case ThrowableSmoke:
		return utilCanStyle{
			body: color.NRGBA{R: 0x5a, G: 0x63, B: 0x3e, A: 0xff}, band: color.NRGBA{R: 0xe4, G: 0xe2, B: 0xd8, A: 0xff},
			bandY: 38, bandH: 13, cap: color.NRGBA{R: 0x40, G: 0x46, B: 0x2c, A: 0xff},
		}
	case ThrowableTearGas:
		return utilCanStyle{
			body: color.NRGBA{R: 0x7c, G: 0x80, B: 0x77, A: 0xff}, band: color.NRGBA{R: 0xe6, G: 0xc8, B: 0x2a, A: 0xff},
			bandY: 52, bandH: 20, cap: color.NRGBA{R: 0x55, G: 0x58, B: 0x50, A: 0xff},
		}
	}
	return utilCanStyle{body: color.NRGBA{R: 0x77, G: 0x77, B: 0x77, A: 0xff}, cap: color.NRGBA{R: 0x50, G: 0x50, B: 0x50, A: 0xff}}
}

var utilThrowableArts = map[int]*toonArt{}

func utilityThrowableArt(kind int) *toonArt {
	if a, ok := utilThrowableArts[kind]; ok {
		return a
	}
	st := utilCanStyleFor(kind)
	a := &toonArt{W: utilCanW, H: utilCanH, Outline: 3.1, Draw: func(t *toon) { drawUtilityCanister(t, kind, st) }}
	utilThrowableArts[kind] = a
	return a
}

func init() {
	for _, kind := range [...]int{ThrowableShock, ThrowableFlashbang, ThrowableSmoke, ThrowableTearGas} {
		utilityThrowableArt(kind)
	}
}

func utilityThrowableID(kind int) string { return fmt.Sprintf("throw.%d", kind) }

func drawUtilityCanister(t *toon, kind int, st utilCanStyle) {
	bx, by, bw, bh := utilBodyX, utilBodyY, utilBodyW, utilBodyH
	body := func(b *tpath) { b.RRect(bx, by, bw, bh, 6) }
	shade := toonShadeOf(st.body, 0.62)
	light := toonLightOf(st.body, 0.45)

	if kind == ThrowableShock {
		drawShockSparks(t)
	}

	// Canister body with its band, stencil and perforations.
	t.Part(body, st.body, func() {
		if st.bandY > 0 {
			band := func(b *tpath) { b.Rect(bx-2, st.bandY, bw+4, st.bandH) }
			t.Fill(band, st.band)
			t.Shade(band, -11, 0, toonShadeOf(st.band, 0.72))
			t.Ink(func(b *tpath) { b.M(bx, st.bandY).L(bx+bw, st.bandY) }, 1.6)
			t.Ink(func(b *tpath) { b.M(bx, st.bandY+st.bandH).L(bx+bw, st.bandY+st.bandH) }, 1.6)
		}
		switch kind {
		case ThrowableFlashbang:
			drawFlashbangHoles(t, st)
		case ThrowableShock:
			drawShockBolt(t, st)
		case ThrowableSmoke:
			drawStencilText(t, bx+7, 64, 22, color.NRGBA{R: 0xe8, G: 0xd0, B: 0x48, A: 0xff})
		case ThrowableTearGas:
			drawCSLetters(t, bx+9, st.bandY+3.5, st.bandH-7)
			drawStencilText(t, bx+7, 80, 18, color.NRGBA{R: 0xe8, G: 0xd0, B: 0x48, A: 0xff})
		}
		t.Shade(body, -11, 0, toonA(shade, 0xd8))
		t.Fill(func(b *tpath) { b.RRect(bx+4.5, by+5, 5.5, bh-12, 2.75) }, toonA(light, 0xb0))
		t.Fill(func(b *tpath) { b.Ellipse(bx+7, by+8, 2.6, 3.4) }, toonA(color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}, 0x90))
		// Bottom rim.
		t.Fill(func(b *tpath) { b.Rect(bx, by+bh-6, bw, 6) }, toonA(shade, 0x90))
		t.Ink(func(b *tpath) { b.M(bx, by+bh-6).L(bx+bw, by+bh-6) }, 1.4)
	})

	// Crimped shoulder ring.
	shoulder := func(b *tpath) { b.RRect(bx-2, by-6, bw+4, 10, 3) }
	t.Part(shoulder, st.cap, func() {
		t.Shade(shoulder, -11, 0, toonShadeOf(st.cap, 0.65))
		t.Fill(func(b *tpath) { b.RRect(bx+3, by-4, 6, 4, 1.5) }, toonA(toonLightOf(st.cap, 0.5), 0xc0))
	})

	drawToonFuse(t, 28, by-6)
}

// drawToonFuse draws the fuse neck, striker head, spoon lever and pull ring
// shared by the canisters. (cx, baseY) is the centre of the fuse's foot.
func drawToonFuse(t *toon, cx, baseY float64) {
	neck := func(b *tpath) { b.RRect(cx-8, baseY-15, 16, 16, 2) }
	t.Part(neck, toonMetalDark, func() {
		t.Shade(neck, -5, 0, toonShadeOf(toonMetalDark, 0.7))
		t.Fill(func(b *tpath) { b.Rect(cx-5.5, baseY-14, 3, 13) }, toonA(toonMetalLight, 0x90))
		t.Ink(func(b *tpath) { b.M(cx-8, baseY-6).L(cx+8, baseY-6) }, 1.2)
	})
	head := func(b *tpath) { b.RRect(cx-13, baseY-25, 22, 11, 2.5) }
	t.Part(head, toonMetal, func() {
		t.Shade(head, -6, -2, toonMetalDark)
		t.Fill(func(b *tpath) { b.Rect(cx-11, baseY-23, 15, 2.6) }, toonA(toonMetalLight, 0xd0))
	})
	// Striker pivot knob on the left.
	knob := func(b *tpath) { b.RRect(cx-18, baseY-23, 6, 7, 1.5) }
	t.Part(knob, toonMetal, func() { t.Shade(knob, -2, 0, toonMetalDark) })

	// Spoon lever: over the head, then down the right side of the body.
	lever := func(b *tpath) {
		b.M(cx-6, baseY-26).L(cx+12, baseY-26).Q(cx+17, baseY-25, cx+19, baseY-18).
			L(cx+24, baseY+18).Q(cx+25.5, baseY+38, cx+23, baseY+56)
	}
	t.Line(lever, 4.4, toonMetal, toonA(toonMetalLight, 0xc0))

	// Pin through the fuse and the pull ring hanging on the right.
	rx, ry := cx+26, baseY-12
	t.Line(func(b *tpath) { b.M(cx+6, baseY-20).L(rx-6, ry-4) }, 2.2, toonMetalDark, color.NRGBA{})
	ring := func(b *tpath) { b.Circle(rx, ry, 8.5) }
	t.Line(ring, 3.0, toonMetal, toonA(toonMetalLight, 0xd0))
}

func drawFlashbangHoles(t *toon, st utilCanStyle) {
	hole := toonShadeOf(st.body, 0.28)
	lip := toonLightOf(st.body, 0.35)
	cols := []float64{-0.78, -0.35, 0.1, 0.55}
	for row := 0; row < 4; row++ {
		y := utilBodyY + 9 + float64(row)*12.5
		for _, c := range cols {
			// Cylinder perspective: holes narrow towards the edges.
			x := utilBodyX + utilBodyW/2 + c*utilBodyW/2
			w := 6.2 * math.Sqrt(math.Max(0.15, 1-c*c))
			t.Fill(func(b *tpath) { b.RRect(x-w/2, y, w, 7.5, math.Min(w/2, 2.5)) }, hole)
			t.Fill(func(b *tpath) { b.Rect(x-w/2, y+6, w, 1.5) }, toonA(lip, 0xb0))
		}
	}
	// Two rolled seams.
	for _, y := range []float64{utilBodyY + 5, utilBodyY + 58} {
		t.Ink(func(b *tpath) { b.M(utilBodyX, y).L(utilBodyX+utilBodyW, y) }, 1.3)
	}
}

func drawShockBolt(t *toon, st utilCanStyle) {
	// Glow on the band and a lightning stencil on it.
	cx, cy := utilBodyX+utilBodyW/2-2, st.bandY+st.bandH/2
	t.Fill(func(b *tpath) { b.Ellipse(cx-2, cy, 12, st.bandH*0.45) }, toonA(color.NRGBA{R: 0xe8, G: 0xff, B: 0xff, A: 0xff}, 0xa0))
	bolt := func(b *tpath) {
		b.Poly(cx+3, cy-9, cx-6, cy+1, cx-1, cy+1, cx-4, cy+9, cx+6, cy-2, cx+1, cy-2)
	}
	t.Fill(bolt, color.NRGBA{R: 0xff, G: 0xf4, B: 0x5a, A: 0xff})
	t.Ink(bolt, 1.4)
	// Vent slots under the band.
	for i := 0; i < 3; i++ {
		y := st.bandY + st.bandH + 6 + float64(i)*6
		t.Fill(func(b *tpath) { b.RRect(utilBodyX+8, y, 20, 2.6, 1.3) }, toonShadeOf(st.body, 0.4))
	}
}

// drawShockSparks: little electric arcs around the shock canister.
func drawShockSparks(t *toon) {
	arcs := [][]float64{
		{6, 50, 1.5, 56, 5.5, 59, 1.5, 66},
		{52, 44, 58, 41, 55, 48, 62, 47},
		{51, 84, 57, 87, 53, 90, 59, 95},
	}
	glow := color.NRGBA{R: 0x8a, G: 0xf0, B: 0xff, A: 0xff}
	for _, a := range arcs {
		s := func(b *tpath) {
			b.M(a[0], a[1])
			for i := 2; i+1 < len(a); i += 2 {
				b.L(a[i], a[i+1])
			}
		}
		t.Line(s, 1.8, glow, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff})
	}
}

// drawStencilText suggests a line of stencil lettering with short bars.
func drawStencilText(t *toon, x, y, w float64, c color.NRGBA) {
	widths := []float64{3.2, 2.2, 3.6, 2.8, 3.2}
	for line := 0; line < 2; line++ {
		px := x
		yy := y + float64(line)*6
		for i, cw := range widths {
			if line == 1 && i > 2 {
				break
			}
			cw = cw * w / 18
			t.Fill(func(b *tpath) { b.Rect(px, yy, cw, 3.2) }, toonA(c, 0xd8))
			px += cw + 1.4*w/18
		}
	}
}

// drawCSLetters writes "CS" in ink on the tear gas band.
func drawCSLetters(t *toon, x, y, h float64) {
	w := h * 0.72
	lw := h * 0.24
	t.Stroke(func(b *tpath) {
		b.M(x+w, y+h*0.18).Q(x+w*0.55, y-h*0.02, x+w*0.2, y+h*0.25).Q(x-w*0.05, y+h*0.5, x+w*0.2, y+h*0.78).Q(x+w*0.55, y+h*1.02, x+w, y+h*0.82)
	}, lw, toonInk)
	sx := x + w + h*0.32
	t.Stroke(func(b *tpath) {
		b.M(sx+w, y+h*0.16).Q(sx+w*0.5, y-h*0.05, sx+w*0.15, y+h*0.2).Q(sx, y+h*0.42, sx+w*0.5, y+h*0.5).
			Q(sx+w, y+h*0.6, sx+w*0.85, y+h*0.82).Q(sx+w*0.5, y+h*1.05, sx, y+h*0.84)
	}, lw, toonInk)
}
