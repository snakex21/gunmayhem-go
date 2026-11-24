package game

import (
	"image"
	"image/color"
	"math"
	"strconv"
	"testing"
)

// Every hand the player sees must be in the player's body colour. The only
// hands that are not the player's own hand raster are the GM2 `gunhand`
// instances baked into gun timelines (bolt / pump hands). These tests pin
// which weapons have one and that, on every timeline frame, those pixels carry
// nothing but the requested colour (its shades and the black outline).

func TestEmbeddedGunhandWeapons(t *testing.T) {
	want := map[int]bool{79: true, 80: true, 81: true, 84: true}
	for _, n := range allHandShotWeaponNumbers() {
		frames := weaponGunhandFrames(n)
		if want[n] != (len(frames) > 0) {
			t.Errorf("weapon %d: gunhand frames %v, want embedded hand=%v", n, len(frames), want[n])
		}
	}
	if !weaponGunhandFrames(84)[14] || weaponGunhandFrames(84)[13] || weaponGunhandFrames(79)[0] {
		t.Errorf("gunhand frame ranges do not follow the XFL timeline")
	}
}

// GM1 weapon timelines place the hand as a `gunhand2` instance of Symbol 111,
// but the runtime frames carry no baked hand: the player's own, tinted hand 2
// follows that instance instead. A baked GM1 hand would add a ~100 px blob of
// the untinted #999999 fill to the reload frames compared with the rest frame
// (some guns have constant grey details of their own).
func TestGM1WeaponFramesHaveNoBakedHand(t *testing.T) {
	grey := sourcePlayerPalette[0]
	for n := 1; n <= 66; n++ {
		def, ok := WeaponByNumber(n)
		if !ok {
			continue
		}
		tl := weaponTimeline(n)
		rest := -1
		for f := 0; f < tl.TotalFrames; f++ {
			img := decodeOriginalPNG("sprites", def.SpriteDir, "1", strconv.Itoa(f+1)+".png")
			if img == nil {
				break
			}
			px := 0
			b := img.Bounds()
			for y := b.Min.Y; y < b.Max.Y; y++ {
				for x := b.Min.X; x < b.Max.X; x++ {
					if c := nrgbaAt(img, x, y); c.A > 0 && c.R == grey.R && c.G == grey.G && c.B == grey.B {
						px++
					}
				}
			}
			if rest < 0 {
				rest = px
			}
			if px > rest+20 {
				t.Errorf("GM1 weapon %d frame %d has %d px of untinted hand grey (rest frame %d)", n, f, px, rest)
			}
		}
	}
}

// hueResidual is how far c is from g*(1,1,1) + s*tint (any grey/black plus a
// multiple of tint): 0 means c carries no hue other than tint's.
func hueResidual(c, tint color.NRGBA) float64 {
	g, _, res := gunhandDecompose(c, tint)
	if g < -3 {
		return math.Max(res, -g)
	}
	return res
}

func nrgbaAt(img image.Image, x, y int) color.NRGBA {
	return color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
}

func TestEmbeddedGunhandUsesPlayerColorOnEveryFrame(t *testing.T) {
	// Two pure, distinctive colours that are in neither source palette, then
	// every real GM1 and GM2 body colour.
	tintA := color.NRGBA{R: 0x10, G: 0x30, B: 0xf0, A: 0xff}
	tintB := color.NRGBA{R: 0xf0, G: 0x40, B: 0x10, A: 0xff}
	var real []int
	for i := 0; i < len(sourcePlayerPalette); i++ {
		real = append(real, i)
	}
	for i := 1; i < len(gm2PlayerPalette); i++ {
		real = append(real, -i)
	}
	for _, n := range []int{79, 80, 81, 84} {
		def, _ := WeaponByNumber(n)
		tl := weaponTimeline(n)
		for f := 0; f < tl.TotalFrames; f++ {
			src := decodeOriginalPNGIn("gm2", "sprites", def.SpriteDir, strconv.Itoa(f+1)+".png")
			if src == nil {
				t.Fatalf("weapon %d frame %d missing", n, f)
			}
			a, okA := weaponFrameImageForTint(n, f, tintA)
			b, okB := weaponFrameImageForTint(n, f, tintB)
			if !weaponGunhandFrames(n)[f] {
				if okA || okB {
					t.Errorf("weapon %d frame %d: recoloured without a gunhand", n, f)
				}
				continue
			}
			if !okA || !okB {
				t.Errorf("weapon %d frame %d: gunhand not recoloured", n, f)
				continue
			}
			// The hand region is exactly what changes with the body colour.
			sb := src.Bounds()
			region := 0
			for y := 0; y < sb.Dy(); y++ {
				for x := 0; x < sb.Dx(); x++ {
					ca, cb := nrgbaAt(a, x, y), nrgbaAt(b, x, y)
					if ca == cb {
						continue
					}
					region++
					if r := hueResidual(ca, tintA); r > 3 {
						t.Errorf("weapon %d frame %d (%d,%d): hand pixel %v carries a foreign hue (residual %.1f)", n, f, x, y, ca, r)
					}
					if r := hueResidual(cb, tintB); r > 3 {
						t.Errorf("weapon %d frame %d (%d,%d): hand pixel %v carries a foreign hue (residual %.1f)", n, f, x, y, cb, r)
					}
				}
			}
			if region < 25 {
				t.Errorf("weapon %d frame %d: only %d hand pixels follow the body colour", n, f, region)
			}
			// No rainbow fill survives anywhere in the frame.
			if fill, _, _, _, _, ok := findAMR2ExportedHand(a); ok {
				t.Errorf("weapon %d frame %d: rainbow hand %v left in the gun", n, f, fill)
			}
			// Real palette colours: the fill becomes exactly the body colour.
			for _, ci := range real {
				tint, _ := playerHandTint(ci)
				img, ok := weaponFrameImageForTint(n, f, tint)
				if !ok {
					t.Fatalf("weapon %d frame %d colour %d: not recoloured", n, f, ci)
				}
				exact := 0
				ib := img.Bounds()
				for y := ib.Min.Y; y < ib.Max.Y; y++ {
					for x := ib.Min.X; x < ib.Max.X; x++ {
						c := nrgbaAt(img, x, y)
						if c.A > 0 && c.R == tint.R && c.G == tint.G && c.B == tint.B {
							exact++
						}
					}
				}
				if exact < 15 {
					t.Errorf("weapon %d frame %d colour %d: only %d pixels of the body colour", n, f, ci, exact)
				}
			}
		}
	}
}

// The player's own hand rasters (GM1 tinted, GM2 Symbol 368 colour frames)
// are the reference the gunhand has to match: one hue each.
func TestPlayerHandRastersAreSingleHue(t *testing.T) {
	for i := 1; i < len(gm2PlayerPalette); i++ {
		img := decodeOriginalPNGIn("gm2", "sprites", "DefineSprite_368", strconv.Itoa(i)+".png")
		if img == nil {
			t.Fatalf("GM2 hand colour %d missing", i)
		}
		tint := gm2PlayerPalette[i]
		b := img.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				c := nrgbaAt(img, x, y)
				if c.A > 0 && hueResidual(c, tint) > 3 {
					t.Fatalf("GM2 hand colour %d pixel %v is not a shade of %v", i, c, tint)
				}
			}
		}
	}
}
