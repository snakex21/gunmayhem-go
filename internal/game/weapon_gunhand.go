package game

import (
	"encoding/xml"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	"github.com/hajimehoshi/ebiten/v2"
)

// GM2 bolt-action / pump guns (79 SINGLE SHOT SNIPER, 80 TACTICAL STEALTH
// SNIPER, 81 LIGHT SNIPER, 84 STANDARD SHOTGUN) carry their own `gunhand`
// instance of Symbol 368 inside the gun timeline: the hand that works the
// bolt or the pump. In Flash Symbol 368 gotoAndStop()s on the owner's body
// colour. FFDec's flattened PNG sequence instead lets that 20-frame colour
// clip play along with the gun, so every cycling frame bakes a different
// rainbow hand into the gun image. WeaponFrameForPlayer repaints that hand in
// the player's colour (fill and shading; the black outline stays) on exactly
// the frames whose XFL places a gunhand.

const gunhandSymbol = "Symbol 368"

var (
	gunhandFramesMu    sync.Mutex
	gunhandFramesCache = map[int]map[int]bool{}
)

// weaponGunhandFrames lists the zero-based timeline frames of a weapon whose
// source symbol shows the embedded gunhand. Only GM2 guns have one (the GM1
// guns move the player's own hand instead).
func weaponGunhandFrames(number int) map[int]bool {
	gunhandFramesMu.Lock()
	defer gunhandFramesMu.Unlock()
	if frames, ok := gunhandFramesCache[number]; ok {
		return frames
	}
	frames := map[int]bool{}
	gunhandFramesCache[number] = frames
	def, ok := WeaponByNumber(number)
	if !ok || weaponAssetNamespace(number) != "gm2" {
		return frames
	}
	libraryName := sourceLibraryNameFromSpriteDir(def.SpriteDir)
	libraryDir, err := findOriginalPathIn("gm2", "fla", "LIBRARY")
	if libraryName == "" || err != nil {
		return frames
	}
	data, err := os.ReadFile(filepath.Join(libraryDir, libraryName+".xml"))
	if err != nil {
		return frames
	}
	var doc xflSymbolDoc
	if xml.Unmarshal(data, &doc) != nil {
		return frames
	}
	for _, layer := range doc.Timeline.Layers {
		for _, f := range layer.Frames {
			hand := false
			for _, inst := range f.Elements.Instances {
				if inst.Library == gunhandSymbol {
					hand = true
				}
			}
			if !hand {
				continue
			}
			d := max(f.Duration, 1)
			for i := f.Index; i < f.Index+d; i++ {
				frames[i] = true
			}
		}
	}
	return frames
}

// playerHandTint resolves the hand colour of a weapon colour index: positive
// values are GM1 palette indexes, negative values a GM2 source colour
// (-1..-20). The second result is the normalised index used as cache key.
func playerHandTint(colorIndex int) (color.NRGBA, int) {
	if colorIndex < 0 {
		if n := -colorIndex; n >= 1 && n < len(gm2PlayerPalette) {
			return gm2PlayerPalette[n], colorIndex
		}
		return sourcePlayerPalette[0], 0
	}
	if colorIndex < len(sourcePlayerPalette) {
		return sourcePlayerPalette[colorIndex], colorIndex
	}
	return sourcePlayerPalette[0], 0
}

// weaponFrameImageForTint is the CPU image of a gun frame with its embedded
// gunhand painted in tint; ok is false when the frame has no gunhand (the
// plain WeaponFrame raster is then correct as is).
func weaponFrameImageForTint(number, frame int, tint color.NRGBA) (image.Image, bool) {
	if !weaponGunhandFrames(number)[frame] {
		return nil, false
	}
	def, ok := WeaponByNumber(number)
	if !ok {
		return nil, false
	}
	img := decodeOriginalPNGIn("gm2", "sprites", def.SpriteDir, strconv.Itoa(frame+1)+".png")
	if img == nil {
		return nil, false
	}
	return recolorAMR2EmbeddedHand(img, frame, tint)
}

// WeaponFrameForPlayer is WeaponFrame with any embedded gunhand painted in
// the owner's body colour. Every gun draw (gameplay, akimbo off hand, loadout
// and setup previews, campaign enemies) goes through it.
func (a *Assets) WeaponFrameForPlayer(number, frame, colorIndex int) *SourceRaster {
	base := a.WeaponFrame(number, frame)
	if base == nil || !weaponGunhandFrames(number)[frame] {
		return base
	}
	tint, colorIndex := playerHandTint(colorIndex)
	key := weaponPlayerColorFrameKey{Number: number, Frame: frame, Color: colorIndex}
	if fixed, ok := a.WeaponPlayerColorFrames[key]; ok {
		return fixed
	}
	fixedImage, changed := weaponFrameImageForTint(number, frame, tint)
	if !changed {
		a.WeaponPlayerColorFrames[key] = base
		return base
	}
	fixed := &SourceRaster{Image: ebiten.NewImageFromImage(fixedImage), Bounds: base.Bounds}
	a.WeaponPlayerColorFrames[key] = fixed
	return fixed
}

// gunhandShade splits c into a neutral (grey / black) part g and a multiple s
// of the hand fill: c ~= g*(1,1,1) + s*fill. Anti-aliased hand edges are the
// fill blended into the black outline or under a dark gun part, so this keeps
// their coverage while the fill hue is swapped. For a grey fill both parts are
// the same direction and the whole pixel counts as fill shade.
func gunhandShade(c, fill color.NRGBA) (g, s float64, ok bool) {
	g, s, res := gunhandDecompose(c, fill)
	if fill.R == fill.G && fill.G == fill.B {
		return 0, s, res <= 12
	}
	return g, s, res <= 16 && g >= -10
}

// gunhandDecompose returns the best g, s and the largest channel error left.
func gunhandDecompose(c, fill color.NRGBA) (g, s, res float64) {
	cr, cg, cb := float64(c.R), float64(c.G), float64(c.B)
	fr, fg, fb := float64(fill.R), float64(fill.G), float64(fill.B)
	if fill.R == fill.G && fill.G == fill.B {
		if fr == 0 {
			return 0, 0, 255
		}
		return 0, (cr + cg + cb) / (3 * fr), math.Max(cr, math.Max(cg, cb)) - math.Min(cr, math.Min(cg, cb))
	}
	// Least squares in the basis {(1,1,1), fill}.
	ww, wf, ff := 3.0, fr+fg+fb, fr*fr+fg*fg+fb*fb
	wc, fc := cr+cg+cb, fr*cr+fg*cg+fb*cb
	det := ww*ff - wf*wf
	if math.Abs(det) < 1e-9 {
		return 0, 0, 255
	}
	g = (wc*ff - wf*fc) / det
	s = (ww*fc - wf*wc) / det
	res = math.Max(math.Abs(cr-g-s*fr), math.Max(math.Abs(cg-g-s*fg), math.Abs(cb-g-s*fb)))
	return g, s, res
}

// recolorAMR2EmbeddedHand paints the baked gunhand of one exported gun frame
// in tint. The hand fill is found from the pixels (the nested colour clip
// loops on its own, so the outer frame number is not trusted), then the hand
// is grown from its exact-fill pixels over every connected pixel that is a
// shade of that fill. Gun parts behind the black outline are never reached.
func recolorAMR2EmbeddedHand(src image.Image, _ int, tint color.NRGBA) (image.Image, bool) {
	b := src.Bounds()
	if b.Empty() {
		return src, false
	}
	fill, minX, minY, maxX, maxY, ok := findAMR2ExportedHand(src)
	if !ok {
		return src, false
	}
	w, h := b.Dx(), b.Dy()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			out.SetNRGBA(x, y, color.NRGBAModel.Convert(src.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA))
		}
	}
	const pad = 3
	x0, y0 := max(minX-b.Min.X-pad, 0), max(minY-b.Min.Y-pad, 0)
	x1, y1 := min(maxX-b.Min.X+pad, w-1), min(maxY-b.Min.Y+pad, h-1)
	type shade struct {
		g, s float64
		in   bool
	}
	seen := make([]bool, w*h)
	var queue []int
	shades := map[int]shade{}
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			c := out.NRGBAAt(x, y)
			if c.A > 0 && c.R == fill.R && c.G == fill.G && c.B == fill.B {
				i := y*w + x
				seen[i] = true
				shades[i] = shade{0, 1, true}
				queue = append(queue, i)
			}
		}
	}
	for len(queue) > 0 {
		i := queue[0]
		queue = queue[1:]
		cx, cy := i%w, i/w
		for dy := -1; dy <= 1; dy++ {
			for dx := -1; dx <= 1; dx++ {
				x, y := cx+dx, cy+dy
				if x < x0 || x > x1 || y < y0 || y > y1 {
					continue
				}
				j := y*w + x
				if seen[j] {
					continue
				}
				seen[j] = true
				c := out.NRGBAAt(x, y)
				if c.A == 0 {
					continue
				}
				g, s, ok := gunhandShade(c, fill)
				if !ok || s < .12 || s > 1.25 {
					continue
				}
				shades[j] = shade{g, s, true}
				queue = append(queue, j)
			}
		}
	}
	clamp := func(v float64) uint8 { return uint8(math.Max(0, math.Min(255, v+.5))) }
	for i, sh := range shades {
		x, y := i%w, i/w
		c := out.NRGBAAt(x, y)
		g := math.Max(sh.g, 0)
		out.SetNRGBA(x, y, color.NRGBA{
			R: clamp(g + sh.s*float64(tint.R)),
			G: clamp(g + sh.s*float64(tint.G)),
			B: clamp(g + sh.s*float64(tint.B)),
			A: c.A,
		})
	}
	return out, len(shades) > 0
}
