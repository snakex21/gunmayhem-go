package game

import (
	"image/color"
	"math"

	"github.com/hajimehoshi/ebiten/v2"
)

// Worn kevlar: a coyote plate carrier seen in the same side / 3-quarter
// profile as the source body (front = +x, toward the gun). It is drawn in
// torso-local units (torso raster origin, before the player scale) and then
// clipped to the character's own silhouette: the torso + shirt alpha, eroded
// by the sprite's ink outline, so the original outline frames the vest and
// nothing ever sticks out of the body. One image per (torso, shirt, pixel
// scale) is cached; poses only move it, facing mirrors it.

// vestShirtDY is the shirt raster offset in torso-local units
// (drawPlayerBody: torso at body+25.3, shirt at body+26.1).
const vestShirtDY = 0.8

// vestErodeUnits is how far the clip mask is pulled in from the body edge:
// about the width of the source sprites' ink outline.
const vestErodeUnits = 1.6

var (
	vestCoyote     = color.NRGBA{R: 0xa8, G: 0x8f, B: 0x62, A: 0xff}
	vestCoyoteDark = color.NRGBA{R: 0x7c, G: 0x68, B: 0x44, A: 0xff}
	vestWebbing    = color.NRGBA{R: 0x5e, G: 0x4e, B: 0x33, A: 0xff}
)

type vestCacheKey struct {
	torso, shirt *SourceRaster
	q            int // pixels per 100 torso units
}

// vestImage is a rendered, clipped vest. OX/OY is the pixel position of the
// torso-local origin, K the pixels per unit.
type vestImage struct {
	Img    *ebiten.Image
	K      float64
	OX, OY float64
}

var vestCache = map[vestCacheKey]*vestImage{}

const vestCacheLimit = 96

// drawWornVestShape paints the carrier in torso-local units. The mask trims
// everything to the body, so the outer pieces deliberately overshoot the
// silhouette: what is left reads as a vest wrapped around the body.
func drawWornVestShape(t *toon) {
	ow := t.ow
	// Side panel (cummerbund) between the plates, with MOLLE rows.
	side := func(b *tpath) { b.M(-13, 0.5).L(8, -1.5).L(8, 19).Q(-2, 20.5, -13, 20).Z() }
	t.PartW(side, vestCoyoteDark, ow*0.8, func() {
		t.Shade(side, 0, -2.2, toonShadeOf(vestCoyoteDark, 0.78))
		for _, y := range []float64{5.5, 10.5} {
			t.Fill(func(b *tpath) { b.M(-14, y).L(9, y-1.6).L(9, y+0.2).L(-14, y+1.8).Z() }, vestWebbing)
		}
	})
	// Back plate: a narrow edge on the far side, cut by the body outline.
	back := func(b *tpath) {
		b.M(-26, -12.5).L(-14.5, -14.5).Q(-11.5, -15, -11.5, -12).L(-11, 18.5).Q(-11, 21, -14, 21).L(-26, 21.5).Z()
	}
	t.Part(back, vestCoyote, func() {
		t.Shade(back, -2.6, -1.4, toonShadeOf(vestCoyote, 0.72))
		t.Fill(func(b *tpath) { b.RRect(-20, -11.5, 6.5, 1.6, 0.8) }, toonA(toonLightOf(vestCoyote, 0.35), 0xb0))
	})
	// Shoulder strap: rises from the back plate over the shoulder and
	// disappears under the head.
	strap := func(b *tpath) {
		b.M(-19, -12.5).L(-13, -13.8).Q(-8, -20, -2, -26).L(-8, -29).Q(-15, -21, -19, -12.5).Z()
	}
	t.Part(strap, vestCoyoteDark, func() {
		t.Shade(strap, -1.6, 0.6, toonShadeOf(vestCoyoteDark, 0.75))
		t.Stroke(func(b *tpath) { b.M(-16.5, -14).Q(-12, -20.5, -6, -27) }, 0.7, toonA(toonLightOf(vestCoyoteDark, 0.35), 0xc0))
	})
	// Front plate: bulges toward the facing side and wraps past the outline.
	front := func(b *tpath) {
		b.M(5, -4.5).Q(5.2, -8, 8.5, -8.2).L(19, -8.5).Q(24.5, -8, 26, -2).L(26, 16).Q(25, 21, 20, 21.2).L(8.5, 21.2).Q(4.6, 21, 4.4, 17.5).Q(3.2, 6, 5, -4.5).Z()
	}
	t.Part(front, vestCoyote, func() {
		// Rounded front: shade crescent on the facing edge and the bottom,
		// highlight strip down the near (side) edge.
		t.Shade(front, -4.2, -1.6, toonShadeOf(vestCoyote, 0.7))
		t.Fill(func(b *tpath) {
			b.M(6.5, -5).Q(6.8, -6.6, 8.6, -6.6).L(9.6, -6.6).Q(7.4, 5, 8, 17).L(6.6, 17).Q(5.4, 6, 6.5, -5).Z()
		}, toonA(toonLightOf(vestCoyote, 0.42), 0xb8))
	})
	// Two magazine pouches low on the front plate and a small admin pouch
	// above them; the outer one wraps round the front edge.
	pouch := func(x, y, w, h float64) {
		body := func(b *tpath) { b.RRect(x, y, w, h, 1.2) }
		t.PartW(body, vestCoyote, ow*0.85, func() {
			t.Shade(body, -1.8, -0.8, toonShadeOf(vestCoyote, 0.7))
		})
		flap := func(b *tpath) {
			b.M(x-0.3, y-0.3).L(x+w+0.3, y-0.3).L(x+w+0.3, y+h*0.3).Q(x+w/2, y+h*0.42, x-0.3, y+h*0.3).Z()
		}
		t.PartW(flap, vestCoyoteDark, ow*0.85, nil)
	}
	pouch(7.2, 7.5, 5.6, 11)
	pouch(13.6, 7.5, 6.4, 11)
	pouch(9.2, 0.2, 7.5, 4.6)
}

// vestRegion is the torso-local box the clipped vest can cover: the union of
// the torso and shirt raster bounds.
func vestRegion(torso, shirt *SourceRaster) Rect {
	r := torso.Bounds
	if shirt != nil {
		sb := shirt.Bounds
		sb.Y += vestShirtDY
		x0, y0 := math.Min(r.X, sb.X), math.Min(r.Y, sb.Y)
		x1, y1 := math.Max(r.X+r.W, sb.X+sb.W), math.Max(r.Y+r.H, sb.Y+sb.H)
		r = Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
	}
	return r
}

// renderWornVest renders the vest for one torso / shirt pair at k pixels per
// unit, clipped to their silhouette. k is quantised to 1/100 like toon art.
func renderWornVest(torso, shirt *SourceRaster, k float64) *vestImage {
	if torso == nil || torso.Image == nil || k <= 0 {
		return nil
	}
	if shirt != nil && shirt.Image == nil {
		shirt = nil
	}
	q := int(math.Round(k * 100))
	if q < 1 {
		q = 1
	}
	key := vestCacheKey{torso, shirt, q}
	toonCacheMu.Lock()
	defer toonCacheMu.Unlock()
	if vi, ok := vestCache[key]; ok {
		return vi
	}
	k = float64(q) / 100
	reg := vestRegion(torso, shirt)
	w, h := int(math.Ceil(reg.W*k))+2, int(math.Ceil(reg.H*k))+2
	if w < 1 || h < 1 || w > 4096 || h > 4096 {
		return nil
	}
	ox, oy := -reg.X*k+1, -reg.Y*k+1

	// Silhouette mask: torso + shirt alpha, sampled exactly like the body.
	mask := ebiten.NewImage(w, h)
	for _, part := range []struct {
		r  *SourceRaster
		dy float64
	}{{torso, 0}, {shirt, vestShirtDY}} {
		if part.r == nil {
			continue
		}
		op := &ebiten.DrawImageOptions{Filter: ebiten.FilterLinear}
		op.GeoM.Translate(part.r.Bounds.X, part.r.Bounds.Y+part.dy)
		op.GeoM.Scale(k, k)
		op.GeoM.Translate(ox, oy)
		mask.DrawImage(part.r.Image, op)
	}
	// Erode by the outline width: keep a pixel only where the mask shifted
	// in every direction still covers it.
	eroded := ebiten.NewImage(w, h)
	eroded.DrawImage(mask, nil)
	rad := vestErodeUnits * k
	for i := 0; i < 12; i++ {
		a := float64(i) * math.Pi / 6
		op := &ebiten.DrawImageOptions{Filter: ebiten.FilterLinear, Blend: ebiten.BlendDestinationIn}
		op.GeoM.Translate(rad*math.Cos(a), rad*math.Sin(a))
		eroded.DrawImage(mask, op)
	}
	mask.Deallocate()

	img := ebiten.NewImage(w, h)
	lk := [2]int{w, h}
	layer := toonLayers[lk]
	if layer == nil {
		layer = ebiten.NewImage(w, h)
		toonLayers[lk] = layer
	}
	ow := math.Max(1.4, 1.1/k)
	t := &toon{dst: img, layer: layer, target: img, k: k, ox: ox, oy: oy, ow: ow}
	drawWornVestShape(t)
	img.DrawImage(eroded, &ebiten.DrawImageOptions{Blend: ebiten.BlendDestinationIn})
	eroded.Deallocate()

	if len(vestCache) >= vestCacheLimit {
		for _, v := range vestCache {
			v.Img.Deallocate()
		}
		vestCache = map[vestCacheKey]*vestImage{}
	}
	vi := &vestImage{Img: img, K: k, OX: ox, OY: oy}
	vestCache[key] = vi
	return vi
}

// drawWornVest draws the kevlar over the body of p (after the shirt). It
// uses torsoPlace, the exact transform of the torso raster.
func (g *Game) drawWornVest(screen *ebiten.Image, p *Player, torso, shirt *SourceRaster) {
	if screen == nil || p == nil || p.AbilityNumber != abilityKevlar || p.Alpha <= 0 {
		return
	}
	place := torsoPlace(p)
	vi := renderWornVest(torso, shirt, geoMScale(place))
	if vi == nil {
		return
	}
	op := &ebiten.DrawImageOptions{Filter: ebiten.FilterLinear}
	op.GeoM.Translate(-vi.OX, -vi.OY)
	op.GeoM.Scale(1/vi.K, 1/vi.K)
	op.GeoM.Concat(place)
	if p.Alpha < 1 {
		op.ColorScale.ScaleAlpha(float32(p.Alpha))
	}
	screen.DrawImage(vi.Img, op)
}
