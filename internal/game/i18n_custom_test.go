package game

import "testing"

// Every i18n id the Custom Game screens build from data keys (modes,
// modifiers, chaos events) or send English-only on the wire has English text.
func TestI18nCustomGeneratedIDsExist(t *testing.T) {
	en := i18nLoad("en")
	if en == nil {
		t.Fatal("no English table")
	}
	var ids []string
	for _, mode := range []int{SourceGameModeNormal, SourceGameModeTeams, SourceGameModeSurvival, SourceGameModeGunGame, SourceGameModeInstagib} {
		key := "mode." + developedModeKey(mode)
		ids = append(ids, key+".name", key+".desc.1", key+".desc.2")
	}
	for _, spec := range customModifierSpecs {
		ids = append(ids, "mod."+spec.Key+".name", "mod."+spec.Key+".desc")
	}
	ids = append(ids, "mod.default.desc")
	for _, spec := range chaosEffectSpecs {
		ids = append(ids, "chaos."+spec.Key+".name", "chaos."+spec.Key+".desc")
	}
	ids = append(ids, "mod.summary.online_host", "mod.summary.chaos", "mod.summary.per_round",
		"mod.summary.random", "mod.summary.none", "mod.summary.active")
	for _, id := range ids {
		m, ok := en[id]
		if !ok || (m.text == "" && m.plural == nil) {
			t.Errorf("%s has no English text", id)
		}
	}
}

// Modifier and chaos keys are unique (they name the i18n ids).
func TestI18nCustomSpecKeysUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, spec := range customModifierSpecs {
		if spec.Key == "" || seen["mod."+spec.Key] {
			t.Errorf("modifier %d key %q empty or duplicated", spec.ID, spec.Key)
		}
		seen["mod."+spec.Key] = true
	}
	for _, spec := range chaosEffectSpecs {
		if spec.Key == "" || seen["chaos."+spec.Key] {
			t.Errorf("chaos %d key %q empty or duplicated", spec.ID, spec.Key)
		}
		seen["chaos."+spec.Key] = true
	}
}

// The server browser's rules line goes to other games, so it stays English
// whatever the local language is.
func TestI18nCustomRuleSummaryStaysEnglish(t *testing.T) {
	defer setLanguage(currentLanguage())
	g := &Game{customChaosEnabled: true, customChaosInterval: 30}
	g.initCustomChaosDefaults()
	want := g.developedModifierSummary()
	if want == "" || want[:10] != "CHAOS MODE" {
		t.Fatalf("summary %q", want)
	}
	for _, lang := range i18nLanguages {
		setLanguage(lang.Code)
		if got := g.developedModifierSummary(); got != want {
			t.Fatalf("%s: rules summary %q want English %q", lang.Code, got, want)
		}
	}
	g.customChaosEnabled = false
	setLanguage("en")
	if got := g.developedModifierSummary(); got != "NO MODIFIERS" {
		t.Fatalf("summary %q", got)
	}
	g.customRuleEnabled = map[int]bool{customModifierLowGravity: true}
	if got := g.developedModifierSummary(); got != "1 MODIFIER ACTIVE" {
		t.Fatalf("summary %q", got)
	}
}
