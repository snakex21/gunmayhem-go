package game

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"gunmayhem-go/internal/updater"
)

const (
	updatePhaseIdle = iota
	updatePhaseChecking
	updatePhaseAvailable
	updatePhaseDownloading
	updatePhaseFailed
)

type updateCheckResult struct {
	release   updater.Release
	available bool
	err       error
}

type updateDownloadResult struct {
	path string
	err  error
}

type updateProgress struct {
	done  int64
	total int64
}

// updateRuntimeState: message is a raw error text; messageID a text ID
// ({tag} = release.Tag) shown instead when set.
type updateRuntimeState struct {
	phase       int
	release     updater.Release
	checkCh     chan updateCheckResult
	downloadCh  chan updateDownloadResult
	progressCh  chan updateProgress
	done        int64
	total       int64
	message     string
	messageID   string
	manualCheck bool
}

func (g *Game) startUpdateCheck(manual bool) {
	if g == nil || g.updateRuntime.phase == updatePhaseDownloading {
		return
	}
	if g.updateRuntime.checkCh != nil {
		// A check (e.g. the automatic one at start) is already running: let a
		// manual click report its result instead of being dropped.
		if manual {
			g.updateRuntime.manualCheck = true
		}
		return
	}
	if !updater.IsReleaseBuild() {
		if manual {
			g.updateRuntime.setMessageID("upd.dev_build_checks")
		}
		return
	}
	g.updateRuntime.phase = updatePhaseChecking
	g.updateRuntime.manualCheck = manual
	g.updateRuntime.setMessageID("")
	g.updateRuntime.checkCh = make(chan updateCheckResult, 1)
	ch := g.updateRuntime.checkCh
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		release, available, err := updater.CheckLatest(ctx)
		if err != nil {
			updater.LogEventNextToExecutable("update check: " + err.Error())
		}
		ch <- updateCheckResult{release: release, available: available, err: err}
	}()
}

func (g *Game) startAutomaticUpdateCheck() {
	if g == nil || g.updateRuntime.phase != updatePhaseIdle {
		return
	}
	g.startUpdateCheck(false)
}

func (g *Game) beginManualUpdateCheck() {
	g.startUpdateCheck(true)
}

func (g *Game) updateUpdaterRuntime() (terminate bool) {
	if g == nil {
		return false
	}
	if ch := g.updateRuntime.checkCh; ch != nil {
		select {
		case result := <-ch:
			g.updateRuntime.checkCh = nil
			manual := g.updateRuntime.manualCheck
			g.updateRuntime.manualCheck = false
			if result.err != nil && g.updateRuntime.release.Asset.URL != "" {
				// A failed re-check (offline, rate limited) must not hide an
				// update that an earlier check already found.
				g.updateRuntime.phase = updatePhaseAvailable
				g.updateRuntime.setMessageID("upd.available_tag")
			} else if result.err != nil {
				// Automatic startup checks stay quiet while offline. Manual checks
				// report the failure inside Settings instead of creating a popup.
				g.updateRuntime.phase = updatePhaseIdle
				if manual {
					g.updateRuntime.setMessageID("upd.check_failed")
				} else {
					g.updateRuntime.setMessageID("")
				}
			} else if result.available {
				g.updateRuntime.phase = updatePhaseAvailable
				g.updateRuntime.release = result.release
				g.updateRuntime.setMessageID("upd.available_tag")
			} else {
				g.updateRuntime.phase = updatePhaseIdle
				g.updateRuntime.release = updater.Release{}
				if manual {
					g.updateRuntime.setMessageID("upd.up_to_date")
				} else {
					g.updateRuntime.setMessageID("")
				}
			}
		default:
		}
	}

	if ch := g.updateRuntime.progressCh; ch != nil {
		for {
			select {
			case p := <-ch:
				g.updateRuntime.done, g.updateRuntime.total = p.done, p.total
			default:
				goto progressDone
			}
		}
	}
progressDone:

	if ch := g.updateRuntime.downloadCh; ch != nil {
		select {
		case result := <-ch:
			g.updateRuntime.downloadCh = nil
			g.updateRuntime.progressCh = nil
			if result.err != nil {
				g.updateRuntime.phase = updatePhaseFailed
				g.updateRuntime.setMessage(result.err.Error())
				updater.LogEventNextToExecutable("download " + g.updateRuntime.release.Tag + ": " + result.err.Error())
				return false
			}
			if err := launchUpdateApply(result.path); err != nil {
				g.updateRuntime.phase = updatePhaseFailed
				g.updateRuntime.setMessage(err.Error())
				updater.LogEventNextToExecutable("start update helper: " + err.Error())
				return false
			}
			// The helper is now waiting for this PID to exit. Returning Ebiten's
			// regular termination lets main save config/progress before process exit.
			return true
		default:
		}
	}
	return false
}

// launchUpdateApply starts the helper that swaps the files after the game
// exits (a variable so tests never start a real helper).
var launchUpdateApply = updater.LaunchApply

func (g *Game) beginUpdateDownload() {
	if g == nil || (g.updateRuntime.phase != updatePhaseAvailable && g.updateRuntime.phase != updatePhaseFailed) {
		return
	}
	release := g.updateRuntime.release
	if release.Asset.URL == "" {
		return
	}
	updateDir, err := updateDownloadDir()
	if err != nil {
		g.updateRuntime.phase = updatePhaseFailed
		g.updateRuntime.setMessage(err.Error())
		return
	}
	g.updateRuntime.phase = updatePhaseDownloading
	g.updateRuntime.done = 0
	g.updateRuntime.total = release.Asset.Size
	g.updateRuntime.setMessageID("")
	g.updateRuntime.downloadCh = make(chan updateDownloadResult, 1)
	g.updateRuntime.progressCh = make(chan updateProgress, 16)
	downloadCh := g.updateRuntime.downloadCh
	progressCh := g.updateRuntime.progressCh
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		path, err := updater.Download(ctx, release, updateDir, func(done, total int64) {
			select {
			case progressCh <- updateProgress{done: done, total: total}:
			default:
			}
		})
		downloadCh <- updateDownloadResult{path: path, err: err}
	}()
}

// updateDownloadDir is data/update next to the game executable (a variable so
// tests download into a temp folder).
var updateDownloadDir = func() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(exe), "data", "update"), nil
}

// setMessage sets a raw (untranslated) status text, e.g. an error.
func (s *updateRuntimeState) setMessage(text string) {
	s.message, s.messageID = text, ""
}

// setMessageID sets the status text by ID ("" clears it).
func (s *updateRuntimeState) setMessageID(id string) {
	s.message, s.messageID = "", id
}

// statusMessage is the current status text in the active language.
func (s *updateRuntimeState) statusMessage() string {
	if s.messageID != "" {
		return trf(s.messageID, "tag", s.release.Tag)
	}
	return s.message
}

func currentUpdateVersionLabel() string {
	if updater.IsReleaseBuild() {
		return updater.CurrentVersion
	}
	return tr("upd.dev_build")
}

func (g *Game) settingsUpdateStatus() string {
	if g == nil {
		return ""
	}
	switch g.updateRuntime.phase {
	case updatePhaseChecking:
		return tr("upd.checking")
	case updatePhaseAvailable:
		return trf("upd.new_version", "tag", g.updateRuntime.release.Tag)
	case updatePhaseDownloading:
		if g.updateRuntime.total > 0 {
			pct := int(float64(g.updateRuntime.done) * 100 / float64(g.updateRuntime.total))
			if pct < 0 {
				pct = 0
			}
			if pct > 100 {
				pct = 100
			}
			return trf("upd.downloading_pct", "tag", g.updateRuntime.release.Tag, "pct", pct)
		}
		return trf("upd.downloading", "tag", g.updateRuntime.release.Tag)
	case updatePhaseFailed:
		return tr("upd.failed")
	default:
		if msg := g.updateRuntime.statusMessage(); msg != "" {
			return msg
		}
		if !updater.IsReleaseBuild() {
			return tr("upd.tagged_only")
		}
		return tr("upd.ready")
	}
}

func (g *Game) settingsUpdateActionAvailable() bool {
	return g != nil && (g.updateRuntime.phase == updatePhaseAvailable || (g.updateRuntime.phase == updatePhaseFailed && g.updateRuntime.release.Asset.URL != ""))
}

func (g *Game) updateNoticeVisible() bool {
	if g == nil {
		return false
	}
	switch g.updateRuntime.phase {
	case updatePhaseAvailable, updatePhaseDownloading, updatePhaseFailed:
		return true
	default:
		return false
	}
}

func (g *Game) updateNoticeLabel() string {
	if g == nil {
		return ""
	}
	tag := g.updateRuntime.release.Tag
	switch g.updateRuntime.phase {
	case updatePhaseAvailable:
		return trf("upd.notice.available", "tag", tag)
	case updatePhaseDownloading:
		if g.updateRuntime.total > 0 {
			pct := int(float64(g.updateRuntime.done) * 100 / float64(g.updateRuntime.total))
			if pct < 0 {
				pct = 0
			}
			if pct > 100 {
				pct = 100
			}
			return trf("upd.notice.downloading_pct", "tag", tag, "pct", pct)
		}
		return trf("upd.notice.downloading", "tag", tag)
	case updatePhaseFailed:
		return tr("upd.notice.failed")
	default:
		return ""
	}
}
