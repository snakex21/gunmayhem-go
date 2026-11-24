package game

import (
	"fmt"
	"image/color"
	"sort"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/ebitenutil"
)

// Art-shot step: every weapon's whole timeline (reload / bolt / pump cycles)
// held by player-coloured characters, so a hand that ignores the body colour
// is visible at a glance. Detailed sheets for the GM2 guns with a source
// `gunhand` (bolt / pump hand baked into the gun timeline) and overview pages
// for the whole arsenal.

var weaponHandShotChars = []artChar{
	{"GM1 blue", false, 2, 1, 3, 1},
	{"GM1 red", false, 6, 6, 12, 3},
	{"GM2 blue", true, 15, 4, 7, 5},
	{"GM2 green", true, 19, 9, 15, 2},
}

func allHandShotWeaponNumbers() []int {
	var out []int
	for n := range weaponCatalog {
		out = append(out, n)
	}
	for n := range developedWeaponCatalog {
		if _, dup := weaponCatalog[n]; !dup {
			out = append(out, n)
		}
	}
	sort.Ints(out)
	return out
}

func drawHandShotPlayer(g *Game, dst *ebiten.Image, c artChar, pose artPose, number, frame int, x, y float64) {
	p := posedPlayer(g, c, abilityNone, pose)
	p.Weapon = NewWeapon(number)
	p.Weapon.Alpha = 1
	p.Weapon.Frame = frame
	p.updateSourceVisualState()
	p.X, p.Y = x, y
	g.drawPlayer(dst, p)
}

func (r *artShotRunner) shootWeaponHands() error {
	g := New()
	g.assets.EnsureGameplay()
	const cellW, cellH = 110, 80
	bg := color.NRGBA{R: 0x9b, G: 0xb7, B: 0xc9, A: 0xff}

	// Detailed: every frame, four characters, both facings.
	for _, n := range []int{79, 80, 81, 84} {
		frames := weaponTimeline(n).TotalFrames
		rows := len(weaponHandShotChars) * 2
		img := ebiten.NewImage(cellW*frames, cellH*rows)
		img.Fill(bg)
		for ci, c := range weaponHandShotChars {
			for fi, pose := range []artPose{artPoses[0], artPoses[1]} {
				row := ci*2 + fi
				for f := 0; f < frames; f++ {
					drawHandShotPlayer(g, img, c, pose, n, f, float64(f*cellW+cellW/2), float64(row*cellH+cellH-10))
				}
			}
		}
		big := zoomed(img, img.Bounds(), 2)
		for f := 0; f < frames; f++ {
			ebitenutil.DebugPrintAt(big, fmt.Sprint(f), f*cellW*2+4, 2)
		}
		if err := r.save(fmt.Sprintf("hands_weapon_%03d.png", n), big); err != nil {
			return err
		}
	}

	// Overview: all weapons, up to 24 timeline frames each, GM1 blue facing
	// right and GM2 blue facing left.
	all := allHandShotWeaponNumbers()
	const perPage, maxCols = 16, 24
	for page := 0; page*perPage < len(all); page++ {
		end := min(len(all), (page+1)*perPage)
		nums := all[page*perPage : end]
		img := ebiten.NewImage(cellW*maxCols, cellH*2*len(nums))
		img.Fill(bg)
		for wi, n := range nums {
			frames := weaponTimeline(n).TotalFrames
			step := 1
			if frames > maxCols {
				step = (frames + maxCols - 1) / maxCols
			}
			for col, f := 0, 0; f < frames && col < maxCols; col, f = col+1, f+step {
				x := float64(col*cellW + cellW/2)
				drawHandShotPlayer(g, img, weaponHandShotChars[0], artPoses[0], n, f, x, float64(wi*2*cellH+cellH-10))
				drawHandShotPlayer(g, img, weaponHandShotChars[2], artPoses[1], n, f, x, float64(wi*2*cellH+2*cellH-10))
			}
			ebitenutil.DebugPrintAt(img, fmt.Sprint(n), 2, wi*2*cellH+2)
		}
		if err := r.save(fmt.Sprintf("hands_all_%02d.png", page), img); err != nil {
			return err
		}
	}
	return nil
}
