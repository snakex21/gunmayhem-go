package game

import (
	"math"
	"testing"
)

// Every throwable verified in a real match: thrown through the player input
// path (local human keyboard path via the input latch, an online guest's
// input bits applied by the host, and a bot's own AI), simulated by
// Game.Update at TicksPerSecond, with its effect checked on players inside
// and outside its radius.

const (
	throwMatchThrower = iota
	throwMatchNear
	throwMatchFar
	throwMatchGear // immune / special gear for the kind (mask, goggles, thermal)
	throwMatchAway // flashbang: stands close but faces away
)

type throwMatch struct {
	g       *Game
	p       []*Player
	floor   float64
	left    float64
	right   float64
	thrower *Player
}

func newThrowMatch(t *testing.T, kind int, mode string) *throwMatch {
	t.Helper()
	g := New()
	g.screen = screenGameplay
	g.arena = OriginalMap1()
	g.fadeActive = false
	g.CrateON, g.PowerON = false, false
	top := g.arena.Platforms[0]
	for len(g.players) < 5 {
		g.players = append(g.players, NewPlayer(len(g.players)+1, g.arena))
	}
	m := &throwMatch{g: g, p: g.players, floor: top.Y, left: top.X + 20, right: top.X + top.W - 20}
	for i, p := range g.players {
		p.AI = false
		p.RemoteControlled = true
		p.RemoteInput = PlayerInputState{}
		p.Controls = Controls{}
		p.Lives, p.TotalLives = 99, 99
		p.ShieldTime = 0
		p.Team = i + 1
		p.X, p.Y, p.VX, p.VY = 60+float64(i)*20, top.Y, 0, 0
		p.JumpNum, p.Grounded = 2, true
		p.Facing = -1
		p.Weapon.Bullets = 0
	}
	th := g.players[throwMatchThrower]
	th.ThrowableType = kind
	th.X, th.Facing = 120, 1
	th.Grenades = 3
	switch mode {
	case "human":
		th.RemoteControlled = false // local keyboard path (input latch)
	case "guest":
		th.RemoteControlled = true // host applies the guest's input bits
	case "bot":
		th.RemoteControlled = false
		th.AI = true
	}
	m.thrower = th
	// Park the others out of the way until the throwable is in the air.
	for i := 1; i < len(g.players); i++ {
		g.players[i].X = m.right - float64(i)*8
	}
	return m
}

func (m *throwMatch) press(grenade bool) {
	in := PlayerInputState{Grenade: grenade}
	switch {
	case m.thrower.AI:
	case m.thrower.RemoteControlled:
		m.thrower.RemoteInput = unpackNetInput(packNetInput(in))
	default:
		if grenade {
			m.thrower.slowMoLatch = packNetInput(in)
		}
	}
}

func (m *throwMatch) tick(t *testing.T) {
	t.Helper()
	if err := m.g.Update(); err != nil {
		t.Fatal(err)
	}
}

// throwAndPlace holds the throw key for hold ticks, releases, then reads the
// live throwable and predicts where it goes off; the victims are placed
// around that point. It returns the predicted detonation.
func (m *throwMatch) throwAndPlace(t *testing.T, kind, hold int) throwSimResult {
	t.Helper()
	before := m.thrower.Grenades
	for i := 0; i < hold; i++ {
		m.press(true)
		m.tick(t)
	}
	m.press(false)
	m.tick(t)
	if m.thrower.Grenades != before-1 {
		t.Fatalf("%s: throwable counter %d -> %d", throwableName(kind), before, m.thrower.Grenades)
	}
	if len(m.g.grenades) != 1 {
		t.Fatalf("%s: %d live throwables after the release", throwableName(kind), len(m.g.grenades))
	}
	res := simulateGrenade(m.g.customRuntimeArena(), m.g.grenades[0], false)
	if !res.OK || math.Abs(res.Y-m.floor) > 12 {
		t.Fatalf("%s: throw does not go off on the test floor: %+v", throwableName(kind), res)
	}
	m.place(res.X, kind)
	return res
}

func (m *throwMatch) place(x float64, kind int) {
	radius := throwableProfileFor(kind).Radius
	put := func(p *Player, px float64, facing int) {
		p.X, p.Y, p.VX, p.VY, p.Facing = px, m.floor, 0, 0, facing
		p.JumpNum, p.Grounded = 2, true
	}
	near := x + 25
	if near > m.right {
		near = x - 25
	}
	toward := -1
	if near < x {
		toward = 1
	}
	put(m.p[throwMatchNear], near, toward)
	put(m.p[throwMatchGear], x-20, 1)
	put(m.p[throwMatchAway], x+45, 1) // faces away from x (to the right)
	far := x + radius + 70
	if far > m.right {
		far = x - radius - 70
	}
	put(m.p[throwMatchFar], far, -1)
	switch normalizedThrowableType(kind) {
	case ThrowableShock, ThrowableTearGas:
		m.p[throwMatchGear].AbilityNumber = abilityGasMask
	case ThrowableFlashbang:
		m.p[throwMatchGear].AbilityNumber = abilityFlashGoggles
	case ThrowableSmoke:
		m.p[throwMatchGear].AbilityNumber = abilityThermalGoggles
	}
}

func (m *throwMatch) runUntilGoneOff(t *testing.T, kind int) {
	t.Helper()
	for i := 0; i < 200 && len(m.g.grenades) > 0; i++ {
		m.tick(t)
	}
	if len(m.g.grenades) != 0 {
		t.Fatalf("%s never went off", throwableName(kind))
	}
}

func TestEveryThrowableWorksInAMatch(t *testing.T) {
	for _, mode := range []string{"human", "guest"} {
		for kind := 0; kind < throwableTypeCount; kind++ {
			kind, mode := kind, mode
			t.Run(mode+"/"+throwableName(kind), func(t *testing.T) {
				m := newThrowMatch(t, kind, mode)
				res := m.throwAndPlace(t, kind, 10)
				m.runUntilGoneOff(t, kind)
				checkThrowableEffect(t, m, kind, res)
			})
		}
	}
}

func checkThrowableEffect(t *testing.T, m *throwMatch, kind int, res throwSimResult) {
	near, far, gear, away := m.p[throwMatchNear], m.p[throwMatchFar], m.p[throwMatchGear], m.p[throwMatchAway]
	ownerID := m.thrower.ID
	if far.StunTime != 0 || far.BlindTime != 0 || far.TearGasTime != 0 || far.BurnTime != 0 || far.LastHitBy != 0 || math.Abs(far.VX) > 0.01 {
		t.Fatalf("%s reached a player beyond its radius: %+v", throwableName(kind), far)
	}
	switch throwableProfileFor(kind).Behavior {
	case throwableBehaviorExplode:
		if near.LastHitBy != ownerID || !near.HitByGrenade || math.Hypot(near.VX, near.VY) < 5 {
			t.Fatalf("%s blast missed: vx %.2f vy %.2f by %d", throwableName(kind), near.VX, near.VY, near.LastHitBy)
		}
	case throwableBehaviorIgnite:
		for i := 0; i < 3 && near.BurnTime == 0; i++ {
			m.tick(t)
		}
		if near.BurnTime <= 0 || len(m.g.firePatches) == 0 {
			t.Fatalf("molotov did not ignite: burn %d patches %d", near.BurnTime, len(m.g.firePatches))
		}
	case throwableBehaviorShock:
		checkShockMatch(t, m)
	case throwableBehaviorFlash:
		if near.BlindTime < flashFullBlindMinFrames-1 || near.BlindTime > flashFullBlindMaxFrames {
			t.Fatalf("flash facing toward: blind %d", near.BlindTime)
		}
		if away.BlindTime > flashAwayBlindFrames || away.BlindTime < flashAwayBlindFrames-2 {
			t.Fatalf("flash facing away: blind %d want ~%d", away.BlindTime, flashAwayBlindFrames)
		}
		if gear.BlindTime != 0 {
			t.Fatal("flash goggles did not protect")
		}
		// It wears off after BlindMax ticks (2-3 s at 30 TPS).
		n := 0
		for near.BlindTime > 0 && n < 200 {
			m.tick(t)
			n++
		}
		if secs := float64(n+1) / TicksPerSecond; secs < 1.9 || secs > 3.05 {
			t.Fatalf("full blind lasted %.2f s", secs)
		}
	case throwableBehaviorSmoke:
		checkSmokeMatch(t, m)
	case throwableBehaviorTearGas:
		for i := 0; i < 10 && near.TearGasTime == 0; i++ {
			m.tick(t)
		}
		if near.TearGasTime <= 0 {
			t.Fatal("tear gas did not reach the player in the cloud")
		}
		if gear.TearGasTime != 0 {
			t.Fatal("gas mask did not protect from tear gas")
		}
		if far.TearGasTime != 0 {
			t.Fatal("tear gas reached a player beyond the cloud")
		}
		life := 0
		for len(m.g.areaEffects) > 0 && life < 400 {
			m.tick(t)
			life++
		}
		if secs := float64(life) / TicksPerSecond; secs < 3.5 || secs > 4.6 {
			t.Fatalf("tear gas cloud lasted %.2f s want ~4.5", secs)
		}
	}
	_ = res
}

func checkShockMatch(t *testing.T, m *throwMatch) {
	near, gear := m.p[throwMatchNear], m.p[throwMatchGear]
	if near.StunTime < shockStunMinFrames || near.StunTime > shockStunMaxFrames {
		t.Fatalf("shock: near stun %d", near.StunTime)
	}
	if gear.StunTime != 0 {
		t.Fatal("gas mask did not protect from the shock")
	}
	if near.LastHitBy != m.thrower.ID {
		t.Fatalf("shock credit %d", near.LastHitBy)
	}
	// Paralysed: holding right/jump/fire/throw does nothing until it ends.
	near.RemoteInput = PlayerInputState{Right: true, Up: true, Shoot: true, Grenade: true}
	near.Weapon.Bullets = 50
	x0, shots, nades := near.X, near.ShotsFired, near.Grenades
	stun := near.StunTime
	n := 0
	for near.StunTime > 0 && n < 200 {
		if math.Abs(near.X-x0) > 0.5 || near.Y < m.floor-1 || near.ShotsFired != shots || near.GrenadeHeld {
			t.Fatalf("stunned player acted after %d ticks: x %.1f->%.1f y %.1f shots %d held %v", n, x0, near.X, near.Y, near.ShotsFired-shots, near.GrenadeHeld)
		}
		m.tick(t)
		n++
	}
	if n != stun {
		t.Fatalf("stun lasted %d ticks, want %d", n, stun)
	}
	if secs := float64(n) / TicksPerSecond; secs < 1.15 || secs > 2.05 {
		t.Fatalf("stun lasted %.2f s", secs)
	}
	for i := 0; i < 6; i++ {
		m.tick(t)
	}
	if near.X <= x0+1 || near.Grenades != nades && near.Grenades != nades-1 {
		t.Fatalf("player did not regain control: x %.1f -> %.1f", x0, near.X)
	}
}

func checkSmokeMatch(t *testing.T, m *throwMatch) {
	near, far, gear := m.p[throwMatchNear], m.p[throwMatchFar], m.p[throwMatchGear]
	if len(m.g.areaEffects) != 1 || m.g.areaEffects[0].Kind != areaEffectSmoke {
		t.Fatalf("no smoke cloud: %+v", m.g.areaEffects)
	}
	for i := 0; i < smokeGrowFrames; i++ {
		m.tick(t)
	}
	// The far player watches the one in the cloud; a thermal wearer sees
	// through it.
	gear.X = far.X + 10
	if m.g.aiCanDetect(far, near) {
		t.Fatal("smoke did not hide the player inside it")
	}
	if !m.g.aiCanDetect(gear, near) {
		t.Fatal("thermal goggles did not see through smoke")
	}
	life := smokeGrowFrames
	for len(m.g.areaEffects) > 0 && life < 600 {
		m.tick(t)
		life++
	}
	if secs := float64(life) / TicksPerSecond; secs < 7 || secs > 7.6 {
		t.Fatalf("smoke lasted %.2f s want ~7.5", secs)
	}
}

// TestBotsThrowEveryThrowableAndItLands lets a bot play against two idle
// players with each throwable and checks that it really throws it and that
// the effect reaches an opponent.
func TestBotsThrowEveryThrowableAndItLands(t *testing.T) {
	if testing.Short() {
		t.Skip("headless bot sim")
	}
	for kind := 0; kind < throwableTypeCount; kind++ {
		kind := kind
		t.Run(throwableName(kind), func(t *testing.T) {
			m := newThrowMatch(t, kind, "bot")
			bot := m.thrower
			bot.Lives, bot.TotalLives = 9999, 9999
			bot.Weapon.Bullets = 0
			m.p[throwMatchGear].Active = false
			m.p[throwMatchAway].Active = false
			m.p[throwMatchFar].X = 330
			m.p[throwMatchNear].X = 620
			throws, hits := 0, 0
			for tick := 0; tick < 90*TicksPerSecond && (throws < 2 || hits == 0); tick++ {
				if bot.Grenades < 3 {
					throws += 3 - bot.Grenades
					bot.Grenades = 3
				}
				m.tick(t)
				for _, v := range m.p[1:3] {
					if !v.Active {
						continue
					}
					switch {
					case v.StunTime > 0, v.BlindTime > 0, v.TearGasTime > 0, v.BurnTime > 0,
						v.HitByGrenade && v.LastHitBy == bot.ID, playerInSmoke(m.g.areaEffects, v):
						hits++
					}
				}
			}
			t.Logf("%s: bot throws %d, opponent affected %d ticks", throwableName(kind), throws, hits)
			if throws == 0 || hits == 0 {
				t.Fatalf("%s: bot throws %d, effect ticks %d", throwableName(kind), throws, hits)
			}
		})
	}
}

// An online guest's own predicted player obeys the host's stun: the
// prediction step (same as the host step) ignores the held input while
// StunTime from the snapshot runs, then gives control back.
func TestGuestPredictionRespectsShockStun(t *testing.T) {
	arena := utilityArena()
	p := utilityPlayer(1, 300, 1)
	p.Weapon = NewWeapon(1)
	p.Grenades = 3
	p.StunTime, p.StunMax = 5, 5
	env := &netPredictEnv{arena: arena}
	in := PlayerInputState{Right: true, Up: true, Shoot: true, Grenade: true}
	for i := 0; i < 5; i++ {
		if !predictStep(p, in, env) {
			t.Fatal("prediction step refused")
		}
		if p.X != 300 || p.ShotsFired != 0 || (p.GrenadeHeld && p.StunTime > 0) {
			t.Fatalf("stunned guest moved/shot in prediction: x %.1f shots %d", p.X, p.ShotsFired)
		}
	}
	if p.StunTime != 0 {
		t.Fatalf("stun not counted down: %d", p.StunTime)
	}
	predictStep(p, in, env)
	predictStep(p, in, env)
	if p.X <= 300 {
		t.Fatal("guest did not regain control after the stun")
	}
}
