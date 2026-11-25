package updater

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	internalApplyFlag = "--internal-apply-update"

	gameExeName   = "GunMayhem.exe"
	helperExeName = "GunMayhemUpdater.exe"

	// Sibling names used while a file is swapped (see replaceFile).
	newFileSuffix = ".update-new"
	oldFileSuffix = ".update-old"

	applyLockName = "apply.lock"
	updateLogName = "update.log"

	// maxExtractedBytes caps the unpacked size of a whole update package.
	maxExtractedBytes int64 = 4 << 30
	// applyLockStale: a lock older than this belongs to a helper that died.
	applyLockStale = 15 * time.Minute
)

// updateDirOf is the private working directory of the updater inside the
// persistent data/ folder (never touched by installPayload).
func updateDirOf(root string) string { return filepath.Join(root, "data", "update") }

// LaunchApply copies the currently running GUI executable to a project-local
// helper, starts that helper, and returns immediately. The caller should then
// terminate the game normally so config/save writes finish before replacement.
func LaunchApply(packagePath string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		return err
	}
	root := filepath.Dir(exe)
	updateDir := updateDirOf(root)
	if err := os.MkdirAll(updateDir, 0o755); err != nil {
		return err
	}
	helper := filepath.Join(updateDir, helperExeName)
	if err := copyFile(exe, helper); err != nil {
		return fmt.Errorf("prepare updater helper: %w", err)
	}
	cmd := exec.Command(helper,
		internalApplyFlag,
		"--update-package", packagePath,
		"--update-target", root,
		"--update-pid", strconv.Itoa(os.Getpid()),
	)
	cmd.Dir = root
	if err := startHidden(cmd); err != nil {
		return fmt.Errorf("launch updater helper: %w", err)
	}
	return nil
}

// MaybeRunInternalApply returns true when args describe the private updater
// helper mode. It is intentionally handled before Ebitengine/window startup.
func MaybeRunInternalApply(args []string) (bool, error) {
	if len(args) == 0 || args[0] != internalApplyFlag {
		return false, nil
	}
	var packagePath, target string
	pid := 0
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--update-package":
			if i+1 < len(args) {
				i++
				packagePath = args[i]
			}
		case "--update-target":
			if i+1 < len(args) {
				i++
				target = args[i]
			}
		case "--update-pid":
			if i+1 < len(args) {
				i++
				pid, _ = strconv.Atoi(args[i])
			}
		}
	}
	if packagePath == "" || target == "" || pid <= 0 {
		return true, errors.New("invalid internal updater arguments")
	}
	return true, ApplyPackage(packagePath, target, pid)
}

// ApplyPackage is the helper process: wait for the game to exit, install the
// package (all or nothing), start the game again and delete the helper.
// When installing fails the previous files are restored and the previous
// game is started, so the player is never left without a working game.
func ApplyPackage(packagePath, target string, pid int) error {
	target, err := filepath.Abs(target)
	if err != nil {
		return err
	}
	applyErr := applyPackage(packagePath, target, pid, 90*time.Second)
	if errors.Is(applyErr, errGameStillRunning) {
		// The game did not close: nothing was touched and it is still open.
		LogEvent(target, "update not applied: "+applyErr.Error())
		return applyErr
	}
	if applyErr != nil {
		LogEvent(target, "update failed, previous version kept: "+applyErr.Error())
	} else {
		LogEvent(target, "update installed from "+filepath.Base(packagePath))
	}

	cmd := exec.Command(filepath.Join(target, gameExeName))
	cmd.Dir = target
	if err := startHidden(cmd); err != nil {
		LogEvent(target, "restart game: "+err.Error())
		if applyErr == nil {
			applyErr = fmt.Errorf("restart updated game: %w", err)
		}
	}
	if self, err := os.Executable(); err == nil {
		_ = scheduleSelfDelete(self)
	}
	return applyErr
}

var errGameStillRunning = errors.New("game did not exit")

// applyPackage does the file work of ApplyPackage without starting or
// deleting any process, so tests can run it on a copy in a temp directory.
func applyPackage(packagePath, target string, pid int, waitTimeout time.Duration) error {
	// Wait first: every later error makes ApplyPackage start the (old) game
	// again, which must not happen while it is still running.
	if err := waitForProcessExit(pid, waitTimeout); err != nil {
		return fmt.Errorf("%w: %v", errGameStillRunning, err)
	}
	packagePath, err := filepath.Abs(packagePath)
	if err != nil {
		return err
	}
	target, err = filepath.Abs(target)
	if err != nil {
		return err
	}
	if filepath.Ext(strings.ToLower(packagePath)) != ".zip" {
		return errors.New("update package must be a ZIP archive")
	}

	updateDir := updateDirOf(target)
	if err := os.MkdirAll(updateDir, 0o755); err != nil {
		return err
	}
	lock := filepath.Join(updateDir, applyLockName)
	if err := os.WriteFile(lock, []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		return err
	}
	defer os.Remove(lock)

	staging := filepath.Join(updateDir, "staging")
	_ = os.RemoveAll(staging)
	if err := os.MkdirAll(staging, 0o755); err != nil {
		return err
	}
	defer os.RemoveAll(staging)

	if err := extractZipSafe(packagePath, staging); err != nil {
		return fmt.Errorf("extract update: %w", err)
	}
	payload, err := findPayloadRoot(staging)
	if err != nil {
		return err
	}
	if err := installPayload(payload, target); err != nil {
		return err
	}

	_ = os.Remove(packagePath)
	_ = removePartFiles(updateDir)
	return nil
}

// installPayload installs every file of the payload over target, all or
// nothing:
//  1. copy each new file next to its destination as <name>.update-new (the
//     slow part; a full disk or a locked folder fails here and nothing of the
//     installed game has changed yet);
//  2. move each existing file into data/update/backup (a rename, which also
//     works for a running .exe on Windows) and move the new file in place,
//     the game executable last;
//  3. on any error move every backup back and delete the new files.
//
// The persistent data/ directory is never copied from the release package,
// so saves and config survive every update.
func installPayload(payload, target string) (err error) {
	type entry struct{ src, rel string }
	var files []entry
	var exe *entry
	walkErr := filepath.WalkDir(payload, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(payload, path)
		if err != nil || rel == "." {
			return err
		}
		first := strings.Split(filepath.ToSlash(rel), "/")[0]
		if strings.EqualFold(first, "data") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("unsupported file type in update: %s", rel)
		}
		if strings.EqualFold(rel, gameExeName) {
			exe = &entry{src: path, rel: gameExeName}
			return nil
		}
		files = append(files, entry{src: path, rel: rel})
		return nil
	})
	if walkErr != nil {
		return fmt.Errorf("install update files: %w", walkErr)
	}
	if exe == nil {
		return errors.New("update package does not contain " + gameExeName)
	}
	files = append(files, *exe)

	backup := filepath.Join(updateDirOf(target), "backup")
	if err := os.RemoveAll(backup); err != nil {
		return fmt.Errorf("clear old update backup: %w", err)
	}

	// Phase 1: stage every new file beside its destination.
	staged := make([]string, 0, len(files))
	defer func() {
		for _, tmp := range staged {
			_ = os.Remove(tmp) // already renamed away on success
		}
	}()
	for _, f := range files {
		dst := filepath.Join(target, f.rel)
		tmp := dst + newFileSuffix
		staged = append(staged, tmp)
		if err := copyToTemp(f.src, tmp); err != nil {
			return fmt.Errorf("install update files: %w", err)
		}
	}

	// Phase 2: swap. journal remembers what to undo.
	type swap struct {
		dst, old string // old == "" when dst did not exist before
	}
	var journal []swap
	defer func() {
		if err == nil {
			return
		}
		var undoErrs []error
		for i := len(journal) - 1; i >= 0; i-- {
			s := journal[i]
			if s.old == "" {
				if rmErr := os.Remove(s.dst); rmErr != nil && !os.IsNotExist(rmErr) {
					undoErrs = append(undoErrs, rmErr)
				}
				continue
			}
			if mvErr := renameRetry(s.old, s.dst); mvErr != nil {
				undoErrs = append(undoErrs, mvErr)
			}
		}
		if len(undoErrs) > 0 {
			err = fmt.Errorf("%w (rollback incomplete, old files are in %s: %v)", err, backup, errors.Join(undoErrs...))
			return
		}
		_ = os.RemoveAll(backup)
	}()
	for i, f := range files {
		dst := filepath.Join(target, f.rel)
		tmp := staged[i]
		s := swap{dst: dst}
		if _, statErr := os.Lstat(dst); statErr == nil {
			s.old = filepath.Join(backup, f.rel)
			if err := os.MkdirAll(filepath.Dir(s.old), 0o755); err != nil {
				return fmt.Errorf("back up %s: %w", f.rel, err)
			}
			if err := renameRetry(dst, s.old); err != nil {
				return fmt.Errorf("back up %s: %w", f.rel, err)
			}
		} else if !os.IsNotExist(statErr) {
			return fmt.Errorf("install %s: %w", f.rel, statErr)
		}
		journal = append(journal, s)
		if err := renameRetry(tmp, dst); err != nil {
			return fmt.Errorf("install %s: %w", f.rel, err)
		}
	}
	// Success: the backup is no longer needed. A file still in use (an old
	// cloudflared.exe) is removed by CleanupLeftovers at the next start.
	_ = os.RemoveAll(backup)
	return nil
}

func findPayloadRoot(staging string) (string, error) {
	if _, err := os.Stat(filepath.Join(staging, gameExeName)); err == nil {
		return staging, nil
	}
	entries, err := os.ReadDir(staging)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		candidate := filepath.Join(staging, entry.Name())
		if _, err := os.Stat(filepath.Join(candidate, gameExeName)); err == nil {
			return candidate, nil
		}
	}
	return "", errors.New("cannot find " + gameExeName + " in update package")
}

// zipEntryPath validates a ZIP entry name (no absolute paths, no "..").
func zipEntryPath(name string) (string, error) {
	clean := filepath.Clean(filepath.FromSlash(name))
	if clean == "." || clean == ".." || filepath.IsAbs(clean) || filepath.VolumeName(clean) != "" ||
		strings.HasPrefix(clean, ".."+string(os.PathSeparator)) || strings.HasPrefix(clean, string(os.PathSeparator)) {
		return "", fmt.Errorf("unsafe ZIP path %q", name)
	}
	return clean, nil
}

// verifyPackage reads the whole archive (so every entry's CRC-32 is checked)
// and requires GunMayhem.exe at the root or in one top-level folder.
func verifyPackage(zipPath string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()
	hasExe := false
	var total int64
	for _, zf := range r.File {
		name, err := zipEntryPath(zf.Name)
		if err != nil {
			return err
		}
		parts := strings.Split(filepath.ToSlash(name), "/")
		if strings.EqualFold(parts[len(parts)-1], gameExeName) && len(parts) <= 2 && !zf.FileInfo().IsDir() {
			hasExe = true
		}
		if zf.FileInfo().IsDir() {
			continue
		}
		if zf.UncompressedSize64 > uint64(maxUpdatePackageBytes) {
			return errors.New("ZIP entry is too large")
		}
		total += int64(zf.UncompressedSize64)
		if total > maxExtractedBytes {
			return errors.New("ZIP contents are too large")
		}
		rc, err := zf.Open()
		if err != nil {
			return err
		}
		_, cpErr := io.Copy(io.Discard, rc)
		closeErr := rc.Close()
		if cpErr != nil {
			return fmt.Errorf("%s: %w", zf.Name, cpErr)
		}
		if closeErr != nil {
			return closeErr
		}
	}
	if !hasExe {
		return errors.New(gameExeName + " is missing")
	}
	return nil
}

func extractZipSafe(zipPath, dst string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()
	cleanDst := filepath.Clean(dst) + string(os.PathSeparator)
	var total int64
	for _, zf := range r.File {
		name, err := zipEntryPath(zf.Name)
		if err != nil {
			return err
		}
		outPath := filepath.Join(dst, name)
		if !strings.HasPrefix(filepath.Clean(outPath)+string(os.PathSeparator), cleanDst) {
			return fmt.Errorf("unsafe ZIP path %q", zf.Name)
		}
		if zf.FileInfo().IsDir() {
			if err := os.MkdirAll(outPath, 0o755); err != nil {
				return err
			}
			continue
		}
		if zf.UncompressedSize64 > uint64(maxUpdatePackageBytes) {
			return errors.New("ZIP entry is too large")
		}
		total += int64(zf.UncompressedSize64)
		if total > maxExtractedBytes {
			return errors.New("ZIP contents are too large")
		}
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			return err
		}
		rc, err := zf.Open()
		if err != nil {
			return err
		}
		out, err := os.Create(outPath)
		if err != nil {
			rc.Close()
			return err
		}
		// archive/zip checks the size and CRC-32 when the entry is read to
		// its end, so a damaged entry fails here.
		_, cpErr := io.Copy(out, rc)
		closeOutErr := out.Close()
		closeInErr := rc.Close()
		if cpErr != nil {
			return fmt.Errorf("%s: %w", zf.Name, cpErr)
		}
		if closeOutErr != nil {
			return closeOutErr
		}
		if closeInErr != nil {
			return closeInErr
		}
	}
	return nil
}

// copyToTemp copies src to tmp (created fresh), creating parent folders.
func copyToTemp(src, tmp string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(tmp), 0o755); err != nil {
		return err
	}
	_ = os.Remove(tmp)
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	_, cpErr := io.Copy(out, in)
	closeErr := out.Close()
	if cpErr != nil {
		_ = os.Remove(tmp)
		return cpErr
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return closeErr
	}
	return nil
}

// copyFile writes src to dst through a sibling temporary file and swaps it in
// with replaceFile, so dst is never missing or half written.
func copyFile(src, dst string) error {
	tmp := dst + newFileSuffix
	if err := copyToTemp(src, tmp); err != nil {
		return err
	}
	if err := replaceFile(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// replaceFile moves tmp over dst. os.Rename replaces an existing file on
// Windows (MoveFileEx REPLACE_EXISTING) but fails for an executable that is
// running; such a file can still be renamed, so it is moved aside to
// <dst>.update-old first and moved back if the swap fails.
func replaceFile(tmp, dst string) error {
	if err := os.Rename(tmp, dst); err == nil {
		return nil
	} else if _, statErr := os.Lstat(dst); statErr != nil {
		return err
	}
	old := dst + oldFileSuffix
	_ = os.Remove(old)
	if err := renameRetry(dst, old); err != nil {
		return err
	}
	if err := renameRetry(tmp, dst); err != nil {
		if backErr := renameRetry(old, dst); backErr != nil {
			return fmt.Errorf("%w (restore %s: %v)", err, filepath.Base(dst), backErr)
		}
		return err
	}
	_ = os.Remove(old) // fails while still running; CleanupLeftovers retries
	return nil
}

// renameAttempts x renameRetryDelay bounds how long a rename keeps retrying.
var (
	renameAttempts   = 30
	renameRetryDelay = 100 * time.Millisecond
)

// renameRetry is os.Rename retried for a few seconds: on Windows a virus
// scanner briefly holds freshly written or started files open without
// FILE_SHARE_DELETE, which makes a rename fail with a sharing violation.
func renameRetry(from, to string) error {
	var err error
	for i := 0; i < renameAttempts; i++ {
		if err = os.Rename(from, to); err == nil {
			return nil
		}
		if _, statErr := os.Lstat(from); os.IsNotExist(statErr) {
			return err
		}
		time.Sleep(renameRetryDelay)
	}
	return err
}

func removePartFiles(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if strings.HasSuffix(strings.ToLower(e.Name()), ".part") {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
	return nil
}

// CleanupLeftovers removes what earlier updates left behind in the game
// folder root: swap files (*.update-new, *.update-old) beside the executable,
// and in data/update the downloads (*.zip, *.part), the extracted staging
// folder, the backup of a finished install and the helper executable.
// It does nothing while a helper is installing (fresh apply.lock). A stale lock means an install was interrupted: its backup is
// kept for manual recovery. Errors are ignored (files still in use are
// retried at the next start).
func CleanupLeftovers(root string) {
	if root == "" {
		return
	}
	updateDir := updateDirOf(root)
	keepBackup := false
	if info, err := os.Stat(filepath.Join(updateDir, applyLockName)); err == nil {
		if time.Since(info.ModTime()) < applyLockStale {
			return // a helper is installing right now
		}
		keepBackup = true
		LogEvent(root, "an earlier update was interrupted; previous files are kept in data/update/backup")
		_ = os.Remove(filepath.Join(updateDir, applyLockName))
	}
	if entries, err := os.ReadDir(root); err == nil {
		for _, e := range entries {
			n := strings.ToLower(e.Name())
			if !e.IsDir() && (strings.HasSuffix(n, newFileSuffix) || strings.HasSuffix(n, oldFileSuffix)) {
				_ = os.Remove(filepath.Join(root, e.Name()))
			}
		}
	}
	entries, err := os.ReadDir(updateDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		n := strings.ToLower(e.Name())
		p := filepath.Join(updateDir, e.Name())
		switch {
		case e.IsDir() && n == "staging":
			_ = os.RemoveAll(p)
		case e.IsDir() && n == "backup" && !keepBackup:
			_ = os.RemoveAll(p)
		case !e.IsDir() && (strings.HasSuffix(n, ".zip") || strings.HasSuffix(n, ".part") ||
			strings.HasSuffix(n, newFileSuffix) || n == strings.ToLower(helperExeName)):
			_ = os.Remove(p)
		}
	}
}

// CleanupLeftoversNextToExecutable runs CleanupLeftovers for the folder of
// the running game.
func CleanupLeftoversNextToExecutable() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	CleanupLeftovers(filepath.Dir(exe))
}

// LogEvent appends one line to data/update/update.log in root (the helper
// and the windowed game have no console to print to).
func LogEvent(root, msg string) {
	dir := updateDirOf(root)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, updateLogName), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	if info, err := f.Stat(); err == nil && info.Size() > 256<<10 {
		_ = f.Truncate(0)
	}
	_, _ = fmt.Fprintf(f, "%s [%s] %s\n", time.Now().Format(time.RFC3339), CurrentVersion, msg)
}

// LogEventNextToExecutable is LogEvent for the folder of the running game.
func LogEventNextToExecutable(msg string) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	LogEvent(filepath.Dir(exe), msg)
}
