package game

import (
	"math"
	"math/rand"
	"testing"
)

// extraMissionBotsVsIdleHumans starts EXTRA mission `level` with idle,
// nearly unkillable humans and real bots.
func extraMissionBotsVsIdleHumans(t *testing.T, level int) *Game {
	t.Helper()
	g := New()
	g.extraCampaignLevels = [len(g.extraCampaignLevels)]int{}
	g.extraCampaignLevels[level-1] = 1
	g.campaignLevel = level
	g.startExtraCampaignMission()
	g.screen = screenGameplay
	g.fadeActive = false
	for _, p := range g.players {
		if !p.AI {
			p.RemoteControlled = true
			p.Lives, p.TotalLives = 9999, 9999
		}
	}
	return g
}

type heavyFireStats struct {
	shots, hits, botTicks int
}

// runHeavyFireSim counts the heavy shots bots fire and how many of them
// knock a human (a fresh hit on a human by that bot).
func runHeavyFireSim(t *testing.T, g *Game, ticks int) heavyFireStats {
	t.Helper()
	var s heavyFireStats
	prevShots := map[int]int{}
	prevVX := map[int]float64{}
	for _, p := range g.players {
		prevShots[p.ID] = p.ShotsFired
	}
	for i := 0; i < ticks; i++ {
		if err := g.Update(); err != nil {
			t.Fatal(err)
		}
		for _, p := range g.players {
			if p.AI && p.Active && aiHeavyClassOf(p.Weapon.Def.Number) != aiHeavyNone {
				s.botTicks++
				s.shots += p.ShotsFired - prevShots[p.ID]
			}
			if !p.AI && knockedThisTick(p, prevVX[p.ID]) {
				s.hits++
			}
			prevShots[p.ID] = p.ShotsFired
			prevVX[p.ID] = p.VX
		}
		if g.GameWin || g.teamGameWin {
			break
		}
	}
	return s
}

func TestMission18HeavyBotsDoNotSpamExplosives(t *testing.T) {
	if testing.Short() {
		t.Skip("headless mission sim")
	}
	rand.Seed(18)
	g := extraMissionBotsVsIdleHumans(t, 18)
	heavy := 0
	for _, p := range g.players {
		if p.AI && aiHeavyClassOf(p.DefaultWeapon) != aiHeavyNone && aiUnlimitedAmmo(p, g) {
			heavy++
		}
	}
	if heavy == 0 {
		t.Fatal("mission 18 has no bot with an endless heavy weapon")
	}
	s := runHeavyFireSim(t, g, 60*TicksPerSecond)
	minutes := float64(s.botTicks) / float64(60*TicksPerSecond)
	perMin := float64(s.shots) / minutes
	t.Logf("mission 18: %d heavy shots over %.2f bot-minutes = %.1f per bot-minute, %d human hits", s.shots, minutes, perMin, s.hits)
	// One shot per MinGap at most: rockets 75 ticks (24/min), grenades 50 (36/min).
	if perMin > 26 {
		t.Fatalf("heavy bots fire %.1f shots per minute", perMin)
	}
	if s.shots == 0 || s.hits == 0 {
		t.Fatalf("heavy bots became harmless: %d shots, %d hits", s.shots, s.hits)
	}
}

// knockedThisTick: an idle player was shoved by an opponent this tick.
func knockedThisTick(p *Player, prevVX float64) bool {
	return p.Active && p.LastHitBy != 0 && p.LastHitBy != p.ID && math.Abs(p.VX-prevVX*Friction) > 3
}

// heavyBotDuel puts one bot with weapon n (endless: it is its starter) at
// a fixed range from an idle human on map 1 and records the gaps between
// its shots.
func heavyBotDuel(t *testing.T, n, ticks int, rangePx float64) (gaps []int, shots, hits int) {
	t.Helper()
	g := New()
	g.screen = screenGameplay
	g.fadeActive = false
	g.arena = OriginalMap1()
	g.CrateON, g.PowerON = false, false
	floor := g.arena.Platforms[0]
	human, bot := g.players[0], g.players[1]
	human.RemoteControlled = true
	human.Lives, human.TotalLives = 9999, 9999
	bot.AI = true
	bot.Lives, bot.TotalLives = 9999, 9999
	bot.DefaultWeapon = n
	bot.EquipWeapon(n)
	human.X, human.Y = 460-rangePx/2, floor.Y
	bot.X, bot.Y = 460+rangePx/2, floor.Y
	last := -1
	prev := bot.ShotsFired
	prevVX := human.VX
	for i := 0; i < ticks; i++ {
		if err := g.Update(); err != nil {
			t.Fatal(err)
		}
		if bot.ShotsFired > prev && bot.Weapon.Def.Number == n {
			shots += bot.ShotsFired - prev
			if last >= 0 {
				gaps = append(gaps, i-last)
			}
			last = i
		}
		prev = bot.ShotsFired
		if knockedThisTick(human, prevVX) {
			hits++
		}
		prevVX = human.VX
		if g.GameWin || g.teamGameWin {
			break
		}
	}
	return gaps, shots, hits
}

func TestHeavyBotsRespectMinimumIntervalPerClass(t *testing.T) {
	if testing.Short() {
		t.Skip("headless bot sim")
	}
	cases := []struct {
		name string
		n    int
	}{
		{"AT4 rocket", 169}, {"Panzerfaust arc rocket", 171}, {"Javelin top attack", 89}, {"HIMARS strike", 90},
		{"M79 grenade launcher", 173}, {"M32 MGL", 175},
	}
	for _, c := range cases {
		class := aiHeavyClassOf(c.n)
		rule := aiHeavyRules[class]
		gaps, shots, hits := heavyBotDuel(t, c.n, 90*TicksPerSecond, 320)
		t.Logf("%s: %d shots, %d hits on the target, gaps %v", c.name, shots, hits, gaps)
		if shots == 0 {
			t.Fatalf("%s: bot never fired", c.name)
		}
		for _, gap := range gaps {
			if gap < rule.MinGap {
				t.Fatalf("%s: shots %d ticks apart (min %d)", c.name, gap, rule.MinGap)
			}
		}
		if hits == 0 {
			t.Fatalf("%s: endless heavy bot never hit an idle target", c.name)
		}
	}
	// Flamethrower / machine gun: bursts with pauses.
	for _, n := range []int{187, 55, 199} {
		class := aiHeavyClassOf(n)
		rule := aiHeavyRules[class]
		rangePx := 320.0
		if class == aiHeavyFlame {
			rangePx = 150
		}
		gaps, shots, _ := heavyBotDuel(t, n, 40*TicksPerSecond, rangePx)
		pauses := 0
		for _, gap := range gaps {
			if gap >= rule.Pause {
				pauses++
			}
		}
		t.Logf("weapon %d: %d shots, %d pauses >= %d ticks", n, shots, pauses, rule.Pause)
		if shots == 0 || pauses == 0 {
			t.Fatalf("weapon %d: %d shots, %d pauses (no burst discipline)", n, shots, pauses)
		}
	}
}

func TestExplosiveBotHoldsFirePointBlank(t *testing.T) {
	g := New()
	g.arena = OriginalMap1()
	floor := g.arena.Platforms[0]
	human, bot := g.players[0], g.players[1]
	bot.AI, bot.DefaultWeapon = true, 169
	bot.EquipWeapon(169)
	human.X, human.Y = 400, floor.Y
	bot.X, bot.Y, bot.Facing = 460, floor.Y, -1
	bot.AITargetValid, bot.AITargetKind, bot.AITargetPlayerID = true, aiTargetPlayer, human.ID
	bot.AIShoot = true
	bot.AIHeavyShots = bot.ShotsFired
	aiHeavyFireDiscipline(bot, g)
	if bot.AIShoot {
		t.Fatal("rocket bot fires at a target 60 px away (self-splash)")
	}
	human.X = 160
	bot.AIShoot = true
	aiHeavyFireDiscipline(bot, g)
	if !bot.AIShoot {
		t.Fatal("rocket bot holds fire at a clean 300 px shot")
	}
}
