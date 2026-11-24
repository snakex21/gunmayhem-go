package game

import (
	"fmt"
	"math"
	"sort"
	"testing"
)

// netplay_stall_test.go: what the host does with a guest's trigger around
// network stalls (netInputReplay), measured on the whole guest Game against
// a host Game (runGuestGameSim).

// burstScript holds fire for hold ticks every period ticks from first. Between
// bursts the player turns around (one tick of LEFT or RIGHT), so the recoil
// of one burst walks it back where the one before pushed it from.
func burstScript(first, period, hold int) feelScript {
	return func(k int) PlayerInputState {
		if k < first {
			return PlayerInputState{Left: k >= 10 && k < 12}
		}
		b, at := (k-first)/period, (k-first)%period
		turn := at == hold+2
		return PlayerInputState{Shoot: at < hold, Left: turn && b%2 == 1, Right: turn && b%2 == 0}
	}
}

// burstFire is the host's fire per burst of a burstScript.
type burstFire struct {
	shots  []int // shots per burst
	maxGap []int // longest host-tick interval between two shots of a burst
}

func (b *burstFire) note(burst, tick int, last *[2]int) {
	for len(b.shots) <= burst {
		b.shots = append(b.shots, 0)
		b.maxGap = append(b.maxGap, 0)
	}
	b.shots[burst]++
	if last[0] == burst && last[1] > 0 {
		b.maxGap[burst] = max(b.maxGap[burst], tick-last[1])
	}
	*last = [2]int{burst, tick}
}

func burstOf(frame, first, period int) int {
	if frame < first {
		return -1
	}
	return (frame - first) / period
}

// localBurstFire plays the script on a host Game directly (no network).
func localBurstFire(t *testing.T, script feelScript, first, period, ticks int, setup func(*Game)) burstFire {
	t.Helper()
	g := newFeelHostGame()
	setup(g)
	p := g.players[1]
	var res burstFire
	var last [2]int
	for k := 0; k < ticks; k++ {
		p.RemoteInput = script(k)
		shots := p.ShotsFired
		if err := g.Update(); err != nil {
			t.Fatal(err)
		}
		for n := shots; n < p.ShotsFired; n++ {
			if b := burstOf(k, first, period); b >= 0 {
				res.note(b, k, &last)
			}
		}
	}
	return res
}

// stallFire compares the host's fire over a link with the local fire of the
// same keys, burst by burst: extra shots (the host fired more than the
// keys do, e.g. it kept repeating a trigger let go during a stall), missing
// shots, and the worst extra gap inside a held burst.
type stallFire struct {
	extra, missing, shots, localShots int
	gapExcess                         int // ticks
	dryTicks                          int64
	// afterRelease: host shots fired on a dry tick standing in for an input
	// frame in which the guest no longer held the trigger.
	afterRelease int
}

func measureStallFire(t *testing.T, cfg guestSimConfig, first, period int, local burstFire) stallFire {
	t.Helper()
	var host burstFire
	var last [2]int
	hostTick, shots := 0, 0
	var dry int64
	afterRelease := 0
	dryRun := 0
	// seqTick[seq]: the guest tick (script index) of input frame seq.
	seqTick := map[uint32]int{}
	guestTick := 0
	cfg.guestHook = func(now float64, g *Game, arrived []guestSimSnapshot) {
		if seq := g.netplay.inputHistory.seq; seq > 0 {
			if _, ok := seqTick[seq]; !ok {
				seqTick[seq] = guestTick
			}
		}
		guestTick++
	}
	cfg.hostHook = func(now float64, g *Game, replay *netInputReplay) {
		hostTick++
		if replay.dryTicks > dry {
			dryRun++
		} else {
			dryRun = 0
		}
		p := g.players[1]
		for ; shots < p.ShotsFired; shots++ {
			if dryRun > 0 {
				if k, ok := seqTick[replay.appliedSeq+uint32(dryRun)]; ok && !cfg.script(k).Shoot {
					afterRelease++
				}
			}
			k, ok := seqTick[replay.appliedSeq]
			if !ok {
				continue
			}
			if b := burstOf(k, first, period); b >= 0 {
				host.note(b, hostTick, &last)
			}
		}
		dry = replay.dryTicks
	}
	runGuestGameSim(t, cfg)
	var r stallFire
	r.dryTicks = dry
	r.afterRelease = afterRelease
	n := min(len(host.shots), len(local.shots)) - 1 // the last burst may be cut off
	for b := 0; b < n; b++ {
		h, l := host.shots[b], local.shots[b]
		r.shots += h
		r.localShots += l
		r.extra += max(0, h-l)
		r.missing += max(0, l-h)
		r.gapExcess = max(r.gapExcess, host.maxGap[b]-local.maxGap[b])
	}
	return r
}

func (r stallFire) String() string {
	return fmt.Sprintf("host %d / local %d shots, fired after release %d; per burst extra %d, missing %d; worst extra gap %d ticks; dry ticks %d", r.shots, r.localShots, r.afterRelease, r.extra, r.missing, r.gapExcess, r.dryTicks)
}

// TestGuestReleasedFireNotRepeatedDuringStall: a trigger let go during a
// TCP retransmit stall is not fired on by the host while it repeats the
// guest's last input (netInputRepeatFireGrace), over seeds 1-12.
func TestGuestReleasedFireNotRepeatedDuringStall(t *testing.T) {
	const first, period, hold, ticks = 60, 37, 11, 1500
	script := burstScript(first, period, hold)
	for _, w := range []struct {
		name   string
		number int
	}{{"MAC-11", 116}, {"AK-12", 130}} {
		local := localBurstFire(t, script, first, period, ticks, equipGuest(w.number))
		total := stallFire{}
		for seed := int64(1); seed <= 12; seed++ {
			r := measureStallFire(t, guestSimConfig{rttMS: 150, jitterMS: 40, loss: 0.03, seed: seed, ticks: ticks, script: script, setup: equipGuest(w.number)}, first, period, local)
			t.Logf("%s seed %d: %v", w.name, seed, r)
			total.extra += r.extra
			total.afterRelease += r.afterRelease
			total.missing += r.missing
			total.shots += r.shots
			total.localShots += r.localShots
		}
		t.Logf("%s seeds 1-12: %v", w.name, total)
		if total.afterRelease > 2 {
			t.Errorf("%s: %d shots fired after the trigger was let go, over seeds 1-12", w.name, total.afterRelease)
		}
	}
}

// TestGuestHeldFireHasNoGapsUnderJitter: held automatic fire reaches the
// host without gaps or lost rounds at up to 60 ms of jitter (no loss).
func TestGuestHeldFireHasNoGapsUnderJitter(t *testing.T) {
	const first, period, hold, ticks = 60, 90, 70, 1200
	script := burstScript(first, period, hold)
	for _, w := range []struct {
		name   string
		number int
	}{{"MAC-11", 116}, {"AK-12", 130}} {
		local := localBurstFire(t, script, first, period, ticks, equipGuest(w.number))
		// A guest clock 0.5 % slow drains the host's input queue: the host
		// then runs dry every few seconds (as a slightly slow PC does).
		for _, c := range []struct {
			jitter, step float64
		}{{20, 1}, {40, 1}, {60, 1}, {60, 1.005}} {
			jitter := c.jitter
			worstGap, extra, missing := 0, 0, 0
			var dry int64
			for seed := int64(1); seed <= 6; seed++ {
				r := measureStallFire(t, guestSimConfig{rttMS: 100, jitterMS: jitter, seed: seed, ticks: ticks, script: script, setup: equipGuest(w.number), clientStepMS: simTickMS * c.step}, first, period, local)
				worstGap = max(worstGap, r.gapExcess)
				extra += r.extra
				missing += r.missing
				dry += r.dryTicks
			}
			t.Logf("%s jitter %.0f ms, guest clock x%.3f, seeds 1-6: worst extra gap %d ticks, extra %d, missing %d, host dry ticks %d", w.name, jitter, c.step, worstGap, extra, missing, dry)
			// A slow guest clock leaves the host one frame short every few
			// seconds; a round can then come one tick late (it did not before
			// the trigger grace, but the host kept firing after a release).
			if worstGap > max(0, int(math.Round((c.step-1)*200))) || missing > 0 {
				t.Errorf("%s jitter %.0f: held fire has gaps (%d ticks) or lost rounds (%d)", w.name, jitter, worstGap, missing)
			}
		}
	}
}

// correctionStats: the guest's own-player reconciliations over a run.
type correctionStats struct {
	corrections []float64 // reconciliation errors > 0.5 px
	snaps       int
	maxStep     float64 // largest per-tick visible correction (offset removed in one tick)
	worst       float64 // drawn vs host at the same input frame
}

func measureCorrections(t *testing.T, cfg guestSimConfig) correctionStats {
	t.Helper()
	var c correctionStats
	lastTick := uint32(0)
	cfg.guestHook = func(now float64, g *Game, arrived []guestSimSnapshot) {
		st := g.netPredict.stats
		if g.netPredict.baseTick != lastTick {
			lastTick = g.netPredict.baseTick
			if st.lastError > 0.5 {
				c.corrections = append(c.corrections, st.lastError)
			}
		}
		// stats.offset is the offset drawn this tick, netPredict.offX/offY
		// what is left of it for the next tick: the part blended out is the
		// visible slide of the character (a new correction itself moves
		// nothing: it is added to the offset).
		if g.netPredict.lastAppliedOK {
			c.maxStep = math.Max(c.maxStep, st.offset-math.Hypot(g.netPredict.offX, g.netPredict.offY))
		}
		c.snaps = st.snaps
	}
	r := runGuestGameSim(t, cfg)
	c.worst, _, _ = r.predictionError()
	return c
}

func percentile(a []float64, p float64) float64 {
	if len(a) == 0 {
		return 0
	}
	b := append([]float64(nil), a...)
	sort.Float64s(b)
	return b[min(len(b)-1, int(float64(len(b))*p))]
}

// TestGuestStallCorrectionNumbers logs the guest's own-player corrections
// over seeds 1-12 (walking, jumping and shooting with TCP stalls): how big
// the reconciliations are, how many snap, and the largest visible slide
// per tick.
func TestGuestStallCorrectionNumbers(t *testing.T) {
	script := func(k int) PlayerInputState {
		seg := (k / 40) % 4
		return PlayerInputState{Right: seg == 0, Left: seg == 2, Up: k%40 == 10 || k%40 == 11, Shoot: k%50 < 6}
	}
	var all []float64
	snaps, worstStep, worst := 0, 0.0, 0.0
	for seed := int64(1); seed <= 12; seed++ {
		c := measureCorrections(t, guestSimConfig{rttMS: 150, jitterMS: 40, loss: 0.02, seed: seed, ticks: 1200, script: script})
		t.Logf("seed %2d: %3d corrections, median %.1f px, p90 %.1f px, max %.1f px; snaps %d; largest slide %.1f px/tick; drawn vs host worst %.1f px",
			seed, len(c.corrections), percentile(c.corrections, 0.5), percentile(c.corrections, 0.9), percentile(c.corrections, 1), c.snaps, c.maxStep, c.worst)
		all = append(all, c.corrections...)
		snaps += c.snaps
		worstStep = math.Max(worstStep, c.maxStep)
		worst = math.Max(worst, c.worst)
	}
	t.Logf("seeds 1-12: %d corrections, median %.1f px, p90 %.1f px, max %.1f px; snaps %d; largest slide %.1f px/tick; drawn vs host worst %.1f px",
		len(all), percentile(all, 0.5), percentile(all, 0.9), percentile(all, 1), snaps, worstStep, worst)
}
