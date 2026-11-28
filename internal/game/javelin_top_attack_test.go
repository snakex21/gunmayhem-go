package game

import (
	"math"
	"testing"
)

// javelinFlight fires the Javelin from x=100 on map m at a standing target
// d px away and returns the missile's highest point, its last velocity, the
// profiles it used and whether the target took a hit.
type javelinFlightResult struct {
	minY        float64
	lastVX      float64
	lastVY      float64
	modes       map[javelinSeekMode]bool
	hit         bool
	ticks       int
	targetChest float64
}

func javelinFlight(m Map, d float64) javelinFlightResult {
	s := sbPlayer(1, 100, 400, 1)
	s.EquipWeapon(89)
	tg := sbPlayer(2, 100+d, 400, -1)
	w := &sbWorld{m: m, players: []*Player{s, tg}}
	r := javelinFlightResult{minY: math.Inf(1), modes: map[javelinSeekMode]bool{}, targetChest: tg.Y - javelinAimChestOffset}
	fired := false
	for f := 0; f < 150; f++ {
		s.X, s.Y, s.VX = 100, 400, 0
		vx0 := tg.VX
		w.step(f < 3)
		if math.Abs(tg.VX-vx0) > 40 {
			r.hit = true
		}
		alive := false
		for _, b := range w.bullets {
			if b.DevelopedProjectile != DevelopedProjectileTopAttack {
				continue
			}
			alive, fired = true, true
			r.minY = math.Min(r.minY, b.Y)
			r.lastVX, r.lastVY = b.VX, b.VY
			r.modes[b.seekMode] = true
			r.ticks = b.Time
		}
		if fired && !alive {
			break
		}
	}
	return r
}

func TestJavelinTopAttackArcsOverAndDives(t *testing.T) {
	for _, d := range []float64{300, 500, 700} {
		r := javelinFlight(sbFlat(), d)
		apex := r.targetChest - r.minY
		dive := math.Atan2(r.lastVY, math.Abs(r.lastVX)) * 180 / math.Pi
		t.Logf("%.0f px: apex %.0f px over the chest, dive %.0f deg, %.2f s, hit %v", d, apex, dive, float64(r.ticks)/30, r.hit)
		if !r.modes[javelinSeekDive] || r.modes[javelinSeekDirect] {
			t.Errorf("%.0f px: modes %v, want a top-attack dive", d, r.modes)
		}
		if apex < 120 || apex > javelinCruiseHeight+20 {
			t.Errorf("%.0f px: apex %.0f px over the target, want 120..190", d, apex)
		}
		if dive < 40 {
			t.Errorf("%.0f px: dive angle %.0f deg, want a steep top attack (>= 40)", d, dive)
		}
		if !r.hit {
			t.Errorf("%.0f px: standing target not hit", d)
		}
	}
}

func TestJavelinFallsBackToDirectAttack(t *testing.T) {
	floor := Rect{X: -560, Y: 400, W: 2040, H: 30}
	cases := []struct {
		name string
		m    Map
		d    float64
	}{
		{"close target", sbFlat(), 150},
		// A ceiling 100 px over the heads: no room for the arc (and the
		// soft launch levels off instead of striking it).
		{"low ceiling", Map{Gravity: DefaultGravity, Platforms: []Rect{floor, {X: -560, Y: 280, W: 2040, H: 20}}, LowestY: 900}, 450},
		// A roof over the target only.
		{"roofed target", Map{Gravity: DefaultGravity, Platforms: []Rect{floor, {X: 470, Y: 300, W: 160, H: 16}}, LowestY: 900}, 450},
	}
	for _, c := range cases {
		r := javelinFlight(c.m, c.d)
		t.Logf("%s: modes %v, hit %v, highest y %.0f", c.name, r.modes, r.hit, r.minY)
		if !r.modes[javelinSeekDirect] || r.modes[javelinSeekDive] {
			t.Errorf("%s: modes %v, want the direct attack", c.name, r.modes)
		}
		if !r.hit {
			t.Errorf("%s: standing target not hit by the direct attack", c.name)
		}
	}
}

// Under a ceiling with room for a lower arc the waypoint drops below it.
func TestJavelinTopAttackLowersUnderCeiling(t *testing.T) {
	ceiling := Rect{X: -560, Y: 160, W: 2040, H: 20}
	m := Map{Gravity: DefaultGravity, Platforms: []Rect{{X: -560, Y: 400, W: 2040, H: 30}, ceiling}, LowestY: 900}
	r := javelinFlight(m, 500)
	t.Logf("modes %v, highest y %.0f (ceiling bottom %.0f), hit %v", r.modes, r.minY, ceiling.Y+ceiling.H, r.hit)
	if !r.modes[javelinSeekDive] {
		t.Fatalf("modes %v, want a (lowered) top attack", r.modes)
	}
	if r.minY < ceiling.Y+ceiling.H+javelinClearance-2 {
		t.Errorf("missile rose to y %.0f, into the ceiling's clearance (bottom %.0f)", r.minY, ceiling.Y+ceiling.H)
	}
	if !r.hit {
		t.Error("standing target not hit")
	}
}

// The diving missile's floor strike is a shaped charge; a direct body hit
// and the direct attack keep the full blast.
func TestJavelinDiveFloorStrikeBlast(t *testing.T) {
	b := Bullet{DevelopedProjectile: DevelopedProjectileTopAttack, seekMode: javelinSeekDive}
	if got := javelinDiveBlast(&b); got != javelinDiveBlastScale {
		t.Fatalf("dive blast scale %.2f want %.2f", got, javelinDiveBlastScale)
	}
	b.seekMode = javelinSeekDirect
	if got := javelinDiveBlast(&b); got != 1 {
		t.Fatalf("direct attack blast scale %.2f want 1", got)
	}
	rocket := Bullet{DevelopedProjectile: DevelopedProjectileRocket, seekMode: javelinSeekDive}
	if javelinDiveBlast(&rocket) != 1 {
		t.Fatal("only the Javelin has the shaped-charge floor strike")
	}
}

// Every pair of platforms (>= 60 px wide, >= 200 px apart) of the 13 GM1
// and 9 GM2 maps: shooter and a standing target pinned to the centres. GM
// maps stack their platforms ~90 px apart, so most pairs have a platform
// overhead and get the direct attack; the top attack flies only under open
// sky and must never strike a ceiling. Before the top attack (and the
// launch level-off under a low ceiling) 220 of these 644 shots hit; now
// about 417 (78 by top attack).
func TestJavelinOnSourceMaps(t *testing.T) {
	g := New()
	ids := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13}
	for i := 1; i <= 9; i++ {
		ids = append(ids, gm2MapID(i))
	}
	tot := map[string]int{}
	for _, id := range ids {
		m, ok := g.ensureMap(id)
		if !ok {
			continue
		}
		cnt := map[string]int{}
		for ai, a := range m.Platforms {
			for bi, bp := range m.Platforms {
				if ai == bi || a.W < 60 || bp.W < 60 {
					continue
				}
				sx, tx := a.X+a.W/2, bp.X+bp.W/2
				if math.Abs(tx-sx) < 200 {
					continue
				}
				facing := 1
				if tx < sx {
					facing = -1
				}
				s := sbPlayer(1, sx, a.Y, facing)
				s.EquipWeapon(89)
				tg := sbPlayer(2, tx, bp.Y, -facing)
				w := &sbWorld{m: m, players: []*Player{s, tg}}
				hit, mode := false, javelinSeekUndecided
				fired := false
				for f := 0; f < 200; f++ {
					s.X, s.Y, s.VX, s.VY = sx, a.Y, 0, 0
					tg.X, tg.Y, tg.VX, tg.VY = tx, bp.Y, 0, 0
					w.step(f < 3)
					if math.Hypot(tg.VX, tg.VY) > 25 {
						hit = true
					}
					alive := false
					for _, b := range w.bullets {
						if b.DevelopedProjectile == DevelopedProjectileTopAttack {
							alive, fired = true, true
							if b.seekMode > mode {
								mode = b.seekMode
							}
						}
					}
					if fired && !alive {
						break
					}
				}
				k := map[javelinSeekMode]string{0: "none", 1: "top", 2: "dive", 3: "direct"}[mode]
				if hit {
					cnt[k+" hit"]++
				} else {
					cnt[k+" miss"]++
				}
			}
		}
		t.Logf("map %d: %v", id, cnt)
		for k, v := range cnt {
			tot[k] += v
		}
	}
	t.Logf("total: %v", tot)
	if tot["top miss"]+tot["dive miss"] > 0 {
		t.Errorf("a top attack missed a standing target: %v", tot)
	}
	shots := 0
	for _, v := range tot {
		shots += v
	}
	if hits := tot["direct hit"] + tot["dive hit"]; shots == 0 || hits*100 < shots*55 {
		t.Errorf("Javelin hit %d of %d standing targets, want >= 55%%", hits, shots)
	}
}
