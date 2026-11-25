package updater

import "net/http"

// OverrideFeedForTest points the release check at a fake GitHub API (an
// httptest TLS server) and its transport, and returns a function that
// restores the real feed. Only tests call it; the game has no flag or
// environment variable that can redirect updates.
func OverrideFeedForTest(apiBase string, transport http.RoundTripper) (restore func()) {
	oldBase, oldTransport := githubAPIBase, httpTransport
	githubAPIBase, httpTransport = apiBase, transport
	return func() { githubAPIBase, httpTransport = oldBase, oldTransport }
}
