package game

import "math"

// ai_pickup.go: how much a bot wants a crate or powerup (developed).
//
// The source playerAI only went for a pickup that was nearer than the
// nearest enemy (plus a forced break for EXTRA LIFE and JETPACK). In practice
// an enemy is almost always nearer, so bots barely collected anything, and
// the crate approach also stopped 200 px short of the arena edges. Bots now
// weigh every pickup by usefulness (a weapon crate while holding the starter
// pistol, an extra life when lives run low, powerups by kind), by reach cost
// (vertical distance costs more) and by danger (enemies camping it, live
// grenades, fire and gas next to it, a narrow ledge), and compare that with
// the urge to fight the nearest enemy. Pickups with no floor under them are
// never chased. Skill (aiThrowSkill: campaign level, 0.6 in custom games)
// scales how carefully the danger is judged.

const (
	aiPickupReachScale    = 300.0 // score = value * scale / (cost + offset)
	aiPickupReachOffset   = 200.0
	aiPickupUpCost        = 1.6 // vertical climb costs more than walking
	aiPickupDownCost      = 0.7
	aiFightUrgeScale      = 250.0 // urge = scale / (enemyDist + offset)
	aiFightUrgeOffset     = 150.0
	aiPickupStickBonus    = 1.3   // keep the pickup already being walked to
	aiPickupFloorReach    = 320.0 // a floor at most this far below the pickup
	aiPickupEdgeMargin    = 30.0  // bots walk this close to the arena edge for a pickup
	aiPickupCampRadius    = 100.0 // an enemy this close to the pickup guards it
	aiPickupHazardReach   = 60.0  // fire / cloud edge this close spoils it
	aiPickupSideFireRange = 420.0 // while walking to a pickup, shoot enemies this close
)

// aiPickupValue is the usefulness of a pickup to p (0 = worthless).
func aiPickupValue(p *Player, pickup aiPickupRef) float64 {
	if pickup.Kind == aiTargetCrate {
		w := p.Weapon
		switch {
		case w.Bullets <= 0:
			return 1.5
		case w.Def.Number == p.DefaultWeapon || w.Def.Bullets >= 9999:
			return 1.2 // starter / infinite pistol: any crate is an upgrade
		case w.Def.Bullets > 0 && w.Bullets*4 <= w.Def.Bullets:
			return 0.9 // nearly empty
		}
		return 0.45
	}
	switch pickup.Type {
	case 0: // EXTRA LIFE
		if p.IsDouble {
			return 0
		}
		v := 1.0
		if p.TotalLives > 0 && p.TotalLives < 1000 {
			switch {
			case p.Lives <= 1:
				v = 3
			case p.Lives <= 2 || p.Lives*3 <= p.TotalLives:
				v = 2
			}
		}
		return v
	case 1: // INVISIBILITY
		if p.InvisibleTime > 0 {
			return 0.15
		}
		return 0.8
	case 2: // SHIELD
		if p.ShieldTime > 60 {
			return 0.15
		}
		return 0.9
	case 3: // JETPACK
		if p.JetFuel > 50 {
			return 0.15
		}
		return 0.7
	case 4: // DOUBLE
		return 0.9
	case 5: // SPEED
		if p.SpeedTime > 60 {
			return 0.15
		}
		return 0.55
	case 6: // MINI (smaller target)
		return 0.5
	case powerupAkimbo:
		if p.AkimboTime > 0 || isMeleeWeapon(p.Weapon.Def.Number) {
			return 0.2
		}
		return 0.85
	case powerupBallisticShield:
		if p.ShieldGearPickup || p.AbilityNumber == abilityBallisticShield {
			return 0.1
		}
		return 0.75
	case powerupSlowMo:
		return 0.4
	}
	return 0.3
}

// aiPickupReachable: the pickup lies over the arena and has a floor under
// it (a falling crate lands on it; a powerup floats 40 px above one).
func aiPickupReachable(g *Game, pickup aiPickupRef) bool {
	left, _, right, _, ok := platformBounds(g.arena.Platforms)
	if !ok || pickup.X < left+4 || pickup.X > right-4 || pickup.Y > g.arena.LowestY+60 {
		return false
	}
	for _, r := range g.arena.Platforms {
		if r.ContainsX(pickup.X) && r.Y >= pickup.Y-12 && r.Y <= pickup.Y+aiPickupFloorReach {
			return true
		}
	}
	return false
}

// aiPickupCost is the effort to reach the pickup in px-equivalents.
func aiPickupCost(p *Player, pickup aiPickupRef) float64 {
	dx := math.Abs(pickup.X - p.X)
	dy := (pickup.Y + 30) - p.Y // feet level of a player standing at it
	if dy < 0 {
		return dx + -dy*aiPickupUpCost
	}
	return dx + dy*aiPickupDownCost
}

// aiPickupSafety is a 0..1 multiplier: enemies guarding the pickup, live
// throwables, fire and gas clouds next to it, a narrow ledge.
func aiPickupSafety(p *Player, g *Game, pickup aiPickupRef, skill float64) float64 {
	safety := 1.0
	myDist := math.Hypot(pickup.X-p.X, pickup.Y-p.Y)
	for _, e := range g.aiTargetPool() {
		if e == nil || !e.Active || e.Team == p.Team || e.scoreOwnerID() == p.scoreOwnerID() {
			continue
		}
		d := math.Hypot(e.X-pickup.X, e.Y-30-pickup.Y)
		if d < aiPickupCampRadius && d < myDist {
			safety *= 0.55
		}
	}
	for i := range g.grenades {
		gr := &g.grenades[i]
		if gr.Dead {
			continue
		}
		if r, _, harmful := aiThrowHarmRadius(gr.Type); harmful && math.Hypot(gr.X-pickup.X, gr.Y-pickup.Y) < r+20 {
			safety *= 0.15
		}
	}
	for i := range g.firePatches {
		f := &g.firePatches[i]
		if !f.Dead && math.Abs(f.X-pickup.X) < aiPickupHazardReach && math.Abs(f.Y-(pickup.Y+30)) < 60 {
			safety *= 0.3
			break
		}
	}
	for i := range g.areaEffects {
		a := &g.areaEffects[i]
		if a.Dead || (a.Kind != areaEffectGas && a.Kind != areaEffectTear) {
			continue
		}
		if a.Kind == areaEffectTear && p.AbilityNumber == abilityGasMask {
			continue
		}
		if math.Hypot(a.X-pickup.X, a.Y-pickup.Y) < a.Radius+aiPickupHazardReach/2 {
			safety *= 0.3
		}
	}
	// A pickup at the very end of a ledge is easy to overshoot.
	for _, r := range g.arena.Platforms {
		if r.ContainsX(pickup.X) && r.Y >= pickup.Y-12 && r.Y <= pickup.Y+aiPickupFloorReach {
			if pickup.X-r.X < 25 || r.X+r.W-pickup.X < 25 {
				safety *= 0.75
			}
			break
		}
	}
	// Careless low-skill bots weigh danger less.
	return 1 - (1-safety)*(0.4+0.6*clamp01(skill))
}

// aiPickupScore combines value, reach and danger. 0 = not worth it.
func aiPickupScore(p *Player, g *Game, pickup aiPickupRef, skill float64) float64 {
	if !aiPickupReachable(g, pickup) {
		return 0
	}
	v := aiPickupValue(p, pickup)
	if v <= 0 {
		return 0
	}
	return v * aiPickupReachScale / (aiPickupCost(p, pickup) + aiPickupReachOffset) * aiPickupSafety(p, g, pickup, skill)
}

// aiFightUrge is how strongly the nearest visible enemy at enemyDist holds
// the bot's attention.
func aiFightUrge(enemyDist float64) float64 {
	return aiFightUrgeScale / (enemyDist + aiFightUrgeOffset)
}

// aiChoosePickup replaces the source "nearest wins" pickup pass of
// prepareAITarget. enemyDist < 0 means no enemy in sight. prevSerial and
// prevKind are the pickup the bot was already going for (hysteresis).
func aiChoosePickup(p *Player, g *Game, enemyDist float64, prevKind, prevSerial int) (aiPickupRef, bool) {
	skill := aiThrowSkill(p, g)
	var best aiPickupRef
	bestScore := 0.0
	for _, pickup := range sourceCrateArray(g) {
		if !aiPickupReachable(g, pickup) {
			continue
		}
		// Exact source precedence kept for its forced breaks:
		// (this._name != "double" && powerupnumber == 0) || powerupnumber == 3
		// (EXTRA LIFE / JETPACK), as long as the pickup is reachable and
		// not inside a live blast.
		if pickup.Kind == aiTargetPowerup && ((!p.IsDouble && pickup.Type == 0) || pickup.Type == 3) &&
			aiPickupSafety(p, g, pickup, 1) > 0.25 {
			return pickup, true
		}
		s := aiPickupScore(p, g, pickup, skill)
		if pickup.Kind == prevKind && pickup.Serial == prevSerial {
			s *= aiPickupStickBonus
		}
		if s > bestScore {
			best, bestScore = pickup, s
		}
	}
	if bestScore <= 0 {
		return aiPickupRef{}, false
	}
	if enemyDist >= 0 && bestScore <= aiFightUrge(enemyDist) {
		return aiPickupRef{}, false
	}
	return best, true
}

// aiPickupSideFire: a bot walking to a pickup still shoots an enemy it
// faces on its own level instead of ignoring the fight.
func aiPickupSideFire(p *Player, g *Game) {
	if p.AIShoot || !p.AITargetValid || (p.AITargetKind != aiTargetCrate && p.AITargetKind != aiTargetPowerup) {
		return
	}
	for _, e := range g.aiTargetPool() {
		if e == nil || !e.Active || e.Team == p.Team || e.scoreOwnerID() == p.scoreOwnerID() || !g.aiCanDetect(p, e) {
			continue
		}
		if e.Y >= p.Y+20 || e.Y <= p.Y-80 || math.Abs(e.X-p.X) > aiPickupSideFireRange {
			continue
		}
		if (e.X > p.X && p.Facing == 1) || (e.X < p.X && p.Facing == -1) {
			if p.Weapon.Def.Shotgun > 0 && math.Abs(e.X-p.X) >= 150 {
				continue
			}
			p.AIShoot = true
			return
		}
	}
}

// aiRecoverFromVoid (developed): a bot that slid off a ledge and is falling
// with nothing under it steers back to the nearest platform it can still
// reach and uses its remaining air jump, instead of dropping off the map. The
// source AI only recovered at the outer ends of the arena.
func aiRecoverFromVoid(p *Player, platforms []Rect) {
	if p.JumpNum == 2 || p.VY <= 2 {
		return
	}
	for _, r := range platforms {
		if r.ContainsX(p.X) && r.Y >= p.Y-4 {
			return // something below catches the fall
		}
	}
	bestD, bestX := math.Inf(1), 0.0
	for _, r := range platforms {
		if r.Y < p.Y-90 {
			continue // too high to get back onto
		}
		x := math.Max(r.X+20, math.Min(p.X, r.X+r.W-20))
		if d := math.Abs(x - p.X); d < bestD {
			bestD, bestX = d, x
		}
	}
	if math.IsInf(bestD, 1) || bestD > 260 {
		return
	}
	// Jump only once the fall has started in earnest, so the air jump is
	// not spent at the top of the arc.
	p.AIUp = (p.JumpNum == 1 || p.JumpNum == 11) && p.VY > 6
	p.AILockLeft, p.AILockRight = 0, 0
	p.AILeft, p.AIRight = bestX < p.X, bestX > p.X
}
