package game

import (
	"math"
	"sort"
	"testing"

	"github.com/hajimehoshi/ebiten/v2"
	"golang.org/x/image/font"
)

// Text drawn outside the UI kit (HUD banners, badges, kill feed) has fixed
// boxes the kit cannot shrink. These budgets are the boxes from the drawing
// code; every language must fit them with the font that draws it.

// measureSourceHUDText is the width drawSourceHUDText gives value.
func measureSourceHUDText(size float64, value string) float64 {
	face, err := sourceHUDFaceForText(size, value)
	if err != nil || face == nil {
		return 0
	}
	if !sourceFaceCoversText(face, value) {
		return math.Ceil(i18nTextAdvance(true, size, value))
	}
	return float64(font.MeasureString(face, value).Ceil())
}

type i18nBudget struct {
	what  string
	text  func() string
	width float64
	// measure returns the drawn width of s.
	measure func(s string) float64
}

func i18nFixedBudgets() []i18nBudget {
	menu15 := func(s string) float64 { return measureSourceMenuText(menuFontCondensedExtraBold, 15, s) }
	menu24 := func(s string) float64 { return measureSourceMenuText(menuFontCondensedExtraBold, 24, s) }
	hud9 := func(s string) float64 { return measureSourceHUDText(9, s) }
	var out []i18nBudget
	for id := 1; id < chaosEffectCount; id++ {
		id := id
		// drawChaosHUD: 390 px bar, text from x+14 (banner frames widen it).
		out = append(out, i18nBudget{"chaos HUD", func() string {
			return trf("chaos.hud", "name", chaosEffectLabel(id), "s", 30)
		}, 390 - 20, menu15})
	}
	out = append(out, i18nBudget{"slow-mo banner", func() string { return tr("slowmo.banner") }, 110 - 32 - 4, menu15})
	for _, id := range []string{"killfeed.killed", "killfeed.cheapshot", "killfeed.exploded", "killfeed.greedykilled"} {
		id := id
		// The victim name moves right of the verb; keep the line on screen.
		out = append(out, i18nBudget{"kill feed", func() string { return tr(id) }, 230, menu24})
	}
	// HUD badges (hud_powerup_badges.go, abilities_visuals.go).
	out = append(out,
		i18nBudget{"akimbo badge", func() string { return tr("hud.akimbo") }, hudBadgeW - 16 - 13, hud9},
		i18nBudget{"shield badge", func() string { return tr("hud.shield") }, hudBadgeW - 18, hud9},
	)
	for n := 1; n < abilityCount; n++ {
		n := n
		if abilityKey(n) == "" || n == abilityRandom {
			continue
		}
		out = append(out, i18nBudget{"ability badge", func() string { return abilityShortName(n) }, 72 - 18, hud9})
	}
	return out
}

func TestI18nFixedBoxesFit(t *testing.T) {
	defer setLanguage("en")
	var langs []string
	for code := range i18nRawFiles(t) {
		langs = append(langs, code)
	}
	sort.Strings(langs)
	for _, lang := range langs {
		setLanguage(lang)
		for _, b := range i18nFixedBudgets() {
			s := b.text()
			if w := b.measure(s); w > b.width {
				t.Errorf("%s [%s]: %q is %.0f px, box %.0f px", b.what, lang, s, w, b.width)
			}
		}
	}
}

// The zombie shop lists every tab's items in kit rows; render each tab in
// every language and require no more "..." cuts than English.
func TestI18nZombieShopDoesNotOverflow(t *testing.T) {
	if testing.Short() {
		t.Skip("renders the shop in every language")
	}
	defer setLanguage("en")
	defer func() { uiOverflowHook = nil }()
	var langs []string
	for code := range i18nRawFiles(t) {
		langs = append(langs, code)
	}
	sort.Strings(langs)
	img := ebiten.NewImage(ScreenWidth, ScreenHeight)
	render := func(lang string, tab int) []string {
		setLanguage(lang)
		g := newZombieTestGame(t, 0, [4]int{1, 0, 0, 0})
		g.zombie.hud.Phase = zombiePhaseBreak
		g.zombieSetShopOpen(g.players[0], true)
		g.zombie.shop[0].browsing = true
		g.zombie.shop[0].tab = tab
		var hits []string
		uiOverflowHook = func(s string, size, width float64) { hits = append(hits, s) }
		img.Clear()
		g.drawZombieShops(img)
		uiOverflowHook = nil
		return hits
	}
	for tab := 0; tab < zombieTabCount; tab++ {
		base := len(render("en", tab))
		for _, lang := range langs {
			if lang == "en" {
				continue
			}
			if hits := render(lang, tab); len(hits) > base {
				t.Errorf("zombie shop tab %d [%s]: %d labels cut (English %d): %q", tab, lang, len(hits), base, hits)
			}
		}
	}
}
