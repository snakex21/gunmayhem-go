package updater

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func updaterTestDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join("..", "..", "build", "test-data", "updater-"+strconv.Itoa(os.Getpid())+"-"+t.Name())
	_ = os.RemoveAll(dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestInstallPayloadPreservesPersistentData(t *testing.T) {
	root := updaterTestDir(t)
	payload := filepath.Join(root, "payload")
	target := filepath.Join(root, "target")
	for _, dir := range []string{
		filepath.Join(payload, "assets"), filepath.Join(payload, "data"),
		filepath.Join(target, "assets"), filepath.Join(target, "data"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(payload, "GunMayhem.exe"), []byte("new-exe"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(payload, "assets", "asset.txt"), []byte("new-asset"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(payload, "data", "config.json"), []byte("packaged-config"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "GunMayhem.exe"), []byte("old-exe"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "assets", "asset.txt"), []byte("old-asset"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "data", "config.json"), []byte("my-save-config"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := installPayload(payload, target); err != nil {
		t.Fatal(err)
	}
	gotExe, _ := os.ReadFile(filepath.Join(target, "GunMayhem.exe"))
	gotAsset, _ := os.ReadFile(filepath.Join(target, "assets", "asset.txt"))
	gotConfig, _ := os.ReadFile(filepath.Join(target, "data", "config.json"))
	if string(gotExe) != "new-exe" || string(gotAsset) != "new-asset" {
		t.Fatalf("payload did not update executable/assets: exe=%q asset=%q", gotExe, gotAsset)
	}
	if string(gotConfig) != "my-save-config" {
		t.Fatalf("update overwrote persistent data: %q", gotConfig)
	}
}

func TestCleanupLeftovers(t *testing.T) {
	root := updaterTestDir(t)
	write := func(rel string) string {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	exists := func(rel string) bool {
		_, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
		return err == nil
	}
	setup := func() {
		for _, rel := range []string{
			"GunMayhem.exe", "GunMayhem.exe.update-old", "cloudflared.exe.update-new",
			"data/config.json", "data/update/update.log",
			"data/update/GunMayhem-Windows-x64.zip", "data/update/GunMayhem-Windows-x64.zip.part",
			"data/update/GunMayhemUpdater.exe", "data/update/staging/GunMayhem.exe",
			"data/update/backup/assets/a.txt",
		} {
			write(rel)
		}
	}

	// An install is running (fresh lock): nothing is touched.
	setup()
	lock := write("data/update/" + applyLockName)
	CleanupLeftovers(root)
	if !exists("cloudflared.exe.update-new") ||
		!exists("data/update/staging/GunMayhem.exe") || !exists("data/update/GunMayhem-Windows-x64.zip") || !exists("data/update/backup/assets/a.txt") {
		t.Fatal("cleanup touched data/update during an install")
	}

	// A stale lock (helper died): clean up, but keep the backup.
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(lock, old, old); err != nil {
		t.Fatal(err)
	}
	CleanupLeftovers(root)
	if exists("GunMayhem.exe.update-old") || exists("cloudflared.exe.update-new") {
		t.Fatal("swap files in the game folder were not removed")
	}
	if exists("data/update/"+applyLockName) || exists("data/update/staging") || exists("data/update/GunMayhem-Windows-x64.zip") ||
		exists("data/update/GunMayhem-Windows-x64.zip.part") || exists("data/update/GunMayhemUpdater.exe") {
		t.Fatal("stale update files were not removed")
	}
	if !exists("data/update/backup/assets/a.txt") {
		t.Fatal("backup of an interrupted install was deleted")
	}

	// Normal start: everything temporary goes, game files and saves stay.
	setup()
	CleanupLeftovers(root)
	if exists("data/update/backup") || exists("data/update/staging") {
		t.Fatal("finished update leftovers were not removed")
	}
	for _, rel := range []string{"GunMayhem.exe", "data/config.json", "data/update/update.log"} {
		if !exists(rel) {
			t.Fatalf("%s was removed", rel)
		}
	}
}
