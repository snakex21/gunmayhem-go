package game

// Dry run of the in-game updater flow (check -> notice -> download -> hand
// over to the helper) against a fake GitHub release feed. Nothing talks to
// the real GitHub and no helper process is started.

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"gunmayhem-go/internal/updater"
)

type fakeUpdateFeed struct {
	srv *httptest.Server

	mu     sync.Mutex
	tag    string
	pkg    []byte // served package
	listed []byte // package whose size/digest the API lists (nil: pkg)
}

func newFakeUpdateFeed(t *testing.T) *fakeUpdateFeed {
	t.Helper()
	f := &fakeUpdateFeed{tag: "v0.18.0"}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("GunMayhem-Windows-x64/GunMayhem.exe")
	_, _ = w.Write([]byte(strings.Repeat("exe", 1000)))
	_ = zw.Close()
	f.pkg = buf.Bytes()

	f.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch r.URL.Path {
		case "/repos/snakex21/gunmayhem-go/releases/latest":
			listed := f.listed
			if listed == nil {
				listed = f.pkg
			}
			sum := sha256.Sum256(listed)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": f.tag, "name": f.tag,
				"assets": []map[string]any{{
					"name": "GunMayhem-Windows-x64.zip", "browser_download_url": f.srv.URL + "/pkg.zip",
					"size": len(listed), "digest": "sha256:" + hex.EncodeToString(sum[:]),
				}},
			})
		case "/pkg.zip":
			w.Header().Set("Content-Length", strconv.Itoa(len(f.pkg)))
			_, _ = w.Write(f.pkg)
		default:
			http.NotFound(w, r)
		}
	}))
	restore := updater.OverrideFeedForTest(f.srv.URL, f.srv.Client().Transport)
	oldVersion := updater.CurrentVersion
	updater.CurrentVersion = "v0.17.0"
	dir := filepath.Join("..", "..", "build", "test-data", "game-update-"+strconv.Itoa(os.Getpid())+"-"+strings.ReplaceAll(t.Name(), "/", "_"))
	_ = os.RemoveAll(dir)
	oldDir, oldLaunch := updateDownloadDir, launchUpdateApply
	updateDownloadDir = func() (string, error) { return dir, nil }
	launchUpdateApply = func(string) error { t.Error("helper launched without a stub"); return nil }
	prevLang := currentLanguage()
	setLanguage("en")
	t.Cleanup(func() {
		setLanguage(prevLang)
		updateDownloadDir, launchUpdateApply = oldDir, oldLaunch
		updater.CurrentVersion = oldVersion
		restore()
		f.srv.Close()
		_ = os.RemoveAll(dir)
	})
	return f
}

// settleUpdate runs the per-frame updater hook until no check/download is in
// flight; it returns whether the game asked to terminate for the helper.
func settleUpdate(t *testing.T, g *Game) bool {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if g.updateUpdaterRuntime() {
			return true
		}
		if g.updateRuntime.checkCh == nil && g.updateRuntime.downloadCh == nil {
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("updater did not settle")
	return false
}

func TestUpdaterDryRunAvailableDownloadAndHandOver(t *testing.T) {
	feed := newFakeUpdateFeed(t)
	var handed string
	launchUpdateApply = func(p string) error { handed = p; return nil }

	g := New()
	g.beginManualUpdateCheck()
	if got := g.settingsUpdateStatus(); got != "CHECKING GITHUB..." {
		t.Fatalf("status while checking=%q", got)
	}
	if settleUpdate(t, g) {
		t.Fatal("check terminated the game")
	}
	if g.updateRuntime.phase != updatePhaseAvailable || !g.settingsUpdateActionAvailable() {
		t.Fatalf("phase=%d", g.updateRuntime.phase)
	}
	if got := g.settingsUpdateStatus(); got != "NEW VERSION: v0.18.0" {
		t.Fatalf("status=%q", got)
	}
	if !g.updateNoticeVisible() || g.updateNoticeLabel() != "UPDATE AVAILABLE v0.18.0  -  DOWNLOAD & UPDATE" {
		t.Fatalf("notice=%q", g.updateNoticeLabel())
	}

	g.beginUpdateDownload()
	if !settleUpdate(t, g) {
		t.Fatalf("download did not hand over to the helper (phase %d)", g.updateRuntime.phase)
	}
	b, err := os.ReadFile(handed)
	if err != nil || !bytes.Equal(b, feed.pkg) {
		t.Fatalf("handed package %q: err=%v", handed, err)
	}
}

func TestUpdaterDryRunUpToDateOfflineAndCorrupt(t *testing.T) {
	feed := newFakeUpdateFeed(t)

	// Up to date.
	feed.tag = "v0.17.0"
	g := New()
	g.beginManualUpdateCheck()
	settleUpdate(t, g)
	if got := g.settingsUpdateStatus(); got != "YOU ARE UP TO DATE" || g.updateNoticeVisible() {
		t.Fatalf("up to date status=%q", got)
	}

	// A manual click while the automatic start-up check is still running
	// reports that check's result instead of being lost.
	g = New()
	g.startAutomaticUpdateCheck()
	g.beginManualUpdateCheck()
	settleUpdate(t, g)
	if got := g.settingsUpdateStatus(); got != "YOU ARE UP TO DATE" {
		t.Fatalf("manual click during automatic check: status=%q", got)
	}

	// Corrupted download: the listed digest does not match what is served.
	feed.tag = "v0.18.0"
	feed.listed = append([]byte(nil), feed.pkg...)
	feed.listed[len(feed.listed)-1] ^= 1
	g = New()
	g.beginManualUpdateCheck()
	settleUpdate(t, g)
	g.beginUpdateDownload()
	if settleUpdate(t, g) {
		t.Fatal("corrupted package was handed to the helper")
	}
	if g.updateRuntime.phase != updatePhaseFailed || g.updateNoticeLabel() != "UPDATE FAILED - CLICK TO RETRY" ||
		g.settingsUpdateStatus() != "UPDATE FAILED - TRY AGAIN" || !g.settingsUpdateActionAvailable() {
		t.Fatalf("after corrupt download phase=%d notice=%q status=%q", g.updateRuntime.phase, g.updateNoticeLabel(), g.settingsUpdateStatus())
	}
	if entries, _ := os.ReadDir(func() string { d, _ := updateDownloadDir(); return d }()); len(entries) != 0 {
		t.Fatalf("corrupt download left files: %v", entries)
	}

	// Offline re-check keeps the update that was already found.
	feed.listed = nil
	g = New()
	g.beginManualUpdateCheck()
	settleUpdate(t, g)
	feed.srv.Close()
	g.beginManualUpdateCheck()
	settleUpdate(t, g)
	if g.updateRuntime.phase != updatePhaseAvailable || g.settingsUpdateStatus() != "NEW VERSION: v0.18.0" {
		t.Fatalf("offline re-check hid the update: phase=%d status=%q", g.updateRuntime.phase, g.settingsUpdateStatus())
	}

	// Offline with nothing found: manual check says so, in the UI language.
	g = New()
	g.beginManualUpdateCheck()
	settleUpdate(t, g)
	if got := g.settingsUpdateStatus(); got != "CHECK FAILED - TRY AGAIN" || g.updateNoticeVisible() {
		t.Fatalf("offline status=%q", got)
	}
	setLanguage("pl")
	if got := g.settingsUpdateStatus(); got != tr("upd.check_failed") || got == "CHECK FAILED - TRY AGAIN" {
		t.Fatalf("offline status not translated: %q", got)
	}
	// Offline automatic check stays quiet.
	setLanguage("en")
	g = New()
	g.startAutomaticUpdateCheck()
	settleUpdate(t, g)
	if got := g.settingsUpdateStatus(); got != "READY TO CHECK" || g.updateNoticeVisible() {
		t.Fatalf("offline automatic check status=%q", got)
	}
}
