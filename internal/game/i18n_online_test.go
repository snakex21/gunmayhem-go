package game

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Every id built at run time by the online screens (key + ".info", ...) and
// every literal id passed to netMsgEN / netMsgErrorf exists in English.
func TestI18nOnlineIDsExistInEnglish(t *testing.T) {
	en := i18nLoad("en")
	if en == nil {
		t.Fatal("no English table")
	}
	var ids []string
	for _, key := range []string{"ob.list.searching", "ob.list.no_lan", "ob.list.no_open", "ob.preview.unavailable", "ob.preview.unverified"} {
		ids = append(ids, key, key+".info")
	}
	for _, key := range []string{"oh.reach.lan", "oh.reach.internet", "oh.access.open", "oh.access.invite"} {
		ids = append(ids, key, key+".sub", key+".info")
	}
	for _, key := range []string{"net.msg.tunnel.starting_cloudflared", "net.msg.tunnel.waiting_edge"} {
		ids = append(ids, key, key+"_retry")
	}
	for _, id := range ids {
		if _, ok := en[id]; !ok {
			t.Errorf("generated id %q has no English text", id)
		}
	}

	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	used := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			fn, ok := call.Fun.(*ast.Ident)
			if !ok {
				return true
			}
			arg := -1
			switch fn.Name {
			case "netMsgEN":
				arg = 0
			case "netMsgErrorf":
				arg = 1
			case "reportNetError":
				arg = 0
			}
			if arg < 0 || len(call.Args) <= arg {
				return true
			}
			lit, ok := call.Args[arg].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			id, err := strconv.Unquote(lit.Value)
			if err != nil || (fn.Name == "reportNetError" && !strings.HasPrefix(id, "net.msg.")) {
				return true
			}
			used++
			if _, ok := en[id]; !ok {
				t.Errorf("%s: %s(%q) has no English text", fset.Position(lit.Pos()), fn.Name, id)
			}
			return true
		})
	}
	if used == 0 {
		t.Fatal("no netMsgEN calls found")
	}
}

// netMsgEN keeps the English text the game showed before (stored status
// lines are compared and classified in English).
func TestI18nOnlineEnglishMessages(t *testing.T) {
	cases := map[string]string{
		netMsgEN("net.msg.connecting_to", "target", "GM-ABC234", "s", 3):     "CONNECTING TO GM-ABC234... 3s (ESC TO CANCEL)",
		netMsgEN("net.msg.join_error", "reason", "boom"):                     "JOIN ERROR: boom",
		netVersionMismatchMessage("v1", netRemoteVersionLabel(5, "")):        "version mismatch: Host has version v1, you have an older version (network protocol 5). Both players need the same game version.",
		onlineInternetListUnavailableText():                                  "PUBLIC INTERNET LIST UNAVAILABLE - YOUR NETWORK OR VPN MAY BLOCK P2P (UDP). LAN GAMES AND INVITE CODES STILL WORK.",
		(*cloudflareQuickTunnel)(nil).StartupStatusText():                    "STARTING TUNNEL...",
		netMsgEN("net.msg.tunnel.waiting_edge_retry", "n", 2, "max", 3):      "WAITING FOR CLOUDFLARE EDGE (RETRY 2/3)...",
		netMsgErrorf(errors.New("x"), "net.msg.err.cf_connect").Error():      "connect through Cloudflare: x",
		trn("ob.status.found", 1):                                            "1 SESSION FOUND",
		trn("ob.status.found", 4):                                            "4 SESSIONS FOUND",
		trf("ob.row.info", "name", "Box", "source", "LAN", "players", "1/4"): "Box - LAN, players 1/4.",
	}
	for got, want := range cases {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	cause := errors.New("inner")
	if err := netMsgErrorf(cause, "net.msg.err.code_not_in_dht"); !errors.Is(err, cause) {
		t.Fatal("netMsgErrorf does not wrap its cause")
	}
	if got := trNetMessage("JOIN ERROR: boom"); got != "JOIN ERROR: boom" {
		t.Fatalf("English trNetMessage changed the text: %q", got)
	}
}

// trNetMessage translates finished English messages (from any file) at
// display time: exact text, templates with nested reasons, "A | B" pairs and
// upper-cased reasons; unknown text stays.
func TestI18nOnlineTranslateNetMessage(t *testing.T) {
	const lang = "pl"
	fake := i18nTable{
		"net.msg.join_error":            {text: "BLAD DOLACZANIA: {reason}"},
		"net.msg.err.host_rejected":     {text: "host odrzucil: {reason}"},
		"net.msg.err.wrong_invite":      {text: "zly kod"},
		"net.msg.host_disconnected":     {text: "HOST ROZLACZONY: {reason}"},
		"net.msg.host_closed":           {text: "host zamknal polaczenie"},
		"net.msg.searching_network":     {text: "SZUKANIE..."},
		"net.msg.paste_failed":          {text: "WKLEJANIE NIEUDANE: {reason}"},
		"net.msg.err.clipboard_no_text": {text: "schowek nie zawiera tekstu"},
		"net.msg.connecting_to":         {text: "LACZENIE Z {target}... {s}s (ESC ANULUJE)"},
		"net.msg.join_progress":         {text: "{progress}... {s}s (ESC ANULUJE)"},
		"net.msg.tunnel_wait":           {text: "CZEKAM NA TUNEL: {what} (PROBA {n}/{max} S)"},
		"net.msg.tunnel_wait.dns":       {text: "BRAK W DNS"},
	}
	i18nTablesMu.Lock()
	old, had := i18nTables[lang]
	i18nTables[lang] = fake
	i18nTablesMu.Unlock()
	defer func() {
		i18nTablesMu.Lock()
		if had {
			i18nTables[lang] = old
		} else {
			delete(i18nTables, lang)
		}
		i18nTablesMu.Unlock()
		setLanguage("en")
	}()
	if setLanguage(lang) != lang {
		t.Skip("language pl not available")
	}
	cases := map[string]string{
		"JOIN ERROR: host rejected the connection: wrong or expired invite code":                                 "BLAD DOLACZANIA: host odrzucil: zly kod",
		"HOST DISCONNECTED: the host closed the connection | SEARCHING NETWORK...":                               "HOST ROZLACZONY: host zamknal polaczenie | SZUKANIE...",
		"PASTE FAILED: CLIPBOARD DOES NOT CONTAIN TEXT":                                                          "WKLEJANIE NIEUDANE: SCHOWEK NIE ZAWIERA TEKSTU",
		"CONNECTING TO GM-ABC234... 7s (ESC TO CANCEL)":                                                          "LACZENIE Z GM-ABC234... 7s (ESC ANULUJE)",
		"WAITING FOR THE HOST'S TUNNEL: TUNNEL ADDRESS NOT IN DNS YET (TRY 2, UP TO 45 S)... 9s (ESC TO CANCEL)": "CZEKAM NA TUNEL: BRAK W DNS (PROBA 2/45 S)... 9s (ESC ANULUJE)",
		"JOIN ERROR: dial tcp: something technical":                                                              "BLAD DOLACZANIA: dial tcp: something technical",
		"some unknown text": "some unknown text",
	}
	for in, want := range cases {
		if got := trNetMessage(in); got != want {
			t.Errorf("trNetMessage(%q) = %q, want %q", in, got, want)
		}
	}
}
