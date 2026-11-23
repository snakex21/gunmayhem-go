package game

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/ebitenutil"
)

// Art review harness. `GUNMAYHEM_ART_SHOTS=<dir> go test ./internal/game -run XXX`
// opens a tiny window (ReadPixels needs the running loop), renders the menu
// screens and gameplay close-ups that show the procedural art, writes PNGs to
// <dir> and exits. It is a developer tool, not a test: without the variable
// TestMain runs the normal suite.

func runArtShotsIfRequested() {
	dir := os.Getenv("GUNMAYHEM_ART_SHOTS")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	ebiten.SetWindowSize(320, 200)
	ebiten.SetWindowTitle("art shots")
	shots := &artShotRunner{dir: dir}
	if err := ebiten.RunGame(shots); err != nil && err != ebiten.Termination {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if shots.err != nil {
		fmt.Fprintln(os.Stderr, shots.err)
		os.Exit(1)
	}
	os.Exit(0)
}

type artShotRunner struct {
	dir  string
	err  error
	done bool
}

func (r *artShotRunner) Layout(int, int) (int, int) { return 320, 200 }
func (r *artShotRunner) Draw(*ebiten.Image)         {}
func (r *artShotRunner) Update() error {
	if r.done {
		return ebiten.Termination
	}
	r.done = true
	r.err = r.shootAll()
	return nil
}

func (r *artShotRunner) save(name string, img *ebiten.Image) error {
	b := img.Bounds()
	pix := make([]byte, 4*b.Dx()*b.Dy())
	img.ReadPixels(pix)
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	copy(out.Pix, pix)
	f, err := os.Create(filepath.Join(r.dir, name))
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, out)
}

// zoomed copies a region of src into a new image scaled by k (nearest, so
// the real gameplay pixels stay visible).
func zoomed(src *ebiten.Image, region image.Rectangle, k int) *ebiten.Image {
	out := ebiten.NewImage(region.Dx()*k, region.Dy()*k)
	op := &ebiten.DrawImageOptions{}
	op.GeoM.Scale(float64(k), float64(k))
	out.DrawImage(src.SubImage(region).(*ebiten.Image), op)
	return out
}

func (r *artShotRunner) shootAll() error {
	steps := []func() error{r.shootSheets, r.shootLoadout, r.shootLibrary, r.shootGearPoses, r.shootThrowablesInFlight, r.shootWorldItems}
	for _, s := range steps {
		if err := s(); err != nil {
			return err
		}
	}
	return nil
}

func (r *artShotRunner) shootLoadout() error {
	g := New()
	g.screen = screenCustomGame
	g.customOnlineMode = false
	g.customNetworkOpen = false
	g.setCustomV2Page(customPagePlayers)
	if g.customPlayers[0].Type == 0 {
		g.customPlayers[0].Type = 2
	}
	g.runCustomLocalUpdate(uiInput{})
	g.openCustomLoadout(0)
	screen := ebiten.NewImage(ScreenWidth, ScreenHeight)
	for _, tab := range []struct {
		tab  int
		name string
		cfg  func()
	}{
		{loadoutTabThrowable, "loadout_throwable.png", func() { g.customPlayers[0].Throwable = ThrowableFlashbang }},
		{loadoutTabGear, "loadout_gear.png", func() { g.customPlayers[0].Ability = abilityGasMask }},
		{loadoutTabPerk, "loadout_perk.png", func() {}},
		{loadoutTabWeapon, "loadout_weapon.png", func() {}},
	} {
		tab.cfg()
		g.customLoadoutTab = tab.tab
		g.runCustomLocalUpdate(uiInput{X: -10, Y: -10})
		g.runCustomLocalUpdate(uiInput{X: -10, Y: -10})
		screen.Clear()
		g.drawMenu(screen)
		if err := r.save(tab.name, screen); err != nil {
			return err
		}
	}
	return nil
}

func (r *artShotRunner) shootLibrary() error {
	g := New()
	g.screen = screenGunLibrary
	screen := ebiten.NewImage(ScreenWidth, ScreenHeight)
	for view, name := range map[int]string{
		gunLibraryViewThrowables: "library_throwables.png",
		gunLibraryViewGear:       "library_gear.png",
		gunLibraryViewPowerups:   "library_powerups.png",
	} {
		g.setGunLibraryView(view)
		g.runGunLibraryUpdate(uiInput{X: -10, Y: -10})
		g.runGunLibraryUpdate(uiInput{X: -10, Y: -10})
		screen.Clear()
		g.drawMenu(screen)
		if err := r.save(name, screen); err != nil {
			return err
		}
	}
	return nil
}

type artPose struct {
	name   string
	facing int
	vy     float64
	ticks  int
	head   int
}

var artPoses = []artPose{
	{"idle R", 1, 0, 20, 5},
	{"idle L", -1, 0, 20, 30},
	{"jump R", 1, -6, 6, 12},
	{"jump L", -1, -6, 14, 44},
	{"fall R", 1, 6, 10, 20},
	{"fall L", -1, 6, 3, 50},
	{"land R", 1, 0, 3, 8},
}

type artChar struct {
	name                    string
	gm2                     bool
	color, shirt, hat, eyes int
}

var artChars = []artChar{
	{"GM1", false, 1, 1, 3, 1},
	{"GM1b", false, 4, 6, 12, 3},
	{"GM2", true, 3, 4, 7, 5},
	{"GM2b", true, 9, 9, 15, 2},
}

func posedPlayer(g *Game, c artChar, gear int, pose artPose) *Player {
	p := NewPlayer(1, g.arena)
	p.Active = true
	p.Facing = pose.facing
	p.PlayerScale = 0.8
	p.PlayerColor, p.ShirtNumber, p.HatNumber, p.EyeNumber = c.color, c.shirt, c.hat, c.eyes
	p.UseGM2Cosmetics = c.gm2
	p.AbilityNumber = gear
	p.Alpha = 1
	p.Weapon = NewWeapon(1)
	p.Weapon.Alpha = 1
	p.HeadFrame = pose.head
	// Settle into the pose with the source visual easing.
	p.VY = 0
	for i := 0; i < 20; i++ {
		p.advanceHeadTimeline(g.assets.HeadTimeline)
		p.updateSourceVisualState()
	}
	p.VY = pose.vy
	for i := 0; i < pose.ticks; i++ {
		p.advanceHeadTimeline(g.assets.HeadTimeline)
		p.updateSourceVisualState()
	}
	return p
}

func (r *artShotRunner) shootGearPoses() error {
	g := New()
	g.assets.EnsureGameplay()
	gears := []int{abilityNone, abilityFlashGoggles, abilityThermalGoggles, abilityGasMask, abilityKevlar, abilityBallisticShield}
	const cellW, cellH = 70, 100
	for _, c := range artChars {
		img := ebiten.NewImage(cellW*len(artPoses), cellH*len(gears))
		img.Fill(color.NRGBA{R: 0x9b, G: 0xb7, B: 0xc9, A: 0xff})
		for gi, gear := range gears {
			for pi, pose := range artPoses {
				p := posedPlayer(g, c, gear, pose)
				p.X = float64(pi*cellW + cellW/2)
				p.Y = float64(gi*cellH + cellH - 12)
				g.drawPlayer(img, p)
			}
		}
		big := zoomed(img, img.Bounds(), 3)
		for pi, pose := range artPoses {
			ebitenutil.DebugPrintAt(big, pose.name, pi*cellW*3+4, 2)
		}
		if err := r.save(fmt.Sprintf("ingame_gear_%s.png", c.name), big); err != nil {
			return err
		}
	}
	return nil
}

func (r *artShotRunner) shootThrowablesInFlight() error {
	g := New()
	g.assets.EnsureGameplay()
	const cell = 60
	rots := []float64{0, 40, 90, 160, 230, 300}
	img := ebiten.NewImage(cell*len(rots), cell*throwableTypeCount)
	img.Fill(color.NRGBA{R: 0x9b, G: 0xb7, B: 0xc9, A: 0xff})
	for kind := 0; kind < throwableTypeCount; kind++ {
		for i, rot := range rots {
			g.drawThrowable(img, Grenade{X: float64(i*cell + cell/2), Y: float64(kind*cell + cell/2), Rotation: rot, Type: kind})
		}
	}
	return r.save("throwables_in_flight.png", zoomed(img, img.Bounds(), 3))
}

func (r *artShotRunner) shootWorldItems() error {
	g := New()
	g.assets.EnsureGameplay()
	img := ebiten.NewImage(420, 110)
	img.Fill(color.NRGBA{R: 0x9b, G: 0xb7, B: 0xc9, A: 0xff})
	for i, kind := range []int{powerupAkimbo, powerupBallisticShield, powerupSlowMo} {
		if icon := arsenal2PowerupIcon(kind); icon != nil {
			drawSourceRaster(img, icon, float64(40+i*70), 30, 1, 1, 1)
		}
		if icon := g.assets.PowerupIcons[i+1]; icon != nil {
			drawSourceRaster(img, icon, float64(40+i*70), 80, 1, 1, 1)
		}
	}
	// Held weapons: bat, leaf blower, harpoon gun.
	for i, w := range []int{weaponBaseballBat, weaponLeafBlower, weaponHarpoonGun} {
		p := posedPlayer(g, artChars[0], abilityNone, artPoses[0])
		p.Weapon = NewWeapon(w)
		p.Weapon.Alpha = 1
		p.X, p.Y = float64(250+i*60), 100
		g.drawPlayer(img, p)
	}
	if bolt := harpoonProjectileImage(); bolt != nil {
		op := &ebiten.DrawImageOptions{}
		op.GeoM.Translate(200, 10)
		img.DrawImage(bolt, op)
	}
	return r.save("world_items.png", zoomed(img, img.Bounds(), 3))
}

// shootSheets draws the menu art large next to the original sprites.
func (r *artShotRunner) shootSheets() error {
	g := New()
	g.assets.EnsureGameplay()
	img := ebiten.NewImage(10*130, 220)
	img.Fill(color.NRGBA{R: 0xf0, G: 0xf0, B: 0xea, A: 0xff})
	for kind := 0; kind < throwableTypeCount; kind++ {
		g.drawThrowableArt(img, kind, Rect{X: float64(kind*130 + 5), Y: 10, W: 120, H: 200})
	}
	if err := r.save("sheet_throwables.png", img); err != nil {
		return err
	}
	abil := selectableAbilityNumbers()
	img = ebiten.NewImage(len(abil)*110, 190)
	img.Fill(color.NRGBA{R: 0xf0, G: 0xf0, B: 0xea, A: 0xff})
	for i, a := range abil {
		drawAbilityArt(img, a, Rect{X: float64(i*110 + 5), Y: 5, W: 100, H: 100}, 1)
		drawAbilityArt(img, a, Rect{X: float64(i*110 + 5), Y: 115, W: 48, H: 48}, 1)
		drawAbilityIcon(img, a, float64(i*110+75), 140, 5.5, 1)
	}
	return r.save("sheet_abilities.png", img)
}
