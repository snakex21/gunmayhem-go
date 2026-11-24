package game

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// Localization (docs/localization.md).
//
// User-facing strings are looked up by ID: tr("main.custom_game"). Every
// language is one JSON file under i18n/ (<code>.json) mapping IDs to text. A
// value is either a string or, for counted text, an object of CLDR plural
// forms ("one", "few", "many", "other"; plus "zero"/"two" where a language
// uses them). Placeholders are written {name} and filled by trf/trn.
//
// Lookup order: current language -> English -> the ID itself. English
// (i18n/en.json) is the source of truth: tests require every ID used by the
// code to exist there and every other file to use only English IDs with the
// same placeholders.

//go:embed i18n/*.json
var i18nFS embed.FS

// i18nMessage is one translated entry: plain text, or plural forms.
type i18nMessage struct {
	text   string
	plural map[string]string
}

func (m *i18nMessage) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		m.text = s
		return nil
	}
	var forms map[string]string
	if err := json.Unmarshal(b, &forms); err != nil {
		return fmt.Errorf("i18n value must be a string or plural object: %w", err)
	}
	// Languages give only the CLDR categories they use (Polish and Russian
	// have one/few/many and no "other"); the plain text is the most general
	// form present.
	for _, c := range []string{"other", "many", "few", "one"} {
		if forms[c] != "" {
			m.text = forms[c]
			break
		}
	}
	if m.text == "" {
		return fmt.Errorf("i18n plural object has no forms")
	}
	m.plural = forms
	return nil
}

type i18nTable map[string]i18nMessage

var (
	i18nTablesMu sync.Mutex
	i18nTables   = map[string]i18nTable{}
	i18nLoadErr  = map[string]error{}
	// i18nCurrent is the active language code ("en", "pl", "zh-Hans", ...).
	i18nCurrent atomic.Pointer[string]
)

func init() {
	en := "en"
	i18nCurrent.Store(&en)
}

// i18nLoad returns the parsed table of a language (nil when it has no file).
func i18nLoad(code string) i18nTable {
	i18nTablesMu.Lock()
	defer i18nTablesMu.Unlock()
	if t, ok := i18nTables[code]; ok {
		return t
	}
	t, err := i18nParseLanguage(code)
	if err != nil {
		i18nLoadErr[code] = err
		t = nil
	}
	i18nTables[code] = t
	return t
}

// i18nLanguageFiles lists the files of a language: <code>.json plus, for
// English only, optional domain parts en.<part>.json merged into it.
func i18nLanguageFiles(code string) []string {
	files := []string{"i18n/" + code + ".json"}
	if code == "en" {
		parts, _ := fs.Glob(i18nFS, "i18n/en.*.json")
		sort.Strings(parts)
		files = append(files, parts...)
	}
	return files
}

func i18nParseLanguage(code string) (i18nTable, error) {
	var t i18nTable
	for i, name := range i18nLanguageFiles(code) {
		data, err := i18nFS.ReadFile(name)
		if err != nil {
			if i == 0 {
				return nil, err
			}
			continue
		}
		var part i18nTable
		if err := json.Unmarshal(data, &part); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if t == nil {
			t = part
			continue
		}
		for k, v := range part {
			if _, dup := t[k]; dup {
				return nil, fmt.Errorf("%s: duplicate id %q", name, k)
			}
			t[k] = v
		}
	}
	return t, nil
}

// currentLanguage returns the active language code.
func currentLanguage() string {
	if p := i18nCurrent.Load(); p != nil {
		return *p
	}
	return "en"
}

// setLanguage switches the active language. Unknown codes fall back to
// English. It returns the code actually used.
func setLanguage(code string) string {
	code = normalizeLanguageCode(code)
	i18nCurrent.Store(&code)
	return code
}

// i18nLookup finds the message of id in the active language, then English.
func i18nLookup(id string) (i18nMessage, string, bool) {
	lang := currentLanguage()
	if lang != "en" {
		if t := i18nLoad(lang); t != nil {
			if m, ok := t[id]; ok && (m.text != "" || m.plural != nil) {
				return m, lang, true
			}
		}
	}
	if t := i18nLoad("en"); t != nil {
		if m, ok := t[id]; ok {
			return m, "en", true
		}
	}
	return i18nMessage{}, "", false
}

// tr returns the text of id in the active language.
func tr(id string) string {
	m, _, ok := i18nLookup(id)
	if !ok {
		return id
	}
	return m.text
}

// trf returns the text of id with {name} placeholders replaced. args are
// alternating names and values: trf("lobby.players", "n", 3, "max", 4).
func trf(id string, args ...any) string {
	return i18nFill(tr(id), args)
}

// trn returns the counted text of id for n (CLDR plural rules of the active
// language); {n} is filled with n, other placeholders from args.
func trn(id string, n int, args ...any) string {
	m, lang, ok := i18nLookup(id)
	if !ok {
		return i18nFill(id, append([]any{"n", n}, args...))
	}
	s := m.text
	if m.plural != nil {
		if v := m.plural[pluralCategory(lang, n)]; v != "" {
			s = v
		}
	}
	return i18nFill(s, append([]any{"n", n}, args...))
}

// trOr returns the translation of id when the English table has it, else
// fallback (used for data-driven text whose IDs are built from keys).
func trOr(id, fallback string) string {
	if _, _, ok := i18nLookup(id); ok {
		return tr(id)
	}
	return fallback
}

var (
	i18nReverseOnce sync.Once
	i18nReverse     map[string]string
)

// trEnglish translates a finished English message produced by code that does
// not use IDs (status text from the network layer): when s is exactly the
// English text of an ID, the active language's text of that ID is returned,
// else s unchanged.
func trEnglish(s string) string {
	if s == "" || currentLanguage() == "en" {
		return s
	}
	i18nReverseOnce.Do(func() {
		i18nReverse = map[string]string{}
		en := i18nLoad("en")
		ids := make([]string, 0, len(en))
		for id := range en {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			if m := en[id]; m.plural == nil && m.text != "" && !strings.Contains(m.text, "{") {
				if _, dup := i18nReverse[m.text]; !dup {
					i18nReverse[m.text] = id
				}
			}
		}
	})
	if id, ok := i18nReverse[s]; ok {
		return tr(id)
	}
	return s
}

func i18nFill(s string, args []any) string {
	if len(args) < 2 || !strings.Contains(s, "{") {
		return s
	}
	pairs := make([]string, 0, len(args))
	for i := 0; i+1 < len(args); i += 2 {
		name, _ := args[i].(string)
		var v string
		switch x := args[i+1].(type) {
		case string:
			v = x
		case int:
			v = strconv.Itoa(x)
		default:
			v = fmt.Sprint(x)
		}
		pairs = append(pairs, "{"+name+"}", v)
	}
	return strings.NewReplacer(pairs...).Replace(s)
}

// i18nPlaceholders lists the {name} placeholders of s, sorted and unique.
func i18nPlaceholders(s string) []string {
	seen := map[string]bool{}
	var out []string
	for {
		i := strings.IndexByte(s, '{')
		if i < 0 {
			break
		}
		j := strings.IndexByte(s[i:], '}')
		if j < 0 {
			break
		}
		name := s[i+1 : i+j]
		if name != "" && !strings.ContainsAny(name, " {") && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
		s = s[i+j+1:]
	}
	sort.Strings(out)
	return out
}

// pluralCategory implements the integer CLDR cardinal rules used by the
// shipped languages.
func pluralCategory(lang string, n int) string {
	if n < 0 {
		n = -n
	}
	mod10, mod100 := n%10, n%100
	switch languageBase(lang) {
	case "ja", "ko", "zh", "th", "vi", "id", "tr":
		// Turkish nouns after a number stay singular ("3 can").
		if languageBase(lang) == "tr" && n == 1 {
			return "one"
		}
		return "other"
	case "pl":
		switch {
		case n == 1:
			return "one"
		case mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14):
			return "few"
		default:
			return "many"
		}
	case "ru", "uk":
		switch {
		case mod10 == 1 && mod100 != 11:
			return "one"
		case mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14):
			return "few"
		default:
			return "many"
		}
	case "cs", "sk":
		switch {
		case n == 1:
			return "one"
		case n >= 2 && n <= 4:
			return "few"
		default:
			return "other"
		}
	case "ro":
		switch {
		case n == 1:
			return "one"
		case n == 0 || (mod100 >= 1 && mod100 <= 19):
			return "few"
		default:
			return "other"
		}
	case "fr", "pt":
		if lang == "pt-PT" {
			if n == 1 {
				return "one"
			}
			return "other"
		}
		if n == 0 || n == 1 {
			return "one"
		}
		return "other"
	case "ar":
		switch {
		case n == 0:
			return "zero"
		case n == 1:
			return "one"
		case n == 2:
			return "two"
		case mod100 >= 3 && mod100 <= 10:
			return "few"
		case mod100 >= 11 && mod100 <= 99:
			return "many"
		default:
			return "other"
		}
	default:
		if n == 1 {
			return "one"
		}
		return "other"
	}
}

// pluralForms lists the categories a language's plural objects should give.
func pluralForms(lang string) []string {
	seen := map[string]bool{}
	var out []string
	for n := 0; n < 200; n++ {
		c := pluralCategory(lang, n)
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	sort.Strings(out)
	return out
}

func languageBase(code string) string {
	if i := strings.IndexByte(code, '-'); i > 0 {
		return code[:i]
	}
	return code
}
