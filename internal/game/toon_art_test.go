package game

import (
	"math"
	"testing"

	"github.com/hajimehoshi/ebiten/v2"
)

// allToonArts lists every cartoon drawing with its cache id.
func allToonArts() map[string]*toonArt {
	out := map[string]*toonArt{
		"wpn.bat": batArt, "wpn.blower": blowerArt, "proj.harpoon": boltArt,
		"pu.akimbo": akimboArt, "pu.slowmo": hourglassArt, "worn.vest": vestArt,
		"worn.shield.front": shieldFrontArt, "worn.shield.back": shieldBackArt,
	}
	for _, kind := range []int{ThrowableShock, ThrowableFlashbang, ThrowableSmoke, ThrowableTearGas} {
		out[utilityThrowableID(kind)] = utilityThrowableArt(kind)
	}
	for n, a := range gearIconArts {
		out[gearIconID(n)] = a
	}
	for n, a := range headGearArts {
		out[headGearID(n)] = a
	}
	for n, a := range abilityIconArts {
		out[abilityIconID(n)] = a
	}
	return out
}

func TestToonArtsRenderAtMenuAndGameplaySizes(t *testing.T) {
	for id, art := range allToonArts() {
		for _, k := range []float64{0.2, 0.8, 1, 2.5} {
			ti := renderToon(id, art, k)
			if ti == nil || ti.Img == nil {
				t.Fatalf("%s did not render at k=%v", id, k)
			}
			w, h := ti.Img.Bounds().Dx(), ti.Img.Bounds().Dy()
			if float64(w) < art.W*ti.K || float64(h) < art.H*ti.K {
				t.Fatalf("%s at k=%v: image %dx%d smaller than the design box", id, k, w, h)
			}
		}
	}
	for _, a := range selectableAbilityNumbers() {
		if abilityIconArts[a] == nil && gearIconArts[a] == nil {
			t.Fatalf("ability %d has no toon icon", a)
		}
	}
}

func TestToonCacheReusesRenderedImages(t *testing.T) {
	art := utilityThrowableArt(ThrowableFlashbang)
	id := utilityThrowableID(ThrowableFlashbang)
	a := renderToon(id, art, 0.44)
	b := renderToon(id, art, 0.441) // same 1/100 bucket
	if a == nil || a != b {
		t.Fatal("same art at the same scale must come from the cache")
	}
	if c := renderToon(id, art, 0.9); c == a {
		t.Fatal("a different scale must render its own image")
	}
	// Drawing every frame must not grow the cache.
	screen := ebiten.NewImage(200, 200)
	before := len(toonCache)
	for i := 0; i < 50; i++ {
		drawToonFit(screen, id, art, Rect{X: 10, Y: 10, W: 60, H: 90}, 1)
	}
	after := len(toonCache)
	if after > before+1 {
		t.Fatalf("cache grew by %d entries for one repeated draw", after-before)
	}
}

// The worn gear rides on the head raster: headPlace must put the head-local
// origin exactly where drawPlayerBody puts the head raster's origin, for
// every head-bob frame, body pose, facing and player scale.
func TestWornGearFollowsTheHeadInEveryPose(t *testing.T) {
	g := New()
	g.assets.EnsureGameplay()
	if len(g.assets.HeadTimeline) == 0 {
		t.Fatal("head timeline missing")
	}
	inner := g.assets.HeadInnerMatrix
	for frame := 0; frame < len(g.assets.HeadTimeline); frame++ {
		for _, bodyY := range []float64{-70, -64, -60, -55} {
			for _, facing := range []int{1, -1} {
				for _, scale := range []float64{0.8, 1, 1.3450927734375} {
					p := NewPlayer(1, g.arena)
					p.X, p.Y = 300, 400
					p.HeadFrame, p.VisualBodyY, p.Facing, p.PlayerScale = frame, bodyY, facing, scale
					hf := g.assets.HeadTimeline[frame].Matrix
					if !g.assets.HeadTimeline[frame].Valid {
						hf = xflMatrix{A: 1, D: 1}
					}
					// The head raster chain from drawPlayerBody, applied to (0, 0).
					var want ebiten.GeoM
					want.Concat(geoMFromXFL(inner))
					want.Concat(geoMFromXFL(hf))
					want.Translate(9.4, bodyY+4)
					want.Scale(float64(facing), 1)
					want.Scale(scale, scale)
					want.Translate(p.X, p.Y)
					wx, wy := want.Apply(0, 0)
					head := g.headPlace(p)
					gx, gy := head.Apply(0, 0)
					if math.Abs(wx-gx) > 1e-9 || math.Abs(wy-gy) > 1e-9 {
						t.Fatalf("frame %d body %v facing %d scale %v: gear at (%v,%v), head at (%v,%v)", frame, bodyY, facing, scale, gx, gy, wx, wy)
					}
					// A point in front of the face mirrors with facing.
					fx, _ := head.Apply(10, 0)
					if (fx-gx)*float64(facing) <= 0 {
						t.Fatalf("facing %d: gear front not on the facing side", facing)
					}
					// Torso: same placement drawPlayerPart uses for the torso raster.
					tp := torsoPlace(p)
					tx, ty := tp.Apply(0, 0)
					if math.Abs(tx-p.X) > 1e-9 || math.Abs(ty-(p.Y+(bodyY+25.3)*scale)) > 1e-9 {
						t.Fatalf("vest anchor (%v,%v) off the torso", tx, ty)
					}
				}
			}
		}
	}
}

// Every gear on GM1 and GM2 characters, both facings, jumping and idle,
// draws without panicking (and with the hat hidden only for head gear).
func TestDrawPlayerWithEveryGear(t *testing.T) {
	g := New()
	g.assets.EnsureGameplay()
	screen := ebiten.NewImage(ScreenWidth, ScreenHeight)
	for _, gm2 := range []bool{false, true} {
		for _, gear := range selectableAbilityNumbers() {
			for _, facing := range []int{1, -1} {
				for _, vy := range []float64{0, -6, 6} {
					p := NewPlayer(1, g.arena)
					p.Active, p.Alpha = true, 1
					p.X, p.Y, p.Facing = 400, 400, facing
					p.UseGM2Cosmetics = gm2
					p.PlayerColor, p.HatNumber = 3, 4
					p.AbilityNumber = gear
					p.Weapon = NewWeapon(1)
					p.VY = vy
					for i := 0; i < 8; i++ {
						p.advanceHeadTimeline(g.assets.HeadTimeline)
						p.updateSourceVisualState()
					}
					g.drawPlayer(screen, p)
				}
			}
		}
	}
	for kind := 0; kind < throwableTypeCount; kind++ {
		for rot := 0.0; rot < 360; rot += 45 {
			g.drawThrowable(screen, Grenade{X: 100, Y: 100, Rotation: rot, Type: kind})
		}
		g.drawThrowableArt(screen, kind, Rect{X: 10, Y: 10, W: 90, H: 100})
	}
	for kind := powerupAkimbo; kind < powerupKindCount; kind++ {
		if r := arsenal2PowerupIcon(kind); r == nil || r.Image == nil {
			t.Fatalf("powerup %d has no icon", kind)
		}
	}
	for _, w := range []int{weaponBaseballBat, weaponLeafBlower} {
		if proceduralWeaponRaster(w) == nil || proceduralWeaponThumb(w) == nil {
			t.Fatalf("weapon %d art missing", w)
		}
	}
	if harpoonProjectileImage() == nil {
		t.Fatal("harpoon bolt missing")
	}
}
