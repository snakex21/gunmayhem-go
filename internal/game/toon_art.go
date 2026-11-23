package game

import (
	"image/color"
	"math"
	"sync"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/vector"
)

// Cartoon vector toolkit for the art added on top of the original game
// (utility grenades, perk gear, new powerups, procedural weapons). The look
// follows the source sprites: a thick dark ink outline, a flat base colour, a
// darker shade crescent on the lower right and a light highlight on the upper
// left. Art is described in "design units" and rendered with anti-aliased
// vector paths directly at the pixel size it is shown at, then cached, so
// nothing is upscaled and no path is rebuilt per frame.

// toonInk is the outline colour shared by all toon art (the source sprites
// use a near-black, slightly warm ink).
var toonInk = color.NRGBA{R: 0x1a, G: 0x18, B: 0x16, A: 0xff}

// toonArt is one cached drawing. W/H is the design box; Draw paints inside
// it (outlines may extend by Outline/2 beyond the box, which the renderer
// pads for).
type toonArt struct {
	W, H    float64
	Outline float64 // ink outline width in design units
	Draw    func(t *toon)
}

// toon is the drawing context handed to toonArt.Draw.
type toon struct {
	dst    *ebiten.Image // final image
	layer  *ebiten.Image // scratch layer for clipped part shading
	target *ebiten.Image // where fills currently go (dst or layer)
	clip   bool          // fills are clipped to the current part (SourceAtop)
	k      float64       // pixels per design unit
	ox, oy float64       // pixel offset of the design origin
	ow     float64       // outline width in design units (>= ~1.1 px)
}

// tpath builds a vector path in design units through an optional affine
// transform (rotation about a pivot), converted to pixels.
type tpath struct {
	t     *toon
	p     vector.Path
	a, b  float64 // linear part (cos, sin) * scale
	c, d  float64
	tx    float64
	ty    float64
	sx    float64 // shift applied after the transform (Shade)
	sy    float64
	plain bool
}

func (t *toon) newPath() *tpath { return &tpath{t: t, a: 1, d: 1, plain: true} }

// Rotate sets a rotation (radians) about (cx, cy) for every later point.
func (b *tpath) Rotate(cx, cy, ang float64) *tpath {
	cs, sn := math.Cos(ang), math.Sin(ang)
	b.a, b.b, b.c, b.d = cs, sn, -sn, cs
	b.tx = cx - cs*cx + sn*cy
	b.ty = cy - sn*cx - cs*cy
	b.plain = false
	return b
}

func (b *tpath) xy(x, y float64) (float32, float32) {
	if !b.plain {
		x, y = b.a*x+b.c*y+b.tx, b.b*x+b.d*y+b.ty
	}
	x, y = x+b.sx, y+b.sy
	return float32(b.t.ox + x*b.t.k), float32(b.t.oy + y*b.t.k)
}

func (b *tpath) M(x, y float64) *tpath { px, py := b.xy(x, y); b.p.MoveTo(px, py); return b }
func (b *tpath) L(x, y float64) *tpath { px, py := b.xy(x, y); b.p.LineTo(px, py); return b }
func (b *tpath) Q(x1, y1, x, y float64) *tpath {
	ax, ay := b.xy(x1, y1)
	px, py := b.xy(x, y)
	b.p.QuadTo(ax, ay, px, py)
	return b
}
func (b *tpath) C(x1, y1, x2, y2, x, y float64) *tpath {
	ax, ay := b.xy(x1, y1)
	bx, by := b.xy(x2, y2)
	px, py := b.xy(x, y)
	b.p.CubicTo(ax, ay, bx, by, px, py)
	return b
}
func (b *tpath) Z() *tpath { b.p.Close(); return b }

// Poly adds a closed polygon.
func (b *tpath) Poly(pts ...float64) *tpath {
	for i := 0; i+1 < len(pts); i += 2 {
		if i == 0 {
			b.M(pts[0], pts[1])
		} else {
			b.L(pts[i], pts[i+1])
		}
	}
	return b.Z()
}

// Rect adds a closed rectangle.
func (b *tpath) Rect(x, y, w, h float64) *tpath { return b.Poly(x, y, x+w, y, x+w, y+h, x, y+h) }

// RRect adds a rounded rectangle.
func (b *tpath) RRect(x, y, w, h, r float64) *tpath {
	r = math.Max(0, math.Min(r, math.Min(w, h)/2))
	if r == 0 {
		return b.Rect(x, y, w, h)
	}
	const kk = 0.5523
	b.M(x+r, y).L(x+w-r, y).C(x+w-r+r*kk, y, x+w, y+r-r*kk, x+w, y+r)
	b.L(x+w, y+h-r).C(x+w, y+h-r+r*kk, x+w-r+r*kk, y+h, x+w-r, y+h)
	b.L(x+r, y+h).C(x+r-r*kk, y+h, x, y+h-r+r*kk, x, y+h-r)
	b.L(x, y+r).C(x, y+r-r*kk, x+r-r*kk, y, x+r, y)
	return b.Z()
}

// Ellipse adds a closed ellipse.
func (b *tpath) Ellipse(cx, cy, rx, ry float64) *tpath {
	const kk = 0.5523
	b.M(cx+rx, cy)
	b.C(cx+rx, cy+ry*kk, cx+rx*kk, cy+ry, cx, cy+ry)
	b.C(cx-rx*kk, cy+ry, cx-rx, cy+ry*kk, cx-rx, cy)
	b.C(cx-rx, cy-ry*kk, cx-rx*kk, cy-ry, cx, cy-ry)
	b.C(cx+rx*kk, cy-ry, cx+rx, cy-ry*kk, cx+rx, cy)
	return b.Z()
}

func (b *tpath) Circle(cx, cy, r float64) *tpath { return b.Ellipse(cx, cy, r, r) }

// Shape is a reusable geometry description.
type Shape func(b *tpath)

func (t *toon) build(s Shape) *vector.Path {
	b := t.newPath()
	s(b)
	return &b.p
}

func toonDrawOpts(c color.NRGBA, blend ebiten.Blend) *vector.DrawPathOptions {
	op := &vector.DrawPathOptions{AntiAlias: true, Blend: blend}
	op.ColorScale.ScaleWithColor(c)
	return op
}

func (t *toon) blend() ebiten.Blend {
	if t.clip {
		return ebiten.BlendSourceAtop
	}
	return ebiten.BlendSourceOver
}

// Fill paints s with c (clipped to the current part inside Part details).
func (t *toon) Fill(s Shape, c color.NRGBA) {
	vector.FillPath(t.target, t.build(s), nil, toonDrawOpts(c, t.blend()))
}

// Stroke draws the centre line of s with width w (design units, at least
// one pixel so fine detail never vanishes at small sizes).
func (t *toon) Stroke(s Shape, w float64, c color.NRGBA) {
	t.strokeOn(t.target, s, w, c, t.blend())
}

func (t *toon) strokeOn(dst *ebiten.Image, s Shape, w float64, c color.NRGBA, blend ebiten.Blend) {
	px := math.Max(w*t.k, 0.9)
	vector.StrokePath(dst, t.build(s), &vector.StrokeOptions{Width: float32(px), LineJoin: vector.LineJoinRound, LineCap: vector.LineCapRound}, toonDrawOpts(c, blend))
}

// Shade paints the part of the current part that the same shape shifted by
// (dx, dy) does not cover: a crescent on the side opposite to the shift.
// Only valid inside Part details.
func (t *toon) Shade(s Shape, dx, dy float64, c color.NRGBA) {
	b := t.newPath()
	s(b)
	sh := t.newPath()
	sh.sx, sh.sy = dx, dy
	s(sh)
	b.p.AddPath(&sh.p, nil)
	vector.FillPath(t.target, &b.p, &vector.FillOptions{FillRule: vector.FillRuleEvenOdd}, toonDrawOpts(c, t.blend()))
}

// Part draws one closed piece: base fill, optional clipped details (shade,
// highlight, stripes, holes — everything drawn inside stays within the
// piece), then the ink outline on top. Parts drawn later sit in front and
// their outline separates them from earlier parts, like the source art.
func (t *toon) Part(s Shape, base color.NRGBA, details func()) {
	t.PartW(s, base, t.ow, details)
}

// PartW is Part with an explicit outline width (0 = no outline).
func (t *toon) PartW(s Shape, base color.NRGBA, outline float64, details func()) {
	if details == nil {
		vector.FillPath(t.dst, t.build(s), nil, toonDrawOpts(base, ebiten.BlendSourceOver))
	} else {
		t.layer.Clear()
		t.target = t.layer
		vector.FillPath(t.layer, t.build(s), nil, toonDrawOpts(base, ebiten.BlendSourceOver))
		t.clip = true
		details()
		t.clip = false
		t.target = t.dst
		t.dst.DrawImage(t.layer, nil)
	}
	if outline > 0 {
		t.strokeOn(t.dst, s, outline, toonInk, ebiten.BlendSourceOver)
	}
}

// Line draws an outlined round-capped bar from a polyline (wire, lever,
// strap): ink first, then the colour, then an optional light core.
func (t *toon) Line(s Shape, w float64, c color.NRGBA, shine color.NRGBA) {
	t.strokeOn(t.target, s, w+t.ow*2, toonInk, t.blend())
	t.strokeOn(t.target, s, w, c, t.blend())
	if shine.A > 0 {
		t.strokeOn(t.target, s, w*0.35, shine, t.blend())
	}
}

// Ink draws a plain ink line (inner detail lines, thinner than the outline).
func (t *toon) Ink(s Shape, w float64) { t.Stroke(s, w, toonInk) }

// ---------------------------------------------------------------------------
// Colour helpers

func toonShadeOf(c color.NRGBA, f float64) color.NRGBA {
	return color.NRGBA{R: uint8(float64(c.R) * f), G: uint8(float64(c.G) * f), B: uint8(float64(c.B) * f), A: c.A}
}

func toonLightOf(c color.NRGBA, f float64) color.NRGBA {
	l := func(v uint8) uint8 { return uint8(float64(v) + (255-float64(v))*f) }
	return color.NRGBA{R: l(c.R), G: l(c.G), B: l(c.B), A: c.A}
}

func toonA(c color.NRGBA, a uint8) color.NRGBA { c.A = a; return c }

// ---------------------------------------------------------------------------
// Rendering and cache

type toonCacheKey struct {
	id string
	px int // rendered pixels per 100 design units
}

var (
	toonCacheMu sync.Mutex
	toonCache   = map[toonCacheKey]*toonImage{}
	toonLayers  = map[[2]int]*ebiten.Image{}
)

// toonImage is a rendered toon: the image plus where the design origin and
// scale ended up, so callers can place it in design units.
type toonImage struct {
	Img    *ebiten.Image
	K      float64 // pixels per design unit
	OX, OY float64 // pixel position of the design origin
}

const toonCacheLimit = 600

// renderToon renders art at k pixels per design unit, cached under id.
// k is quantised to 1/100 so continuously varying scales share images.
func renderToon(id string, art *toonArt, k float64) *toonImage {
	if art == nil || art.Draw == nil || k <= 0 {
		return nil
	}
	q := int(math.Round(k * 100))
	if q < 1 {
		q = 1
	}
	key := toonCacheKey{id, q}
	toonCacheMu.Lock()
	defer toonCacheMu.Unlock()
	if img, ok := toonCache[key]; ok {
		return img
	}
	k = float64(q) / 100
	ow := math.Max(art.Outline, 1.1/k)
	pad := ow + 2/k
	w := int(math.Ceil((art.W + 2*pad) * k))
	h := int(math.Ceil((art.H + 2*pad) * k))
	if w < 1 || h < 1 || w > 4096 || h > 4096 {
		return nil
	}
	dst := ebiten.NewImage(w, h)
	lk := [2]int{w, h}
	layer := toonLayers[lk]
	if layer == nil {
		layer = ebiten.NewImage(w, h)
		toonLayers[lk] = layer
	}
	t := &toon{dst: dst, layer: layer, target: dst, k: k, ox: pad * k, oy: pad * k, ow: ow}
	art.Draw(t)
	if len(toonCache) >= toonCacheLimit {
		toonCache = map[toonCacheKey]*toonImage{}
	}
	if len(toonLayers) > 64 {
		toonLayers = map[[2]int]*ebiten.Image{}
	}
	ti := &toonImage{Img: dst, K: k, OX: pad * k, OY: pad * k}
	toonCache[key] = ti
	return ti
}

// drawToonFit draws art centred in r, as large as fits (keeping aspect).
func drawToonFit(dst *ebiten.Image, id string, art *toonArt, r Rect, alpha float64) {
	if dst == nil || art == nil || r.W <= 0 || r.H <= 0 || alpha <= 0 {
		return
	}
	k := math.Min(r.W/art.W, r.H/art.H)
	ti := renderToon(id, art, k)
	if ti == nil {
		return
	}
	op := &ebiten.DrawImageOptions{Filter: ebiten.FilterLinear}
	s := k / ti.K
	op.GeoM.Translate(-ti.OX, -ti.OY)
	op.GeoM.Scale(s, s)
	op.GeoM.Translate(r.X+(r.W-art.W*k)/2, r.Y+(r.H-art.H*k)/2)
	if alpha < 1 {
		op.ColorScale.ScaleAlpha(float32(alpha))
	}
	dst.DrawImage(ti.Img, op)
}

// drawToonAt draws art so that design point (ax, ay) lands on the origin of
// place, which maps design units (relative to the anchor) to the screen. The
// art is rendered at place's scale, so it stays crisp at any size.
func drawToonAt(dst *ebiten.Image, id string, art *toonArt, ax, ay float64, place ebiten.GeoM, alpha float64) {
	if dst == nil || art == nil || alpha <= 0 {
		return
	}
	ti := renderToon(id, art, geoMScale(place))
	if ti == nil {
		return
	}
	op := &ebiten.DrawImageOptions{Filter: ebiten.FilterLinear}
	op.GeoM.Translate(-ti.OX, -ti.OY)
	op.GeoM.Scale(1/ti.K, 1/ti.K)
	op.GeoM.Translate(-ax, -ay)
	op.GeoM.Concat(place)
	if alpha < 1 {
		op.ColorScale.ScaleAlpha(float32(alpha))
	}
	dst.DrawImage(ti.Img, op)
}

// geoMScale is the average linear scale of m (pixels per unit).
func geoMScale(m ebiten.GeoM) float64 {
	a, b, c, d := m.Element(0, 0), m.Element(0, 1), m.Element(1, 0), m.Element(1, 1)
	return math.Sqrt(math.Abs(a*d - b*c))
}
