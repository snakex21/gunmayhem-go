package game

import (
	"image/color"
	"math"
	"sync"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/ebitenutil"
)

// slowmo_visuals.go: SLOW-MO feedback — the hourglass powerup icon, a cool
// desaturating tint with a blue vignette over the arena, and the top-centre
// timer bar.

var (
	slowMoVignetteOnce sync.Once
	slowMoVignette     *ebiten.Image
)

// slowMoVignetteImage is a screen-sized radial darkening in deep blue,
// transparent in the middle.
func slowMoVignetteImage() *ebiten.Image {
	slowMoVignetteOnce.Do(func() {
		const w, h = ScreenWidth, ScreenHeight
		pix := make([]byte, w*h*4)
		for y := 0; y < h; y++ {
			ny := (float64(y)+0.5)/h*2 - 1
			for x := 0; x < w; x++ {
				nx := (float64(x)+0.5)/w*2 - 1
				d := math.Sqrt(nx*nx*0.85 + ny*ny)
				a := (d - 0.62) / 0.6
				if a <= 0 {
					continue
				}
				if a > 1 {
					a = 1
				}
				a = a * a * 0.62
				i := (y*w + x) * 4
				// Premultiplied RGBA.
				pix[i] = byte(8 * a)
				pix[i+1] = byte(22 * a)
				pix[i+2] = byte(64 * a)
				pix[i+3] = byte(255 * a)
			}
		}
		img := ebiten.NewImage(w, h)
		img.WritePixels(pix)
		slowMoVignette = img
	})
	return slowMoVignette
}

// drawSlowMoOverlay tints the arena while the match runs slowed: a grey-blue
// wash (it pulls the colours towards grey) and the blue vignette.
func (g *Game) drawSlowMoOverlay(screen *ebiten.Image) {
	a := g.slowMoFeedbackAlpha()
	if a <= 0 {
		return
	}
	ebitenutil.DrawRect(screen, 0, 0, ScreenWidth, ScreenHeight, color.NRGBA{R: 104, G: 124, B: 160, A: uint8(70 * a)})
	op := &ebiten.DrawImageOptions{}
	op.ColorScale.ScaleAlpha(float32(a))
	screen.DrawImage(slowMoVignetteImage(), op)
}

// slowMoBarRect is the top-centre timer bar (below the Chaos banner when
// that is on screen).
func (g *Game) slowMoBarRect() Rect {
	const w, h = 236.0, 30.0
	y := 70.0
	if g.customChaosEnabled && g.chaosCurrentEffect != chaosEffectNone {
		y = 158
	}
	return Rect{X: (ScreenWidth - w) / 2, Y: y, W: w, H: h}
}

// drawSlowMoBar draws "SLOW-MO" with the time left as a draining bar.
func (g *Game) drawSlowMoBar(screen *ebiten.Image) {
	a := g.slowMoFeedbackAlpha()
	if a <= 0 {
		return
	}
	r := g.slowMoBarRect()
	panel := withAlpha(color.NRGBA{R: 0x12, G: 0x1a, B: 0x2c, A: 0xff}, 0.86*a)
	accent := withAlpha(color.NRGBA{R: 0x7c, G: 0xd4, B: 0xff, A: 0xff}, a)
	track := withAlpha(color.NRGBA{R: 0x2a, G: 0x3a, B: 0x55, A: 0xff}, a)
	ebitenutil.DrawRect(screen, r.X, r.Y, r.W, r.H, panel)
	ebitenutil.DrawRect(screen, r.X, r.Y, r.W, 3, accent)
	drawToonFit(screen, "pu.slowmo", hourglassArt, Rect{X: r.X + 5, Y: r.Y + 4, W: 24, H: 24}, a)
	drawSourceMenuText(screen, tr("slowmo.banner"), menuFontCondensedExtraBold, 15, withAlpha(color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}, a), r.X+32, r.Y+7)
	barX, barW := r.X+110, r.W-122
	ebitenutil.DrawRect(screen, barX, r.Y+12, barW, 8, track)
	left := float64(g.slowMo.left) / slowMoRealTicks
	ebitenutil.DrawRect(screen, barX, r.Y+12, barW*math.Max(0, math.Min(1, left)), 8, accent)
}
