package game

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/inpututil"
)

// Online quality-of-life helpers: clipboard copy/paste of join codes,
// asynchronous joins with cancel, run-while-unfocused during online sessions,
// and multi-line error rendering.

const inviteCopyFeedbackDuration = 2500 * time.Millisecond

// ---------------------------------------------------------------------------
// Focus policy

// updateUnfocusedRunPolicy keeps the game loop running while unfocused only
// during online sessions (or while a join is in progress). A host that alt-tabs
// to share the invite code must keep sending snapshots, and a client must keep
// its connection serviced. Local games still pause when the window loses focus,
// as main.go configures at startup.
func (g *Game) updateUnfocusedRunPolicy() {
	if g == nil {
		return
	}
	want := g.netplay != nil || g.pendingNetJoin != nil
	if want == g.runnableUnfocused {
		return
	}
	ebiten.SetRunnableOnUnfocused(want)
	g.runnableUnfocused = want
}

// netClientInputForFocus releases every control while the client window is
// unfocused. The host only keeps the latest input it received, so without this
// an alt-tab while holding a key would keep that key held on the host.
func netClientInputForFocus(input PlayerInputState, focused bool) PlayerInputState {
	if !focused {
		return PlayerInputState{}
	}
	return input
}

// ---------------------------------------------------------------------------
// Clipboard: join input paste and host invite copy

func isClipboardModifierPressed() bool {
	return ebiten.IsKeyPressed(ebiten.KeyControl) || ebiten.IsKeyPressed(ebiten.KeyMeta)
}

func isPasteShortcutJustPressed() bool {
	if isClipboardModifierPressed() && inpututil.IsKeyJustPressed(ebiten.KeyV) {
		return true
	}
	return ebiten.IsKeyPressed(ebiten.KeyShift) && inpututil.IsKeyJustPressed(ebiten.KeyInsert)
}

func trimJoinTokenPunctuation(token string) string {
	return strings.TrimFunc(token, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '[' || r == ']')
	})
}

// normalizePastedJoinInput turns pasted text into something the join field
// accepts. It finds an invite code (GMT1-/GM16-/GM-) or a trycloudflare.com URL
// inside a longer chat message, strips whitespace/quotes and characters the
// field does not accept, and caps the length.
func normalizePastedJoinInput(raw string) string {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune("\"'`<>(){}“”‘’,;", r)
	})
	if len(fields) == 0 {
		return ""
	}
	pick := ""
	// A trycloudflare URL first: its random hostname may itself contain "gm-".
	for _, field := range fields {
		if strings.Contains(strings.ToLower(field), cloudflareTunnelHostSuffix) {
			if wsURL, err := normalizeCloudflareTunnelURL(trimJoinTokenPunctuation(field)); err == nil {
				// Keep only the hostname: it fits the field's character set
				// and the join dispatcher recognises the suffix.
				pick = strings.TrimSuffix(strings.TrimPrefix(wsURL, "wss://"), cloudflareNetplayPath)
				break
			}
		}
	}
	// Most specific prefix first: GMT1- and GM16- do not contain "GM-". The
	// prefix must start the word or follow a separator such as "code:".
	for _, prefix := range []string{cloudflareInviteCodePrefix, shortOpenCodePrefix} {
		if pick != "" {
			break
		}
		for _, field := range fields {
			upper := strings.ToUpper(field)
			i := strings.Index(upper, prefix)
			if i < 0 {
				continue
			}
			if i > 0 {
				prev := rune(upper[i-1])
				if prev >= 'A' && prev <= 'Z' || prev >= '0' && prev <= '9' || prev == '-' || prev == '.' {
					continue
				}
			}
			pick = strings.ToUpper(trimJoinTokenPunctuation(field[i:]))
			break
		}
	}
	if pick == "" {
		if len(fields) != 1 {
			// Unknown multi-word text: do not guess which word is the address.
			pick = strings.Join(fields, "")
		} else {
			pick = trimJoinTokenPunctuation(fields[0])
		}
	}
	var b strings.Builder
	for _, r := range pick {
		if validNetAddressRune(r) {
			b.WriteRune(r)
		}
	}
	out := b.String()
	if len(out) > cloudflareTunnelURLMaxLen {
		out = out[:cloudflareTunnelURLMaxLen]
	}
	return out
}

// pasteIntoMultiplayerAddress replaces the join field with clipboard text.
func (g *Game) pasteIntoMultiplayerAddress() {
	text, err := readClipboardText()
	if err != nil {
		g.multiplayerMessage = netMsgEN("net.msg.paste_failed", "reason", strings.ToUpper(err.Error()))
		networkDiagnostic("JOIN paste failed err=%v", err)
		return
	}
	value := normalizePastedJoinInput(text)
	if value == "" {
		g.multiplayerMessage = netMsgEN("net.msg.clipboard_no_code")
		return
	}
	g.multiplayerAddress = value
	g.multiplayerFocus = true
	g.multiplayerMessage = netMsgEN("net.msg.pasted")
}

// updateInviteCodeClipboard lets the host copy the invite code with Ctrl+C on
// any non-gameplay screen (the lobby also has COPY LINK buttons).
func (g *Game) updateInviteCodeClipboard() {
	if g == nil || g.netplay == nil || g.netplay.mode != netplayHost || g.screen == screenGameplay {
		return
	}
	if isClipboardModifierPressed() && inpututil.IsKeyJustPressed(ebiten.KeyC) {
		g.copyHostInviteCode()
	}
}

func (g *Game) setInviteCopyFeedback(text string) {
	g.inviteCopyFeedback = text
	g.inviteCopyFeedbackUntil = time.Now().Add(inviteCopyFeedbackDuration)
}

func (g *Game) copyHostInviteCode() bool {
	code, ready := g.currentHostDisplayJoinCode()
	if !ready || code == "" {
		if g.onlineSessionVisibility == onlineSessionInviteOnly {
			g.setInviteCopyFeedback(netMsgEN("net.msg.code_not_ready"))
		} else {
			g.setInviteCopyFeedback(netMsgEN("net.msg.open_no_code"))
		}
		return false
	}
	if err := writeClipboardText(code); err != nil {
		g.setInviteCopyFeedback(netMsgEN("net.msg.copy_failed", "reason", strings.ToUpper(err.Error())))
		networkDiagnostic("HOST invite code copy failed err=%v", err)
		return false
	}
	g.setInviteCopyFeedback(netMsgEN("net.msg.copied"))
	networkDiagnostic("HOST invite code copied to clipboard len=%d", len(code))
	return true
}

// ---------------------------------------------------------------------------
// Asynchronous join

type netJoinResult struct {
	session    *netplaySession
	visibility int
	scope      int
	err        error
}

type pendingNetJoin struct {
	target    string
	started   time.Time
	done      chan netJoinResult
	onSuccess func()
	cancel    context.CancelFunc
	// progress is a status line from the connecting goroutine (for example
	// "waiting for the host's tunnel"); empty while it just connects.
	progress atomic.Pointer[string]
}

// netJoinHooks lets a background join report progress and be cancelled. It is
// set only on the scratch Game an async join connects with.
type netJoinHooks struct {
	ctx      context.Context
	progress func(string)
}

// netJoinContext returns the join's cancel context and progress callback, or
// a background context and nil for synchronous callers.
func (g *Game) netJoinContext() (context.Context, func(string)) {
	if g == nil || g.netJoinHooks == nil {
		return context.Background(), nil
	}
	ctx := g.netJoinHooks.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return ctx, g.netJoinHooks.progress
}

// startNetClientFromInput dispatches a join field value to the right client
// path. It only touches g.netplay and the online session visibility/scope, so
// it can run on a scratch Game from a background goroutine.
func (g *Game) startNetClientFromInput(address string) error {
	address = strings.TrimSpace(address)
	upper := strings.ToUpper(address)
	switch {
	case strings.HasPrefix(upper, cloudflareInviteCodePrefix):
		return g.StartNetClientCloudflareInvite(address)
	case strings.HasPrefix(upper, shortOpenCodePrefix):
		return g.StartNetClientShortOpenCode(address)
	case strings.Contains(strings.ToLower(address), cloudflareTunnelHostSuffix):
		return g.StartNetClientServer(multiplayerServerInfo{
			Name: "CLOUDFLARE URL", Address: address, TunnelAddress: address, Transport: "cloudflare",
			Sources: "JOIN FIELD", Players: -1, MaxPlayers: maxOnlinePlayers, Protocol: netplayProtocolVersion,
		})
	default:
		return g.StartNetClient(address)
	}
}

// beginAsyncNetJoin runs connect on a background goroutine so the window keeps
// responding during dial + handshake (up to ~16 s). The result is installed on
// the game thread by updatePendingNetJoin.
func (g *Game) beginAsyncNetJoin(target string, connect func(scratch *Game) error, onSuccess func()) {
	if g == nil || connect == nil {
		return
	}
	_ = g.CloseNetplay()
	ctx, cancel := context.WithCancel(context.Background())
	job := &pendingNetJoin{
		target:    target,
		started:   time.Now(),
		done:      make(chan netJoinResult, 1),
		onSuccess: onSuccess,
		cancel:    cancel,
	}
	visibility, scope := g.onlineSessionVisibility, g.onlineSessionScope
	g.pendingNetJoin = job
	g.multiplayerFocus = false
	networkDiagnostic("JOIN async start target=%s", target)
	go func() {
		defer cancel()
		scratch := &Game{onlineSessionVisibility: visibility, onlineSessionScope: scope}
		scratch.netJoinHooks = &netJoinHooks{ctx: ctx, progress: func(text string) {
			job.progress.Store(&text)
		}}
		var err error
		func() {
			defer func() {
				if r := recover(); r != nil {
					err = fmt.Errorf("join crashed: %v", r)
				}
			}()
			err = connect(scratch)
		}()
		if err != nil && scratch.netplay != nil {
			_ = scratch.netplay.Close()
			scratch.netplay = nil
		}
		job.done <- netJoinResult{
			session:    scratch.netplay,
			visibility: scratch.onlineSessionVisibility,
			scope:      scratch.onlineSessionScope,
			err:        err,
		}
	}()
	g.refreshPendingNetJoinMessage()
}

func (g *Game) refreshPendingNetJoinMessage() {
	job := g.pendingNetJoin
	if job == nil {
		return
	}
	target := job.target
	if len(target) > 48 {
		target = target[:45] + "..."
	}
	seconds := int(time.Since(job.started).Seconds())
	if p := job.progress.Load(); p != nil && *p != "" {
		g.multiplayerMessage = netMsgEN("net.msg.join_progress", "progress", *p, "s", seconds)
		return
	}
	g.multiplayerMessage = netMsgEN("net.msg.connecting_to", "target", strings.ToUpper(target), "s", seconds)
}

// cancelPendingNetJoin abandons an in-flight join. The background goroutine
// cannot be interrupted mid-dial, so a drainer closes any session it produces.
func (g *Game) cancelPendingNetJoin() {
	job := g.pendingNetJoin
	if job == nil {
		return
	}
	g.pendingNetJoin = nil
	if job.cancel != nil {
		job.cancel()
	}
	go func() {
		if result := <-job.done; result.session != nil {
			_ = result.session.Close()
		}
	}()
	networkDiagnostic("JOIN async cancelled target=%s after=%v", job.target, time.Since(job.started).Round(time.Millisecond))
}

// updatePendingNetJoin returns true while a join is in progress; the caller
// then skips normal menu input for this frame.
func (g *Game) updatePendingNetJoin() bool {
	job := g.pendingNetJoin
	if job == nil {
		return false
	}
	select {
	case result := <-job.done:
		g.pendingNetJoin = nil
		if result.err != nil {
			g.reportNetError("net.msg.join_error", result.err)
			return true
		}
		if result.session == nil {
			g.reportNetError("net.msg.join_error", errors.New(netMsgEN("net.msg.no_session")))
			return true
		}
		g.netplay = result.session
		g.onlineSessionVisibility = result.visibility
		g.onlineSessionScope = result.scope
		networkDiagnostic("JOIN async ready target=%s player=%d after=%v", job.target, result.session.assignedPlayer(), time.Since(job.started).Round(time.Millisecond))
		if job.onSuccess != nil {
			job.onSuccess()
		}
		return true
	default:
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyEscape) {
		g.cancelPendingNetJoin()
		g.multiplayerMessage = netMsgEN("net.msg.connection_cancelled")
		return true
	}
	g.refreshPendingNetJoinMessage()
	return true
}

// reportNetError shows the complete error (rendered wrapped) and writes it to
// network.log. prefix is a net.msg.* id with a {reason} placeholder
// ("JOIN ERROR: {reason}") or a plain English prefix ("HOST ERROR").
func (g *Game) reportNetError(prefix string, err error) {
	if g == nil || err == nil {
		return
	}
	if strings.HasPrefix(prefix, "net.msg.") {
		g.multiplayerMessage = netMsgEN(prefix, "reason", err.Error())
	} else {
		g.multiplayerMessage = prefix + ": " + err.Error()
	}
	networkDiagnostic("%s", g.multiplayerMessage)
}
