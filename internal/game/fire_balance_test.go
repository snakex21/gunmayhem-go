package game

import (
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
)

// Fire weapons and the leaf blower: balance harness on the real Game.Update
// (map 1, two players driven through the guest input path). Set
// GUNMAYHEM_FIRE_REPORT=1 to print the full measurement table that
// docs/weapons_roster.md quotes; the assertion tests below run on a smaller
// sample.

const (
	fbTargetIdle   = "idle"
	fbTargetResist = "resist"
	fbTargetBot    = "bot"
)

// fbMatch: map 1 with a small ledge left of the top platform so a shooter
// can stand 500 px from a target in the middle. Both players are driven by
// remote input; the shooter holds weapon.
func fbMatch(t *testing.T, weapon int) (*Game, *Player, *Player, Rect) {
	t.Helper()
	g := New()
	g.screen = screenGameplay
	g.fadeActive = false
	g.arena = OriginalMap1()
	g.arena.Platforms = append(g.arena.Platforms, Rect{X: -140, Y: g.arena.Platforms[0].Y, W: g.arena.Platforms[0].X + 140, H: 24})
	g.CrateON, g.PowerON = false, false
	for _, p := range g.players {
		p.RemoteControlled = true
		p.Lives, p.TotalLives = 99, 99
		p.Controls = Controls{}
	}
	a := g.players[0]
	a.EquipWeapon(weapon)
	for i := 0; i < 2; i++ {
		if err := g.Update(); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range g.players {
		p.ShieldTime = 0
	}
	return g, a, g.players[1], g.arena.Platforms[0]
}

func fbPlace(p *Player, x, y float64, facing int) {
	p.X, p.Y, p.VX, p.VY, p.Facing, p.JumpNum, p.Grounded = x, y, 0, 0, facing, 2, true
}

// fbShooterInput: hold fire while the pickup lasts; with keep > 0 walk
// toward the target until it is keep px away (never off the floor).
func fbShooterInput(g *Game, a, b *Player, weapon int, keep float64) PlayerInputState {
	in := PlayerInputState{Shoot: a.Weapon.Def.Number == weapon}
	dx := b.X - a.X
	if r := fbReach(weapon); r > 0 && (math.Abs(dx) > r || math.Abs(b.Y-a.Y) > 80) {
		in.Shoot = false // short-range weapon: no fuel wasted out of reach
	}
	dir := sign(dx)
	if dir == 0 {
		dir = 1
	}
	if float64(a.Facing) != dir && math.Abs(dx) > 10 {
		in.Left, in.Right = dir < 0, dir > 0
		return in
	}
	if keep > 0 && math.Abs(dx) > keep+12 && pointHitsPlatforms(g.arena.Platforms, a.X+40*dir, a.Y+16) {
		in.Left, in.Right = dir < 0, dir > 0
	}
	return in
}

// fbReach: the reach of the short-range weapons (a player saves fuel
// beyond it).
func fbReach(weapon int) float64 {
	switch {
	case isLeafBlower(weapon):
		return blowerRange + 40
	case aiHeavyClassOf(weapon) == aiHeavyFlame:
		return 330
	}
	return 0
}

// fbRingOut returns the ticks until the target is rung out (-1: not within
// limit) and whether the shooter was rung out first (duel against a bot).
func fbRingOut(t *testing.T, weapon int, gap float64, target string, keep float64, limit int, jitter float64) (int, bool) {
	g, a, b, top := fbMatch(t, weapon)
	mid := top.X + top.W/2 + jitter
	fbPlace(a, mid-gap, top.Y, 1)
	fbPlace(b, mid, top.Y, -1)
	if target == fbTargetBot {
		b.RemoteControlled = false
		b.AI = true
	}
	ad, bd := a.Deaths, b.Deaths
	x0 := b.X
	pinned := keep == 0
	spent := 0
	for f := 0; f < limit; f++ {
		a.RemoteInput = fbShooterInput(g, a, b, weapon, keep)
		if pinned {
			a.X, a.VX = mid-gap, 0
		}
		switch target {
		case fbTargetResist:
			b.RemoteInput = PlayerInputState{Left: b.X > x0+2}
		case fbTargetIdle:
			b.RemoteInput = PlayerInputState{}
		}
		if err := g.Update(); err != nil {
			t.Fatal(err)
		}
		if a.Deaths != ad {
			return -1, true
		}
		if b.Deaths != bd || b.Y > top.Y+160 {
			return f, false
		}
		if a.Weapon.Def.Number != weapon {
			spent++
		}
		if spent > 0 && len(g.bullets) == 0 && len(g.firePatches) == 0 && b.BurnTime == 0 && math.Abs(b.VX) < 0.3 && b.JumpNum == 2 {
			return -1, false // the pickup is spent and the target came to rest
		}
		if target == fbTargetBot && spent > 2*TicksPerSecond {
			return -1, false // duel: the pickup is spent, no decision
		}
	}
	return -1, false
}

// fbEdgeKill: an idle target 120 px from the right edge, the shooter 150 px
// further in (chasing short-range weapons keep keep px). Returns the mean
// seconds to ring it out (-1: not every run did) over runs.
func fbEdgeKill(t *testing.T, weapon int, keep float64, runs int) float64 {
	sum, n := 0, 0
	for i := 0; i < runs; i++ {
		g, a, b, top := fbMatch(t, weapon)
		bx := top.X + top.W - 120 - float64(i)*3
		ax := bx - 150
		fbPlace(a, ax, top.Y, 1)
		fbPlace(b, bx, top.Y, -1)
		bd := b.Deaths
		for f := 0; f < 300; f++ {
			a.RemoteInput = fbShooterInput(g, a, b, weapon, keep)
			if keep == 0 {
				a.X, a.VX = ax, 0
			}
			b.RemoteInput = PlayerInputState{}
			if err := g.Update(); err != nil {
				t.Fatal(err)
			}
			if b.Deaths != bd || b.Y > top.Y+160 {
				sum += f
				n++
				break
			}
		}
	}
	if n < runs {
		return -1
	}
	return float64(sum) / float64(n) / TicksPerSecond
}

// fbRingOutStats: mean ring-out seconds over the runs that rang out and the
// share of runs that did.
func fbRingOutStats(t *testing.T, weapon int, gap float64, target string, keep float64, limit, runs int) (float64, float64, float64) {
	sum, n, lost := 0, 0, 0
	for i := 0; i < runs; i++ {
		f, shooterOut := fbRingOut(t, weapon, gap, target, keep, limit, float64(i%7)*3-9)
		if shooterOut {
			lost++
		}
		if f >= 0 {
			sum += f
			n++
		}
	}
	if n == 0 {
		return -1, 0, float64(lost) / float64(runs)
	}
	return float64(sum) / float64(n) / TicksPerSecond, float64(n) / float64(runs), float64(lost) / float64(runs)
}

// fbPinnedPush: shooter and target pinned gap px apart; the target's
// velocity is read and zeroed every tick. Returns the sustained push per
// second over the first 2 s and the whole pickup's total (+ = away).
func fbPinnedPush(t *testing.T, weapon int, gap float64) (perSecond, perPickup float64) {
	g, a, b, top := fbMatch(t, weapon)
	ax := top.X + 200
	done := -1
	first := 0.0
	for f := 0; f < 1500; f++ {
		fbPlace(a, ax, top.Y, 1)
		fbPlace(b, ax+gap, top.Y, -1)
		a.RemoteInput = PlayerInputState{Shoot: a.Weapon.Def.Number == weapon}
		if err := g.Update(); err != nil {
			t.Fatal(err)
		}
		perPickup += b.VX
		if f < 2*TicksPerSecond {
			first += b.VX
		}
		if a.Weapon.Def.Number != weapon && done < 0 {
			done = f
		}
		if done >= 0 && f > done+150 && len(g.bullets) == 0 && b.BurnTime == 0 {
			break
		}
	}
	return first / 2, perPickup
}

// fbWalkAgainst: the target walks toward a blowing / burning shooter from
// gap px for 2 s; returns the target's net gain toward the shooter (px).
func fbWalkAgainst(t *testing.T, weapon int, gap float64) float64 {
	g, a, b, top := fbMatch(t, weapon)
	ax := top.X + 150
	fbPlace(a, ax, top.Y, 1)
	fbPlace(b, ax+gap, top.Y, -1)
	x0 := b.X
	for f := 0; f < 2*TicksPerSecond; f++ {
		a.X, a.VX = ax, 0
		a.RemoteInput = PlayerInputState{Shoot: a.Weapon.Def.Number == weapon}
		b.RemoteInput = PlayerInputState{Left: true}
		if err := g.Update(); err != nil {
			t.Fatal(err)
		}
	}
	return x0 - b.X
}

// fbStandingSlide: a free standing target gap px away, the shooter pinned,
// over the whole pickup. Returns how far the target slid (no edge: the
// floor is extended).
func fbStandingSlide(t *testing.T, weapon int, gap float64) float64 {
	g, a, b, top := fbMatch(t, weapon)
	g.arena.Platforms[0].W += 2000
	ax := top.X + 60
	fbPlace(a, ax, top.Y, 1)
	fbPlace(b, ax+gap, top.Y, -1)
	x0 := b.X
	for f := 0; f < 600; f++ {
		a.X, a.VX = ax, 0
		a.RemoteInput = PlayerInputState{Shoot: a.Weapon.Def.Number == weapon}
		if err := g.Update(); err != nil {
			t.Fatal(err)
		}
		if a.Weapon.Def.Number != weapon && b.BurnTime == 0 && math.Abs(b.VX) < 0.05 {
			break
		}
	}
	return b.X - x0
}

// fbZombieDamage: a pinned wave-1 walker (huge HP) gap px in front of the
// shooter for one pickup; returns the HP it lost and the distance a free
// walker is held back (blower crowd control).
func fbZombieDamage(t *testing.T, weapon int, gap float64) float64 {
	g := newZombieTestGame(t, 1, [4]int{1, 0, 0, 0})
	holdZombieWave(g)
	p := g.players[0]
	p.EquipWeapon(weapon)
	zp := g.zombie.playerState(p.ID)
	px, py := 200.0, 511.0
	z := spawnTestZombie(g, zombieWalker, px+gap, py, 100000)
	hp := z.HP
	for f := 0; f < 1200; f++ {
		placePlayer(p, px, py)
		p.Facing = 1
		zp.HP = 100
		z.body.X, z.body.VX, z.body.Y = px+gap, 0, py
		p.RemoteInput = PlayerInputState{Shoot: p.Weapon.Def.Number == weapon}
		if err := g.Update(); err != nil {
			t.Fatal(err)
		}
		if p.Weapon.Def.Number != weapon && z.body.BurnTime == 0 && len(g.bullets) == 0 {
			break
		}
	}
	return float64(hp - z.HP)
}

// fbZombieHoldBack: a free walker starts gap px away and walks at the
// shooter; returns ticks until it reaches 40 px (or the limit).
func fbZombieHoldBack(t *testing.T, weapon int, gap float64, limit int) (int, float64) {
	g := newZombieTestGame(t, 1, [4]int{1, 0, 0, 0})
	holdZombieWave(g)
	p := g.players[0]
	p.EquipWeapon(weapon)
	zp := g.zombie.playerState(p.ID)
	px, py := 200.0, 511.0
	z := spawnTestZombie(g, zombieWalker, px+gap, py, 100000)
	far := 0.0
	for f := 0; f < limit; f++ {
		placePlayer(p, px, py)
		p.Facing = 1
		zp.HP = 100
		p.RemoteInput = PlayerInputState{Shoot: p.Weapon.Def.Number == weapon}
		if err := g.Update(); err != nil {
			t.Fatal(err)
		}
		far = math.Max(far, z.body.X-px)
		if z.Dead || z.body.X-px < 40 {
			return f, far
		}
	}
	return limit, far
}

// fbMolotov drops a Molotov off px from a standing target that is edge px
// from the right edge of the top platform (off > 0: the bottle breaks on the
// thrower's side, so the fire pushes toward the edge; off < 0: the fire is
// between the target and the edge). With resist the burning target walks
// back toward the middle (at most 150 px). Returns whether the target
// ignited and was rung out.
func fbMolotov(t *testing.T, off, edge float64, resist bool, jitter float64) (ignited, ringOut bool) {
	g, a, b, top := fbMatch(t, 1)
	right := top.X + top.W
	bx := right - edge + jitter
	fbPlace(a, top.X+60, top.Y, 1)
	fbPlace(b, bx, top.Y, -1)
	g.grenades = append(g.grenades, Grenade{X: bx - off, Y: top.Y - 30, VX: 0, VY: 6, Fuse: 90, OwnerID: a.ID, Type: ThrowableMolotov})
	bd := b.Deaths
	for f := 0; f < 8*TicksPerSecond; f++ {
		a.RemoteInput = PlayerInputState{}
		in := PlayerInputState{}
		if resist && b.BurnTime > 0 && b.X > bx-150 {
			in.Left = true // get away from the edge
		}
		b.RemoteInput = in
		if err := g.Update(); err != nil {
			t.Fatal(err)
		}
		if b.BurnTime > 0 {
			ignited = true
		}
		if b.Deaths != bd || b.Y > top.Y+160 {
			return ignited, true
		}
	}
	return ignited, false
}

// fbBurnDrift: a target edge px from the edge is lit by a flare-strength
// burn aimed at the edge. Returns the ring-out share over runs.
func fbBurnDrift(t *testing.T, edge float64, resist bool, runs int) float64 {
	outs := 0
	for i := 0; i < runs; i++ {
		g, a, b, top := fbMatch(t, 1)
		right := top.X + top.W
		fbPlace(a, top.X+60, top.Y, 1)
		x0 := right - edge + float64(i)*1.37
		fbPlace(b, x0, top.Y, -1)
		b.igniteWithPower(a.ID, 1, flareIgniteFrames, 35)
		bd := b.Deaths
		for f := 0; f < flareIgniteFrames+60; f++ {
			a.RemoteInput = PlayerInputState{}
			b.RemoteInput = PlayerInputState{Left: resist && b.BurnTime > 0 && b.X > x0}
			if err := g.Update(); err != nil {
				t.Fatal(err)
			}
			if b.Deaths != bd || b.Y > top.Y+160 {
				outs++
				break
			}
		}
	}
	return float64(outs) / float64(runs)
}

// fbFlareIgnition: the share of flares that set the target alight (or
// refresh its burn). The target is held around its spot (it cannot be rung
// out); dodge makes it hop and strafe like a player under fire.
func fbFlareIgnition(t *testing.T, gap float64, dodge bool, runs int) float64 {
	shots, lit := 0, 0
	for i := 0; i < runs; i++ {
		g, a, b, top := fbMatch(t, 181)
		x0 := top.X + top.W/2 + float64(i)*5 - 20
		ax := x0 - gap
		fbPlace(a, ax, top.Y, 1)
		fbPlace(b, x0, top.Y, -1)
		prev := 0
		s0 := a.ShotsFired
		for f := 0; f < 6*TicksPerSecond; f++ {
			a.X, a.VX = ax, 0
			a.RemoteInput = PlayerInputState{Shoot: a.Weapon.Def.Number == 181}
			in := PlayerInputState{}
			if dodge {
				phase := (f + i*7) % 40
				in.Up = phase == 0 || phase == 21
				in.Left = phase >= 10 && phase < 20 && b.X > x0-50
				in.Right = phase >= 30 && b.X < x0+50
			} else {
				b.X, b.VX = x0, 0
			}
			if math.Abs(b.X-x0) > 60 {
				b.X, b.VX = x0+math.Copysign(60, b.X-x0), 0
			}
			b.RemoteInput = in
			if err := g.Update(); err != nil {
				t.Fatal(err)
			}
			if b.BurnTime > prev+1 {
				lit++
			}
			prev = b.BurnTime
			if a.Weapon.Def.Number != 181 && len(g.bullets) == 0 {
				break
			}
		}
		shots += a.ShotsFired - s0
	}
	return float64(lit) / float64(shots)
}

func fbFmt(v float64) string {
	if v < 0 {
		return "no"
	}
	return fmt.Sprintf("%.2f", v)
}

// TestFireBalanceReport prints the measurement table (GUNMAYHEM_FIRE_REPORT=1).
func TestFireBalanceReport(t *testing.T) {
	if os.Getenv("GUNMAYHEM_FIRE_REPORT") == "" {
		t.Skip("set GUNMAYHEM_FIRE_REPORT=1 for the fire / blower balance table")
	}
	type wpn struct {
		num  int
		name string
		keep float64 // chase distance for the short-range weapons
	}
	weapons := []wpn{
		{177, "Crossbow", 0}, {22, "Thompson (SMG)", 0}, {13, "Sawed-off (shotgun)", 0}, {11, "PSG-1 (sniper)", 0},
		{181, "Flare Gun", 0}, {187, "M2 Flamethrower", 130}, {188, "Flammenwerfer 35", 130}, {weaponLeafBlower, "Leaf Blower", 90},
	}
	var sb strings.Builder
	sb.WriteString("\n| Weapon | push/s @60 / 150 / 250 | per pickup @60 / 150 | idle ring-out 150 / 300 / 500 (s) | chase idle 150 / 300 / 500 | resist 150 / 300 (s, share) | duel vs bot 150 (s, win, lost) | zombie HP @80 / 200 | edge kill (s) |\n|---|---|---|---|---|---|---|---|---|\n")
	const runs = 6
	for _, w := range weapons {
		p60, pp60 := fbPinnedPush(t, w.num, 60)
		p150, pp150 := fbPinnedPush(t, w.num, 150)
		p250, _ := fbPinnedPush(t, w.num, 250)
		var idle, chase [3]float64
		for i, d := range []float64{150, 300, 500} {
			idle[i], _, _ = fbRingOutStats(t, w.num, d, fbTargetIdle, 0, 600, runs)
			keep := w.keep
			if keep == 0 {
				keep = d
			}
			chase[i], _, _ = fbRingOutStats(t, w.num, d, fbTargetIdle, math.Min(keep, d), 600, runs)
		}
		keep := w.keep
		if keep == 0 {
			keep = 150
		}
		r150, s150, _ := fbRingOutStats(t, w.num, 150, fbTargetResist, keep, 600, runs)
		r300, s300, _ := fbRingOutStats(t, w.num, 300, fbTargetResist, math.Max(keep, 0), 600, runs)
		duel, win, lost := fbRingOutStats(t, w.num, 150, fbTargetBot, keep, 450, 10)
		z80 := fbZombieDamage(t, w.num, 80)
		z200 := fbZombieDamage(t, w.num, 200)
		edge := fbEdgeKill(t, w.num, w.keep, 4)
		fmt.Fprintf(&sb, "| %d %s | %.1f / %.1f / %.1f | %.0f / %.0f | %s / %s / %s | %s / %s / %s | %s (%.0f%%) / %s (%.0f%%) | %s, %.0f%%, %.0f%% | %.0f / %.0f | %s |\n",
			w.num, w.name, p60*1, p150, p250, pp60, pp150,
			fbFmt(idle[0]), fbFmt(idle[1]), fbFmt(idle[2]), fbFmt(chase[0]), fbFmt(chase[1]), fbFmt(chase[2]),
			fbFmt(r150), s150*100, fbFmt(r300), s300*100, fbFmt(duel), win*100, lost*100, z80, z200, fbFmt(edge))
	}
	fmt.Fprintf(&sb, "\nLeaf blower: standing slide from 80 px %.0f px, from 150 px %.0f px; walker gain over 2 s from 70 / 150 / 190 / 230 / 300 px: %.0f / %.0f / %.0f / %.0f / %.0f px\n",
		fbStandingSlide(t, weaponLeafBlower, 80), fbStandingSlide(t, weaponLeafBlower, 150),
		fbWalkAgainst(t, weaponLeafBlower, 70), fbWalkAgainst(t, weaponLeafBlower, 150), fbWalkAgainst(t, weaponLeafBlower, 190),
		fbWalkAgainst(t, weaponLeafBlower, 230), fbWalkAgainst(t, weaponLeafBlower, 300))
	fmt.Fprintf(&sb, "Flamethrower M2: walker gain over 2 s from 70 / 150 px: %.0f / %.0f px\n", fbWalkAgainst(t, 187, 70), fbWalkAgainst(t, 187, 150))
	for _, gap := range []float64{80, 150} {
		ticks, far := fbZombieHoldBack(t, weaponLeafBlower, gap, 300)
		fmt.Fprintf(&sb, "Blower vs free walker from %.0f px: reaches the player after %d ticks (max distance %.0f)\n", gap, ticks, far)
		ticks, far = fbZombieHoldBack(t, 1, gap, 300)
		fmt.Fprintf(&sb, "  (pistol for reference: %d ticks, max %.0f)\n", ticks, far)
	}
	for _, gap := range []float64{150, 300, 500} {
		fmt.Fprintf(&sb, "Flare ignitions per flare from %.0f px: standing %.0f%%, hopping %.0f%%\n", gap, fbFlareIgnition(t, gap, false, 4)*100, fbFlareIgnition(t, gap, true, 8)*100)
	}
	// Molotov.
	sb.WriteString("\nMolotov (bottle breaks off px from the target on the thrower's side):\n")
	for _, off := range []float64{0, 40, 80, 120, 150} {
		ign, out := 0, 0
		for i := 0; i < 6; i++ {
			a, b := fbMolotov(t, off, 140, false, float64(i)*2)
			if a {
				ign++
			}
			if b {
				out++
			}
		}
		fmt.Fprintf(&sb, "  off %3.0f px (target 140 px from edge, idle): ignited %d/6, rung out %d/6\n", off, ign, out)
	}
	for _, edge := range []float64{100, 200} {
		out, outR := 0, 0
		for i := 0; i < 6; i++ {
			if _, b := fbMolotov(t, -30, edge, false, float64(i)*2); b {
				out++
			}
			if _, b := fbMolotov(t, -30, edge, true, float64(i)*2); b {
				outR++
			}
		}
		fmt.Fprintf(&sb, "  bottle 30 px on the edge side of a target %.0f px from the edge: idle rung out %d/6, running away %d/6\n", edge, out, outR)
	}
	sb.WriteString("\nBurn panic alone (flare burn 135 ticks aimed at the edge), ring-out share over 12 runs:\n")
	for _, edge := range []float64{60, 120, 200} {
		fmt.Fprintf(&sb, "  %3.0f px from the edge: idle %.0f%%, fighting it %.0f%%\n", edge, fbBurnDrift(t, edge, false, 12)*100, fbBurnDrift(t, edge, true, 12)*100)
	}
	t.Log(sb.String())
}

// ---------------------------------------------------------------------------
// Assertions (the numbers docs/weapons_roster.md quotes)

// Flamethrowers: an automatic's push inside ~300 px, nothing beyond the
// stream, a chasing operator rings an idle target out in under 3 s, and the
// stream stays under the rifle class cap.
func TestFlamethrowerPushBand(t *testing.T) {
	if testing.Short() {
		t.Skip("match sim")
	}
	rifleCap := sourceMaxPush(t, sourceRifleNumbers)
	thompson, _ := fbPinnedPush(t, 22, 150)
	for _, w := range []int{187, 188} {
		def := developedWeaponCatalog[w]
		stream := flamethrowerContactPushPerFirepower * def.Firepower / float64(flamethrowerContactCooldown)
		if stream > rifleCap {
			t.Errorf("%s stream push %.2f/tick above the rifle cap %.2f", def.Name, stream, rifleCap)
		}
		p150, _ := fbPinnedPush(t, w, 150)
		p300, _ := fbPinnedPush(t, w, 300)
		p380, _ := fbPinnedPush(t, w, 380)
		chase, _, _ := fbRingOutStats(t, w, 150, fbTargetIdle, 130, 600, 4)
		t.Logf("%s: push/s @150 %.0f @300 %.0f @380 %.0f (Thompson @150 %.0f), chase ring-out from 150 px %.2fs", def.Name, p150, p300, p380, thompson, chase)
		if p150 < 0.75*thompson || p300 < 70 || p380 > 1 {
			t.Errorf("%s push/s @150 %.0f @300 %.0f @380 %.0f: want an automatic's push to ~300 px and none beyond", def.Name, p150, p300, p380)
		}
		if chase < 0 || chase > 3.0 {
			t.Errorf("%s: a chasing flamethrower rings an idle target out from 150 px in %.2fs, want under 3 s", def.Name, chase)
		}
	}
}

// Leaf blower: a standing target 80 px away slides ~400 px (was 270), a
// walker loses within ~200 px and makes headway at the end of the stream.
func TestLeafBlowerPushBand(t *testing.T) {
	if blowerFuelTicks != 180 {
		t.Fatalf("blower fuel %d, want 180 (6 s)", blowerFuelTicks)
	}
	slide := fbStandingSlide(t, weaponLeafBlower, 80)
	w150 := fbWalkAgainst(t, weaponLeafBlower, 150)
	w300 := fbWalkAgainst(t, weaponLeafBlower, 300)
	t.Logf("standing slide from 80 px %.0f px, walker gain over 2 s from 150 / 300 px: %.0f / %.0f", slide, w150, w300)
	if slide < 360 || slide > 480 {
		t.Errorf("standing target slid %.0f px from 80 px, want ~400", slide)
	}
	if w150 > -60 {
		t.Errorf("a walker 150 px away gained %.0f px against the blower, want it clearly pushed back", w150)
	}
	if w300 < 10 {
		t.Errorf("a walker at the end of the stream gained only %.0f px", w300)
	}
}

// Zombie mode: the blower still deals no damage, but it holds a walker off
// (it never reaches the player while the fuel lasts) and its stream blows
// away a claw wind-up.
func TestLeafBlowerZombieCrowdControl(t *testing.T) {
	if dmg := fbZombieDamage(t, weaponLeafBlower, 80); dmg != 0 {
		t.Fatalf("blower did %.0f damage to a zombie", dmg)
	}
	ticks, far := fbZombieHoldBack(t, weaponLeafBlower, 80, 150)
	pistolTicks, _ := fbZombieHoldBack(t, 1, 80, 150)
	t.Logf("walker from 80 px: blower holds it %d ticks (pushed to %.0f px), starter pistol %d ticks", ticks, far, pistolTicks)
	if ticks < 150 || far < 180 {
		t.Fatalf("blower let a walker through after %d ticks (max %.0f px)", ticks, far)
	}
	g := newZombieTestGame(t, 1, [4]int{1, 0, 0, 0})
	holdZombieWave(g)
	p := g.players[0]
	p.EquipWeapon(weaponLeafBlower)
	placePlayer(p, 200, 511)
	p.Facing = 1
	z := spawnTestZombie(g, zombieWalker, 245, 511, 1000)
	z.State, z.StateTimer = zombieStateAttack, 20
	p.RemoteInput = PlayerInputState{Shoot: true}
	updateN(t, g, 3) // the trigger is read one tick late
	if z.State == zombieStateAttack || z.windStagger == 0 {
		t.Fatalf("blown zombie kept its claw wind-up: state %d stagger %d", z.State, z.windStagger)
	}
	boss := spawnTestZombie(g, zombieBoss, 290, 511, 5000)
	updateN(t, g, 1)
	if boss.windStagger != 0 {
		t.Fatal("the boss staggers in the wind")
	}
}

// Zombie HP per pickup: the flamethrowers sit with the 1000-point Thompson
// (box weapons, a little above), the flare gun with the crossbow.
func TestFireWeaponsZombieDamagePerPickup(t *testing.T) {
	if testing.Short() {
		t.Skip("zombie sim")
	}
	thompson := fbZombieDamage(t, 22, 80)
	crossbow := fbZombieDamage(t, 177, 80)
	m2 := fbZombieDamage(t, 187, 80)
	f35 := fbZombieDamage(t, 188, 80)
	flare := fbZombieDamage(t, 181, 80)
	t.Logf("zombie HP per pickup @80 px: Thompson %.0f, crossbow %.0f, M2 %.0f, Flammenwerfer %.0f, flare %.0f", thompson, crossbow, m2, f35, flare)
	for _, c := range []struct {
		name string
		dmg  float64
	}{{"M2", m2}, {"Flammenwerfer 35", f35}} {
		if c.dmg < 0.9*thompson || c.dmg > 1.7*thompson {
			t.Errorf("%s zombie damage per pickup %.0f, want 0.9-1.7x the Thompson (%.0f)", c.name, c.dmg, thompson)
		}
	}
	if flare < 0.6*crossbow || flare > 1.3*crossbow {
		t.Errorf("flare zombie damage per pickup %.0f vs crossbow %.0f", flare, crossbow)
	}
}

// Flare: a near miss still catches, a flare striking the floor next to a
// target lights it (shorter burn), a far one does not.
func TestFlareProximityAndFloorSplashIgnite(t *testing.T) {
	floor := Map{Platforms: []Rect{{X: 0, Y: 400, W: 800, H: 24}}}
	target := func() *Player {
		return &Player{ID: 2, Team: 2, Active: true, X: 300, Y: 400, PlayerScale: .8, DamageMulti: 1, JumpNum: 2}
	}
	flare := func(x, y, vx, vy float64) *Bullet {
		return &Bullet{DevelopedProjectile: DevelopedProjectileFlare, X: x, Y: y, VX: vx, VY: vy, Firepower: 35, OwnerID: 1, Team: 1,
			Facing: 1, Time: 5, Lifetime: 140, IgniteFrames: flareIgniteFrames}
	}
	p := target()
	h := p.Hitbox()
	b := flare(h.X-20, h.Y-flareProximity+2, 17, 0) // skims just over the head
	updateDevelopedProjectile(floor, b, []*Player{p}, nil, nil)
	if p.BurnTime != flareIgniteFrames {
		t.Fatalf("near-miss flare burn %d, want %d", p.BurnTime, flareIgniteFrames)
	}
	p = target()
	b = flare(p.X+30, 380, 2, 30) // into the floor 30 px in front
	updateDevelopedProjectile(floor, b, []*Player{p}, nil, nil)
	if !b.Dead || p.BurnTime != flareSplashIgniteFrames || p.VX > 4.5 {
		t.Fatalf("floor splash: dead %v burn %d vx %.1f, want burn %d and no direct push", b.Dead, p.BurnTime, p.VX, flareSplashIgniteFrames)
	}
	p = target()
	b = flare(p.X+120, 380, 2, 30)
	updateDevelopedProjectile(floor, b, []*Player{p}, nil, nil)
	if p.BurnTime != 0 {
		t.Fatal("a flare 120 px away lit the target")
	}
}

// Molotov: a wider, longer fire strip and a bigger ignition radius.
func TestMolotovWiderFireAndReliableIgnition(t *testing.T) {
	arena := Map{Platforms: []Rect{{X: 0, Y: 300, W: 900, H: 24}}, LowestY: 600}
	near := &Player{ID: 2, Active: true, X: 400 + 118, Y: 300, DamageMulti: 1}
	far := &Player{ID: 3, Active: true, X: 400 - 160, Y: 300, DamageMulti: 1}
	var patches []FirePatch
	g := Grenade{X: 400, Y: 300, Type: ThrowableMolotov, OwnerID: 1}
	if !spawnMolotovFire(arena, &g, []*Player{near, far}, &patches) {
		t.Fatal("no fire")
	}
	if len(patches) != 2*molotovPatchSpan+1 || patches[molotovPatchSpan].Life != molotovPatchLife {
		t.Fatalf("fire strip: %d patches, middle life %d", len(patches), patches[molotovPatchSpan].Life)
	}
	width := patches[len(patches)-1].X - patches[0].X + 2*molotovFireHalfWidth
	if width < 280 {
		t.Fatalf("fire strip %.0f px wide, want ~290", width)
	}
	if near.BurnTime == 0 || far.BurnTime != 0 {
		t.Fatalf("bottle ignition: 118 px burn %d, 160 px burn %d", near.BurnTime, far.BurnTime)
	}
}

// Burn panic: a burning player who does nothing slides off a nearby edge,
// one who fights it (walks back) survives from mid-platform distances.
func TestBurnPanicPushesTowardEdgesButIsFightable(t *testing.T) {
	if testing.Short() {
		t.Skip("match sim")
	}
	idle := fbBurnDrift(t, 120, false, 12)
	fight := fbBurnDrift(t, 200, true, 12)
	t.Logf("flare burn aimed at the edge: idle at 120 px rung out %.0f%%, fighting it at 200 px %.0f%%", idle*100, fight*100)
	if idle < 0.66 {
		t.Errorf("an idle burning player 120 px from the edge survived too often (%.0f%% rung out)", idle*100)
	}
	if fight > 0.17 {
		t.Errorf("fighting the burn 200 px from the edge still rang out %.0f%%", fight*100)
	}
}

// Bots fire the flamethrower only at targets the stream can reach.
func TestFlameBotsFireOnlyInReach(t *testing.T) {
	g := New()
	g.arena = OriginalMap1()
	floor := g.arena.Platforms[0]
	human, bot := g.players[0], g.players[1]
	bot.AI = true
	bot.EquipWeapon(187)
	bot.AITargetValid, bot.AITargetKind, bot.AITargetPlayerID = true, aiTargetPlayer, human.ID
	bot.X, bot.Y, bot.Facing = 200, floor.Y, 1
	check := func(x, y float64, want bool) {
		t.Helper()
		human.X, human.Y = x, y
		bot.AIShoot = true
		bot.AIHeavyShots = bot.ShotsFired
		aiHeavyFireDiscipline(bot, g)
		if bot.AIShoot != want {
			t.Fatalf("flame bot vs target at dx %.0f dy %.0f: shoot %v, want %v", x-bot.X, y-bot.Y, bot.AIShoot, want)
		}
	}
	check(bot.X+220, floor.Y, true)
	check(bot.X+aiFlameMaxRange+40, floor.Y, false)
	check(bot.X+150, floor.Y-180, false) // another floor
	if r := aiPreferredRange(bot); r >= aiFlameMaxRange || r < 80 {
		t.Fatalf("flame bot keeps %.0f px", r)
	}
}

// Online: the guest's predicted flamethrower uses fuel and recoils like the
// host step for step (protocol unchanged: tunables only).
func TestFlamethrowerGuestPredictionMatchesHost(t *testing.T) {
	g, a, b, top := fbMatch(t, 187)
	fbPlace(a, top.X+200, top.Y, 1)
	fbPlace(b, top.X+700, top.Y, -1)
	pred := *a
	env := &netPredictEnv{arena: g.customRuntimeArena()}
	for i := 0; i < 25; i++ {
		in := PlayerInputState{Shoot: true, Right: i%10 < 5}
		a.RemoteInput = in
		if err := g.Update(); err != nil {
			t.Fatal(err)
		}
		if !predictStep(&pred, in, env) {
			t.Fatal("prediction refused")
		}
	}
	if pred.Weapon.Bullets != a.Weapon.Bullets || math.Abs(pred.X-a.X) > 1 || math.Abs(pred.VX-a.VX) > 0.05 {
		t.Fatalf("prediction drift: fuel %d vs %d, x %.2f vs %.2f, vx %.2f vs %.2f", pred.Weapon.Bullets, a.Weapon.Bullets, pred.X, a.X, pred.VX, a.VX)
	}
	if netplayProtocolVersion != 29 {
		t.Fatalf("fire / blower tuning must not change the wire (protocol %d)", netplayProtocolVersion)
	}
}
