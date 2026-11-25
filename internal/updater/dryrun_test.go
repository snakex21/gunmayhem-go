package updater

// Dry run of the whole update flow against a fake GitHub release feed (an
// httptest TLS server); nothing here talks to the real GitHub.

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type fakeAsset struct {
	name   string
	data   []byte // what the download URL serves
	size   int64  // listed size (0: len(data))
	digest string // listed digest ("-": none, "": sha256 of data)
	url    string // listed URL override
}

type fakeFeed struct {
	srv *httptest.Server

	mu         sync.Mutex
	tag        string
	prerelease bool
	draft      bool
	assets     []fakeAsset
	apiStatus  int
	apiHeader  map[string]string
	downloads  int
}

// newFakeFeed starts the fake feed and points the updater at it.
func newFakeFeed(t *testing.T, current string) *fakeFeed {
	t.Helper()
	f := &fakeFeed{}
	f.srv = httptest.NewTLSServer(http.HandlerFunc(f.serve))
	restore := OverrideFeedForTest(f.srv.URL, f.srv.Client().Transport)
	oldVersion := CurrentVersion
	CurrentVersion = current
	t.Cleanup(func() {
		CurrentVersion = oldVersion
		restore()
		f.srv.Close()
	})
	return f
}

func (f *fakeFeed) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case r.URL.Path == "/repos/snakex21/gunmayhem-go/releases/latest":
		for k, v := range f.apiHeader {
			w.Header().Set(k, v)
		}
		if f.apiStatus != 0 {
			w.WriteHeader(f.apiStatus)
			return
		}
		type ghAsset struct {
			Name   string `json:"name"`
			URL    string `json:"browser_download_url"`
			Size   int64  `json:"size"`
			Digest string `json:"digest,omitempty"`
		}
		var assets []ghAsset
		for _, a := range f.assets {
			size := a.size
			if size == 0 {
				size = int64(len(a.data))
			}
			digest := a.digest
			if digest == "" {
				sum := sha256.Sum256(a.data)
				digest = "sha256:" + hex.EncodeToString(sum[:])
			} else if digest == "-" {
				digest = ""
			}
			u := a.url
			if u == "" {
				u = f.srv.URL + "/download/" + a.name
			}
			assets = append(assets, ghAsset{Name: a.name, URL: u, Size: size, Digest: digest})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": f.tag, "name": f.tag, "html_url": f.srv.URL + "/release",
			"draft": f.draft, "prerelease": f.prerelease, "assets": assets,
		})
	case strings.HasPrefix(r.URL.Path, "/download/"):
		name := strings.TrimPrefix(r.URL.Path, "/download/")
		for _, a := range f.assets {
			if a.name == name {
				f.downloads++
				w.Header().Set("Content-Length", strconv.Itoa(len(a.data)))
				_, _ = w.Write(a.data)
				return
			}
		}
		http.NotFound(w, r)
	case r.URL.Path == "/redirect-http":
		http.Redirect(w, r, "http://"+r.Host+"/download/x.zip", http.StatusFound)
	default:
		http.NotFound(w, r)
	}
}

// makeUpdateZip builds a release package like scripts/package_portable.go:
// everything inside one GunMayhem-Windows-x64/ folder.
func makeUpdateZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: "GunMayhem-Windows-x64/" + n, Method: zip.Deflate})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(files[n])); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// corruptEntry flips one byte inside the compressed data of entry name.
func corruptEntry(t *testing.T, pkg []byte, name string) []byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(pkg), int64(len(pkg)))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range zr.File {
		if f.Name == name {
			off, err := f.DataOffset()
			if err != nil {
				t.Fatal(err)
			}
			out := append([]byte(nil), pkg...)
			out[off+int64(f.CompressedSize64)/2] ^= 0x40
			return out
		}
	}
	t.Fatalf("entry %s not found", name)
	return nil
}

func v018Package(t *testing.T) []byte {
	return makeUpdateZip(t, map[string]string{
		"GunMayhem.exe":         strings.Repeat("new-exe ", 4096),
		"cloudflared.exe":       "new-cloudflared",
		"assets/lang.txt":       "30 languages",
		"assets/new_in_018.txt": "new file",
		"MULTIPLAYER.md":        "new docs",
		"data/config.json":      "packaged config must never be installed",
	})
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestDryRunUpdateAvailableDownloadsVerifiedPackage(t *testing.T) {
	feed := newFakeFeed(t, "v0.17.0")
	pkg := v018Package(t)
	feed.tag = "v0.18.0"
	feed.assets = []fakeAsset{
		{name: "GunMayhem-Source.zip", data: []byte("not this one")},
		{name: "GunMayhem-Windows-x64.zip", data: pkg},
	}
	release, available, err := CheckLatest(context.Background())
	if err != nil || !available {
		t.Fatalf("available=%v err=%v", available, err)
	}
	if release.Tag != "v0.18.0" || release.Asset.Name != "GunMayhem-Windows-x64.zip" || !strings.HasPrefix(release.Asset.Digest, "sha256:") {
		t.Fatalf("release=%+v", release)
	}
	dir := filepath.Join(updaterTestDir(t), "data", "update")
	var lastDone, lastTotal int64
	path, err := Download(context.Background(), release, dir, func(done, total int64) { lastDone, lastTotal = done, total })
	if err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); got != string(pkg) {
		t.Fatal("downloaded package differs from the served one")
	}
	if lastDone != int64(len(pkg)) || lastTotal != int64(len(pkg)) {
		t.Fatalf("progress %d/%d want %d", lastDone, lastTotal, len(pkg))
	}
	if _, err := os.Stat(path + ".part"); !os.IsNotExist(err) {
		t.Fatalf(".part left behind: %v", err)
	}
}

func TestDryRunAlreadyUpToDate(t *testing.T) {
	feed := newFakeFeed(t, "v0.18.0")
	feed.assets = []fakeAsset{{name: "GunMayhem-Windows-x64.zip", data: []byte("zip")}}
	for _, tag := range []string{"v0.18.0", "v0.17.0", "v0.18.0-rc1", "0.18"} {
		feed.tag = tag
		if _, available, err := CheckLatest(context.Background()); err != nil || available {
			t.Fatalf("tag %s: available=%v err=%v", tag, available, err)
		}
	}
	// A pre-release or a draft is never offered, even when newer.
	feed.tag = "v0.19.0"
	feed.prerelease = true
	if _, available, err := CheckLatest(context.Background()); err != nil || available {
		t.Fatalf("prerelease offered: available=%v err=%v", available, err)
	}
	feed.prerelease, feed.draft = false, true
	if _, available, err := CheckLatest(context.Background()); err != nil || available {
		t.Fatalf("draft offered: available=%v err=%v", available, err)
	}
	// No release at all (404).
	feed.draft = false
	feed.apiStatus = http.StatusNotFound
	if _, available, err := CheckLatest(context.Background()); err != nil || available {
		t.Fatalf("404: available=%v err=%v", available, err)
	}
}

func TestDryRunCorruptedDownloadIsRejected(t *testing.T) {
	pkg := v018Package(t)
	flipped := corruptEntry(t, pkg, "GunMayhem-Windows-x64/GunMayhem.exe")
	truncated := pkg[:len(pkg)-100]
	cases := []struct {
		name  string
		asset fakeAsset
		want  string
	}{
		{"digest mismatch", fakeAsset{data: flipped, digest: func() string {
			s := sha256.Sum256(pkg)
			return "sha256:" + hex.EncodeToString(s[:])
		}()}, "SHA-256"},
		{"no digest, bad CRC", fakeAsset{data: flipped, digest: "-"}, "damaged"},
		{"truncated", fakeAsset{data: truncated, size: int64(len(pkg)), digest: "-"}, "size mismatch"},
		{"not a zip", fakeAsset{data: []byte("<html>error page</html>"), digest: "-"}, "damaged"},
		{"zip without game", fakeAsset{data: makeUpdateZip(t, map[string]string{"readme.txt": "x"}), digest: "-"}, "GunMayhem.exe is missing"},
		{"unknown digest", fakeAsset{data: pkg, digest: "md5:abc"}, "unsupported update digest"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			feed := newFakeFeed(t, "v0.17.0")
			feed.tag = "v0.18.0"
			tc.asset.name = "GunMayhem-Windows-x64.zip"
			feed.assets = []fakeAsset{tc.asset}
			release, available, err := CheckLatest(context.Background())
			if err != nil || !available {
				t.Fatalf("available=%v err=%v", available, err)
			}
			dir := updaterTestDir(t)
			path, err := Download(context.Background(), release, dir, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Download err=%v path=%q, want %q", err, path, tc.want)
			}
			entries, _ := os.ReadDir(dir)
			if len(entries) != 0 {
				t.Fatalf("download left files behind: %v", entries)
			}
		})
	}
}

func TestDryRunMissingAsset(t *testing.T) {
	feed := newFakeFeed(t, "v0.17.0")
	feed.tag = "v0.18.0"
	feed.assets = []fakeAsset{
		{name: "GunMayhem-Source.zip", data: []byte("src")},
		{name: "GunMayhem-Linux-x64.zip", data: []byte("linux")},
		{name: "notes.txt", data: []byte("notes")},
		{name: "GunMayhem-Windows-x64.zip", data: nil, size: -1}, // empty upload
	}
	_, available, err := CheckLatest(context.Background())
	if err == nil || available || !strings.Contains(err.Error(), "no supported Windows ZIP asset") {
		t.Fatalf("available=%v err=%v", available, err)
	}
	feed.assets = nil
	if _, available, err = CheckLatest(context.Background()); err == nil || available {
		t.Fatalf("release without assets: available=%v err=%v", available, err)
	}
}

func TestDryRunOfflineAndRateLimited(t *testing.T) {
	feed := newFakeFeed(t, "v0.17.0")
	feed.tag = "v0.18.0"
	feed.assets = []fakeAsset{{name: "GunMayhem-Windows-x64.zip", data: v018Package(t)}}
	release, _, err := CheckLatest(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	feed.apiStatus = http.StatusForbidden
	feed.apiHeader = map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": "1767225600"}
	if _, available, err := CheckLatest(context.Background()); !errors.Is(err, ErrRateLimited) || available {
		t.Fatalf("403 rate limit: available=%v err=%v", available, err)
	}
	feed.apiStatus, feed.apiHeader = http.StatusTooManyRequests, nil
	if _, _, err := CheckLatest(context.Background()); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("429: err=%v", err)
	}
	feed.apiStatus = http.StatusForbidden // other 403 (e.g. blocked)
	if _, _, err := CheckLatest(context.Background()); err == nil || errors.Is(err, ErrRateLimited) {
		t.Fatalf("plain 403: err=%v", err)
	}
	feed.apiStatus = http.StatusInternalServerError
	if _, _, err := CheckLatest(context.Background()); err == nil {
		t.Fatal("500 accepted")
	}

	// Offline: nothing listens any more.
	feed.srv.Close()
	if _, available, err := CheckLatest(context.Background()); err == nil || available {
		t.Fatalf("offline check: available=%v err=%v", available, err)
	}
	dir := updaterTestDir(t)
	if _, err := Download(context.Background(), release, dir, nil); err == nil {
		t.Fatal("offline download succeeded")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("offline download left files: %v", entries)
	}
}

func TestDryRunRefusesPlainHTTP(t *testing.T) {
	feed := newFakeFeed(t, "v0.17.0")
	feed.tag = "v0.18.0"
	feed.assets = []fakeAsset{{name: "GunMayhem-Windows-x64.zip", data: []byte("zip"), url: "http://example.invalid/GunMayhem-Windows-x64.zip"}}
	if _, available, err := CheckLatest(context.Background()); err == nil || available {
		t.Fatalf("http asset accepted: available=%v err=%v", available, err)
	}
	// An HTTPS asset URL that redirects to plain HTTP is refused too.
	rel := Release{Tag: "v0.18.0", Asset: Asset{Name: "x.zip", URL: feed.srv.URL + "/redirect-http", Size: 3}}
	if _, err := Download(context.Background(), rel, updaterTestDir(t), nil); err == nil || !strings.Contains(err.Error(), "non-HTTPS") {
		t.Fatalf("redirect to http: err=%v", err)
	}
	rel.Asset.URL = "http://" + strings.TrimPrefix(feed.srv.URL, "https://") + "/download/x.zip"
	if _, err := Download(context.Background(), rel, updaterTestDir(t), nil); err == nil || !strings.Contains(err.Error(), "non-HTTPS") {
		t.Fatalf("http download: err=%v", err)
	}
	restore := OverrideFeedForTest("http://127.0.0.1:1", nil)
	defer restore()
	if _, _, err := CheckLatest(context.Background()); err == nil || !strings.Contains(err.Error(), "non-HTTPS") {
		t.Fatalf("http API: err=%v", err)
	}
}

func TestVersionComparisonForRelease018(t *testing.T) {
	tests := []struct {
		candidate, current string
		want               bool
	}{
		{"v0.18.0", "v0.17.0", true},
		{"v0.17.0", "v0.18.0", false},
		{"v0.18.0", "v0.18.0-rc", true},
		{"v0.18.0-rc", "v0.17.0", true},
		{"v0.18.0-rc", "v0.18.0", false},
		{"v0.18.0-rc2", "v0.18.0-rc1", true},
		{"v0.18.0-rc.10", "v0.18.0-rc.2", true},
		{"v0.18.0-rc.2", "v0.18.0-rc.10", false},
		{"v0.18.0-rc.1", "v0.18.0-rc", true},
		{"v0.18.0-beta", "v0.18.0-alpha", true},
		{"v0.18.0-1", "v0.18.0-alpha", false},
		{"v0.18", "v0.18.0", false},
		{"v0.18.1", "v0.18", true},
		{"v0.18.0+build5", "v0.18.0", false},
		{"v0.10.0", "v0.9.0", true},
	}
	for _, tc := range tests {
		got, err := versionNewer(tc.candidate, tc.current)
		if err != nil || got != tc.want {
			t.Errorf("versionNewer(%q,%q)=%v,%v want %v", tc.candidate, tc.current, got, err, tc.want)
		}
	}
	for _, bad := range []string{"latest", "v1", "v0.18.x", "dev", "v0.18.0-dev"} {
		if _, err := versionNewer(bad, "v0.17.0"); err == nil {
			t.Errorf("tag %q accepted", bad)
		}
	}
}
