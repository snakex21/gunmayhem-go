package game

import (
	"fmt"
	"image/color"
	"os"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/ebitenutil"
)

// Art-shot step: the play-test "too big / badly held" weapons next to source
// and added references of the same class, held by a GM1 and a GM2 character
// at gameplay scale (frame 0, both facings), zoomed 3x. Run alone with
// GUNMAYHEM_ART_STEP=scale (the full art-shot run includes it too).

var weaponScaleShotRows = [][]int{
	{1, 2, 181, 180, 98, 233},     // handguns vs flare / nail gun
	{12, 22, 114, 117, 118, 113},  // SMGs vs Skorpion / PP-2000
	{10, 177, 178, 179, 189, 185}, // rifle, bows, portal, energy
	{65, 187, 188, 232, 87, 89},   // LMG / flamethrowers / launchers
}

func (r *artShotRunner) shootWeaponScale() error {
	g := New()
	g.assets.EnsureGameplay()
	const cellW, cellH = 110, 86
	cols := 0
	for _, row := range weaponScaleShotRows {
		cols = max(cols, len(row))
	}
	img := ebiten.NewImage(cellW*cols, cellH*4*len(weaponScaleShotRows))
	img.Fill(color.NRGBA{R: 0x9b, G: 0xb7, B: 0xc9, A: 0xff})
	for ri, row := range weaponScaleShotRows {
		for ci, n := range row {
			x := float64(ci*cellW + cellW/2)
			y := float64(ri * 4 * cellH)
			drawHandShotPlayer(g, img, weaponHandShotChars[0], artPoses[0], n, 0, x, y+cellH-8)
			drawHandShotPlayer(g, img, weaponHandShotChars[2], artPoses[1], n, 0, x, y+2*cellH-8)
			drawAimShotPlayer(g, img, weaponHandShotChars[0], 1, n, x, y+3*cellH-8)
			drawAimShotPlayer(g, img, weaponHandShotChars[2], -1, n, x, y+4*cellH-8)
		}
	}
	big := zoomed(img, img.Bounds(), 3)
	for ri, row := range weaponScaleShotRows {
		for ci, n := range row {
			ebitenutil.DebugPrintAt(big, fmt.Sprintf("%d %s", n, weaponDisplayName(n)), ci*cellW*3+4, ri*4*cellH*3+2)
		}
	}
	// Projectiles at gameplay size next to a held nail gun: arrow / bolt vs nail.
	proj := ebiten.NewImage(cellW*2, cellH)
	proj.Fill(color.NRGBA{R: 0x9b, G: 0xb7, B: 0xc9, A: 0xff})
	drawAimShotPlayer(g, proj, weaponHandShotChars[0], 1, 180, 30, cellH-8)
	ensureDevelopedProjectileVisuals()
	for i, im := range []*ebiten.Image{developedBoltImage, nailProjectileImage()} {
		op := &ebiten.DrawImageOptions{}
		op.GeoM.Translate(float64(90+i*60), 38)
		proj.DrawImage(im, op)
	}
	if err := r.save("projectile_nail.png", zoomed(proj, proj.Bounds(), 4)); err != nil {
		return err
	}
	name := "weapon_scale.png"
	if tag := os.Getenv("GUNMAYHEM_ART_TAG"); tag != "" {
		name = "weapon_scale_" + tag + ".png"
	}
	return r.save(name, big)
}

// drawAimShotPlayer draws the shooting pose (the hands and gun on the
// weapon's WeaponPose, rotation 0), the pose every shot is fired from.
func drawAimShotPlayer(g *Game, dst *ebiten.Image, c artChar, facing, number int, x, y float64) {
	p := posedPlayer(g, c, abilityNone, artPoses[0])
	p.Facing = facing
	p.Weapon = NewWeapon(number)
	p.Weapon.Alpha = 1
	pose := poseForWeapon(number)
	p.VisualHand1ChildX, p.VisualHand1ChildY = pose.ShootX, pose.ShootY
	p.VisualHand2ChildX, p.VisualHand2ChildY = pose.HandX, pose.HandY
	p.VisualGunX, p.VisualGunY, p.VisualGunRotation = pose.ShootX, pose.ShootY, 0
	p.X, p.Y = x, y
	g.drawPlayer(dst, p)
}
