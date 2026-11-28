package game

import (
	"math"
	"testing"
)

// Regression tests for the zombie playtest feedback: reload and double
// shots, the non-blocking shop, stacking armour, armour against zombies,
// blinking zombies and bots that pay for doors.

// shotTicks holds the trigger of player 1 for n ticks through Game.Update and
// returns the ticks on which a shot left the gun.
func shotTicks(t *testing.T, g *Game, n int) []int {
	t.Helper()
	p := g.players[0]
	var ticks []int
	last := p.ShotsFired
	for k := 0; k < n; k++ {
		g.zombie.hud.Phase = zombiePhaseWave
		g.zombie.playerState(1).Invuln = 1000
		placePlayer(p, 400, 511) // recoil must not walk the shooter off the ledge
		p.RemoteInput = PlayerInputState{Shoot: true}
		updateN(t, g, 1)
		if p.ShotsFired != last {
			ticks = append(ticks, k)
			last = p.ShotsFired
		}
	}
	return ticks
}

// A bought gun that runs dry reloads a spare magazine: the next shot waits
// the reload on top of the fire cooldown. Before, the fresh magazine fired 2
// ticks after the last round of the old one ("two shots at once") and there
// was no reload at all.
func TestZombieSpareMagazineReloadsWithoutADoubleShot(t *testing.T) {
	for _, gun := range []int{14, 22, 13} {
		g := newZombieTestGame(t, 1, [4]int{1, 0, 0, 0})
		holdZombieWave(g)
		p := g.players[0]
		p.PerkNumber = 0
		placePlayer(p, 400, 511)
		zp := g.zombie.playerState(1)
		zp.Gun, zp.Reserve = gun, 1
		p.EquipWeapon(gun)
		mag := p.Weapon.Def.Bullets
		rof := p.Weapon.Def.ROF
		ticks := shotTicks(t, g, 2*mag*rof+zombieReloadFrames(gun)+60)
		if len(ticks) < 2*mag {
			t.Fatalf("gun %d: only %d shots", gun, len(ticks))
		}
		// Two magazines of the bought gun (then the starter pistol fires).
		for i := 1; i < 2*mag; i++ {
			gap := ticks[i] - ticks[i-1]
			if gap < rof {
				t.Fatalf("gun %d: shots %d and %d only %d ticks apart (ROF %d)", gun, i-1, i, gap, rof)
			}
			if i == mag && gap < rof+zombieReloadFrames(gun)-1 {
				t.Fatalf("gun %d: no reload between magazines (gap %d)", gun, gap)
			}
		}
		if zp.Reserve != 0 || zp.Gun != gun {
			t.Fatalf("gun %d: reserve=%d owned=%d", gun, zp.Reserve, zp.Gun)
		}
	}
}

func TestZombieReloadProgressAndLength(t *testing.T) {
	g := newZombieTestGame(t, 1, [4]int{1, 0, 0, 0})
	p := g.players[0]
	zp := g.zombie.playerState(1)
	zp.Gun = 10
	p.EquipWeapon(10)
	if zombieReloadProgress(p, zp) >= 0 {
		t.Fatal("a fresh gun shows a reload")
	}
	zombieStartReload(p)
	if f := zombieReloadProgress(p, zp); f != 0 {
		t.Fatalf("reload start progress %.2f", f)
	}
	p.Weapon.WaitTime = -zombieReloadFrames(10) / 2
	if f := zombieReloadProgress(p, zp); f < 0.4 || f > 0.6 {
		t.Fatalf("half way progress %.2f", f)
	}
	for _, n := range []int{10, 14, 55, 57} {
		if f := zombieReloadFrames(n); f < 24 || f > 70 {
			t.Fatalf("gun %d reload %d ticks", n, f)
		}
	}
	if zombieReloadFrames(55) <= zombieReloadFrames(14) {
		t.Fatal("a minigun belt reloads no slower than a sniper magazine")
	}
}

// --- shop ---------------------------------------------------------------------------------

// The break no longer masks anybody's input: only a local player who holds
// ABILITY (browsing) stands still, and a guest's input reaches the host.
func TestZombieShopDoesNotBlockMovement(t *testing.T) {
	g := newZombieTestGame(t, 1, [4]int{1, 1, 0, 0})
	m := g.zombie
	openZombieBreak(g)
	local, guest := g.players[0], g.players[1]
	m.hostPlayer(1).remote = false
	local.RemoteControlled = false
	g.updateZombiePreInput()
	if local.RemoteControlled || m.hostPlayer(1).masked {
		t.Fatal("an open shop masks a local player who does not browse")
	}
	guest.RemoteInput = PlayerInputState{Right: true, Shoot: true}
	g.updateZombiePreInput()
	if !guest.RemoteInput.Right || !guest.RemoteInput.Shoot {
		t.Fatal("the host masks a guest's input during the break")
	}
	m.shop[0].browsing = true
	g.updateZombiePreInput()
	if !local.RemoteControlled || local.RemoteInput != (PlayerInputState{}) {
		t.Fatal("a browsing player still moves")
	}
	m.shop[0].browsing = false
	g.updateZombiePreInput()
	if local.RemoteControlled {
		t.Fatal("the player stays masked after browsing")
	}
	// A guest moves through the whole break (its input over the network).
	placePlayer(guest, 300, 511)
	x0 := guest.X
	for i := 0; i < 20; i++ {
		guest.RemoteInput = PlayerInputState{Right: true}
		updateN(t, g, 1)
	}
	if guest.X <= x0+20 || m.hud.Phase != zombiePhaseBreak {
		t.Fatalf("guest did not walk in the break: x %.0f -> %.0f", x0, guest.X)
	}
}

// --- gear ---------------------------------------------------------------------------------

func TestZombieArmourStacksWithGear(t *testing.T) {
	g := newZombieTestGame(t, 1, [4]int{1, 0, 0, 0})
	m := g.zombie
	p := g.players[0]
	zp := m.playerState(1)
	openZombieBreak(g)
	zp.Points = 100000
	kevlar := shopItemFor(t, zombieItemGear, abilityKevlar)
	riot := shopItemFor(t, zombieItemGear, abilityBallisticShield)
	shield := shopItemFor(t, zombieItemGear, abilityShield)
	dash := shopItemFor(t, zombieItemGear, abilityDash)
	p.AbilityNumber = abilityNone
	for _, it := range []zombieShopItem{shield, kevlar, riot} {
		if c := g.zombieBuy(p, it.ID); c != zombieMsgBought {
			t.Fatalf("buy %s: %d", it.displayName(), c)
		}
	}
	if !hasGear(p, abilityShield) || !hasGear(p, abilityKevlar) || !hasGear(p, abilityBallisticShield) || !hasBallisticShield(p) {
		t.Fatalf("shield + vest + riot shield do not stack: ability=%d extra=%b", p.AbilityNumber, p.ExtraGear)
	}
	for _, it := range []zombieShopItem{kevlar, riot, shield} {
		if c := g.zombieBuy(p, it.ID); c != zombieMsgOwned {
			t.Fatalf("second %s: %d", it.displayName(), c)
		}
	}
	// Another ability replaces SHIELD but never the armour.
	g.zombieBuy(p, dash.ID)
	if p.AbilityNumber != abilityDash || hasGear(p, abilityShield) || !hasGear(p, abilityKevlar) || !hasGear(p, abilityBallisticShield) {
		t.Fatalf("dash: ability=%d extra=%b", p.AbilityNumber, p.ExtraGear)
	}
	// Loadout KEVLAR (ability slot) stays on when an ability is bought.
	p.AbilityNumber, p.ExtraGear = abilityKevlar, 0
	if g.zombieBuy(p, kevlar.ID) != zombieMsgOwned {
		t.Fatal("loadout kevlar bought again")
	}
	g.zombieBuy(p, shield.ID)
	if p.AbilityNumber != abilityShield || !hasGear(p, abilityKevlar) {
		t.Fatalf("loadout kevlar lost: ability=%d extra=%b", p.AbilityNumber, p.ExtraGear)
	}
	// Armour slows like the ability did, and is worn through a ring-out.
	if abilityMoveMultiplier(p) != kevlarMoveScale || kevlarBulletKnockbackMultiplier(p) != kevlarBulletKnockbackScale {
		t.Fatal("armour kevlar has no effect")
	}
	p.Kill(g.arena)
	if !hasGear(p, abilityKevlar) {
		t.Fatal("armour lost on a ring-out")
	}
	// The field rides along in the snapshot (guests draw the vest and
	// predict the slower run).
	q := Player{ID: 1, ExtraGear: 1<<abilityKevlar | 1<<abilityBallisticShield}
	var back Player
	if _, err := netDecodeValue(netEncodeValue(nil, &q), &back); err != nil || back.ExtraGear != q.ExtraGear {
		t.Fatalf("ExtraGear over the wire: %b err %v", back.ExtraGear, err)
	}
}

// KEVLAR reduces every zombie attack: claws, the leaper's pounce, the boss
// slam and exploder blasts.
func TestZombieKevlarProtectsAgainstZombies(t *testing.T) {
	type attack struct {
		name string
		hit  func(g *Game, p *Player)
	}
	attacks := []attack{
		{"claw", func(g *Game, p *Player) {
			g.zombieClawPlayer(p, zombieStats[zombieBrute].Damage, -zombieStats[zombieBrute].Push, zombieStats[zombieBrute].Lift, zombieIDBase)
		}},
		{"pounce", func(g *Game, p *Player) {
			st := zombieStats[zombieLeaper]
			g.zombieClawPlayer(p, st.Damage, st.Push, st.Lift, zombieIDBase)
		}},
		{"slam", func(g *Game, p *Player) {
			z := spawnTestZombie(g, zombieBoss, p.X+60, p.Y, 5000)
			g.zombieBossSlam(z)
		}},
		{"exploder", func(g *Game, p *Player) {
			g.zombieExplode(zombiePendingBlast{x: p.X + 40, y: p.Y, zone: 0})
		}},
	}
	for _, a := range attacks {
		var hpLoss [3]int
		var push [3]float64
		for i, gear := range []int{0, 1, 2} {
			g := newZombieTestGame(t, 1, [4]int{1, 0, 0, 0})
			holdZombieWave(g)
			p := g.players[0]
			p.AbilityNumber, p.ExtraGear = abilityNone, 0
			switch gear {
			case 1:
				p.AbilityNumber = abilityKevlar
			case 2:
				p.ExtraGear = 1 << abilityKevlar
			}
			placePlayer(p, 400, 511)
			p.Facing = 1
			zp := g.zombie.playerState(1)
			zp.Invuln = 0
			a.hit(g, p)
			hpLoss[i] = zombiePlayerHP - zp.HP
			push[i] = math.Abs(p.VX)
		}
		if hpLoss[0] <= 0 {
			t.Fatalf("%s: no damage without armour", a.name)
		}
		for i := 1; i < 3; i++ {
			if hpLoss[i] >= hpLoss[0] || push[i] >= push[0] {
				t.Fatalf("%s: kevlar (%d) took %d HP / push %.2f, bare %d HP / push %.2f", a.name, i, hpLoss[i], push[i], hpLoss[0], push[0])
			}
		}
	}
}

// --- visuals -------------------------------------------------------------------------------

// A hit flash fades out; it never toggles between bright and normal (the
// old odd/even flash strobed under sustained fire and online).
func TestZombieHitFlashFadesWithoutBlinking(t *testing.T) {
	z := &Zombie{}
	prev := float32(math.Inf(1))
	for f := zombieHitFlashFrames; f >= 0; f-- {
		z.HitFlash = f
		k := zombieHitFlashScale(z)
		if k > prev || (f > 0 && k <= 1) {
			t.Fatalf("flash %d: brightness %.2f after %.2f", f, k, prev)
		}
		prev = k
	}
	if zombieHitFlashScale(z) != 1 {
		t.Fatal("no flash still brightens")
	}
	// Under fire every 4 ticks the zombie stays lit the whole time.
	z.HitFlash = 0
	for tick := 0; tick < 40; tick++ {
		if tick%4 == 0 {
			z.HitFlash = zombieHitFlashFrames
		}
		if zombieHitFlashScale(z) <= 1 {
			t.Fatalf("tick %d: the flash went dark between hits", tick)
		}
		z.HitFlash--
	}
}

// --- bots and doors ---------------------------------------------------------------------------

// A human who cannot pay for a door gets help from a bot that can.
func TestZombieBotPaysForADoorAHumanCannotAfford(t *testing.T) {
	g := newZoneTestGame(t, [4]int{1, 2, 0, 0})
	m := g.zombie
	openZombieBreak(g)
	human, bot := g.players[0], g.players[1]
	d := m.arena.Doors[0]
	zpH, zpB := m.playerState(1), m.playerState(2)
	zpH.Points, zpB.Points = d.Cost-1, d.Cost+100
	placePlayer(human, d.At.X, d.At.Y)
	placePlayer(bot, d.At.X-200, d.At.Y)
	// Nobody asked yet: the bot leaves the door alone.
	for i := 0; i < 60; i++ {
		m.hud.PhaseTimer = zombieBreakFrames
		placePlayer(human, d.At.X, d.At.Y)
		updateN(t, g, 1)
	}
	if m.hud.Doors[0].Open {
		t.Fatal("a bot opened a door on its own")
	}
	g.zombieUseDoor(human, 0) // NOT ENOUGH POINTS
	opened := false
	for i := 0; i < 300 && !opened; i++ {
		m.hud.PhaseTimer = zombieBreakFrames
		placePlayer(human, d.At.X, d.At.Y)
		updateN(t, g, 1)
		opened = m.hud.Doors[0].Open
	}
	if !opened || m.hud.Doors[0].BoughtBy != bot.ID || zpB.Points != 100 || zpH.Points != d.Cost-1 {
		t.Fatalf("bot door help: open=%v by=%d bot points=%d human points=%d (bot at %.0f,%.0f)",
			opened, m.hud.Doors[0].BoughtBy, zpB.Points, zpH.Points, bot.X, bot.Y)
	}
}
