package game

import (
	"math"
	"testing"
)

// Hold-to-fire: every weapon, source and added, keeps firing while the fire
// button is held, at its own rate (Def.ROF, plus the burst of a burst weapon).

// heldFireRounds holds fire on a remote-controlled (human) shooter for ticks
// ticks and counts the rounds fired while the weapon is still in hand.
func heldFireRounds(number, ticks int) int {
	p := newShooter(number)
	p.AI = false
	p.RemoteControlled = true
	p.RemoteInput.Shoot = true
	var bullets []Bullet
	var shells []Shell
	var flashes []MuzzleFlash
	rounds := 0
	for i := 0; i < ticks && p.Weapon.Def.Number == number; i++ {
		before := p.ShotsFired
		updateWeapon(p, &bullets, &shells, &flashes)
		rounds += p.ShotsFired - before
	}
	return rounds
}

// sourceHeldRounds90 is the number of rounds every source weapon fires in 90
// held ticks (3 s), recorded before the added weapons became hold-to-fire.
// Source weapons were always hold-to-fire; this pins them (timelines, reloads
// and discard included) against regressions.
var sourceHeldRounds90 = map[int]int{
	1: 9, 2: 7, 3: 15, 4: 6, 5: 12, 6: 5, 8: 9, 9: 5, 10: 23, 11: 3, 12: 23, 13: 4, 14: 7, 15: 12, 16: 4,
	17: 15, 18: 5, 19: 30, 20: 23, 21: 30, 22: 23, 23: 23, 24: 23, 25: 23, 26: 23, 27: 23, 28: 30, 29: 23,
	30: 28, 31: 30, 32: 30, 33: 3, 34: 3, 35: 3, 36: 3, 37: 4, 38: 4, 39: 6, 40: 6, 41: 8, 42: 8, 43: 5,
	44: 3, 45: 4, 46: 12, 47: 10, 48: 4, 49: 4, 50: 4, 51: 8, 52: 7, 53: 4, 54: 5, 55: 45, 56: 23, 57: 30,
	58: 18, 59: 18, 60: 23, 61: 13, 62: 23, 63: 13, 64: 30, 65: 30, 66: 30, 67: 30, 68: 32, 69: 30, 70: 23,
	71: 23, 72: 18, 73: 18, 74: 23, 75: 18, 76: 30, 77: 5, 78: 8, 79: 1, 80: 4, 81: 3, 82: 10, 83: 8, 84: 4,
	85: 9, 86: 4,
}

func TestHeldFireSourceWeaponsUnchanged(t *testing.T) {
	checked := 0
	for number := range weaponCatalog {
		if _, developed := developedWeaponSpec(number); developed {
			continue
		}
		want, ok := sourceHeldRounds90[number]
		if !ok {
			t.Errorf("source weapon %d has no recorded held-fire count", number)
			continue
		}
		if got := heldFireRounds(number, 90); got != want {
			t.Errorf("source weapon %d fired %d rounds in 90 held ticks, want %d", number, got, want)
		}
		// Never faster than its ROF allows.
		if rof := weaponCatalog[number].ROF; rof > 0 && sourceHeldRounds90[number] > 1+(90-1)/rof {
			t.Errorf("source weapon %d: %d rounds exceed ROF %d", number, want, rof)
		}
		checked++
	}
	if checked != len(sourceHeldRounds90) {
		t.Fatalf("checked %d source weapons, want %d", checked, len(sourceHeldRounds90))
	}
}

// Every added weapon held down fires k triggers in k cycles: a cycle is ROF
// ticks, or (rounds-1)*BurstGap + ROF for a burst weapon (the burst plus its
// pause). k stays within one magazine (no reload, no discard in between).
func TestHeldFireAddedWeaponsFollowFireRate(t *testing.T) {
	semi := 0
	for _, number := range allDevelopedWeaponNumbers() {
		spec, _ := developedWeaponSpec(number)
		def := developedWeaponCatalog[number]
		rounds := developedBurstRounds(spec)
		cycle := def.ROF
		if rounds > 1 {
			cycle += (rounds - 1) * developedBurstGap(spec)
		}
		triggers := min(5, max(1, def.Bullets/rounds))
		want := triggers * rounds
		if got := heldFireRounds(number, triggers*cycle); got != want {
			t.Errorf("%d %s (ROF %d, cycle %d): %d rounds in %d held ticks, want %d",
				number, def.Name, def.ROF, cycle, got, triggers*cycle, want)
		}
		if def.Bullets > rounds {
			// Not one tick earlier: the cadence is the weapon's own.
			if got := heldFireRounds(number, cycle); got != rounds {
				t.Errorf("%d %s fired %d rounds in its first cycle (%d ticks), want %d", number, def.Name, got, cycle, rounds)
			}
		}
		if spec.FireMode == DevelopedFireSemi {
			semi++
		}
	}
	if semi < 60 {
		t.Fatalf("only %d semi-auto weapons checked", semi)
	}
}

// A human holding fire now gets exactly the cadence a bot already had.
func TestHeldFireHumanMatchesBot(t *testing.T) {
	for _, number := range allDevelopedWeaponNumbers() {
		human := heldFireRounds(number, 90)
		p := newShooter(number) // AI with AIShoot held
		var bullets []Bullet
		var shells []Shell
		var flashes []MuzzleFlash
		bot := 0
		for i := 0; i < 90 && p.Weapon.Def.Number == number; i++ {
			before := p.ShotsFired
			updateWeapon(p, &bullets, &shells, &flashes)
			bot += p.ShotsFired - before
		}
		if human != bot {
			t.Errorf("%d: human held fire %d rounds, bot %d", number, human, bot)
		}
	}
}

// AKIMBO: a held semi-auto pistol alternates hands at the halved cooldown.
func TestHeldFireAkimboSemiAuto(t *testing.T) {
	const number = 98 // FN Five-seveN
	p := newShooter(number)
	p.AI = false
	p.RemoteControlled = true
	p.RemoteInput.Shoot = true
	p.AkimboTime = 1000
	if !akimboActive(p) {
		t.Fatal("akimbo not active")
	}
	rof := effectiveWeaponROF(p)
	if rof >= p.Weapon.Def.ROF {
		t.Fatalf("akimbo ROF %d not below %d", rof, p.Weapon.Def.ROF)
	}
	var bullets []Bullet
	var shells []Shell
	var flashes []MuzzleFlash
	hands := map[int]int{}
	for i := 0; i < 4*rof; i++ {
		before := p.ShotsFired
		hand := p.AkimboHand
		updateWeapon(p, &bullets, &shells, &flashes)
		if p.ShotsFired > before {
			hands[hand]++
		}
	}
	if hands[0] != 2 || hands[1] != 2 {
		t.Fatalf("akimbo held fire per hand %v, want 2 and 2", hands)
	}
}

// The guest's prediction replays the same weapon step as the host: holding
// fire gives the same shots, ammo, cooldown and recoil on both sides.
func TestHeldFirePredictionMatchesHost(t *testing.T) {
	for _, number := range []int{1, 14, 98, 111, 150, 159, 162, 179, 219, 135, 232, 233} {
		g := newPredSimHost()
		guest := g.players[1]
		guest.Weapon = NewWeapon(number)
		guest.Weapon.Frame = 1
		guest.Weapon.WaitTime = guest.Weapon.Def.ROF
		guest.DefaultWeapon = 1
		env := netPredictEnv{arena: g.customRuntimeArena()}
		pred := *guest
		pred.PendingSounds = nil
		hold := PlayerInputState{Shoot: true}
		for tick := 0; tick < 75; tick++ {
			guest.RemoteInput = hold
			g.players[0].RemoteInput = PlayerInputState{}
			if err := g.Update(); err != nil {
				t.Fatal(err)
			}
			if !predictStep(&pred, hold, &env) {
				t.Fatalf("weapon %d tick %d: prediction refused the step", number, tick)
			}
			hw, pw := guest.Weapon, pred.Weapon
			if guest.ShotsFired != pred.ShotsFired || hw.Def.Number != pw.Def.Number || hw.Bullets != pw.Bullets ||
				hw.WaitTime != pw.WaitTime || hw.BurstLeft != pw.BurstLeft || math.Abs(guest.X-pred.X) > 1e-6 {
				t.Fatalf("weapon %d tick %d: host shots %d gun %d ammo %d wait %d burst %d x %.3f; guest shots %d gun %d ammo %d wait %d burst %d x %.3f",
					number, tick, guest.ShotsFired, hw.Def.Number, hw.Bullets, hw.WaitTime, hw.BurstLeft, guest.X,
					pred.ShotsFired, pw.Def.Number, pw.Bullets, pw.WaitTime, pw.BurstLeft, pred.X)
			}
		}
		if guest.ShotsFired < 2 {
			t.Fatalf("weapon %d: held fire on the host fired only %d rounds", number, guest.ShotsFired)
		}
	}
}
