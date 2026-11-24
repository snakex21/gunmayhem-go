package game

import (
	"bytes"
	"embed"
	"image/color"
	"math"
	"sync"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/text/v2"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/text/language"
)

// Localized UI text rendering: Ebitengine text/v2 (go-text shaping) with a
// per-language font fallback chain.
//
//   - Barlow Condensed (ui_font.go) draws Latin, including Vietnamese.
//   - Roboto Condensed: Cyrillic and Greek.
//   - Noto Sans JP / KR / SC / TC: CJK; the language's own font comes first
//     so shared Han characters take the regional glyph shapes.
//   - Noto Sans Thai and Noto Sans Arabic (condensed instances).
//
// All script fonts are SIL OFL 1.1 subsets holding only the characters the
// translations use (scripts/i18nfonts regenerates them; licences in
// uifonts/i18n/OFL-*.txt and assets/fonts/*-OFL.txt).
//
// Arabic is drawn right-to-left: a string is split into Arabic runs (shaped
// RTL) and other runs (Latin words, numbers; LTR) laid out in reverse order.

//go:embed uifonts/i18n/*.ttf
var i18nFontFS embed.FS

type i18nFontID int

const (
	fontBarlowBold i18nFontID = iota
	fontBarlowSemi
	fontRobotoBold
	fontRobotoSemi
	fontNotoJP
	fontNotoKR
	fontNotoSC
	fontNotoTC
	fontThaiBold
	fontThaiSemi
	fontArabicBold
	fontArabicSemi
	fontCount
)

var i18nFontFiles = [fontCount]string{
	fontRobotoBold: "RobotoCondensed-Bold.ttf",
	fontRobotoSemi: "RobotoCondensed-SemiBold.ttf",
	fontNotoJP:     "NotoSansJP.ttf",
	fontNotoKR:     "NotoSansKR.ttf",
	fontNotoSC:     "NotoSansSC.ttf",
	fontNotoTC:     "NotoSansTC.ttf",
	fontThaiBold:   "NotoSansThai-Bold.ttf",
	fontThaiSemi:   "NotoSansThai-SemiBold.ttf",
	fontArabicBold: "NotoSansArabic-Bold.ttf",
	fontArabicSemi: "NotoSansArabic-SemiBold.ttf",
}

// i18nFontScale evens out the visual size of each font against Barlow's
// caps (CJK ideographs fill the whole em).
var i18nFontScale = [fontCount]float64{
	fontBarlowBold: 1, fontBarlowSemi: 1,
	fontRobotoBold: 0.97, fontRobotoSemi: 0.97,
	fontNotoJP: 0.86, fontNotoKR: 0.86, fontNotoSC: 0.86, fontNotoTC: 0.86,
	fontThaiBold: 0.92, fontThaiSemi: 0.92,
	fontArabicBold: 0.9, fontArabicSemi: 0.9,
}

var (
	i18nFontOnce    [fontCount]sync.Once
	i18nFontSources [fontCount]*text.GoTextFaceSource
)

func i18nFontSource(id i18nFontID) *text.GoTextFaceSource {
	i18nFontOnce[id].Do(func() {
		var data []byte
		switch id {
		case fontBarlowBold:
			data = uiFontBoldTTF
		case fontBarlowSemi:
			data = uiFontSemiBoldTTF
		default:
			b, err := i18nFontFS.ReadFile("uifonts/i18n/" + i18nFontFiles[id])
			if err != nil {
				return
			}
			data = b
		}
		src, err := text.NewGoTextFaceSource(bytes.NewReader(data))
		if err == nil {
			i18nFontSources[id] = src
		}
	})
	return i18nFontSources[id]
}

// i18nFontChain is the fallback order for a language: its own script first,
// then every other script so names written in other scripts (the LANGUAGE
// selector) still draw.
func i18nFontChain(lang i18nLanguage, bold bool) []i18nFontID {
	pick := func(b, s i18nFontID) i18nFontID {
		if bold {
			return b
		}
		return s
	}
	barlow := pick(fontBarlowBold, fontBarlowSemi)
	roboto := pick(fontRobotoBold, fontRobotoSemi)
	thai := pick(fontThaiBold, fontThaiSemi)
	arabic := pick(fontArabicBold, fontArabicSemi)
	var first []i18nFontID
	switch lang.Script {
	case scriptJapanese:
		first = []i18nFontID{fontNotoJP}
	case scriptKorean:
		first = []i18nFontID{fontNotoKR}
	case scriptChineseSimplified:
		first = []i18nFontID{fontNotoSC}
	case scriptChineseTraditional:
		first = []i18nFontID{fontNotoTC}
	}
	chain := []i18nFontID{barlow}
	chain = append(chain, first...)
	for _, id := range []i18nFontID{roboto, fontNotoJP, fontNotoSC, fontNotoTC, fontNotoKR, thai, arabic} {
		dup := false
		for _, c := range chain {
			dup = dup || c == id
		}
		if !dup {
			chain = append(chain, id)
		}
	}
	return chain
}

type i18nFaceKey struct {
	lang string
	bold bool
	size int
	rtl  bool
}

var (
	i18nFaceMu    sync.Mutex
	i18nFaceCache = map[i18nFaceKey]text.Face{}
)

func i18nGoTextFace(id i18nFontID, size float64, lang i18nLanguage, dir text.Direction) *text.GoTextFace {
	src := i18nFontSource(id)
	if src == nil {
		return nil
	}
	f := &text.GoTextFace{Source: src, Size: size * i18nFontScale[id], Direction: dir}
	if tag, err := language.Parse(lang.Code); err == nil {
		f.Language = tag
	}
	return f
}

// i18nFace returns the LTR multi-font face of the active language.
func i18nFace(bold bool, size float64) text.Face {
	return i18nFaceFor(currentLanguageInfo(), bold, size)
}

func i18nFaceFor(lang i18nLanguage, bold bool, size float64) text.Face {
	key := i18nFaceKey{lang: lang.Code, bold: bold, size: int(math.Round(size * 100))}
	i18nFaceMu.Lock()
	defer i18nFaceMu.Unlock()
	if f, ok := i18nFaceCache[key]; ok {
		return f
	}
	var faces []text.Face
	for _, id := range i18nFontChain(lang, bold) {
		if f := i18nGoTextFace(id, size, lang, text.DirectionLeftToRight); f != nil {
			faces = append(faces, f)
		}
	}
	var face text.Face
	switch len(faces) {
	case 0:
	case 1:
		face = faces[0]
	default:
		if m, err := text.NewMultiFace(faces...); err == nil {
			face = m
		} else {
			face = faces[0]
		}
	}
	i18nFaceCache[key] = face
	return face
}

// i18nArabicFace is the right-to-left face for Arabic runs.
func i18nArabicFace(bold bool, size float64) text.Face {
	key := i18nFaceKey{lang: "ar", bold: bold, size: int(math.Round(size * 100)), rtl: true}
	i18nFaceMu.Lock()
	defer i18nFaceMu.Unlock()
	if f, ok := i18nFaceCache[key]; ok {
		return f
	}
	id := fontArabicSemi
	if bold {
		id = fontArabicBold
	}
	var face text.Face
	if f := i18nGoTextFace(id, size, i18nLanguageInfo("ar"), text.DirectionRightToLeft); f != nil {
		face = f
	}
	i18nFaceCache[key] = face
	return face
}

// i18nAscent is the distance from a line's top to the shared baseline.
func i18nAscent(face text.Face) float64 {
	if face == nil {
		return 0
	}
	return face.Metrics().HAscent
}

func isArabicRune(r rune) bool {
	return (r >= 0x0600 && r <= 0x06FF) || (r >= 0x0750 && r <= 0x077F) ||
		(r >= 0x08A0 && r <= 0x08FF) || (r >= 0xFB50 && r <= 0xFDFF) || (r >= 0xFE70 && r <= 0xFEFF)
}

func isStrongLTRRune(r rune) bool {
	if isArabicRune(r) {
		return false
	}
	return (r >= '0' && r <= '9') || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || r >= 0x00C0
}

type i18nRun struct {
	text string
	rtl  bool
}

// i18nBidiRuns splits s into visual-order runs for an RTL paragraph. Neutral
// characters (spaces, punctuation) join an LTR run only when they sit between
// two LTR characters; otherwise they follow the paragraph (RTL).
func i18nBidiRuns(s string) []i18nRun {
	rs := []rune(s)
	if len(rs) == 0 {
		return nil
	}
	cls := make([]int, len(rs)) // 1 = RTL, 2 = LTR, 0 = neutral
	hasRTL := false
	for i, r := range rs {
		switch {
		case isArabicRune(r):
			cls[i] = 1
			hasRTL = true
		case isStrongLTRRune(r):
			cls[i] = 2
		}
	}
	if !hasRTL {
		return []i18nRun{{text: s}}
	}
	for i := 0; i < len(rs); i++ {
		if cls[i] != 0 {
			continue
		}
		j := i
		for j < len(rs) && cls[j] == 0 {
			j++
		}
		fill := 1
		if i > 0 && j < len(rs) && cls[i-1] == 2 && cls[j] == 2 {
			fill = 2
		}
		for k := i; k < j; k++ {
			cls[k] = fill
		}
		i = j - 1
	}
	var logical []i18nRun
	start := 0
	for i := 1; i <= len(rs); i++ {
		if i == len(rs) || cls[i] != cls[start] {
			logical = append(logical, i18nRun{text: string(rs[start:i]), rtl: cls[start] == 1})
			start = i
		}
	}
	// Visual order of an RTL paragraph: runs right to left.
	for i, j := 0, len(logical)-1; i < j; i, j = i+1, j-1 {
		logical[i], logical[j] = logical[j], logical[i]
	}
	return logical
}

// i18nTextAdvance measures s in the active language's UI font.
func i18nTextAdvance(bold bool, size float64, s string) float64 {
	if s == "" {
		return 0
	}
	if currentLanguageInfo().RTL {
		var w float64
		for _, run := range i18nBidiRuns(s) {
			w += text.Advance(run.text, i18nRunFace(run, bold, size))
		}
		return w
	}
	face := i18nFace(bold, size)
	if face == nil {
		return 0
	}
	return text.Advance(s, face)
}

func i18nRunFace(run i18nRun, bold bool, size float64) text.Face {
	if run.rtl {
		if f := i18nArabicFace(bold, size); f != nil {
			return f
		}
	}
	return i18nFace(bold, size)
}

// i18nDrawText draws s with its left edge at x and its baseline at baseline.
func i18nDrawText(dst *ebiten.Image, s string, bold bool, size float64, clr color.Color, x, baseline float64) {
	if dst == nil || s == "" {
		return
	}
	ltr := i18nFace(bold, size)
	if ltr == nil {
		return
	}
	asc := i18nAscent(ltr)
	draw := func(run string, face text.Face, x float64) {
		op := &text.DrawOptions{}
		op.GeoM.Translate(math.Round(x), math.Round(baseline-asc))
		op.ColorScale.ScaleWithColor(clr)
		text.Draw(dst, run, face, op)
	}
	if !currentLanguageInfo().RTL {
		draw(s, ltr, x)
		return
	}
	for _, run := range i18nBidiRuns(s) {
		face := i18nRunFace(run, bold, size)
		if run.rtl {
			// Align the run's baseline with the LTR chain's baseline.
			fa := i18nAscent(face)
			op := &text.DrawOptions{}
			op.LayoutOptions.PrimaryAlign = text.AlignEnd
			op.GeoM.Translate(math.Round(x), math.Round(baseline-fa))
			op.ColorScale.ScaleWithColor(clr)
			text.Draw(dst, run.text, face, op)
		} else {
			draw(run.text, face, x)
		}
		x += text.Advance(run.text, face)
	}
}

// i18nCovers reports whether the active language's font chain has a glyph
// for every character of s.
func i18nCovers(s string) bool {
	for _, r := range s {
		if r == '\n' || r == ' ' {
			continue
		}
		if !i18nHasGlyph(r) {
			return false
		}
	}
	return true
}

var (
	i18nCoverOnce  sync.Once
	i18nCoverFonts []*sfnt.Font
)

func i18nHasGlyph(r rune) bool {
	i18nCoverOnce.Do(func() {
		for id := i18nFontID(0); id < fontCount; id++ {
			var data []byte
			switch id {
			case fontBarlowBold:
				data = uiFontBoldTTF
			case fontBarlowSemi:
				data = uiFontSemiBoldTTF
			default:
				data, _ = i18nFontFS.ReadFile("uifonts/i18n/" + i18nFontFiles[id])
			}
			if f, err := sfnt.Parse(data); err == nil {
				i18nCoverFonts = append(i18nCoverFonts, f)
			}
		}
	})
	var buf sfnt.Buffer
	for _, f := range i18nCoverFonts {
		if gi, err := f.GlyphIndex(&buf, r); err == nil && gi != 0 {
			return true
		}
	}
	return false
}
