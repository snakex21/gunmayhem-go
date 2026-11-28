package game

import "math"

// FGM-148 Javelin top attack. The missile launches up and forward (soft
// launch, the TopAttack branch of the fire code), then flies one of two
// profiles, decided on its first guided tick:
//
//   - top attack: it climbs toward a waypoint javelinCruiseHeight above the
//     target's chest, set back from the target by the dive run, so it arcs
//     over; once the target is within the dive slope (about 50 degrees
//     down) it pitches over and commits to a straight dive at the point the
//     target's feet will reach if it keeps its current speed
//     (javelinPounce). Every tick of the climb re-checks the remaining path
//     (missile -> waypoint -> target, javelinClearance from every platform)
//     and lowers the waypoint under a ceiling in javelinCeilingStep steps;
//   - direct attack (the original Javelin flight, guided with a committed
//     terminal phase): when the target is closer than javelinTopMinRange
//     horizontally, or when no path with at least javelinMinCruiseHeight of
//     room is clear (low ceiling, target under a roof, missile under the
//     target's floor). A top-attack missile may fall back to direct attack
//     during its climb, never the other way round.
//
// Fairness: the pitch-over is the warning (plus the impact reticle drawn by
// drawJavelinDiveWarning). A target that keeps still or keeps running is
// hit; one that starts, stops or turns when the missile tips over is missed
// (the dive takes ~0.5 s), and a dive that misses the body strikes the floor
// with a shaped charge: javelinDiveBlastScale of the blast radius. Numbers:
// specials_balance_test.go TestJavelinTopAttackDodgeable.
//
// The profile is host state (unexported Bullet.seekMode, never on the wire):
// online guests draw the host's missile from the snapshot, and a guest's own
// shot is predicted by its local copy running this same code against the
// drawn players until the host's missile reaches the playout
// (netShotHandover). No protocol change.

type javelinSeekMode int8

const (
	javelinSeekUndecided javelinSeekMode = iota
	javelinSeekTop
	javelinSeekDive
	javelinSeekDirect
)

// Javelin guidance tuning (30 TPS ticks). Direct attack: speed 18 / steer
// .16 with a terminal phase inside 130 px keeps standing and running targets
// hit, while zigzagging or jumping targets can dodge it.
const (
	javelinGuidedSpeed      = 18.0
	javelinSteerRate        = .16
	javelinTerminalDistance = 130.0
	javelinTerminalMinTime  = 16

	// Top attack: apex 170 px over the target's chest (inside the 600 px
	// view), at least 80 px of room under a ceiling, top attack only past
	// 120 px of horizontal distance on the first guided tick (about 220 px
	// from the launcher), a dive that starts dx <= 0.8 * height + 24 px out
	// (about 50 degrees) and a 14 px gap kept to platforms.
	javelinCruiseHeight    = 170.0
	javelinMinCruiseHeight = 80.0
	javelinCeilingStep     = 22.0
	javelinTopMinRange     = 120.0
	javelinDiveSlope       = .8
	javelinDiveRunPad      = 24.0
	javelinClearance       = 14.0
	javelinClimbSteerRate  = .2
	javelinLaunchTicks     = 10
	javelinLaunchLook      = 4.0
	javelinAimChestOffset  = 28.0

	// Dive: 17 px/tick straight at a point 10 px above the target's feet
	// (inside the hitbox); a floor strike keeps 45 % of the blast radius
	// (225 -> 101 px), so a dodged dive pushes less than a rifle round.
	javelinDiveSpeed        = 17.0
	javelinDiveAimAboveFeet = 10.0
	javelinDiveBlastScale   = .45
)

// javelinDiveBlast: the radius scale of a diving Javelin that misses the
// body and strikes the floor.
func javelinDiveBlast(b *Bullet) float64 {
	if b.DevelopedProjectile == DevelopedProjectileTopAttack && b.seekMode == javelinSeekDive {
		return javelinDiveBlastScale
	}
	return 1
}

func updateJavelinGuidance(arena Map, b *Bullet, players []*Player) {
	if b.Time <= javelinLaunchTicks {
		// A short climb remains visible on normal maps. Under a low ceiling
		// (a platform within the next javelinLaunchLook ticks of the climb)
		// it levels off and the flight becomes a direct attack.
		b.VY += .42
		if b.VY < 0 && !javelinSegmentClear(arena, b.X, b.Y, b.X+b.VX*javelinLaunchLook, b.Y+b.VY*javelinLaunchLook) {
			b.VY *= .2
			b.seekMode = javelinSeekDirect
		}
		return
	}
	if b.GuidanceLost {
		if b.seekMode != javelinSeekDive {
			b.VY += .35 // a committed dive flies straight at its point
		}
		return
	}
	target := javelinTarget(b, players)
	if target == nil {
		b.VY += 1.35
		if math.Abs(b.VX) < 18 {
			b.VX += .35 * float64(b.Facing)
		}
		return
	}
	aimX, aimY := target.X, target.Y-javelinAimChestOffset
	dx, dy := aimX-b.X, aimY-b.Y
	distance := math.Hypot(dx, dy)
	if distance < 1 {
		return
	}
	if b.seekMode == javelinSeekUndecided {
		b.seekMode = javelinSeekDirect
		if math.Abs(dx) >= javelinTopMinRange {
			b.seekMode = javelinSeekTop
		}
	}
	if b.seekMode == javelinSeekTop {
		cruiseY, ok := javelinCruiseAltitude(arena, b.X, b.Y, aimX, aimY)
		switch {
		case !ok:
			b.seekMode = javelinSeekDirect
		case math.Abs(dx) <= math.Max(0, aimY-b.Y)*javelinDiveSlope+javelinDiveRunPad || dx*float64(javelinSide(b, dx)) < 0:
			b.seekMode = javelinSeekDive
			javelinPounce(b, target)
			return
		default:
			wx, wy := javelinWaypoint(b.X, aimX, aimY, cruiseY)
			javelinSteer(b, wx-b.X, wy-b.Y, javelinGuidedSpeed, javelinClimbSteerRate)
			return
		}
	}
	if b.seekMode != javelinSeekDive && distance < javelinTerminalDistance && b.Time > javelinTerminalMinTime {
		// Terminal phase: the seeker commits to its current line, so a target
		// that zigzags or jumps at the last moment can still dodge.
		b.GuidanceLost = true
		b.VY += .35
		return
	}
	// Direct attack: smooth steering keeps a shallow arc instead of snapping.
	javelinSteer(b, dx, dy, javelinGuidedSpeed, javelinSteerRate)
}

// javelinTarget is the nearest hittable player not behind the missile.
func javelinTarget(b *Bullet, players []*Player) *Player {
	var target *Player
	bestDistance := math.MaxFloat64
	for _, p := range players {
		if !bulletCanHitPlayer(b, p) {
			continue
		}
		dx := p.X - b.X
		if dx*float64(b.Facing) < -45 {
			continue
		}
		dy := p.Y - javelinAimChestOffset - b.Y
		if d := dx*dx + dy*dy; d < bestDistance {
			bestDistance = d
			target = p
		}
	}
	return target
}

// javelinSide is the direction the missile is attacking in.
func javelinSide(b *Bullet, dx float64) int {
	if b.Facing != 0 {
		return b.Facing
	}
	if dx < 0 {
		return -1
	}
	return 1
}

func javelinSteer(b *Bullet, dx, dy, speed, rate float64) {
	d := math.Hypot(dx, dy)
	if d < 1 {
		return
	}
	b.VX += (dx/d*speed - b.VX) * rate
	b.VY += (dy/d*speed - b.VY) * rate
}

// javelinWaypoint is the top of the arc: at cruise height, one dive run
// short of the target.
func javelinWaypoint(x, aimX, aimY, cruiseY float64) (float64, float64) {
	run := (aimY-cruiseY)*javelinDiveSlope + javelinDiveRunPad
	if aimX < x {
		return aimX + run, cruiseY
	}
	return aimX - run, cruiseY
}

// javelinCruiseAltitude returns the highest clear cruise height (at most
// javelinCruiseHeight over the aim point): the path missile -> waypoint ->
// target must keep javelinClearance from every platform. ok is false when
// no height with at least javelinMinCruiseHeight of room is clear.
func javelinCruiseAltitude(arena Map, x, y, aimX, aimY float64) (float64, bool) {
	for h := javelinCruiseHeight; h >= javelinMinCruiseHeight; h -= javelinCeilingStep {
		cruiseY := aimY - h
		wx, wy := javelinWaypoint(x, aimX, aimY, cruiseY)
		if y < cruiseY {
			// Already above the planned cruise: fly level to the waypoint.
			wy = y
		}
		if javelinSegmentClear(arena, x, y, wx, wy) && javelinSegmentClear(arena, wx, wy, aimX, aimY) {
			return cruiseY, true
		}
	}
	return 0, false
}

func javelinSegmentClear(arena Map, x0, y0, x1, y1 float64) bool {
	for _, r := range arena.Platforms {
		grown := Rect{X: r.X - javelinClearance, Y: r.Y - javelinClearance, W: r.W + 2*javelinClearance, H: r.H + 2*javelinClearance}
		if segmentIntersectsRect(x0, y0, x1, y1, grown) {
			return false
		}
	}
	return true
}

// javelinPounce pitches the missile over at the top of its arc and commits
// it to a straight dive (no gravity) at the point where the target will be
// at impact if it keeps its current speed.
func javelinPounce(b *Bullet, target *Player) {
	x, y := target.X, target.Y-javelinDiveAimAboveFeet
	for i := 0; i < 3; i++ {
		eta := math.Hypot(x-b.X, y-b.Y) / javelinDiveSpeed
		x = target.X + target.VX*eta
	}
	dx, dy := x-b.X, y-b.Y
	d := math.Hypot(dx, dy)
	if d < 1 {
		return
	}
	b.VX, b.VY = dx/d*javelinDiveSpeed, dy/d*javelinDiveSpeed
	b.GuidanceLost = true
}
