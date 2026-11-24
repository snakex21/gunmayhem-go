package game

import (
	"strings"
	"testing"
)

// i18nScript selects the font fallback chain of a language (i18n_font.go).
type i18nScript int

const (
	scriptLatin i18nScript = iota
	scriptCyrillicGreek
	scriptJapanese
	scriptKorean
	scriptChineseSimplified
	scriptChineseTraditional
	scriptThai
	scriptArabic
)

// i18nLanguage describes one shipped language. Native is the language's
// name in itself (the LANGUAGE selector shows it so).
type i18nLanguage struct {
	Code    string
	Native  string
	English string
	Script  i18nScript
	RTL     bool
	// NoSpaces: words are not separated by spaces (line breaks may fall
	// between any two characters).
	NoSpaces bool
}

// i18nLanguages is the selector order (English first, then by English name
// as Steam lists them).
var i18nLanguages = []i18nLanguage{
	{Code: "en", Native: "English", English: "English"},
	{Code: "ar", Native: "العربية", English: "Arabic", Script: scriptArabic, RTL: true},
	{Code: "bg", Native: "Български", English: "Bulgarian", Script: scriptCyrillicGreek},
	{Code: "zh-Hans", Native: "简体中文", English: "Simplified Chinese", Script: scriptChineseSimplified, NoSpaces: true},
	{Code: "zh-Hant", Native: "繁體中文", English: "Traditional Chinese", Script: scriptChineseTraditional, NoSpaces: true},
	{Code: "cs", Native: "Čeština", English: "Czech"},
	{Code: "da", Native: "Dansk", English: "Danish"},
	{Code: "nl", Native: "Nederlands", English: "Dutch"},
	{Code: "fi", Native: "Suomi", English: "Finnish"},
	{Code: "fr", Native: "Français", English: "French"},
	{Code: "de", Native: "Deutsch", English: "German"},
	{Code: "el", Native: "Ελληνικά", English: "Greek", Script: scriptCyrillicGreek},
	{Code: "hu", Native: "Magyar", English: "Hungarian"},
	{Code: "id", Native: "Bahasa Indonesia", English: "Indonesian"},
	{Code: "it", Native: "Italiano", English: "Italian"},
	{Code: "ja", Native: "日本語", English: "Japanese", Script: scriptJapanese, NoSpaces: true},
	{Code: "ko", Native: "한국어", English: "Korean", Script: scriptKorean},
	{Code: "no", Native: "Norsk", English: "Norwegian"},
	{Code: "pl", Native: "Polski", English: "Polish"},
	{Code: "pt-PT", Native: "Português", English: "Portuguese (Portugal)"},
	{Code: "pt-BR", Native: "Português (Brasil)", English: "Portuguese (Brazil)"},
	{Code: "ro", Native: "Română", English: "Romanian"},
	{Code: "ru", Native: "Русский", English: "Russian", Script: scriptCyrillicGreek},
	{Code: "es", Native: "Español (España)", English: "Spanish (Spain)"},
	{Code: "es-419", Native: "Español (Latinoamérica)", English: "Spanish (Latin America)"},
	{Code: "sk", Native: "Slovenčina", English: "Slovak"},
	{Code: "sv", Native: "Svenska", English: "Swedish"},
	{Code: "th", Native: "ไทย", English: "Thai", Script: scriptThai, NoSpaces: true},
	{Code: "tr", Native: "Türkçe", English: "Turkish"},
	{Code: "uk", Native: "Українська", English: "Ukrainian", Script: scriptCyrillicGreek},
	{Code: "vi", Native: "Tiếng Việt", English: "Vietnamese"},
}

func i18nLanguageInfo(code string) i18nLanguage {
	for _, l := range i18nLanguages {
		if l.Code == code {
			return l
		}
	}
	return i18nLanguages[0]
}

func i18nLanguageIndex(code string) int {
	for i, l := range i18nLanguages {
		if l.Code == code {
			return i
		}
	}
	return 0
}

// currentLanguageInfo describes the active language.
func currentLanguageInfo() i18nLanguage { return i18nLanguageInfo(currentLanguage()) }

// normalizeLanguageCode maps a stored code or an OS locale name ("pl-PL",
// "zh-TW", "pt_BR", "nb-NO") to a shipped language code; unknown -> "en".
func normalizeLanguageCode(code string) string {
	code = strings.TrimSpace(strings.ReplaceAll(code, "_", "-"))
	for _, l := range i18nLanguages {
		if strings.EqualFold(l.Code, code) {
			return l.Code
		}
	}
	lower := strings.ToLower(code)
	base := lower
	region := ""
	if i := strings.IndexByte(lower, '-'); i > 0 {
		base, region = lower[:i], lower[i+1:]
	}
	switch base {
	case "zh":
		if strings.Contains(region, "hant") || strings.HasPrefix(region, "tw") || strings.HasPrefix(region, "hk") || strings.HasPrefix(region, "mo") {
			return "zh-Hant"
		}
		return "zh-Hans"
	case "es":
		if region == "" || region == "es" {
			return "es"
		}
		return "es-419"
	case "pt":
		if region == "pt" {
			return "pt-PT"
		}
		return "pt-BR"
	case "nb", "nn", "no":
		return "no"
	case "in":
		return "id"
	}
	for _, l := range i18nLanguages {
		if l.Code == base {
			return l.Code
		}
	}
	return "en"
}

// detectSystemLanguage returns the shipped language closest to the user's
// Windows UI language (English elsewhere or when unknown).
func detectSystemLanguage() string {
	if testing.Testing() {
		// Tests always run in English whatever the machine's language is.
		return "en"
	}
	return normalizeLanguageCode(systemLocaleName())
}
