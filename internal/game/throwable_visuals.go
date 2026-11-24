package game

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"sync"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/vector"
)

var (
	throwableVisualOnce       sync.Once
	throwableImages           [throwableTypeCount]*ebiten.Image
	throwableDynamiteSetupArt *SourceRaster
)

func ensureThrowableVisuals() {
	throwableVisualOnce.Do(func() {
		throwableDynamiteSetupArt = loadSourceRaster("Symbol 665", 0, "sprites", "DefineSprite_665_wep_grenade", "1.png")
		// Dynamite keeps the original source art. The added throwables use polished
		// generated sprites; compact vector drawings remain as a portable fallback
		// if an optional custom asset is missing from an incomplete installation.
		throwableImages[ThrowableMk2] = loadGeneratedThrowableImage("mk2.png")
		throwableImages[ThrowableF1] = loadGeneratedThrowableImage("f1.png")
		throwableImages[ThrowableStielhand] = loadGeneratedThrowableImage("m24.png")
		throwableImages[ThrowableRGD5] = loadGeneratedThrowableImage("rgd5.png")
		throwableImages[ThrowableMolotov] = loadGeneratedThrowableImage("molotov.png")

		if throwableImages[ThrowableMk2] == nil {
			mk2 := ebiten.NewImage(24, 32)
			vector.DrawFilledCircle(mk2, 12, 17, 10, color.NRGBA{R: 0x22, G: 0x28, B: 0x18, A: 0xff}, true)
			vector.DrawFilledRect(mk2, 8, 3, 8, 7, color.NRGBA{R: 0x49, G: 0x4f, B: 0x38, A: 0xff}, true)
			for y := float32(10); y < 27; y += 5 {
				vector.StrokeLine(mk2, 4, y, 20, y, 1.2, color.NRGBA{R: 0x70, G: 0x78, B: 0x52, A: 0xff}, true)
			}
			throwableImages[ThrowableMk2] = mk2
		}

		if throwableImages[ThrowableF1] == nil {
			f1 := ebiten.NewImage(24, 32)
			vector.DrawFilledCircle(f1, 12, 17, 10, color.NRGBA{R: 0x28, G: 0x32, B: 0x1b, A: 0xff}, true)
			vector.DrawFilledRect(f1, 8, 3, 8, 7, color.NRGBA{R: 0x35, G: 0x3a, B: 0x2b, A: 0xff}, true)
			vector.StrokeCircle(f1, 12, 17, 7, 1.5, color.NRGBA{R: 0x75, G: 0x82, B: 0x4c, A: 0xff}, true)
			throwableImages[ThrowableF1] = f1
		}

		if throwableImages[ThrowableStielhand] == nil {
			m24 := ebiten.NewImage(42, 16)
			vector.DrawFilledRect(m24, 2, 5, 26, 7, color.NRGBA{R: 0x8a, G: 0x63, B: 0x32, A: 0xff}, true)
			vector.DrawFilledRect(m24, 26, 2, 13, 13, color.NRGBA{R: 0x4c, G: 0x54, B: 0x35, A: 0xff}, true)
			vector.StrokeRect(m24, 26, 2, 13, 13, 1.5, color.NRGBA{R: 0x12, G: 0x12, B: 0x10, A: 0xff}, true)
			throwableImages[ThrowableStielhand] = m24
		}

		if throwableImages[ThrowableRGD5] == nil {
			rgd := ebiten.NewImage(24, 30)
			vector.DrawFilledCircle(rgd, 12, 17, 9, color.NRGBA{R: 0x55, G: 0x63, B: 0x31, A: 0xff}, true)
			vector.DrawFilledRect(rgd, 8, 4, 8, 7, color.NRGBA{R: 0x38, G: 0x3c, B: 0x2c, A: 0xff}, true)
			throwableImages[ThrowableRGD5] = rgd
		}

		if throwableImages[ThrowableMolotov] == nil {
			molotov := ebiten.NewImage(18, 42)
			vector.DrawFilledRect(molotov, 6, 3, 6, 11, color.NRGBA{R: 0x4c, G: 0x28, B: 0x18, A: 0xff}, true)
			vector.DrawFilledCircle(molotov, 9, 27, 8, color.NRGBA{R: 0x8a, G: 0xb6, B: 0xa7, A: 0xc8}, true)
			vector.DrawFilledRect(molotov, 3, 20, 12, 10, color.NRGBA{R: 0xb5, G: 0x46, B: 0x19, A: 0xd0}, true)
			vector.DrawFilledCircle(molotov, 9, 2, 4, color.NRGBA{R: 0xff, G: 0x70, B: 0x0c, A: 0xff}, true)
			throwableImages[ThrowableMolotov] = molotov
		}
	})
}

func loadGeneratedThrowableImage(filename string) *ebiten.Image {
	src := decodeOriginalPNGIn("custom", "throwables", filename)
	if src == nil {
		return nil
	}
	bounds, ok := alphaBounds(src)
	if !ok || bounds.Empty() {
		return nil
	}
	// Strip the transparent generation canvas before uploading the texture.
	// This keeps memory use small and makes all later fit calculations operate
	// on the visible sprite rather than its original square padding.
	trimmed := image.NewNRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(trimmed, trimmed.Bounds(), src, bounds.Min, draw.Src)
	return ebiten.NewImageFromImage(trimmed)
}

// drawThrowableArt fits the throwable's sprite (the original dynamite or the
// generated grenade art) into inner.
func (g *Game) drawThrowableArt(dst *ebiten.Image, kind int, inner Rect) {
	if dst == nil || inner.W <= 0 || inner.H <= 0 || kind < 0 || kind >= throwableTypeCount {
		return
	}
	if isUtilityThrowable(kind) {
		drawToonFit(dst, utilityThrowableID(kind), utilityThrowableArt(kind), inner, 1)
		return
	}
	ensureThrowableVisuals()
	if kind == ThrowableDynamite {
		art := throwableDynamiteSetupArt
		if g != nil && g.assets != nil && g.assets.Grenade != nil {
			art = g.assets.Grenade
		}
		if art != nil {
			drawSetupThumbFit(dst, art, inner, 1)
			return
		}
		drawSourceMenuText(dst, "T", menuFontCondensedExtraBold, 12, color.Black, inner.X+6, inner.Y+3)
		return
	}
	img := throwableImages[kind]
	if img == nil {
		return
	}
	w, h := float64(img.Bounds().Dx()), float64(img.Bounds().Dy())
	if w <= 0 || h <= 0 {
		return
	}
	s := math.Min(inner.W/w, inner.H/h)
	op := &ebiten.DrawImageOptions{}
	applySourceRenderQuality(op)
	op.GeoM.Scale(s, s)
	op.GeoM.Translate(inner.X+(inner.W-w*s)/2, inner.Y+(inner.H-h*s)/2)
	dst.DrawImage(img, op)
}

func throwableGameplaySize(kind int) (float64, float64) {
	switch normalizedThrowableType(kind) {
	case ThrowableMk2, ThrowableF1:
		return 34, 44
	case ThrowableStielhand:
		return 62, 28
	case ThrowableRGD5:
		return 34, 42
	case ThrowableMolotov:
		return 31, 58
	case ThrowableShock, ThrowableFlashbang, ThrowableSmoke, ThrowableTearGas:
		return 32, 44
	default:
		return 40, 48
	}
}

func (g *Game) drawThrowable(screen *ebiten.Image, gr Grenade) {
	kind := normalizedThrowableType(gr.Type)
	if kind == ThrowableDynamite && g.assets.Grenade != nil {
		drawSourceRasterRot(screen, g.assets.Grenade, g.worldX(gr.X), g.worldY(gr.Y), .8, .8, gr.Rotation, 1)
		return
	}
	if isUtilityThrowable(kind) {
		art := utilityThrowableArt(kind)
		maxW, maxH := throwableGameplaySize(kind)
		k := math.Min(maxW/art.W, maxH/art.H)
		var place ebiten.GeoM
		place.Scale(k, k)
		place.Rotate(gr.Rotation * math.Pi / 180)
		place.Translate(g.worldX(gr.X), g.worldY(gr.Y))
		drawToonAt(screen, utilityThrowableID(kind), art, art.W/2, art.H/2, place, 1)
		return
	}
	ensureThrowableVisuals()
	img := throwableImages[kind]
	if img == nil {
		return
	}
	op := &ebiten.DrawImageOptions{}
	w, h := float64(img.Bounds().Dx()), float64(img.Bounds().Dy())
	op.GeoM.Translate(-w/2, -h/2)
	maxW, maxH := throwableGameplaySize(kind)
	scale := math.Min(maxW/w, maxH/h)
	op.GeoM.Scale(scale, scale)
	op.GeoM.Rotate(gr.Rotation * math.Pi / 180)
	op.GeoM.Translate(g.worldX(gr.X), g.worldY(gr.Y))
	screen.DrawImage(img, op)
}

func isUtilityThrowable(kind int) bool {
	switch kind {
	case ThrowableShock, ThrowableFlashbang, ThrowableSmoke, ThrowableTearGas:
		return true
	}
	return false
}

// throwableKeys are the i18n keys of the throwables (throw.<key>.name in
// i18n/en.arsenal.json), indexed by kind.
var throwableKeys = [throwableTypeCount]string{
	ThrowableDynamite:  "dynamite",
	ThrowableMk2:       "mk2",
	ThrowableF1:        "f1",
	ThrowableStielhand: "m24",
	ThrowableRGD5:      "rgd5",
	ThrowableMolotov:   "molotov",
	ThrowableShock:     "shock",
	ThrowableFlashbang: "flashbang",
	ThrowableSmoke:     "smoke",
	ThrowableTearGas:   "tear_gas",
}

// throwableDisplayName is the translated name of a throwable kind
// (throwableName keeps the English profile name).
func throwableDisplayName(kind int) string {
	return tr("throw." + throwableKeys[normalizedThrowableType(kind)] + ".name")
}

// throwableBehaviorDisplay is the short stat line the gun library shows
// (throwableBehaviorLabel, translated).
func throwableBehaviorDisplay(kind int) string {
	switch throwableProfileFor(kind).Behavior {
	case throwableBehaviorIgnite:
		return tr("throw.behavior.ignite")
	case throwableBehaviorShock:
		return tr("throw.behavior.shock")
	case throwableBehaviorFlash:
		return tr("throw.behavior.flash")
	case throwableBehaviorSmoke:
		return tr("throw.behavior.smoke")
	case throwableBehaviorTearGas:
		return tr("throw.behavior.tear_gas")
	}
	return ""
}
