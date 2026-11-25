package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	repoOwner = "snakex21"
	repoName  = "gunmayhem-go"
)

// CurrentVersion is injected by build.bat for tagged/release builds.
// Local development builds intentionally remain "dev" so they never try to
// replace a newer checkout with an older GitHub release.
var CurrentVersion = "dev"

var githubAPIBase = "https://api.github.com"

// httpTransport is nil in the game (http.DefaultTransport). Tests point it at
// an httptest TLS server's client transport so the HTTPS-only rule stays on.
var httpTransport http.RoundTripper

// ErrRateLimited is returned when the GitHub API refuses the release check
// because the anonymous rate limit (60 requests/hour per IP) is used up.
var ErrRateLimited = errors.New("GitHub API rate limit reached")

// newHTTPClient refuses plain-HTTP URLs, also on redirects (GitHub sends
// release downloads to a different HTTPS host).
func newHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Transport: httpTransport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("too many redirects")
			}
			return requireHTTPS(req.URL.String())
		},
	}
}

func requireHTTPS(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if !strings.EqualFold(u.Scheme, "https") || u.Host == "" {
		return fmt.Errorf("refusing non-HTTPS update URL %q", raw)
	}
	return nil
}

const maxUpdatePackageBytes int64 = 2 << 30 // 2 GiB safety cap

type Asset struct {
	Name   string
	URL    string
	Size   int64
	Digest string
}

type Release struct {
	Tag     string
	Name    string
	HTMLURL string
	Body    string
	Asset   Asset
}

type githubRelease struct {
	TagName    string `json:"tag_name"`
	Name       string `json:"name"`
	HTMLURL    string `json:"html_url"`
	Body       string `json:"body"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
	Assets     []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
		Size               int64  `json:"size"`
		Digest             string `json:"digest"`
	} `json:"assets"`
}

func IsReleaseBuild() bool {
	_, ok := parseVersion(CurrentVersion)
	return ok && !strings.Contains(strings.ToLower(CurrentVersion), "dev")
}

func CheckLatest(ctx context.Context) (Release, bool, error) {
	if !IsReleaseBuild() {
		return Release{}, false, nil
	}
	apiURL := strings.TrimRight(githubAPIBase, "/") + "/repos/" + repoOwner + "/" + repoName + "/releases/latest"
	if err := requireHTTPS(apiURL); err != nil {
		return Release{}, false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return Release{}, false, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "GunMayhem-Updater/"+CurrentVersion)
	resp, err := newHTTPClient(8 * time.Second).Do(req)
	if err != nil {
		return Release{}, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return Release{}, false, nil
	}
	if resp.StatusCode == http.StatusTooManyRequests ||
		(resp.StatusCode == http.StatusForbidden && resp.Header.Get("X-RateLimit-Remaining") == "0") {
		return Release{}, false, fmt.Errorf("%w (HTTP %d, reset %s)", ErrRateLimited, resp.StatusCode, resp.Header.Get("X-RateLimit-Reset"))
	}
	if resp.StatusCode != http.StatusOK {
		return Release{}, false, fmt.Errorf("GitHub release check: HTTP %d", resp.StatusCode)
	}
	var gh githubRelease
	dec := json.NewDecoder(io.LimitReader(resp.Body, 1<<20))
	if err := dec.Decode(&gh); err != nil {
		return Release{}, false, err
	}
	if gh.Draft || gh.Prerelease {
		return Release{}, false, nil
	}
	newer, err := versionNewer(gh.TagName, CurrentVersion)
	if err != nil {
		return Release{}, false, err
	}
	if !newer {
		return Release{}, false, nil
	}
	asset, ok := pickPortableAsset(gh)
	if !ok {
		return Release{}, false, fmt.Errorf("release %s has no supported Windows ZIP asset", gh.TagName)
	}
	return Release{Tag: gh.TagName, Name: gh.Name, HTMLURL: gh.HTMLURL, Body: gh.Body, Asset: asset}, true, nil
}

func pickPortableAsset(gh githubRelease) (Asset, bool) {
	usable := func(name, dl string, size int64) bool {
		return dl != "" && requireHTTPS(dl) == nil && size > 0 && size <= maxUpdatePackageBytes &&
			name != "" && filepath.Base(name) == name && name != "." && name != ".."
	}
	preferred := []string{"gunmayhem-windows-x64.zip", "gunmayhem-multiplayer-portable.zip"}
	for _, want := range preferred {
		for _, a := range gh.Assets {
			if strings.EqualFold(a.Name, want) && usable(a.Name, a.BrowserDownloadURL, a.Size) {
				return Asset{Name: a.Name, URL: a.BrowserDownloadURL, Size: a.Size, Digest: a.Digest}, true
			}
		}
	}
	// Fallback for a renamed package: a GunMayhem Windows/portable ZIP, never
	// a package for another OS or a source archive.
	for _, a := range gh.Assets {
		name := strings.ToLower(a.Name)
		if !strings.HasSuffix(name, ".zip") || !strings.Contains(name, "gunmayhem") ||
			!(strings.Contains(name, "windows") || strings.Contains(name, "win64") || strings.Contains(name, "portable")) ||
			strings.Contains(name, "source") || strings.Contains(name, "src") {
			continue
		}
		if usable(a.Name, a.BrowserDownloadURL, a.Size) {
			return Asset{Name: a.Name, URL: a.BrowserDownloadURL, Size: a.Size, Digest: a.Digest}, true
		}
	}
	return Asset{}, false
}

func Download(ctx context.Context, release Release, dir string, progress func(done, total int64)) (string, error) {
	if release.Asset.URL == "" || release.Asset.Name == "" {
		return "", errors.New("release has no downloadable asset")
	}
	if release.Asset.Size <= 0 || release.Asset.Size > maxUpdatePackageBytes {
		return "", errors.New("update package size is invalid")
	}
	if err := requireHTTPS(release.Asset.URL); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	finalPath := filepath.Join(dir, filepath.Base(release.Asset.Name))
	partPath := finalPath + ".part"
	_ = os.Remove(partPath)
	_ = os.Remove(finalPath)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, release.Asset.URL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "GunMayhem-Updater/"+CurrentVersion)
	resp, err := newHTTPClient(30 * time.Minute).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download update: HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > maxUpdatePackageBytes {
		return "", errors.New("update package is too large")
	}
	if resp.ContentLength > 0 && resp.ContentLength != release.Asset.Size {
		return "", fmt.Errorf("update package size mismatch: server sends %d, release lists %d", resp.ContentLength, release.Asset.Size)
	}

	f, err := os.Create(partPath)
	if err != nil {
		return "", err
	}
	// fail closes the file first: Windows cannot delete an open file.
	fail := func(err error) (string, error) {
		_ = f.Close()
		_ = os.Remove(partPath)
		return "", err
	}

	total := release.Asset.Size
	buf := make([]byte, 128*1024)
	hash := sha256.New()
	var done int64
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			done += int64(n)
			if done > release.Asset.Size {
				return fail(fmt.Errorf("update package is larger than the release lists (%d bytes)", release.Asset.Size))
			}
			if _, err := f.Write(buf[:n]); err != nil {
				return fail(err)
			}
			_, _ = hash.Write(buf[:n])
			if progress != nil {
				progress(done, total)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return fail(readErr)
		}
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(partPath)
		return "", err
	}
	if done != release.Asset.Size {
		_ = os.Remove(partPath)
		return "", fmt.Errorf("incomplete update download: got %d want %d", done, release.Asset.Size)
	}
	if digest := strings.TrimSpace(release.Asset.Digest); digest != "" {
		algo, want, _ := strings.Cut(digest, ":")
		if !strings.EqualFold(algo, "sha256") {
			_ = os.Remove(partPath)
			return "", fmt.Errorf("unsupported update digest %q", digest)
		}
		got := hex.EncodeToString(hash.Sum(nil))
		if !strings.EqualFold(strings.TrimSpace(want), got) {
			_ = os.Remove(partPath)
			return "", errors.New("update package SHA-256 verification failed")
		}
	}
	// Check the whole archive (every entry's CRC-32 and the game executable)
	// while the game still runs, so a broken package is reported in the menu
	// instead of making the helper fail after the game has closed.
	if err := verifyPackage(partPath); err != nil {
		_ = os.Remove(partPath)
		return "", fmt.Errorf("update package is damaged: %w", err)
	}
	if err := os.Rename(partPath, finalPath); err != nil {
		_ = os.Remove(partPath)
		return "", err
	}
	return finalPath, nil
}

type versionParts struct {
	nums       []int
	prerelease string
}

func parseVersion(v string) (versionParts, bool) {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(strings.TrimPrefix(v, "v"), "V")
	if v == "" || strings.Contains(strings.ToLower(v), "dev") {
		return versionParts{}, false
	}
	if i := strings.IndexByte(v, '+'); i >= 0 {
		v = v[:i]
	}
	pre := ""
	if i := strings.IndexByte(v, '-'); i >= 0 {
		pre = v[i+1:]
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) < 2 || len(parts) > 4 {
		return versionParts{}, false
	}
	nums := make([]int, len(parts))
	for i, p := range parts {
		if p == "" {
			return versionParts{}, false
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return versionParts{}, false
		}
		nums[i] = n
	}
	return versionParts{nums: nums, prerelease: pre}, true
}

func versionNewer(candidate, current string) (bool, error) {
	a, ok := parseVersion(candidate)
	if !ok {
		return false, fmt.Errorf("unsupported release version %q", candidate)
	}
	b, ok := parseVersion(current)
	if !ok {
		return false, fmt.Errorf("unsupported current version %q", current)
	}
	max := len(a.nums)
	if len(b.nums) > max {
		max = len(b.nums)
	}
	for i := 0; i < max; i++ {
		av, bv := 0, 0
		if i < len(a.nums) {
			av = a.nums[i]
		}
		if i < len(b.nums) {
			bv = b.nums[i]
		}
		if av != bv {
			return av > bv, nil
		}
	}
	return comparePrerelease(a.prerelease, b.prerelease) > 0, nil
}

// comparePrerelease orders SemVer pre-release tags: a release ("") is newer
// than any pre-release; identifiers compare numerically when both are
// numbers, numbers sort before words, and more identifiers win a tie.
func comparePrerelease(a, b string) int {
	if a == b {
		return 0
	}
	if a == "" {
		return 1
	}
	if b == "" {
		return -1
	}
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) && i < len(bs); i++ {
		x, y := as[i], bs[i]
		xn, xErr := strconv.Atoi(x)
		yn, yErr := strconv.Atoi(y)
		switch {
		case xErr == nil && yErr == nil:
			if xn != yn {
				if xn > yn {
					return 1
				}
				return -1
			}
		case xErr == nil:
			return -1
		case yErr == nil:
			return 1
		default:
			if c := strings.Compare(strings.ToLower(x), strings.ToLower(y)); c != 0 {
				return c
			}
		}
	}
	switch {
	case len(as) > len(bs):
		return 1
	case len(as) < len(bs):
		return -1
	}
	return 0
}
