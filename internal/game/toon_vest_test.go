package game

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/hajimehoshi/ebiten/v2"
)

// Pixel checks need ReadPixels, which ebiten only allows inside a running
// game loop. TestWornVestPixels re-runs this test binary with
// GUNMAYHEM_GPU_CHECKS=1; TestMain then runs gpuChecks inside a tiny,
// unfocused window and exits with their result.

var gpuChecks = []struct {
	name string
	fn   func() error
}{
	{"vest inside the body silhouette", checkVestInsideBody},
	{"vest under the head, gun and front hand", checkVestDrawOrder},
}

func runGPUChecksIfRequested() {
	if os.Getenv("GUNMAYHEM_GPU_CHECKS") != "1" {
		return
	}
	ebiten.SetWindowSize(64, 48)
	ebiten.SetWindowTitle("gpu checks")
	ebiten.SetWindowPosition(-2000, -2000)
	r := &gpuCheckRunner{}
	if err := ebiten.RunGameWithOptions(r, &ebiten.RunGameOptions{InitUnfocused: true}); err != nil && err != ebiten.Termination {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if r.failed {
		os.Exit(1)
	}
	fmt.Println("GPU CHECKS OK")
	os.Exit(0)
}

type gpuCheckRunner struct {
	done, failed bool
}

func (r *gpuCheckRunner) Layout(int, int) (int, int) { return 64, 48 }
func (r *gpuCheckRunner) Draw(*ebiten.Image)         {}
func (r *gpuCheckRunner) Update() error {
	if r.done {
		return ebiten.Termination
	}
	r.done = true
	for _, c := range gpuChecks {
		if err := c.fn(); err != nil {
			fmt.Fprintf(os.Stderr, "FAIL %s: %v\n", c.name, err)
			r.failed = true
		}
	}
	return nil
}

func TestWornVestPixels(t *testing.T) {
	if testing.Short() {
		t.Skip("opens a window for GPU readback")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), "GUNMAYHEM_GPU_CHECKS=1", "GUNMAYHEM_ART_SHOTS=")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "GPU CHECKS OK") {
		t.Fatalf("GPU pixel checks failed: %v\n%s", err, out)
	}
}

// vestCase is one rendered situation of a kevlar wearer.
type vestCase struct {
	name string
	p    *Player
}

// vestCases covers every pose source the torso has (it only moves with
// VisualBodyY, facing and scale) plus the hand / gun states drawn over it:
// idle, walk, aim, jump, fall, land, reload / throw weapon frames, burn
// panic, shield in front and on the back, GM1 and GM2 bodies, every scale.
func vestCases(g *Game) []vestCase {
	var out []vestCase
	scales := []float64{0.8, 1, 1.3450927734375}
	for ci, c := range artChars {
		for pi, pose := range artPoses {
			for si, s := range scales {
				p := posedPlayer(g, c, abilityKevlar, pose)
				p.PlayerScale = s
				p.Weapon = NewWeapon(1 + (ci+pi+si)%9)
				p.Weapon.Alpha = 1
				switch (pi + si) % 6 {
				case 1: // walking, aiming
					p.WalkAnim, p.IdleTime = 1+pi%2, 0
					p.updateSourceVisualState()
				case 2: // reload / throw: mid weapon timeline
					p.Weapon.Frame = 45
				case 3: // burn panic flail
					p.BurnTime = 60
					p.updateSourceVisualState()
				case 4: // ballistic shield (front or back by weapon)
					p.ShieldGearPickup = true
				case 5:
					p.ShieldGearPickup = true
					p.Weapon = NewWeapon(3)
					p.Weapon.Alpha = 1
				}
				out = append(out, vestCase{fmt.Sprintf("%s/%s/x%.2f", c.name, pose.name, s), p})
			}
		}
	}
	// Loadout preview pose, both facings, extreme body bob values.
	for _, facing := range []int{1, -1} {
		for _, bodyY := range []float64{-70, -60, -55} {
			cfg := CustomPlayerConfig{Color: 4, Shirt: 6, Hat: 2, Eyes: 1, Gun: 1}
			p := NewPlayer(1, g.arena)
			p.Active, p.Alpha, p.Facing, p.PlayerScale = true, 1, facing, 1
			p.PlayerColor, p.ShirtNumber, p.HatNumber, p.EyeNumber = cfg.Color, cfg.Shirt, cfg.Hat, cfg.Eyes
			p.AbilityNumber = abilityKevlar
			p.Weapon = NewWeapon(1)
			p.Weapon.Alpha = 1
			pose := poseForWeapon(1)
			p.VisualBodyY, p.VisualEyesY = bodyY, -46
			p.VisualHand1X, p.VisualHand1Y = 0, -35
			p.VisualHand2X, p.VisualHand2Y = 0, -25
			p.VisualHand1ChildX, p.VisualHand1ChildY = pose.ShootX, pose.ShootY
			p.VisualGunX, p.VisualGunY = pose.ShootX, pose.ShootY
			out = append(out, vestCase{fmt.Sprintf("loadout f%d body%v", facing, bodyY), p})
		}
	}
	return out
}

const vestCheckW, vestCheckH = 160, 160

func placeForCheck(p *Player) {
	p.X, p.Y = vestCheckW/2, vestCheckH-24
}

func readAlphaRGBA(img *ebiten.Image) []byte {
	pix := make([]byte, 4*img.Bounds().Dx()*img.Bounds().Dy())
	img.ReadPixels(pix)
	return pix
}

// checkVestInsideBody: the vest layer alone never covers a pixel the torso +
// shirt rasters (drawn exactly as drawPlayerBody draws them) leave empty, and
// it is never more opaque than the body under it.
func checkVestInsideBody() error {
	g := New()
	g.assets.EnsureGameplay()
	vest := ebiten.NewImage(vestCheckW, vestCheckH)
	body := ebiten.NewImage(vestCheckW, vestCheckH)
	for _, c := range vestCases(g) {
		p := c.p
		placeForCheck(p)
		torso, _, shirt := g.playerBodyRasters(p)
		vest.Clear()
		body.Clear()
		g.drawWornVest(vest, p, torso, shirt)
		drawPlayerPart(body, torso, p, 0, p.VisualBodyY+25.3)
		drawPlayerPart(body, shirt, p, 0, p.VisualBodyY+26.1)
		vp, bp := readAlphaRGBA(vest), readAlphaRGBA(body)
		covered := 0
		for i := 3; i < len(vp); i += 4 {
			if vp[i] == 0 {
				continue
			}
			covered++
			if bp[i] == 0 || int(vp[i]) > int(bp[i])+2 {
				x, y := (i/4)%vestCheckW, (i/4)/vestCheckW
				return fmt.Errorf("%s: vest alpha %d over body alpha %d at (%d,%d)", c.name, vp[i], bp[i], x, y)
			}
		}
		if covered < 150 {
			return fmt.Errorf("%s: vest covers only %d pixels", c.name, covered)
		}
	}
	return nil
}

// checkVestDrawOrder: rendering the whole player with and without kevlar
// differs only where the vest is, and never where the head, the gun or the
// front hand is opaque (they stay on top like the source layering).
func checkVestDrawOrder() error {
	g := New()
	g.assets.EnsureGameplay()
	with := ebiten.NewImage(vestCheckW, vestCheckH)
	without := ebiten.NewImage(vestCheckW, vestCheckH)
	front := ebiten.NewImage(vestCheckW, vestCheckH)
	vest := ebiten.NewImage(vestCheckW, vestCheckH)
	for _, c := range vestCases(g) {
		p := c.p
		placeForCheck(p)
		torso, _, shirt := g.playerBodyRasters(p)
		with.Clear()
		without.Clear()
		front.Clear()
		vest.Clear()
		g.drawPlayer(with, p)
		bare := *p
		bare.AbilityNumber = abilityNone
		g.drawPlayer(without, &bare)
		g.drawWornVest(vest, p, torso, shirt)
		// Layers drawn after the vest that can overlap the chest.
		g.drawGun(front, p)
		drawPlayerPartAlpha(front, g.playerHandRaster(p), p,
			p.VisualHand1X+p.VisualHand1ChildX, p.VisualHand1Y+p.VisualHand1ChildY, p.VisualHand1Alpha)
		wp, np, fp, vp := readAlphaRGBA(with), readAlphaRGBA(without), readAlphaRGBA(front), readAlphaRGBA(vest)
		diff, frontPx := 0, 0
		for i := 0; i < len(wp); i += 4 {
			if fp[i+3] == 255 {
				frontPx++
			}
			// Opaque layers on top may still let a rounding step of what
			// is under them through; anything visible is a real change.
			d := 0
			for j := 0; j < 4; j++ {
				if v := int(wp[i+j]) - int(np[i+j]); v > d {
					d = v
				} else if -v > d {
					d = -v
				}
			}
			if d <= 2 {
				continue
			}
			diff++
			x, y := (i/4)%vestCheckW, (i/4)/vestCheckW
			if vp[i+3] == 0 {
				return fmt.Errorf("%s: kevlar changed pixel (%d,%d) outside the vest", c.name, x, y)
			}
			if fp[i+3] == 255 {
				return fmt.Errorf("%s: vest drawn over the gun / front hand at (%d,%d): %v vs %v", c.name, x, y, wp[i:i+4], np[i:i+4])
			}
		}
		if diff == 0 {
			return fmt.Errorf("%s: kevlar not visible", c.name)
		}
		if frontPx == 0 {
			return errors.New(c.name + ": front layers not rendered")
		}
	}
	return nil
}

// The clipped vest is rendered once per torso / shirt / pixel scale and then
// reused for every pose, facing and frame.
func TestWornVestCacheReuse(t *testing.T) {
	g := New()
	g.assets.EnsureGameplay()
	p := posedPlayer(g, artChars[0], abilityKevlar, artPoses[0])
	torso, _, shirt := g.playerBodyRasters(p)
	a := renderWornVest(torso, shirt, 0.8)
	if a == nil || a != renderWornVest(torso, shirt, 0.801) {
		t.Fatal("same torso / shirt / scale must come from the cache")
	}
	if renderWornVest(torso, shirt, 1.3) == a {
		t.Fatal("another scale must render its own image")
	}
	other := posedPlayer(g, artChars[2], abilityKevlar, artPoses[0])
	ot, _, osh := g.playerBodyRasters(other)
	if renderWornVest(ot, osh, 0.8) == a {
		t.Fatal("another body must render its own image")
	}
	screen := ebiten.NewImage(ScreenWidth, ScreenHeight)
	before := len(vestCache)
	for i, pose := range artPoses {
		q := posedPlayer(g, artChars[0], abilityKevlar, pose)
		q.X, q.Y = float64(100+i*60), 300
		for f := 0; f < 10; f++ {
			q.VisualBodyY = -70 + float64(f)*1.5
			g.drawPlayer(screen, q)
		}
	}
	if len(vestCache) != before {
		t.Fatalf("poses / facings / bob grew the vest cache by %d", len(vestCache)-before)
	}
	// The vest image is bounded by the body rasters, never the old big box.
	reg := vestRegion(torso, shirt)
	if b := a.Img.Bounds(); float64(b.Dx()) > reg.W*a.K+3 || float64(b.Dy()) > reg.H*a.K+3 {
		t.Fatalf("vest image %v larger than the body region %v", b, reg)
	}
}
