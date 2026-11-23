package game

import (
	"errors"
	"fmt"
	"math"
	"testing"

	"github.com/hajimehoshi/ebiten/v2"
)

// Leaf blower end to end: a player holds fire through the real input path
// (local keyboard latch, or an online guest's input bits applied by the
// host) and Game.Update pushes an opponent standing in the stream.

func newBlowerMatch(t *testing.T, mode string, gap float64) (*Game, *Player, *Player) {
	t.Helper()
	g := New()
	g.screen = screenGameplay
	g.fadeActive = false
	g.arena = OriginalMap1()
	g.CrateON, g.PowerON = false, false
	floor := g.arena.Platforms[0]
	a, b := g.players[0], g.players[1]
	for _, p := range g.players {
		p.RemoteControlled = true
		p.Lives, p.TotalLives = 99, 99
		p.ShieldTime = 0
		p.Controls = Controls{}
	}
	if mode == "human" {
		a.RemoteControlled = false
	}
	a.EquipWeapon(weaponLeafBlower)
	settle(t, g, 2)
	a.X, a.Y, a.VX, a.VY, a.Facing, a.JumpNum = 250, floor.Y, 0, 0, 1, 2
	b.X, b.Y, b.VX, b.VY, b.Facing, b.JumpNum = 250+gap, floor.Y, 0, 0, -1, 2
	return g, a, b
}

func holdBlower(a *Player, mode string) {
	in := PlayerInputState{Shoot: true}
	if mode == "human" {
		a.slowMoLatch = packNetInput(in)
	} else {
		a.RemoteInput = unpackNetInput(packNetInput(in))
	}
}

func TestLeafBlowerPushesThroughRealInput(t *testing.T) {
	for _, mode := range []string{"human", "guest"} {
		g, a, b := newBlowerMatch(t, mode, 80)
		x0, fuel0 := b.X, a.Weapon.Bullets
		gust, buffet := 0, 0
		ticks := 0
		for ; ticks < 5*TicksPerSecond && a.Weapon.Def.Number == weaponLeafBlower; ticks++ {
			holdBlower(a, mode)
			settle(t, g, 1)
			if a.BlowerTime > 0 {
				gust++
			}
			if b.WindTime > 0 {
				buffet++
			}
		}
		moved := b.X - x0
		t.Logf("%s: target pushed %.0f px in %d ticks, gust visible %d ticks, buffet %d, fuel %d -> %d", mode, moved, ticks, gust, buffet, fuel0, a.Weapon.Bullets)
		if moved < 200 || moved > 420 {
			t.Fatalf("%s: standing target pushed %.0f px from 80 px (want ~250-350)", mode, moved)
		}
		if gust < ticks-1 || buffet == 0 {
			t.Fatalf("%s: gust visible %d/%d ticks, target buffet %d", mode, gust, ticks, buffet)
		}
		if a.Weapon.Def.Number == weaponLeafBlower && a.Weapon.Bullets >= fuel0 {
			t.Fatalf("%s: blower used no fuel", mode)
		}
		if b.HitNumber != 0 {
			t.Fatalf("%s: wind counted as a hit", mode)
		}
	}
}

// Walking into the stream up close loses; far out a walker makes headway.
func TestLeafBlowerWalkAgainstOnlyAtRange(t *testing.T) {
	g, a, b := newBlowerMatch(t, "guest", 70)
	for i := 0; i < 30; i++ {
		holdBlower(a, "guest")
		b.RemoteInput = PlayerInputState{Left: true}
		settle(t, g, 1)
	}
	if b.X-a.X <= 70 {
		t.Fatalf("a walker beat the blower at point blank: gap %.0f", b.X-a.X)
	}
	g, a, b = newBlowerMatch(t, "guest", 190)
	x0 := b.X
	for i := 0; i < 60; i++ {
		holdBlower(a, "guest")
		b.RemoteInput = PlayerInputState{Left: true}
		settle(t, g, 1)
	}
	t.Logf("walker at the end of the stream: %.0f -> %.0f", x0, b.X)
	if b.X > x0-10 {
		t.Fatalf("a walker at the end of the stream was still pushed back: %.0f -> %.0f", x0, b.X)
	}
}

// Sustained blowing from close range rings a standing target out over an
// edge within a few seconds.
func TestLeafBlowerRingsOutAtAnEdge(t *testing.T) {
	g, a, b := newBlowerMatch(t, "guest", 80)
	floor := g.arena.Platforms[0]
	right := floor.X + floor.W
	a.X = right - 240
	b.X = right - 160
	deaths := b.Deaths
	for i := 0; i < 4*TicksPerSecond && b.Deaths == deaths; i++ {
		holdBlower(a, "guest")
		// The blower follows its target.
		if b.X-a.X > 110 {
			a.RemoteInput.Right = true
		}
		settle(t, g, 1)
	}
	if b.Deaths == deaths && b.Y < floor.Y+40 {
		t.Fatalf("target never left the edge: x %.0f (edge %.0f)", b.X, right)
	}
	if b.LastDeathBy != a.ID && b.LastHitBy != a.ID {
		t.Fatalf("ring-out not credited to the blower (by %d / %d)", b.LastDeathBy, b.LastHitBy)
	}
}

// It deflects an incoming throwable and blows a rocket back.
func TestLeafBlowerInMatchDeflectsThrowablesAndRockets(t *testing.T) {
	g, a, b := newBlowerMatch(t, "guest", 300)
	g.grenades = []Grenade{{X: a.X + 80, Y: a.Y - 40, VX: -4, VY: -2, Type: ThrowableDynamite, OwnerID: b.ID}}
	holdBlower(a, "guest")
	settle(t, g, 1)
	if len(g.grenades) == 0 || g.grenades[0].VX <= -4 {
		t.Fatalf("grenade not blown back: %+v", g.grenades)
	}
	g, a, b = newBlowerMatch(t, "guest", 300)
	b.EquipWeapon(169)
	shots := b.ShotsFired
	for i := 0; i < 60 && b.ShotsFired == shots; i++ {
		b.RemoteInput = PlayerInputState{Shoot: true}
		settle(t, g, 1)
	}
	b.RemoteInput = PlayerInputState{}
	if b.ShotsFired == shots {
		t.Fatal("rocket never fired")
	}
	reflected := false
	for i := 0; i < 40 && !reflected; i++ {
		holdBlower(a, "guest")
		settle(t, g, 1)
		for _, bl := range g.bullets {
			if bl.DevelopedProjectile == DevelopedProjectileRocket && bl.OwnerID == a.ID && bl.VX > 0 {
				reflected = true
			}
		}
	}
	if !reflected {
		t.Fatal("rocket was not blown back")
	}
}

// Online: the guest's predicted blower shows the gust at once and its fuel
// use matches the host step for step.
func TestLeafBlowerGuestPredictionMatchesHost(t *testing.T) {
	g, a, _ := newBlowerMatch(t, "guest", 120)
	pred := *a
	env := &netPredictEnv{arena: g.customRuntimeArena()}
	in := PlayerInputState{Shoot: true}
	for i := 0; i < 20; i++ {
		a.RemoteInput = in
		settle(t, g, 1)
		if !predictStep(&pred, in, env) {
			t.Fatal("prediction refused")
		}
		if pred.BlowerTime <= 0 {
			t.Fatal("guest does not see its own gust")
		}
	}
	if pred.Weapon.Bullets != a.Weapon.Bullets || math.Abs(pred.X-a.X) > 1 {
		t.Fatalf("prediction drift: fuel %d vs %d, x %.1f vs %.1f", pred.Weapon.Bullets, a.Weapon.Bullets, pred.X, a.X)
	}
	// The synced snapshot carries the stream and the victim's buffet.
	in2 := netSnapshot{Players: []Player{{ID: 1, Active: true, BlowerTime: 3, WindTime: 5, WindDir: -1}}}
	var out netSnapshot
	if _, err := netDecodeValue(netEncodeValue(nil, &in2), &out); err != nil {
		t.Fatal(err)
	}
	if p := out.Players[0]; p.BlowerTime != 3 || p.WindTime != 5 || p.WindDir != -1 {
		t.Fatalf("blower FX lost on the wire: %+v", p)
	}
}

func TestLeafBlowerHarmlessInZombieRules(t *testing.T) {
	// Wind is never a hit: no hit counter, no damage path (zombie damage is
	// the per-frame hit impulse via HitNumber / endZombieHitPhase).
	g, a, b := newBlowerMatch(t, "guest", 80)
	for i := 0; i < 20; i++ {
		holdBlower(a, "guest")
		settle(t, g, 1)
	}
	if b.HitNumber != 0 || b.HitByGrenade {
		t.Fatalf("wind registered as a hit: %d", b.HitNumber)
	}
}

func init() {
	gpuChecks = append(gpuChecks, struct {
		name string
		fn   func() error
	}{"leaf blower gust and wind buffet are drawn", checkLeafBlowerVisible})
}

func checkLeafBlowerVisible() error {
	g := New()
	g.assets.EnsureGameplay()
	count := func(img *ebiten.Image) int {
		n := 0
		pix := readAlphaRGBA(img)
		for i := 3; i < len(pix); i += 4 {
			if pix[i] > 20 {
				n++
			}
		}
		return n
	}
	p := NewPlayer(1, g.arena)
	p.EquipWeapon(weaponLeafBlower)
	p.X, p.Y, p.Facing = 30, 120, 1
	img := ebiten.NewImage(260, 160)
	g.drawLeafBlowerGust(img, p)
	if n := count(img); n != 0 {
		return fmt.Errorf("gust drawn while not blowing (%d px)", n)
	}
	p.BlowerTime = blowerVisualTicks
	p.ShotsFired = 7
	g.drawLeafBlowerGust(img, p)
	if n := count(img); n < 400 {
		return fmt.Errorf("gust too faint: %d px", n)
	}
	img.Clear()
	v := NewPlayer(2, g.arena)
	v.X, v.Y, v.WindTime, v.WindDir = 130, 120, blowerWindFXTicks, 1
	g.drawWindBuffet(img, v)
	if n := count(img); n < 40 {
		return errors.New("blown target shows no wind buffet")
	}
	return nil
}
