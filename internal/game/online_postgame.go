package game

import (
	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/inpututil"
)

const postGameReadyCountdownFrames = 180

func (g *Game) resetOnlinePostGameReady() {
	if g == nil {
		return
	}
	g.postGameReady = [4]bool{}
	g.postGameReadyCountdown = 0
	if g.netplay != nil && g.netplay.mode == netplayHost {
		g.netplay.resetPostGameReady()
	}
}

func (g *Game) onlinePostGameReadySnapshot() [4]bool {
	if g == nil {
		return [4]bool{}
	}
	if g.netplay == nil || g.netplay.mode != netplayHost {
		return g.postGameReady
	}
	ready := [4]bool{}
	ready[0] = g.postGameReady[0]
	for _, id := range g.netplay.connectedPlayerIDs() {
		if id >= 2 && id <= maxOnlinePlayers {
			ready[id-1] = g.netplay.postGameReadyFor(id)
		}
	}
	return ready
}

func (g *Game) onlinePostGameReadyCounts() (readyCount, total int) {
	if g == nil || !g.onlineMatchSetup || g.netplay == nil {
		return 0, 0
	}
	ready := g.postGameReady
	present := g.onlinePlayerSlots
	if g.netplay.mode == netplayHost {
		ready = g.onlinePostGameReadySnapshot()
		present = [4]bool{true, false, false, false}
		for _, id := range g.netplay.connectedPlayerIDs() {
			if id >= 1 && id <= len(present) {
				present[id-1] = true
			}
		}
	}
	for i, isPresent := range present {
		if !isPresent {
			continue
		}
		total++
		if ready[i] {
			readyCount++
		}
	}
	return readyCount, total
}

func (g *Game) localPostGameReady() bool {
	if g == nil || g.netplay == nil {
		return false
	}
	id := 1
	if g.netplay.mode == netplayClient {
		id = g.netplay.assignedPlayer()
	}
	return id >= 1 && id <= len(g.postGameReady) && g.postGameReady[id-1]
}

func (g *Game) markLocalPostGameReady() {
	if g == nil || g.netplay == nil || !g.onlineMatchSetup {
		return
	}
	if g.netplay.mode == netplayHost {
		g.postGameReady[0] = true
		return
	}
	id := g.netplay.assignedPlayer()
	if id < 2 || id > maxOnlinePlayers {
		return
	}
	g.postGameReady[id-1] = true
	g.netplay.queuePostGameReady(true)
}

func (g *Game) updateOnlineHostPostGame() {
	if g == nil || g.netplay == nil || g.netplay.mode != netplayHost || !g.onlineMatchSetup {
		return
	}

	// READY button (results_ui.go).
	g.runResultsUpdate(g.readUIInput(&g.resultsUI))

	g.postGameReady = g.onlinePostGameReadySnapshot()
	ready, total := g.onlinePostGameReadyCounts()
	if total > 0 && ready == total {
		if g.postGameReadyCountdown <= 0 {
			g.postGameReadyCountdown = postGameReadyCountdownFrames
		} else {
			g.postGameReadyCountdown--
			if g.postGameReadyCountdown <= 0 {
				if g.customSeriesRound > 0 && !g.customSeriesIsFinalRound() {
					g.startNextCustomSeriesRound()
					return
				}
				if g.customSeriesRound > 0 {
					g.finishCustomSeriesToSummary()
					return
				}
				g.customOnlineMode = true
				g.customPage = customPagePlayers
				g.customMenuX = 0
				g.beginFade(screenCustomGame, fadePurposeScreen)
			}
		}
	} else {
		g.postGameReadyCountdown = 0
	}
}

func (g *Game) updateOnlineClientPostGame() {
	if g == nil || g.netplay == nil || g.netplay.mode != netplayClient || !g.onlineMatchSetup {
		return
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyEscape) {
		g.guestLeaveSession()
		return
	}
	// READY / LEAVE SESSION buttons (results_ui.go).
	g.runResultsUpdate(g.readUIInput(&g.resultsUI))
}

func (g *Game) onlinePostGameStatusText() string {
	ready, total := g.onlinePostGameReadyCounts()
	if total <= 0 {
		return ""
	}
	if g.postGameReadyCountdown > 0 {
		seconds := ticksToSecondsCeil(g.postGameReadyCountdown)
		return trf("onpost.ready_countdown", "ready", ready, "total", total, "seconds", seconds)
	}
	if g.localPostGameReady() {
		return trf("onpost.ready_waiting", "ready", ready, "total", total)
	}
	return trf("onpost.ready", "ready", ready, "total", total)
}
