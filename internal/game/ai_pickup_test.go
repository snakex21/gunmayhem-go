package game

import (
	"math"
	"math/rand"
	"testing"
)

func TestAIPickupValueOrdering(t *testing.T) {
	p := &Player{Lives: 9, TotalLives: 10, DefaultWeapon: 1, Weapon: NewWeapon(1)}
	crate := aiPickupRef{Kind: aiTargetCrate}
	life := aiPickupRef{Kind: aiTargetPowerup, Type: 0}
	starterCrate := aiPickupValue(p, crate)
	p.Weapon = NewWeapon(10)
	armedCrate := aiPickupValue(p, crate)
	if starterCrate <= armedCrate {
		t.Fatalf("a crate should matter more with the starter pistol: %.2f vs %.2f", starterCrate, armedCrate)
	}
	fullLife := aiPickupValue(p, life)
	p.Lives = 1
	if lowLife := aiPickupValue(p, life); lowLife <= fullLife || lowLife <= starterCrate {
		t.Fatalf("extra life on the last life %.2f (full %.2f, crate %.2f)", lowLife, fullLife, starterCrate)
	}
	p.ShieldTime = 200
	if aiPickupValue(p, aiPickupRef{Kind: aiTargetPowerup, Type: 2}) > 0.2 {
		t.Fatal("bot wants a shield it already has")
	}
	p.IsDouble = true
	if aiPickupValue(p, life) != 0 {
		t.Fatal("a DOUBLE clone must not go for a life (source rule)")
	}
}

// pickupTestGame: one bot on an original map, its enemy parked far away
// and idle, nothing spawning on its own.
func pickupTestGame(t *testing.T, mapNum int) (*Game, *Player, *Player) {
	t.Helper()
	arena, err := LoadOriginalMap(mapNum)
	if err != nil {
		t.Skipf("map %d: %v", mapNum, err)
	}
	g := New()
	g.screen = screenGameplay
	g.fadeActive = false
	g.arena = arena
	g.CrateON, g.PowerON = false, false
	g.crateTimer = -1 << 30
	for _, p := range g.players {
		p.Lives, p.TotalLives = 99, 99
		p.Respawn(arena)
	}
	bot, enemy := g.players[1], g.players[0]
	bot.AI, bot.RemoteControlled = true, false
	enemy.AI, enemy.RemoteControlled = false, true
	return g, bot, enemy
}

// landBotAndCrate lets the bot and a crate at x settle, returns the crate.
func settle(t *testing.T, g *Game, ticks int) {
	t.Helper()
	for i := 0; i < ticks; i++ {
		if err := g.Update(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAIBotReachesReachablePickupsOnSeveralMaps(t *testing.T) {
	if testing.Short() {
		t.Skip("headless bot sim")
	}
	t.Run("alone", func(t *testing.T) { botReachesCrates(t, false, 85) })
	// With an idle enemy on the map a starter-pistol bot still detours for
	// the weapon crate (the source AI only did when the crate was nearer
	// than the enemy).
	t.Run("enemy", func(t *testing.T) { botReachesCrates(t, true, 70) })
}

func botReachesCrates(t *testing.T, withEnemy bool, minPercent int) {
	rng := rand.New(rand.NewSource(7))
	reached, tried, ticksTotal := 0, 0, 0
	for _, mapNum := range []int{1, 2, 3, 4, 5, 6, 7, 8} {
		for trial := 0; trial < 5; trial++ {
			g, bot, mate := pickupTestGame(t, mapNum)
			if !withEnemy {
				mate.Team = bot.Team // a teammate: only the pickup is in play, the round goes on
			}
			settle(t, g, 60)
			// A landed crate on a random platform (inside the arena ends).
			left, _, right, _, _ := platformBounds(g.arena.Platforms)
			r := g.arena.Platforms[rng.Intn(len(g.arena.Platforms))]
			lo, hi := math.Max(r.X+30, left+40), math.Min(r.X+r.W-30, right-40)
			if hi <= lo {
				continue
			}
			c := Crate{Serial: 900 + trial, X: lo + rng.Float64()*(hi-lo), Y: r.Y, Weapon: 10, Facing: 1}
			g.crates = append(g.crates, c)
			before, mateBefore := bot.CratesCollected, mate.CratesCollected
			deaths := bot.Deaths
			got, n := false, 0
			for ; n < 20*TicksPerSecond && !got && mate.CratesCollected == mateBefore; n++ {
				settle(t, g, 1)
				got = bot.CratesCollected > before
			}
			if mate.CratesCollected != mateBefore {
				continue // the idle teammate happened to stand on it
			}
			tried++
			if got {
				reached++
				ticksTotal += n
			} else {
				t.Logf("map %d: missed crate at (%.0f,%.0f); bot at (%.0f,%.0f) target kind %d", mapNum, c.X, c.Y, bot.X, bot.Y, bot.AITargetKind)
			}
			// (With an enemy the bot may also die in the fight itself.)
			if !withEnemy && bot.Deaths != deaths {
				t.Errorf("map %d: bot died chasing a crate at (%.0f,%.0f): death at (%.0f,%.0f) by %d after %d ticks", mapNum, c.X, c.Y, bot.LastDeathX, bot.LastDeathY, bot.LastDeathBy, n)
			}
		}
	}
	if reached > 0 {
		t.Logf("bot reached %d/%d crates within 20 s (mean %.1f s)", reached, tried, float64(ticksTotal)/float64(reached)/TicksPerSecond)
	}
	if reached*100 < tried*minPercent {
		t.Fatalf("bot reached only %d/%d reachable crates", reached, tried)
	}
}

func TestAIBotPrefersExtraLifeWhenLow(t *testing.T) {
	g, bot, enemy := pickupTestGame(t, 1)
	settle(t, g, 60)
	floor := g.arena.Platforms[0]
	bot.X, bot.Y, bot.Lives = 400, floor.Y, 1
	enemy.X, enemy.Y = 520, floor.Y // an enemy close by
	g.crates = []Crate{{Serial: 1, X: 330, Y: floor.Y, Weapon: 10}}
	g.powerups = []Powerup{{Serial: 2, X: 760, Y: floor.Y - 40, Type: 0, Frame: 30}}
	bot.AITargetTimer = 39
	prepareAITarget(bot, g)
	if bot.AITargetKind != aiTargetPowerup || bot.AITargetSerial != 2 {
		t.Fatalf("bot on its last life went for kind %d serial %d instead of the extra life", bot.AITargetKind, bot.AITargetSerial)
	}
	// A plain crate next to an enemy in its face: fight first.
	bot.Lives = 9
	bot.Weapon = NewWeapon(10)
	g.powerups = nil
	g.crates = []Crate{{Serial: 3, X: 800, Y: floor.Y, Weapon: 10}}
	enemy.X = 440
	bot.AITargetTimer = 39
	prepareAITarget(bot, g)
	if bot.AITargetKind != aiTargetPlayer {
		t.Fatalf("armed bot ran for a far crate with an enemy 40 px away (kind %d)", bot.AITargetKind)
	}
	// With the starter pistol and the enemy far, the crate wins.
	bot.Weapon = NewWeapon(1)
	enemy.X = 60
	g.crates = []Crate{{Serial: 4, X: 600, Y: floor.Y, Weapon: 10}}
	bot.AITargetTimer = 39
	prepareAITarget(bot, g)
	if bot.AITargetKind != aiTargetCrate {
		t.Fatalf("bot with the starter pistol ignored a crate (kind %d)", bot.AITargetKind)
	}
}

func TestAIBotDoesNotChaseUnreachablePickupOffMap(t *testing.T) {
	if testing.Short() {
		t.Skip("headless bot sim")
	}
	g, bot, enemy := pickupTestGame(t, 1)
	enemy.Team = bot.Team
	settle(t, g, 60)
	_, _, right, _, _ := platformBounds(g.arena.Platforms)
	bot.Lives = 1
	// An extra life over the void beyond the right edge and one in the air
	// over a gap with no floor below.
	g.powerups = []Powerup{
		{Serial: 1, X: right + 60, Y: 200, Type: 0, Frame: 30},
		{Serial: 2, X: 3, Y: 500, Type: 0, Frame: 30},
	}
	deaths := bot.Deaths
	for i := 0; i < 20*TicksPerSecond; i++ {
		settle(t, g, 1)
		if bot.AITargetValid && bot.AITargetKind == aiTargetPowerup {
			t.Fatalf("bot targets unreachable powerup %d", bot.AITargetSerial)
		}
	}
	if bot.Deaths != deaths {
		t.Fatal("bot jumped off the map")
	}
}

type aiPickupSimStats struct {
	crates, powerups, deaths, selfFalls, kills int
	waitTicks, waited                          int // ticks pickups lay before being taken
}

// runBotVsBotPickupSim plays two bots on a map with crates and powerups on.
func runBotVsBotPickupSim(t *testing.T, mapNum int, seconds int, seed int64) aiPickupSimStats {
	t.Helper()
	rand.Seed(seed)
	g, a, b := pickupTestGame(t, mapNum)
	g.CrateON, g.PowerON = true, true
	g.crateTimer = 0
	b.AI, b.RemoteControlled = true, false
	for _, p := range []*Player{a, b} {
		p.Lives, p.TotalLives = 9999, 9999
	}
	var s aiPickupSimStats
	prevDeaths := []int{a.Deaths, b.Deaths}
	born := map[int]int{}
	for i := 0; i < seconds*TicksPerSecond; i++ {
		settle(t, g, 1)
		alive := map[int]bool{}
		for _, c := range g.crates {
			alive[c.Serial] = true
		}
		for _, pu := range g.powerups {
			if !pu.PickedUp {
				alive[pu.Serial] = true
			}
		}
		for serial := range alive {
			if _, ok := born[serial]; !ok {
				born[serial] = i
			}
		}
		for serial, at := range born {
			if at >= 0 && !alive[serial] {
				s.waitTicks += i - at
				s.waited++
				born[serial] = -1
			}
		}
		for k, p := range []*Player{a, b} {
			if p.Deaths > prevDeaths[k] {
				prevDeaths[k] = p.Deaths
				if p.LastDeathBy == 0 {
					s.selfFalls++
				} else {
					s.kills++
				}
			}
		}
	}
	s.crates = a.CratesCollected + b.CratesCollected
	s.powerups = a.PowerupsCollected + b.PowerupsCollected
	s.deaths = a.Deaths + b.Deaths
	return s
}

func TestAIBotVersusBotPickupSanity(t *testing.T) {
	if testing.Short() {
		t.Skip("headless bot sim")
	}
	var total aiPickupSimStats
	for i, mapNum := range []int{1, 3, 5, 7} {
		s := runBotVsBotPickupSim(t, mapNum, 180, int64(11+i))
		t.Logf("map %d: crates %d powerups %d deaths %d (kills %d, unforced falls %d) mean pickup wait %.1f s", mapNum, s.crates, s.powerups, s.deaths, s.kills, s.selfFalls, float64(s.waitTicks)/float64(max(1, s.waited))/TicksPerSecond)
		total.waitTicks += s.waitTicks
		total.waited += s.waited
		total.crates += s.crates
		total.powerups += s.powerups
		total.deaths += s.deaths
		total.kills += s.kills
		total.selfFalls += s.selfFalls
	}
	meanWait := float64(total.waitTicks) / float64(max(1, total.waited)) / TicksPerSecond
	t.Logf("total: crates %d powerups %d deaths %d kills %d unforced falls %d, mean pickup wait %.1f s", total.crates, total.powerups, total.deaths, total.kills, total.selfFalls, meanWait)
	if total.kills < 8 {
		t.Fatalf("bots stopped fighting: %d kills in 12 minutes", total.kills)
	}
	if total.crates+total.powerups < 20 {
		t.Fatalf("bots barely collect pickups: %d", total.crates+total.powerups)
	}
	if total.selfFalls*3 > total.deaths {
		t.Fatalf("too many unforced falls: %d of %d deaths", total.selfFalls, total.deaths)
	}
}

// Crates near the arena ends used to be out of reach: the crate approach
// stopped at the 200 px fighting edge limit, and the "drift back to the
// middle" rule pulled the bot away within 100 px of the ends.
func TestAIBotFetchesCrateNearArenaEnd(t *testing.T) {
	for _, side := range []float64{-1, 1} {
		g, bot, mate := pickupTestGame(t, 1)
		mate.Team = bot.Team
		settle(t, g, 60)
		floor := g.arena.Platforms[0]
		x := floor.X + 60
		if side > 0 {
			x = floor.X + floor.W - 60
		}
		mate.X, mate.Y, mate.VX, mate.VY = 460, floor.Y, 0, 0
		bot.X, bot.Y, bot.VX, bot.VY, bot.JumpNum = 460-side*80, floor.Y, 0, 0, 2
		g.crates = []Crate{{Serial: 5, X: x, Y: floor.Y, Weapon: 10, Facing: 1}}
		deaths := bot.Deaths
		got := false
		for i := 0; i < 10*TicksPerSecond && !got; i++ {
			settle(t, g, 1)
			got = bot.CratesCollected > 0
		}
		if !got || bot.Deaths != deaths {
			t.Fatalf("side %v: crate at x=%.0f collected=%v, bot at %.0f, died=%v", side, x, got, bot.X, bot.Deaths != deaths)
		}
	}
}

// A bot holding the starter pistol detours for a weapon crate even when an
// enemy is nearer than the crate (the source AI only took nearer pickups).
func TestAIBotDetoursForCrateWithStarterPistol(t *testing.T) {
	g, bot, enemy := pickupTestGame(t, 1)
	settle(t, g, 60)
	floor := g.arena.Platforms[0]
	bot.X, bot.Y, bot.JumpNum = 450, floor.Y, 2
	bot.Weapon = NewWeapon(bot.DefaultWeapon)
	enemy.X, enemy.Y = 200, floor.Y
	g.crates = []Crate{{Serial: 6, X: 720, Y: floor.Y, Weapon: 10, Facing: 1}}
	bot.AITargetTimer = 39
	prepareAITarget(bot, g)
	if bot.AITargetKind != aiTargetCrate {
		t.Fatalf("bot with the starter pistol fought instead of taking the crate (kind %d)", bot.AITargetKind)
	}
	// It keeps shooting at the enemy it faces on the way.
	bot.Facing = -1
	bot.AITargetKind, bot.AITargetValid = aiTargetCrate, true
	bot.AIShoot = false
	aiPickupSideFire(bot, g)
	if !bot.AIShoot {
		t.Fatal("bot ignored a faced enemy while walking to a pickup")
	}
}
