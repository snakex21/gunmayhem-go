package game

// developedModeKey is the stable i18n key of a game mode ("mode.<key>.*").
func developedModeKey(mode int) string {
	switch mode {
	case SourceGameModeTeams:
		return "teams"
	case SourceGameModeSurvival:
		return "survival"
	case SourceGameModeGunGame:
		return "gungame"
	case SourceGameModeInstagib:
		return "instagib"
	default:
		return "lms"
	}
}

func developedModeTitle(mode int) string {
	return tr("mode." + developedModeKey(mode) + ".name")
}

func developedModeDescription(mode int) []string {
	key := "mode." + developedModeKey(mode) + ".desc"
	return []string{tr(key + ".1"), tr(key + ".2")}
}

// customWireText is the English text of id with {name} placeholders filled.
// Text sent to other games (the server browser's rules line) stays English
// whatever the local language is.
func customWireText(id string, args ...any) string {
	return i18nFill(i18nLoad("en")[id].text, args)
}

// customWireCount is customWireText for a counted (plural) English entry.
func customWireCount(id string, n int, args ...any) string {
	m := i18nLoad("en")[id]
	s := m.text
	if v := m.plural[pluralCategory("en", n)]; v != "" {
		s = v
	}
	return i18nFill(s, append([]any{"n", n}, args...))
}

// developedModifierSummary is the rules line published to the server browser
// (netProbeInfo.RuleSummary), so it is always English.
func (g *Game) developedModifierSummary() string {
	if g.customOnlineMode && !g.customModifierEditingAllowed() {
		return customWireText("mod.summary.online_host")
	}
	if g.customChaosEnabled {
		return customWireText("mod.summary.chaos", "n", g.chaosSelectedCount(), "s", g.customChaosInterval)
	}
	if g.customPerRoundRules {
		return customWireText("mod.summary.per_round", "n", clampCustomSeriesRounds(g.customSeriesRounds))
	}
	if g.customRandomRules {
		return customWireText("mod.summary.random", "n", g.customRandomCountForEdit())
	}
	count := 0
	for id := 1; id <= customModifierJetpacks; id++ {
		if g.customModifierEnabledForEdit(id) {
			count++
		}
	}
	if count == 0 {
		return customWireText("mod.summary.none")
	}
	return customWireCount("mod.summary.active", count)
}
