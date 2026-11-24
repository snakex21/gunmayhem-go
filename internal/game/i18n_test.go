package game

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// i18nRawFiles returns language code -> id -> raw JSON value. English parts
// (en.<part>.json) are merged into "en".
func i18nRawFiles(t *testing.T) map[string]map[string]json.RawMessage {
	t.Helper()
	files, err := fs.Glob(i18nFS, "i18n/*.json")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]json.RawMessage{}
	for _, f := range files {
		base := strings.TrimSuffix(filepath.Base(f), ".json")
		code := base
		if strings.HasPrefix(base, "en.") {
			code = "en"
		}
		data, err := i18nFS.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(data, &raw); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if out[code] == nil {
			out[code] = map[string]json.RawMessage{}
		}
		for k, v := range raw {
			if _, dup := out[code][k]; dup {
				t.Fatalf("%s: duplicate id %q", f, k)
			}
			out[code][k] = v
		}
	}
	if out["en"] == nil {
		t.Fatal("i18n/en.json missing")
	}
	return out
}

// i18nForms decodes a raw value into plural category -> text ("" for a plain
// string).
func i18nForms(raw json.RawMessage) (map[string]string, bool) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return map[string]string{"": s}, true
	}
	var forms map[string]string
	if json.Unmarshal(raw, &forms) == nil {
		return forms, true
	}
	return nil, false
}

func TestI18nLanguageFilesMatchEnglish(t *testing.T) {
	all := i18nRawFiles(t)
	en := all["en"]
	for id, raw := range en {
		forms, ok := i18nForms(raw)
		if !ok {
			t.Fatalf("en: %q is neither a string nor a plural object", id)
		}
		if _, plural := forms[""]; !plural && forms["other"] == "" {
			t.Fatalf("en: plural %q has no \"other\" form", id)
		}
		if id == "" || strings.ContainsAny(id, " \t\n") {
			t.Fatalf("en: bad id %q", id)
		}
	}
	for code, table := range all {
		if code == "en" {
			continue
		}
		if normalizeLanguageCode(code) != code {
			t.Errorf("i18n/%s.json is not a shipped language code (i18n_langs.go)", code)
			continue
		}
		for id, raw := range table {
			enRaw, ok := en[id]
			if !ok {
				t.Errorf("%s: unknown id %q (not in en.json)", code, id)
				continue
			}
			enForms, _ := i18nForms(enRaw)
			forms, ok := i18nForms(raw)
			if !ok {
				t.Errorf("%s: %q is neither a string nor a plural object", code, id)
				continue
			}
			_, enPlain := enForms[""]
			_, plain := forms[""]
			if enPlain != plain {
				t.Errorf("%s: %q plural/plain shape differs from English", code, id)
				continue
			}
			want := i18nPlaceholders(enForms["other"])
			if enPlain {
				want = i18nPlaceholders(enForms[""])
			} else {
				for _, c := range pluralForms(code) {
					if forms[c] == "" {
						t.Errorf("%s: plural %q lacks the %q form", code, id, c)
					}
				}
			}
			if !enPlain {
				want = uniqueSorted(append(want, "n"))
			}
			for cat, s := range forms {
				got := i18nPlaceholders(s)
				if !enPlain {
					// A singular form may spell the number out ("one life").
					got = uniqueSorted(append(got, "n"))
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("%s: %q [%s] placeholders %v, English has %v", code, id, cat, got, want)
				}
			}
		}
	}
}

func uniqueSorted(in []string) []string {
	m := map[string]bool{}
	for _, s := range in {
		m[s] = true
	}
	out := make([]string, 0, len(m))
	for s := range m {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// Every literal ID passed to tr/trf/trn in the game code exists in English.
func TestI18nCodeIDsExistInEnglish(t *testing.T) {
	en := i18nRawFiles(t)["en"]
	fset := token.NewFileSet()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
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
			if !ok || len(call.Args) == 0 {
				return true
			}
			fn, ok := call.Fun.(*ast.Ident)
			if !ok || (fn.Name != "tr" && fn.Name != "trf" && fn.Name != "trn") {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			id, err := strconv.Unquote(lit.Value)
			if err != nil {
				return true
			}
			used++
			if _, ok := en[id]; !ok {
				t.Errorf("%s: %s(%q) has no English text in i18n/en.json", fset.Position(lit.Pos()), fn.Name, id)
			}
			return true
		})
	}
	if used == 0 {
		t.Fatal("no tr() calls found")
	}
}

// Every character of every translation has a glyph in the font chain (no
// missing-glyph boxes).
func TestI18nTranslationsHaveGlyphs(t *testing.T) {
	missing := map[string]map[rune]bool{}
	for code, table := range i18nRawFiles(t) {
		for _, raw := range table {
			forms, _ := i18nForms(raw)
			for _, s := range forms {
				for _, r := range s {
					if r == '\n' || r == ' ' || r == '​' || r == ' ' {
						continue
					}
					if !i18nHasGlyph(r) {
						if missing[code] == nil {
							missing[code] = map[rune]bool{}
						}
						missing[code][r] = true
					}
				}
			}
		}
	}
	for code, rs := range missing {
		var list []string
		for r := range rs {
			list = append(list, strconv.QuoteRune(r))
		}
		sort.Strings(list)
		t.Errorf("%s: no glyph for %s (run go run ./scripts/i18nfonts)", code, strings.Join(list, " "))
	}
	for _, l := range i18nLanguages {
		for _, r := range l.Native {
			if r != ' ' && !i18nHasGlyph(r) {
				t.Errorf("language name %q: no glyph for %q", l.Native, r)
			}
		}
	}
}

func TestI18nPluralRules(t *testing.T) {
	cases := []struct {
		lang string
		n    int
		want string
	}{
		{"en", 1, "one"}, {"en", 0, "other"}, {"en", 2, "other"},
		{"pl", 1, "one"}, {"pl", 2, "few"}, {"pl", 5, "many"}, {"pl", 12, "many"}, {"pl", 22, "few"}, {"pl", 0, "many"},
		{"ru", 1, "one"}, {"ru", 21, "one"}, {"ru", 11, "many"}, {"ru", 3, "few"}, {"ru", 14, "many"}, {"uk", 24, "few"},
		{"cs", 1, "one"}, {"cs", 3, "few"}, {"cs", 5, "other"}, {"sk", 4, "few"},
		{"fr", 0, "one"}, {"fr", 1, "one"}, {"fr", 2, "other"}, {"pt-BR", 0, "one"}, {"pt-PT", 0, "other"},
		{"ro", 1, "one"}, {"ro", 5, "few"}, {"ro", 20, "other"}, {"ro", 101, "few"},
		{"ar", 0, "zero"}, {"ar", 2, "two"}, {"ar", 5, "few"}, {"ar", 11, "many"}, {"ar", 100, "other"},
		{"ja", 1, "other"}, {"zh-Hans", 3, "other"}, {"tr", 1, "one"}, {"tr", 3, "other"},
	}
	for _, c := range cases {
		if got := pluralCategory(c.lang, c.n); got != c.want {
			t.Errorf("pluralCategory(%s, %d) = %s, want %s", c.lang, c.n, got, c.want)
		}
	}
}

func TestI18nLookupFallbackAndPlaceholders(t *testing.T) {
	defer setLanguage("en")
	setLanguage("en")
	if got := tr("common.back"); got != "BACK" {
		t.Fatalf("tr(common.back) = %q", got)
	}
	if got := tr("no.such.id"); got != "no.such.id" {
		t.Fatalf("missing id = %q, want the id", got)
	}
	if got := trf("common.player_n", "n", 3); got != "PLAYER 3" {
		t.Fatalf("trf = %q", got)
	}
	// A language without the id falls back to English.
	setLanguage("xx-unknown")
	if currentLanguage() != "en" {
		t.Fatalf("unknown code -> %q, want en", currentLanguage())
	}
	if got := i18nFill("{a} and {b}", []any{"a", 1, "b", "x"}); got != "1 and x" {
		t.Fatalf("fill = %q", got)
	}
}

func TestI18nNormalizeLanguageCode(t *testing.T) {
	cases := map[string]string{
		"pl-PL": "pl", "de-AT": "de", "zh-TW": "zh-Hant", "zh-HK": "zh-Hant", "zh-CN": "zh-Hans", "zh-Hans-SG": "zh-Hans",
		"es-ES": "es", "es-MX": "es-419", "pt-PT": "pt-PT", "pt-BR": "pt-BR", "pt": "pt-BR", "nb-NO": "no", "nn": "no",
		"ar-SA": "ar", "en-GB": "en", "": "en", "xx": "en", "ja-JP": "ja", "pt_BR": "pt-BR", "ZH-hant": "zh-Hant",
	}
	for in, want := range cases {
		if got := normalizeLanguageCode(in); got != want {
			t.Errorf("normalizeLanguageCode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestI18nBidiRunsReverseRTLParagraph(t *testing.T) {
	runs := i18nBidiRuns("لاعب 2 جاهز")
	if len(runs) != 3 || !runs[0].rtl || runs[1].rtl || !runs[2].rtl || runs[1].text != "2" {
		t.Fatalf("runs = %+v", runs)
	}
	if runs := i18nBidiRuns("GUN MAYHEM"); len(runs) != 1 || runs[0].rtl {
		t.Fatalf("latin runs = %+v", runs)
	}
	if runs := i18nBidiRuns("ابدأ GUN MAYHEM الآن"); len(runs) != 3 || runs[1].text != "GUN MAYHEM" {
		t.Fatalf("mixed runs = %+v", runs)
	}
}

func TestI18nWrapBreaksCJKAndThai(t *testing.T) {
	measure := func(s string) float64 { return float64(len([]rune(s))) }
	lines := wrapTextToWidth("日本語のテキストを折り返す", 5, measure)
	if len(lines) < 3 {
		t.Fatalf("CJK not wrapped: %q", lines)
	}
	for _, l := range lines {
		if measure(l) > 5 {
			t.Fatalf("CJK line too long: %q", lines)
		}
	}
	lines = wrapTextToWidth("ภาษา​ไทย​ยาว", 5, measure)
	if len(lines) != 3 || lines[0] != "ภาษา" {
		t.Fatalf("Thai ZWSP wrap = %q", lines)
	}
	if got := wrapTextToWidth("alpha beta gamma", 10, measure); !reflect.DeepEqual(got, []string{"alpha beta", "gamma"}) {
		t.Fatalf("latin wrap = %q", got)
	}
}

// Rendering every kit screen in every language must not shorten more labels
// with "..." than English does (translations that overflow their widget even
// after the kit's auto-shrink).
func TestI18nScreensDoNotOverflow(t *testing.T) {
	if testing.Short() {
		t.Skip("renders every screen in every language")
	}
	defer setLanguage("en")
	defer func() { uiOverflowHook = nil }()
	var langs []string
	for code := range i18nRawFiles(t) {
		langs = append(langs, code)
	}
	sort.Strings(langs)
	img := newTestImage()
	render := func(c kitScreenCase, lang string) []string {
		setLanguage(lang)
		var hits []string
		uiOverflowHook = func(s string, size, width float64) {
			hits = append(hits, s)
		}
		g, k := c.setup(t)
		k.t = t
		k.idle()
		img.Clear()
		if g.screen == screenGameplay {
			g.drawGameplayInteractions(img)
		} else {
			g.drawMenu(img)
		}
		_ = g.CloseNetplay()
		uiOverflowHook = nil
		return hits
	}
	for _, c := range allKitScreenCases() {
		base := len(render(c, "en"))
		for _, lang := range langs {
			if lang == "en" {
				continue
			}
			if hits := render(c, lang); len(hits) > base {
				t.Errorf("%s [%s]: %d labels cut with \"...\" (English: %d): %q", c.name, lang, len(hits), base, hits)
			}
		}
	}
}

// isOtherScriptLetter reports letters of the non-Latin scripts we ship.
func isOtherScriptLetter(r rune) bool {
	switch {
	case r >= 0x0370 && r <= 0x03FF, r >= 0x1F00 && r <= 0x1FFF: // Greek
		return true
	case r >= 0x0400 && r <= 0x052F: // Cyrillic
		return true
	case r >= 0x0E00 && r <= 0x0E7F: // Thai
		return true
	case isArabicRune(r):
		return true
	case r >= 0x3040 && r <= 0x30FF, r >= 0x3400 && r <= 0x9FFF, r >= 0xF900 && r <= 0xFAFF: // kana, Han
		return true
	case r >= 0xAC00 && r <= 0xD7AF, r >= 0x1100 && r <= 0x11FF, r >= 0x3130 && r <= 0x318F: // Hangul
		return true
	}
	return false
}

func isASCIILetter(r rune) bool { return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') }

// i18nMixedScriptWords finds words that glue Latin letters to another
// script: any Latin letter inside a Cyrillic/Greek word (look-alike typos),
// and lowercase Latin or a lone capital touching CJK/Hangul/Thai/Arabic
// ("吹き飛baし"). Upper-case acronyms next to CJK ("ESCキー") are allowed.
func i18nMixedScriptWords(s string) []string {
	// Drop placeholders first.
	for {
		i := strings.IndexByte(s, '{')
		j := strings.IndexByte(s, '}')
		if i < 0 || j < i {
			break
		}
		s = s[:i] + " " + s[j+1:]
	}
	var bad []string
	word := []rune{}
	flush := func() {
		if len(word) == 0 {
			return
		}
		w := word
		word = []rune{}
		hasLatin, hasOther, cyrGreek := false, false, false
		for _, r := range w {
			if isASCIILetter(r) {
				hasLatin = true
			} else if isOtherScriptLetter(r) {
				hasOther = true
				if (r >= 0x0370 && r <= 0x052F) || (r >= 0x1F00 && r <= 0x1FFF) {
					cyrGreek = true
				}
			}
		}
		if !hasLatin || !hasOther {
			return
		}
		if cyrGreek {
			bad = append(bad, string(w))
			return
		}
		// CJK/Thai/Arabic: inspect each Latin run touching other-script letters.
		for i := 0; i < len(w); {
			if !isASCIILetter(w[i]) {
				i++
				continue
			}
			j := i
			lower := false
			for j < len(w) && (isASCIILetter(w[j]) || (w[j] >= '0' && w[j] <= '9')) {
				lower = lower || (w[j] >= 'a' && w[j] <= 'z')
				j++
			}
			touches := (i > 0 && isOtherScriptLetter(w[i-1])) || (j < len(w) && isOtherScriptLetter(w[j]))
			if touches && (lower || j-i == 1) {
				bad = append(bad, string(w))
				return
			}
			i = j
		}
	}
	for _, r := range s {
		if isASCIILetter(r) || isOtherScriptLetter(r) || (r >= '0' && r <= '9') || r == '\'' {
			word = append(word, r)
			continue
		}
		// Combining marks (Thai vowels/tones, Arabic harakat) stay in the word.
		if (r >= 0x0E30 && r <= 0x0E4E) || (r >= 0x064B && r <= 0x065F) {
			word = append(word, r)
			continue
		}
		flush()
	}
	flush()
	return bad
}

func TestI18nNoMixedScriptWords(t *testing.T) {
	for code, table := range i18nRawFiles(t) {
		if code == "en" {
			continue
		}
		for id, raw := range table {
			forms, _ := i18nForms(raw)
			for _, s := range forms {
				if bad := i18nMixedScriptWords(s); len(bad) > 0 {
					t.Errorf("%s: %q mixes Latin letters into %q", code, id, bad)
				}
			}
		}
	}
	if bad := i18nMixedScriptWords("吹き飛baし"); len(bad) != 1 {
		t.Fatalf("self-check: %q", bad)
	}
	if bad := i18nMixedScriptWords("ESCキーで戻る {n}P ИГРOK"); len(bad) != 1 || bad[0] != "ИГРOK" {
		t.Fatalf("self-check: %q", bad)
	}
}

var (
	// Tags and model designations: a capital letter run containing a digit
	// (F-1, RGD-5, KS-23, M1911A1, MG42, X2, F11) or a letter before a
	// placeholder (P{n}, R{n}, H{humans}).
	i18nKeepTokenRE = regexp.MustCompile(`\b[A-Z][A-Z]*-?[0-9][A-Z0-9-]*\b|\b[A-Z]\{[a-z]+\}`)
	// Fixed keyboard keys printed on the key cap.
	i18nKeyTokenRE = regexp.MustCompile(`\bESC\b|\bTAB\b|\bPAGE UP\b|\bPAGE DOWN\b|\bENTER\b`)
)

// Tags, model designations and fixed key names are kept verbatim in every
// language (docs/localization.md, translator notes).
func TestI18nKeepsTagsAndKeyNames(t *testing.T) {
	all := i18nRawFiles(t)
	en := all["en"]
	for code, table := range all {
		if code == "en" {
			continue
		}
		for id, raw := range table {
			enForms, _ := i18nForms(en[id])
			forms, _ := i18nForms(raw)
			enText := enForms["other"]
			if v, ok := enForms[""]; ok {
				enText = v
			}
			for _, s := range forms {
				for _, tok := range i18nKeepTokenRE.FindAllString(enText, -1) {
					if !strings.Contains(s, tok) {
						t.Errorf("%s: %q drops the tag %q", code, id, tok)
					}
				}
				for _, tok := range i18nKeyTokenRE.FindAllString(enText, -1) {
					if tok == "ENTER" && strings.Contains(enText, "ENTER A ") {
						continue // the verb, not the key
					}
					if tok == "TAB" && id == "kit.tab" {
						continue // "<name> TAB" is a UI tab, not the key
					}
					if !strings.Contains(s, tok) {
						t.Errorf("%s: %q translates the key name %q", code, id, tok)
					}
				}
			}
		}
	}
}

// Every language in the selector ships a translation file.
func TestI18nEveryLanguageHasAFile(t *testing.T) {
	all := i18nRawFiles(t)
	for _, l := range i18nLanguages {
		if len(all[l.Code]) == 0 {
			t.Errorf("%s (%s): no i18n/%s.json", l.English, l.Native, l.Code)
		}
	}
}

// The runtime loader accepts every language file (a parse error would
// silently fall back to English).
func TestI18nRuntimeLoadsEveryLanguage(t *testing.T) {
	for _, l := range i18nLanguages {
		tbl := i18nLoad(l.Code)
		if tbl == nil {
			t.Errorf("%s: runtime load failed: %v", l.Code, i18nLoadErr[l.Code])
		}
	}
	defer setLanguage("en")
	setLanguage("pl")
	if got := trn("zhud.zombies_left", 5); !strings.Contains(got, "5") || got == "5 ZOMBIES LEFT" {
		t.Fatalf("pl plural = %q", got)
	}
}
