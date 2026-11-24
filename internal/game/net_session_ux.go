package game

import (
	"errors"
	"io"
	"net"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/hajimehoshi/ebiten/v2"
)

// Player-facing text for netplay version checks, disconnect reasons and the
// ping overlay.

const netDisconnectNoticeDuration = 20 * time.Second

// ---------------------------------------------------------------------------
// Status / error messages (localization)
//
// Network status lines (g.multiplayerMessage, the invite copy feedback, join
// errors, reject reasons sent by the host) are stored in ENGLISH: they are
// classified by English keywords (onlineMessageKind), written to network.log
// and some travel over the network. netMsgEN builds them from the English
// table (net.msg.* in i18n/en.online.json); trNetMessage translates a finished
// message at display time, including messages whose English text is built
// by other files (netplay_*.go): exact text first, then every net.msg.*
// template with {placeholders}, matched as a pattern. Unknown text (raw
// technical errors) stays as it is.

// netMsgEN returns the English text of id with its placeholders filled.
func netMsgEN(id string, args ...any) string {
	if t := i18nLoad("en"); t != nil {
		if m, ok := t[id]; ok {
			return i18nFill(m.text, args)
		}
	}
	return i18nFill(id, args)
}

// netMsgError is an error with an English net.msg text that wraps a cause.
type netMsgError struct {
	msg string
	err error
}

func (e *netMsgError) Error() string { return e.msg }
func (e *netMsgError) Unwrap() error { return e.err }

// netMsgErrorf wraps cause in the English text of id; the cause's text fills
// the {reason} placeholder.
func netMsgErrorf(cause error, id string, args ...any) error {
	reason := ""
	if cause != nil {
		reason = cause.Error()
	}
	return &netMsgError{msg: netMsgEN(id, append(args, "reason", reason)...), err: cause}
}

type netMessageTemplate struct {
	id      string
	re      *regexp.Regexp
	names   []string
	literal int
}

var (
	netMessageTemplatesOnce sync.Once
	netMessageTemplates     []netMessageTemplate
	// netMessageUpper maps the upper-case English text of every fixed
	// net.msg.* entry to its id: some reasons are shown upper-cased
	// ("PASTE FAILED: CLIPBOARD DOES NOT CONTAIN TEXT").
	netMessageUpper map[string]string
)

// netMessageNestedPlaceholders are placeholders that hold another message
// (translated recursively); names, addresses and numbers are kept.
var netMessageNestedPlaceholders = map[string]bool{"reason": true, "status": true, "progress": true, "what": true, "host": true, "you": true}

var netMessagePlaceholderRe = regexp.MustCompile(`\{([a-z_]+)\}`)

func loadNetMessageTemplates() []netMessageTemplate {
	netMessageTemplatesOnce.Do(func() {
		en := i18nLoad("en")
		netMessageUpper = map[string]string{}
		for id, m := range en {
			if strings.HasPrefix(id, "net.msg.") && m.plural == nil && m.text != "" && !strings.Contains(m.text, "{") {
				if prev, dup := netMessageUpper[strings.ToUpper(m.text)]; !dup || id < prev {
					netMessageUpper[strings.ToUpper(m.text)] = id
				}
			}
		}
		for id, m := range en {
			if !strings.HasPrefix(id, "net.msg.") || m.plural != nil || !strings.Contains(m.text, "{") {
				continue
			}
			var pattern strings.Builder
			var names []string
			literal := 0
			last := 0
			for _, loc := range netMessagePlaceholderRe.FindAllStringSubmatchIndex(m.text, -1) {
				lit := m.text[last:loc[0]]
				literal += len(lit)
				pattern.WriteString(regexp.QuoteMeta(lit))
				pattern.WriteString(`(.+?)`)
				names = append(names, m.text[loc[2]:loc[3]])
				last = loc[1]
			}
			lit := m.text[last:]
			literal += len(lit)
			pattern.WriteString(regexp.QuoteMeta(lit))
			re, err := regexp.Compile(`^(?s:` + pattern.String() + `)$`)
			if err != nil || len(names) == 0 {
				continue
			}
			netMessageTemplates = append(netMessageTemplates, netMessageTemplate{id: id, re: re, names: names, literal: literal})
		}
		// Most specific (longest fixed text) first.
		sort.Slice(netMessageTemplates, func(i, j int) bool {
			a, b := netMessageTemplates[i], netMessageTemplates[j]
			if a.literal != b.literal {
				return a.literal > b.literal
			}
			return a.id < b.id
		})
	})
	return netMessageTemplates
}

// trNetMessage translates a finished English network status / error message
// into the active language (unknown parts stay English).
func trNetMessage(msg string) string {
	if strings.TrimSpace(msg) == "" || currentLanguage() == "en" {
		return msg
	}
	return translateNetMessage(msg, 0)
}

func translateNetMessage(msg string, depth int) string {
	if depth > 6 || msg == "" {
		return msg
	}
	if t := trEnglish(msg); t != msg {
		return t
	}
	// "NOTICE | STATUS" (setMultiplayerBrowserStatus).
	if i := strings.Index(msg, " | "); i > 0 {
		return translateNetMessage(msg[:i], depth+1) + " | " + translateNetMessage(msg[i+3:], depth+1)
	}
	for _, t := range loadNetMessageTemplates() {
		match := t.re.FindStringSubmatch(msg)
		if match == nil {
			continue
		}
		args := make([]any, 0, 2*len(t.names))
		for i, name := range t.names {
			v := match[i+1]
			if netMessageNestedPlaceholders[name] {
				v = translateNetMessage(v, depth+1)
			}
			args = append(args, name, v)
		}
		return trf(t.id, args...)
	}
	if id, ok := netMessageUpper[msg]; ok {
		return strings.ToUpper(tr(id))
	}
	return msg
}

func netVersionMismatchMessage(hostVersion, clientVersion string) string {
	return netMsgEN("net.msg.version_mismatch", "host", hostVersion, "you", clientVersion)
}

func netRemoteVersionLabel(protocol int, gameVersion string) string {
	gameVersion = sanitizeNetReason(gameVersion)
	if gameVersion != "" {
		return gameVersion
	}
	if protocol > 0 && protocol < netplayProtocolVersion {
		return netMsgEN("net.msg.version_older", "n", protocol)
	}
	return netMsgEN("net.msg.version_unknown", "n", protocol)
}

// sanitizeNetReason bounds text received from the other side before it is
// shown or logged.
func sanitizeNetReason(reason string) string {
	reason = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(reason))
	if len([]rune(reason)) > 160 {
		reason = string([]rune(reason)[:160]) + "..."
	}
	return reason
}

// friendlyNetError turns a session error into a short reason for the player.
func friendlyNetError(err error) string {
	switch {
	case err == nil:
		return netMsgEN("net.msg.connection_closed")
	case errors.Is(err, errNetPeerTimeout):
		return netMsgEN("net.msg.peer_timeout")
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return netMsgEN("net.msg.host_closed")
	case errors.Is(err, net.ErrClosed):
		return netMsgEN("net.msg.connection_closed")
	}
	return err.Error()
}

// setNetDisconnectNotice shows why the session ended. The server browser
// refresh that follows a disconnect keeps it visible instead of overwriting
// it with "SEARCHING NETWORK...".
func (g *Game) setNetDisconnectNotice(text string) {
	g.netDisconnectNotice = text
	g.netDisconnectNoticeUntil = time.Now().Add(netDisconnectNoticeDuration)
	g.multiplayerMessage = text
}

func (g *Game) setMultiplayerBrowserStatus(text string) {
	if g.netDisconnectNotice != "" && time.Now().Before(g.netDisconnectNoticeUntil) {
		g.multiplayerMessage = g.netDisconnectNotice + " | " + text
		return
	}
	g.netDisconnectNotice = ""
	g.multiplayerMessage = text
}

// netPingLabel is the short ping text for the online overlay ("" offline).
func (g *Game) netPingLabel() string {
	if g == nil || g.netplay == nil {
		return ""
	}
	s := g.netplay
	switch s.mode {
	case netplayClient:
		if !s.connected() {
			return ""
		}
		if rtt, ok := s.hostRTTMillis(); ok {
			return trf("net.ping.ms", "ms", rtt)
		}
		return tr("net.ping.measuring")
	case netplayHost:
		var parts []string
		for _, id := range s.connectedPlayerIDs() {
			if rtt, ok := s.peerRTTMillis(id); ok {
				parts = append(parts, trf("net.ping.peer", "id", id, "ms", rtt))
			} else {
				parts = append(parts, trf("net.ping.peer_measuring", "id", id))
			}
		}
		if len(parts) == 0 {
			return ""
		}
		return trf("net.ping.list", "list", strings.Join(parts, "  "))
	}
	return ""
}

// drawNetPingOverlay draws the ping chip in the top-right corner during
// online sessions (lobby, setup and gameplay).
func (g *Game) drawNetPingOverlay(screen *ebiten.Image) {
	label := g.netPingLabel()
	if label == "" || screen == nil {
		return
	}
	w := uiMeasure(true, uiSizeHint, label) + 26
	r := Rect{X: float64(screen.Bounds().Dx()) - w - 6, Y: 4, W: w, H: 20}
	uiFillRound(screen, r, 4, uiWithAlpha(uiInk900, 0.85))
	uiFillRound(screen, Rect{X: r.X + 7, Y: r.Y + 6, W: 8, H: 8}, 4, uiNetBlue)
	uiTextIn(screen, label, true, uiSizeHint, uiTextLight, Rect{X: r.X + 20, Y: r.Y, W: r.W - 22, H: r.H}, uiAlignLeft, 0)
}

// drawNetClientWaitingScreen is the guest's fallback view before the first
// snapshot of a match (or on a screen guests have no menu for).
func (g *Game) drawNetClientWaitingScreen(screen *ebiten.Image) {
	ctx := (&uiState{}).begin(uiPassDraw, screen, uiInput{X: -1, Y: -1})
	ctx.Page(1)
	title := tr("net.wait.title")
	ctx.Header(title, trf("net.wait.breadcrumb", "status", strings.ToUpper(trNetMessage(g.NetplayStatus()))))
	ctx.Badge(Rect{X: uiMargin + uiMeasure(true, uiSizeTitle, title) + 14, Y: 31, W: 44, H: 22}, tr("net.wait.badge"), uiNetBlue)
	ctx.Panel(Rect{X: 250, Y: 230, W: 400, H: 110}, "")
	ctx.Label(tr("net.wait.heading"), true, uiSizeSection, uiTextLight, ScreenWidth/2, 270, uiAlignCenter)
	ctx.Label(tr("net.wait.body"), false, uiSizeBody, uiTextMuted, ScreenWidth/2, 304, uiAlignCenter)
}
