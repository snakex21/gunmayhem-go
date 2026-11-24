// Command i18nfonts regenerates the embedded font subsets of the localized
// UI (internal/game/uifonts/i18n) from the translation files.
//
// Every language file internal/game/i18n/<code>.json (and the native language
// names in internal/game/i18n_langs.go) is scanned for the characters each
// script font must draw; the full OFL source fonts are then instanced
// (variable fonts -> one static weight, condensed width where the font has a
// width axis) and subset to exactly those characters, keeping all OpenType
// layout features so Arabic/Thai shaping still works.
//
// Subsetting uses fontTools (pip install fonttools), which has no Go
// equivalent that keeps GSUB/GPOS intact:
//
//	go run ./scripts/i18nfonts -src <dir with the source fonts>
//
// The source fonts come from https://github.com/google/fonts (ofl/...):
// RobotoCondensed[wght].ttf, NotoSansJP[wght].ttf, NotoSansKR[wght].ttf,
// NotoSansSC[wght].ttf, NotoSansTC[wght].ttf, NotoSansThai[wdth,wght].ttf,
// NotoSansArabic[wdth,wght].ttf (file names may carry a "<dir>_" prefix).
// See docs/localization.md.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type target struct {
	out    string   // output file in uifonts/i18n
	src    string   // source font file name (suffix match)
	axes   []string // instancer axis settings
	langs  []string // languages whose characters this font draws
	native []string // native names (from i18n_langs.go) drawn by this font
	// blocks are whole Unicode ranges always kept: the shaper may decompose
	// a character into others (Thai SARA AM -> NIKHAHIT + SARA AA).
	blocks [][2]rune
}

var (
	thaiBlock   = [][2]rune{{0x0E01, 0x0E5B}}
	arabicBlock = [][2]rune{{0x0600, 0x06FF}}
)

var targets = []target{
	{out: "RobotoCondensed-Bold.ttf", src: "RobotoCondensed[wght].ttf", axes: []string{"wght=700"}, langs: []string{"ru", "uk", "bg", "el"}},
	{out: "RobotoCondensed-SemiBold.ttf", src: "RobotoCondensed[wght].ttf", axes: []string{"wght=600"}, langs: []string{"ru", "uk", "bg", "el"}},
	{out: "NotoSansJP.ttf", src: "NotoSansJP[wght].ttf", axes: []string{"wght=650"}, langs: []string{"ja"}},
	{out: "NotoSansKR.ttf", src: "NotoSansKR[wght].ttf", axes: []string{"wght=650"}, langs: []string{"ko"}},
	{out: "NotoSansSC.ttf", src: "NotoSansSC[wght].ttf", axes: []string{"wght=650"}, langs: []string{"zh-Hans"}},
	{out: "NotoSansTC.ttf", src: "NotoSansTC[wght].ttf", axes: []string{"wght=650"}, langs: []string{"zh-Hant"}},
	{out: "NotoSansThai-Bold.ttf", blocks: thaiBlock, src: "NotoSansThai[wdth,wght].ttf", axes: []string{"wght=700", "wdth=80"}, langs: []string{"th"}},
	{out: "NotoSansThai-SemiBold.ttf", blocks: thaiBlock, src: "NotoSansThai[wdth,wght].ttf", axes: []string{"wght=600", "wdth=80"}, langs: []string{"th"}},
	{out: "NotoSansArabic-Bold.ttf", blocks: arabicBlock, src: "NotoSansArabic[wdth,wght].ttf", axes: []string{"wght=700", "wdth=80"}, langs: []string{"ar"}},
	{out: "NotoSansArabic-SemiBold.ttf", blocks: arabicBlock, src: "NotoSansArabic[wdth,wght].ttf", axes: []string{"wght=600", "wdth=80"}, langs: []string{"ar"}},
}

// Characters every subset keeps (ASCII and common UI punctuation), so mixed
// strings and placeholders never fall through to a missing glyph.
const baseChars = " !\"#$%&'()*+,-./0123456789:;<=>?@ABCDEFGHIJKLMNOPQRSTUVWXYZ[\\]^_`abcdefghijklmnopqrstuvwxyz{|}~" +
	" °·×–—‘’“”„…•«»←↑→↓"

var nativeRE = regexp.MustCompile(`Code: "([^"]+)", Native: "([^"]+)"`)

func main() {
	src := flag.String("src", "", "directory with the full source fonts")
	root := flag.String("root", ".", "repository root")
	py := flag.String("python", "py", "Python launcher with fontTools installed")
	flag.Parse()
	if *src == "" {
		fmt.Fprintln(os.Stderr, "usage: go run ./scripts/i18nfonts -src <font dir>")
		os.Exit(2)
	}
	gameDir := filepath.Join(*root, "internal", "game")
	chars, err := collectChars(gameDir)
	if err != nil {
		fail(err)
	}
	outDir := filepath.Join(gameDir, "uifonts", "i18n")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		fail(err)
	}
	tmp, err := os.MkdirTemp(filepath.Join(*root, "build"), "i18nfonts-")
	if err != nil {
		if err := os.MkdirAll(filepath.Join(*root, "build"), 0o755); err != nil {
			fail(err)
		}
		if tmp, err = os.MkdirTemp(filepath.Join(*root, "build"), "i18nfonts-"); err != nil {
			fail(err)
		}
	}
	defer os.RemoveAll(tmp)

	for _, t := range targets {
		set := map[rune]bool{}
		for _, r := range baseChars {
			set[r] = true
		}
		for _, l := range t.langs {
			for r := range chars[l] {
				set[r] = true
			}
		}
		for _, b := range t.blocks {
			for r := b[0]; r <= b[1]; r++ {
				set[r] = true
			}
		}
		for _, l := range t.langs {
			for r := range chars["native:"+l] {
				set[r] = true
			}
		}
		srcPath, err := findSource(*src, t.src)
		if err != nil {
			fail(err)
		}
		textFile := filepath.Join(tmp, t.out+".txt")
		if err := os.WriteFile(textFile, []byte(runeString(set)), 0o644); err != nil {
			fail(err)
		}
		inst := filepath.Join(tmp, t.out+".inst.ttf")
		args := append([]string{"-m", "fontTools.varLib.instancer", srcPath}, t.axes...)
		args = append(args, "-o", inst)
		run(*py, args...)
		out := filepath.Join(outDir, t.out)
		run(*py, "-m", "fontTools.subset", inst,
			"--text-file="+textFile,
			"--layout-features=*",
			"--no-hinting",
			"--desubroutinize",
			"--name-IDs=*",
			"--notdef-outline",
			"--output-file="+out)
		st, _ := os.Stat(out)
		size := int64(0)
		if st != nil {
			size = st.Size()
		}
		fmt.Printf("%-30s %5d chars %8d bytes\n", t.out, len(set), size)
	}
}

// collectChars maps language code -> characters used by its translations,
// and "native:<code>" -> characters of the language's own name.
func collectChars(gameDir string) (map[string]map[rune]bool, error) {
	out := map[string]map[rune]bool{}
	files, err := filepath.Glob(filepath.Join(gameDir, "i18n", "*.json"))
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		code := strings.TrimSuffix(filepath.Base(f), ".json")
		data, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(data, &raw); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		set := map[rune]bool{}
		for _, v := range raw {
			var s string
			if json.Unmarshal(v, &s) == nil {
				addRunes(set, s)
				continue
			}
			var forms map[string]string
			if json.Unmarshal(v, &forms) == nil {
				for _, s := range forms {
					addRunes(set, s)
				}
			}
		}
		out[code] = set
	}
	langs, err := os.ReadFile(filepath.Join(gameDir, "i18n_langs.go"))
	if err != nil {
		return nil, err
	}
	for _, m := range nativeRE.FindAllStringSubmatch(string(langs), -1) {
		set := map[rune]bool{}
		addRunes(set, m[2])
		out["native:"+m[1]] = set
	}
	return out, nil
}

func addRunes(set map[rune]bool, s string) {
	for _, r := range s {
		set[r] = true
		// Keep both cases so code that upper-cases text still has glyphs.
		for _, c := range []rune(strings.ToUpper(string(r)) + strings.ToLower(string(r))) {
			set[c] = true
		}
	}
}

func runeString(set map[rune]bool) string {
	rs := make([]rune, 0, len(set))
	for r := range set {
		rs = append(rs, r)
	}
	sort.Slice(rs, func(i, j int) bool { return rs[i] < rs[j] })
	return string(rs)
}

func findSource(dir, name string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), name) {
			return filepath.Join(dir, e.Name()), nil
		}
	}
	return "", fmt.Errorf("source font %q not found in %s", name, dir)
}

func run(name string, args ...string) {
	cmd := exec.Command(name, args...)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		fail(fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err))
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "i18nfonts:", err)
	os.Exit(1)
}
