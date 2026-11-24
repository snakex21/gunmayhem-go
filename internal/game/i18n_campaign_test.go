package game

import (
	"strconv"
	"strings"
	"testing"
)

// The campaign's mission tables are displayed through ids derived from the
// set and level (mission.<set>.<level>.<field>). Every generated id must have
// English text equal to the table text the game showed before.
func TestI18nCampaignMissionIDsExistInEnglish(t *testing.T) {
	en := i18nLoad("en")
	if en == nil {
		t.Fatal("English table missing")
	}
	check := func(id, want string) {
		t.Helper()
		m, ok := en[id]
		if !ok {
			t.Errorf("%s: no English text", id)
			return
		}
		if m.text != want {
			t.Errorf("%s = %q, want %q", id, m.text, want)
		}
	}
	for set := campaignSetGM1; set <= campaignSetExtra; set++ {
		for level := 1; level <= campaignMissionCount(set); level++ {
			check(campaignMissionTextID(set, level, "title"), campaignMissionTitleEnglish(set, level))
		}
	}
	for level := 1; level <= len(gm1CampaignSpecs); level++ {
		check(campaignMissionTextID(campaignSetGM1, level, "brief"), strings.Join(campaignDescriptions[level], " "))
	}
	for i, spec := range extraCampaignMissions {
		level := i + 1
		check(campaignMissionTextID(campaignSetExtra, level, "mode"), spec.Mode)
		check(campaignMissionTextID(campaignSetExtra, level, "brief"), spec.Briefing)
		if spec.RuleText != "" {
			check(campaignMissionTextID(campaignSetExtra, level, "rules"), spec.RuleText)
		}
		// Boss titles and phase banners travel as English text (snapshot) and
		// are translated with trEnglish: they need an exact English entry.
		prefix := "boss.extra." + strconv.Itoa(level)
		for _, e := range spec.Enemies {
			if e.Boss == nil {
				continue
			}
			check(prefix+".title", e.Boss.Title)
			for k, ph := range e.Boss.Phases {
				if ph.Banner != "" {
					check(prefix+".phase"+strconv.Itoa(k+1), ph.Banner)
				}
			}
		}
		for k, u := range spec.Units {
			if u.Title != "" {
				check(prefix+".unit"+strconv.Itoa(k+1)+".title", u.Title)
			}
		}
	}
	for kind := campaignEnemyKind(0); kind < campaignEnemyKindCount; kind++ {
		check("enemy."+kind.i18nKey()+".name", kind.defaultName())
	}
	for _, banner := range heliPhaseBanners {
		if banner != "" && trEnglishID(en, banner) == "" {
			t.Errorf("gunship banner %q has no English entry", banner)
		}
	}
	if trEnglishID(en, "GOING DOWN!") == "" {
		t.Error("gunship crash banner has no English entry")
	}
	for _, mode := range []int{SourceGameModeNormal, SourceGameModeTeams, SourceGameModeSurvival, SourceGameModeGunGame, SourceGameModeInstagib} {
		if trEnglishID(en, developedModeTitle(mode)) == "" {
			t.Errorf("mode %q has no English entry", developedModeTitle(mode))
		}
	}
}

func trEnglishID(en i18nTable, text string) string {
	for id, m := range en {
		if m.plural == nil && m.text == text {
			return id
		}
	}
	return ""
}

// The result line goes to online guests in English; the display re-reads it.
func TestI18nCampaignResultLineRoundTrip(t *testing.T) {
	line := campaignResultLineWire("PLAYER 1", 3, 2, 45)
	if got := campaignResultLineText(line); got != line {
		t.Fatalf("result line %q displayed as %q", line, got)
	}
	if got := campaignResultLineText("A"); got != "A" {
		t.Fatalf("unknown line changed: %q", got)
	}
	if got := bossBannerText("Black Kite: GOING DOWN!"); got != "Black Kite: GOING DOWN!" {
		t.Fatalf("banner = %q", got)
	}
}
