package game

import "math"

// ai_fire_discipline.go: bots with heavy weapons pick their shots (developed).
//
// A bot whose mission / starter weapon is a one-round launcher gets it back
// on every discard (combat.go re-equips DefaultWeapon), so it effectively has
// unlimited rockets and used to fire one every ROF (~1.3 s for an AT4) at
// anything on its level: a wall of explosions. Heavy weapons now follow fire
// discipline, for bots only (human weapons are untouched):
//
//   - Explosives (rockets, top-attack, HIMARS, grenade launchers) are only
//     fired at a visible target in range, not point blank (self-splash), and
//     straight rockets only with a clear line (no platform in between).
//   - With effectively unlimited ammo (the weapon comes back on discard, a
//     9999-round gun, or the INFINITE AMMO modifier) each class keeps a
//     minimum gap between shots, flamethrowers and machine guns fire in
//     bursts with pauses, and after a heavy shot the bot sometimes steps to
//     a new spot instead of standing and firing again.

type aiHeavyClass int

const (
	aiHeavyNone aiHeavyClass = iota
	aiHeavyRocket
	aiHeavyGrenade
	aiHeavyFlame
	aiHeavyMG
)

type aiHeavyRule struct {
	MinGap   int     // ticks from one shot to the next trigger pull (unlimited ammo)
	Burst    int     // ticks of continuous fire before a pause (flame / MG)
	Pause    int     // pause after a burst
	MinRange float64 // never closer (self-splash)
	MaxRange float64 // 0: no limit
	NeedLOS  bool    // straight flight: needs a clear line to the target
}

var aiHeavyRules = map[aiHeavyClass]aiHeavyRule{
	aiHeavyRocket:  {MinGap: 75, MinRange: 130, MaxRange: 720, NeedLOS: true}, // 2.5 s
	aiHeavyGrenade: {MinGap: 50, MinRange: 110, MaxRange: 560},                // 1.7 s
	aiHeavyFlame:   {Burst: 36, Pause: 30, MaxRange: aiFlameMaxRange},
	aiHeavyMG:      {Burst: 30, Pause: 24},
}

const aiHeavyRepositionTicks = 8

// A flamethrower stream reaches ~300 px and flies flat (it curls up a
// little), so bots only open fire at a target inside aiFlameMaxRange and
// within aiFlameMaxDY of their own height: no burning fuel at a target on
// another floor.
const (
	aiFlameMaxRange = 290.0
	aiFlameMaxDY    = 70.0
)

func aiHeavyClassOf(number int) aiHeavyClass {
	if number == 55 { // source MINIGUN
		return aiHeavyMG
	}
	spec, ok := developedWeaponSpec(number)
	if !ok {
		return aiHeavyNone
	}
	switch spec.Projectile {
	case DevelopedProjectileRocket, DevelopedProjectileArcRocket, DevelopedProjectileTopAttack, DevelopedProjectileStrike:
		return aiHeavyRocket
	case DevelopedProjectileGrenade:
		return aiHeavyGrenade
	case DevelopedProjectileFlame:
		return aiHeavyFlame
	}
	if spec.Category == DevelopedCategoryLMG {
		return aiHeavyMG
	}
	return aiHeavyNone
}

// aiUnlimitedAmmo: the bot can keep firing this weapon forever.
func aiUnlimitedAmmo(p *Player, g *Game) bool {
	n := p.Weapon.Def.Number
	if p.Weapon.Def.Bullets >= 9999 || p.Weapon.Bullets >= 9999 {
		return true
	}
	if g != nil && g.customModifierActive(customModifierInfiniteAmmo) {
		return true
	}
	// Discard re-equips DefaultWeapon (modes 1/3/5) for guns >= 9.
	return n >= 9 && n == p.DefaultWeapon && p.GameMode != SourceGameModeGunGame && p.GameMode != SourceGameModeInstagib
}

// aiHeavyShotOK: the trigger pull is worth it for an explosive weapon.
func aiHeavyShotOK(p *Player, g *Game, rule aiHeavyRule, unlimited bool) bool {
	target := sourceAITargetPlayer(p, g)
	if target == nil {
		// Blind fire into a search spot: fine for a limited magazine, not
		// for an endless launcher.
		return !unlimited
	}
	d := math.Abs(target.X - p.X)
	if d < rule.MinRange || (rule.MaxRange > 0 && d > rule.MaxRange) {
		return false
	}
	if rule.NeedLOS {
		facing := float64(p.Facing)
		if facing == 0 {
			facing = 1
		}
		mx, my := p.X+23*facing, p.Y-38
		for _, r := range g.arena.Platforms {
			if segmentIntersectsRect(mx, my, target.X, target.Y-35, r) {
				return false
			}
		}
	}
	return true
}

// aiHeavyFireDiscipline runs last in decideAIController, after every other
// rule that may have set AIShoot.
func aiHeavyFireDiscipline(p *Player, g *Game) {
	if p == nil || !p.AI || !p.Active {
		return
	}
	class := aiHeavyClassOf(p.Weapon.Def.Number)
	if class == aiHeavyNone {
		p.AIHeavyCooldown, p.AIHeavyBurst = 0, 0
		p.AIHeavyShots = p.ShotsFired
		return
	}
	rule := aiHeavyRules[class]
	unlimited := aiUnlimitedAmmo(p, g)
	fired := p.ShotsFired > p.AIHeavyShots
	p.AIHeavyShots = p.ShotsFired

	if unlimited {
		switch class {
		case aiHeavyRocket, aiHeavyGrenade:
			if fired {
				p.AIHeavyCooldown = rule.MinGap
				aiHeavyReposition(p, g)
			}
		default:
			// Ticks of held fire (a burst), then a pause.
			if p.AIShoot && p.AIHeavyCooldown == 0 {
				p.AIHeavyBurst++
				if p.AIHeavyBurst > rule.Burst {
					p.AIHeavyBurst = 0
					p.AIHeavyCooldown = rule.Pause
					aiHeavyReposition(p, g)
				}
			} else if !p.AIShoot {
				p.AIHeavyBurst = 0
			}
		}
		if p.AIHeavyCooldown > 0 {
			p.AIHeavyCooldown--
			p.AIShoot = false
			return
		}
	}
	if !p.AIShoot {
		return
	}
	switch class {
	case aiHeavyRocket, aiHeavyGrenade:
		if !aiHeavyShotOK(p, g, rule, unlimited) {
			p.AIShoot = false
		}
	case aiHeavyFlame:
		if t := sourceAITargetPlayer(p, g); t == nil || math.Abs(t.X-p.X) > rule.MaxRange || math.Abs(t.Y-p.Y) > aiFlameMaxDY {
			p.AIShoot = false
		}
	}
}

// aiHeavyReposition: after a heavy shot a grounded bot sometimes steps to
// one side (where there is floor) instead of firing from the same spot.
func aiHeavyReposition(p *Player, g *Game) {
	if p.JumpNum != 2 || (p.ShotsFired+p.ID)%3 != 0 {
		return
	}
	dir := 1.0
	if (p.ShotsFired/3+p.ID)%2 == 0 {
		dir = -1
	}
	floor := func(d float64) bool {
		return pointHitsPlatforms(g.arena.Platforms, p.X+64*d, p.Y+16) && pointHitsPlatforms(g.arena.Platforms, p.X+130*d, p.Y+16)
	}
	if !floor(dir) {
		dir = -dir
		if !floor(dir) {
			return
		}
	}
	if dir < 0 {
		p.AILockLeft, p.AILockRight = aiHeavyRepositionTicks, 0
	} else {
		p.AILockRight, p.AILockLeft = aiHeavyRepositionTicks, 0
	}
}
