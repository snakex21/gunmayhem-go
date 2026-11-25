//go:build windows

package updater

// Dry run of the exe swap on a copy of a game folder in build/test-data.
// The "game" is a copy of this test binary started as a process, so the swap
// runs against a real running (and then exiting) Windows executable.

import (
	"archive/zip"
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

const helperSleepEnv = "GM_UPDATER_TEST_SLEEP_MS"

// TestUpdaterHelperProcess is the fake running game: it only sleeps.
func TestUpdaterHelperProcess(t *testing.T) {
	ms, _ := strconv.Atoi(os.Getenv(helperSleepEnv))
	if ms <= 0 {
		t.Skip("helper process for the updater dry run")
	}
	time.Sleep(time.Duration(ms) * time.Millisecond)
	os.Exit(0)
}

// startFakeGame copies the test binary to exePath and runs it for ms.
func startFakeGame(t *testing.T, exePath string, ms int) *exec.Cmd {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(exePath); os.IsNotExist(err) {
		if err := copyFile(self, exePath); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(exePath, "-test.run=^TestUpdaterHelperProcess$")
	cmd.Env = append(os.Environ(), helperSleepEnv+"="+strconv.Itoa(ms))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})
	return cmd
}

// installedGame builds a v0.17.0 game folder with a real executable copy.
func installedGame(t *testing.T) string {
	t.Helper()
	target := filepath.Join(updaterTestDir(t), "GunMayhem-Windows-x64")
	files := map[string]string{
		"cloudflared.exe":       "old-cloudflared",
		"assets/lang.txt":       "1 language",
		"assets/only_old.txt":   "kept",
		"MULTIPLAYER.md":        "old docs",
		"data/config.json":      `{"version":9,"language":"pl"}`,
		"data/progress.json":    "my campaign progress",
		"data/network.log":      "log",
		"data/update/stale.txt": "x",
	}
	for rel, body := range files {
		p := filepath.Join(target, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := copyFile(self, filepath.Join(target, gameExeName)); err != nil {
		t.Fatal(err)
	}
	return target
}

func writePackage(t *testing.T, target string, pkg []byte) string {
	t.Helper()
	p := filepath.Join(updateDirOf(target), "GunMayhem-Windows-x64.zip")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, pkg, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func assertNoSwapLeftovers(t *testing.T, target string) {
	t.Helper()
	_ = filepath.WalkDir(target, func(p string, d os.DirEntry, err error) error {
		if err == nil && (strings.HasSuffix(p, newFileSuffix) || strings.HasSuffix(p, oldFileSuffix)) {
			t.Errorf("leftover swap file %s", p)
		}
		return nil
	})
	for _, n := range []string{"staging", "backup", applyLockName} {
		if _, err := os.Stat(filepath.Join(updateDirOf(target), n)); !os.IsNotExist(err) {
			t.Errorf("data/update/%s left behind (%v)", n, err)
		}
	}
}

func TestDryRunApplyWaitsForRunningGameAndSwapsExe(t *testing.T) {
	target := installedGame(t)
	oldExe := readFile(t, filepath.Join(target, gameExeName))
	pkg := v018Package(t)
	pkgPath := writePackage(t, target, pkg)
	game := startFakeGame(t, filepath.Join(target, gameExeName), 1500)

	start := time.Now()
	if err := applyPackage(pkgPath, target, game.Process.Pid, 30*time.Second); err != nil {
		t.Fatal(err)
	}
	if waited := time.Since(start); waited < time.Second {
		t.Fatalf("swap did not wait for the running game (%v)", waited)
	}
	newExe := readFile(t, filepath.Join(target, gameExeName))
	if newExe == oldExe || !strings.HasPrefix(newExe, "new-exe") {
		t.Fatal("GunMayhem.exe was not replaced")
	}
	want := map[string]string{
		"cloudflared.exe":       "new-cloudflared",
		"assets/lang.txt":       "30 languages",
		"assets/new_in_018.txt": "new file",
		"assets/only_old.txt":   "kept",
		"MULTIPLAYER.md":        "new docs",
		"data/config.json":      `{"version":9,"language":"pl"}`,
		"data/progress.json":    "my campaign progress",
	}
	for rel, body := range want {
		if got := readFile(t, filepath.Join(target, filepath.FromSlash(rel))); got != body {
			t.Errorf("%s = %q want %q", rel, got, body)
		}
	}
	if _, err := os.Stat(pkgPath); !os.IsNotExist(err) {
		t.Errorf("installed package not removed: %v", err)
	}
	assertNoSwapLeftovers(t, target)
}

func TestDryRunApplyTimesOutWhileGameRuns(t *testing.T) {
	target := installedGame(t)
	pkgPath := writePackage(t, target, v018Package(t))
	game := startFakeGame(t, filepath.Join(target, gameExeName), 20000)
	before := readFile(t, filepath.Join(target, "assets", "lang.txt"))
	err := applyPackage(pkgPath, target, game.Process.Pid, 300*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), errGameStillRunning.Error()) {
		t.Fatalf("err=%v", err)
	}
	if got := readFile(t, filepath.Join(target, "assets", "lang.txt")); got != before {
		t.Fatal("files changed although the game was still running")
	}
}

func TestDryRunApplyRollsBackWhenExeCannotBeReplaced(t *testing.T) {
	target := installedGame(t)
	exePath := filepath.Join(target, gameExeName)
	oldExe := readFile(t, exePath)
	pkgPath := writePackage(t, target, v018Package(t))

	// Hold GunMayhem.exe open without FILE_SHARE_DELETE (like a virus
	// scanner), so it cannot be renamed: the swap fails on the last file,
	// after every asset was already swapped.
	name, _ := windows.UTF16PtrFromString(exePath)
	oldAttempts := renameAttempts
	renameAttempts = 2
	defer func() { renameAttempts = oldAttempts }()
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	err = applyPackage(pkgPath, target, 0x7ffffff0, time.Second)
	windows.CloseHandle(h)
	if err == nil || !strings.Contains(err.Error(), "install GunMayhem.exe") && !strings.Contains(err.Error(), "back up GunMayhem.exe") {
		t.Fatalf("err=%v", err)
	}
	if strings.Contains(err.Error(), "rollback incomplete") {
		t.Fatalf("rollback failed: %v", err)
	}
	want := map[string]string{
		"cloudflared.exe":     "old-cloudflared",
		"assets/lang.txt":     "1 language",
		"assets/only_old.txt": "kept",
		"MULTIPLAYER.md":      "old docs",
		"data/config.json":    `{"version":9,"language":"pl"}`,
	}
	for rel, body := range want {
		if got := readFile(t, filepath.Join(target, filepath.FromSlash(rel))); got != body {
			t.Errorf("after rollback %s = %q want %q", rel, got, body)
		}
	}
	if _, err := os.Stat(filepath.Join(target, "assets", "new_in_018.txt")); !os.IsNotExist(err) {
		t.Errorf("new file survived the rollback: %v", err)
	}
	if readFile(t, exePath) != oldExe {
		t.Error("GunMayhem.exe changed")
	}
	assertNoSwapLeftovers(t, target)
}

func TestDryRunApplyCorruptPackageLeavesGameUntouched(t *testing.T) {
	target := installedGame(t)
	oldExe := readFile(t, filepath.Join(target, gameExeName))
	for name, pkg := range map[string][]byte{
		"bad crc":  corruptEntry(t, v018Package(t), "GunMayhem-Windows-x64/assets/lang.txt"),
		"not zip":  []byte("garbage"),
		"no exe":   makeUpdateZip(t, map[string]string{"assets/lang.txt": "x"}),
		"zip slip": zipWithRawName(t, "../evil.txt"),
	} {
		pkgPath := writePackage(t, target, pkg)
		if err := applyPackage(pkgPath, target, 0x7ffffff0, time.Second); err == nil {
			t.Fatalf("%s: applied", name)
		}
		if got := readFile(t, filepath.Join(target, "assets", "lang.txt")); got != "1 language" {
			t.Fatalf("%s: assets changed to %q", name, got)
		}
		if readFile(t, filepath.Join(target, gameExeName)) != oldExe {
			t.Fatalf("%s: exe changed", name)
		}
		assertNoSwapLeftovers(t, target)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(target), "evil.txt")); !os.IsNotExist(err) {
		t.Fatal("zip slip wrote outside the target")
	}
}

func TestReplaceFileSwapsRunningExecutable(t *testing.T) {
	dir := updaterTestDir(t)
	exe := filepath.Join(dir, "running.exe")
	game := startFakeGame(t, exe, 20000)
	src := filepath.Join(dir, "new.bin")
	if err := os.WriteFile(src, []byte("replacement"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := copyFile(src, exe); err != nil {
		t.Fatalf("replace running exe: %v", err)
	}
	if got := readFile(t, exe); got != "replacement" {
		t.Fatalf("exe = %q", got)
	}
	// The running image was moved aside and is cleaned up after it exits.
	_ = game.Process.Kill()
	_, _ = game.Process.Wait()
	var err error
	for i := 0; i < 50; i++ {
		CleanupLeftovers(dir)
		if _, err = os.Stat(exe + oldFileSuffix); os.IsNotExist(err) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !os.IsNotExist(err) {
		t.Fatalf("%s%s not cleaned up: %v", exe, oldFileSuffix, err)
	}
}

func zipWithRawName(t *testing.T, name string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("x"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
