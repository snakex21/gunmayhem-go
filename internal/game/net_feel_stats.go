package game

import "time"

// net_feel_stats.go: numbers for the F6 overlay that tell whether an online
// guest runs at real speed: the guest's own simulation rate, the playout's
// time dilation and delay, and the host's input buffer per guest.

// timeDilation is the playout speed over the last ~2 s: host ticks shown
// per real tick (1 = real time, 0.9 = the world shown 10 % slow).
func (p *netPlayout) timeDilation(now time.Time) (float64, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := min(p.histN, netPlayoutHist)
	if n < 2 {
		return 0, false
	}
	newest := p.hist[(p.histN-1)%netPlayoutHist]
	oldest := newest
	for i := 2; i <= n; i++ {
		m := p.hist[(p.histN-i)%netPlayoutHist]
		if now.Sub(m.at) > 2*time.Second {
			break
		}
		oldest = m
	}
	dt := newest.at.Sub(oldest.at).Seconds()
	if dt < 0.5 {
		return 0, false
	}
	return float64(newest.tick-oldest.tick) / (dt * TicksPerSecond), true
}

// counters returns the cumulative underrun holds and catch-up skips.
func (p *netPlayout) counters() (holds, skips int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.holdCount, p.skipCount
}

// netInputStats is the host's view of one guest's input stream.
type netInputStats struct {
	queued                 int
	dry, forgiven, dropped int64
}

func (p *netplayPeer) inputStats() netInputStats {
	p.inputMu.Lock()
	defer p.inputMu.Unlock()
	r := &p.input
	return netInputStats{queued: len(r.queue), dry: r.dryTicks, forgiven: r.forgiven, dropped: r.dropped}
}

// netStepMeter counts events per second on the game thread (no lock: a Game
// is copied by value in tests).
type netStepMeter struct {
	at [64]time.Time
	n  int
}

func (m *netStepMeter) note(t time.Time) {
	m.at[m.n%len(m.at)] = t
	m.n++
}

// rate is the number of events in the last second.
func (m *netStepMeter) rate(now time.Time) float64 {
	c := 0
	for i := 1; i <= min(m.n, len(m.at)); i++ {
		if now.Sub(m.at[(m.n-i)%len(m.at)]) >= time.Second {
			break
		}
		c++
	}
	return float64(c)
}
