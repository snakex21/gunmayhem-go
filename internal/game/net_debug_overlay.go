package game

import (
	"fmt"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/inpututil"
)

// net_debug_overlay.go: F6 toggles a small network/smoothness overlay (any
// screen, local or online). Ctrl+F6 switches the guest's own-player
// prediction off/on for A/B comparison. F6 is not a bindable game key.

func (g *Game) updateNetDebugKeys() {
	if g == nil || !inpututil.IsKeyJustPressed(ebiten.KeyF6) {
		return
	}
	if ebiten.IsKeyPressed(ebiten.KeyControl) {
		g.netPredict.disabled = !g.netPredict.disabled
		g.netPredict.reset()
		g.netDebugOverlay = true
		return
	}
	g.netDebugOverlay = !g.netDebugOverlay
}

// netDebugLines describes the current render and network state.
func (g *Game) netDebugLines(now time.Time) []string {
	smooth := "OFF"
	if g.renderInterpolationEnabled() {
		smooth = "ON"
	}
	fps := "VSYNC"
	if c := displayFrameRateCap(g.displayFrameRate); c > 0 {
		fps = fmt.Sprintf("CAP %d", c)
	} else if g.displayFrameRate == displayFrameRateUnlimited {
		fps = "UNLIMITED"
	}
	lines := []string{fmt.Sprintf("FPS %.0f (%s)  TPS %.0f  SMOOTH %s  alpha %.2f",
		ebiten.ActualFPS(), fps, ebiten.ActualTPS(), smooth, g.renderInterp.lastAlpha)}
	s := g.netplay
	if s == nil {
		return lines
	}
	switch s.mode {
	case netplayClient:
		rate, jitter, gap := s.snapshotMeter.stats(now)
		buffered, delay := s.playout.stats()
		ping := "..."
		if rtt, ok := s.hostRTTMillis(); ok {
			ping = fmt.Sprintf("%d ms", rtt)
		}
		dilation := "..."
		if d, ok := s.playout.timeDilation(now); ok {
			dilation = fmt.Sprintf("%.0f%%", d*100)
		}
		holds, skips := s.playout.counters()
		lines = append(lines,
			fmt.Sprintf("SNAP %.0f/s  jitter %.0f ms  max gap %.0f ms  PING %s", rate, jitter, gap, ping),
			fmt.Sprintf("PLAYOUT delay %d ticks (%d ms)  ahead %d  speed %s  holds %d  skips %d",
				delay, delay*1000/TicksPerSecond, buffered, dilation, holds, skips))
		st := g.netPredict.stats
		pred := "ON"
		if g.netPredict.disabled {
			pred = "OFF (Ctrl+F6)"
		} else if !g.netPredict.lastAppliedOK {
			pred = "IDLE"
		}
		simRate := g.netPredict.steps.rate(now)
		lines = append(lines, fmt.Sprintf("PREDICT %s  own sim %.0f tps  unacked %d  last corr %.1f px  max %.1f  blend %.1f  snaps %d",
			pred, simRate, st.unacked, st.lastError, st.maxError, st.offset, st.snaps))
		lines = append(lines, g.netShotLine())
		if g.slowMo.active() || g.slowMo.acc > 0 {
			lines = append(lines, fmt.Sprintf("SLOW-MO %d ticks left", g.slowMo.left))
		}
	case netplayHost:
		s.peersMu.RLock()
		for _, id := range sortedPeerIDs(s.peers) {
			p := s.peers[id]
			ping := "..."
			if rtt, ok := loadNetRTT(&p.rttMillis); ok {
				ping = fmt.Sprintf("%d ms", rtt)
			}
			in := p.inputStats()
			lines = append(lines, fmt.Sprintf("P%d  PING %s  in flight %d ticks  input queue %d  late %d  forgiven %d  dropped %d",
				id, ping, p.inflightTicks(), in.queued, in.dry, in.forgiven, in.dropped))
		}
		s.peersMu.RUnlock()
	}
	return lines
}

func sortedPeerIDs(peers map[int]*netplayPeer) []int {
	var ids []int
	for id := 1; id <= maxOnlinePlayers; id++ {
		if peers[id] != nil {
			ids = append(ids, id)
		}
	}
	return ids
}

func (g *Game) drawNetDebugOverlay(screen *ebiten.Image) {
	if g == nil || !g.netDebugOverlay || screen == nil {
		return
	}
	lines := g.netDebugLines(time.Now())
	w := 0.0
	for _, l := range lines {
		w = max(w, uiMeasure(false, uiSizeHint, l))
	}
	r := Rect{X: 6, Y: ScreenHeight - 10 - float64(len(lines))*17, W: w + 16, H: float64(len(lines))*17 + 6}
	uiFillRound(screen, r, 4, uiWithAlpha(uiInk900, 0.85))
	for i, l := range lines {
		uiText(screen, l, false, uiSizeHint, uiTextLight, r.X+8, r.Y+11+float64(i)*17, uiAlignLeft)
	}
}

// netShotLine is the guest's own-shot line: shots shown at once, and the
// shot latency (trigger press -> the host's snapshot contains the shot).
func (g *Game) netShotLine() string {
	st := g.netShots.stats
	latency := "..."
	if st.confirmed > 0 {
		latency = fmt.Sprintf("%.0f ms (avg %.0f)", st.lastConfirmMS, st.avgConfirmMS)
	}
	return fmt.Sprintf("SHOTS shown at once %d  shot latency %s  rejected %d  host echoes skipped %d",
		st.local, latency, st.rejected, st.echoes)
}
