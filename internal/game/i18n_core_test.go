package game

import "testing"

// Text IDs of the core screens (main menu, options, credits, pause, results,
// updates, HUD) that are built from tables or stored in state rather than
// written as tr("...") literals all have English text.
func TestI18nCoreGeneratedIDsExistInEnglish(t *testing.T) {
	en := i18nLoad("en")
	if en == nil {
		t.Fatal("no English table")
	}
	var ids []string
	for _, id := range optionControlLabels {
		ids = append(ids, id, id+".lower")
	}
	ids = append(ids, displayScalingLabels...)
	ids = append(ids, displayFilterLabels...)
	ids = append(ids, displayQualityLabels...)
	ids = append(ids, postGameRowLabels[:]...)
	for _, c := range seriesColumns {
		ids = append(ids, c.label)
	}
	for _, list := range [][]creditsLine{creditsOriginal, creditsPort} {
		for _, l := range list {
			ids = append(ids, l.role)
			if l.nameID != "" {
				ids = append(ids, l.nameID)
			}
			if l.quoteID != "" {
				ids = append(ids, l.quoteID)
			}
		}
	}
	// updateRuntimeState.setMessageID
	ids = append(ids, "upd.dev_build_checks", "upd.check_failed", "upd.available_tag", "upd.up_to_date")
	for _, id := range ids {
		if _, ok := en[id]; !ok {
			t.Errorf("%q has no English text", id)
		}
	}
	// The FRAME RATE labels come from render_interp.go as English text.
	for _, s := range displayFrameRateLabels {
		if s == "60" || s == "120" || s == "144" {
			continue
		}
		found := false
		for _, m := range en {
			if m.plural == nil && m.text == s {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("frame rate label %q has no English ID (trEnglish)", s)
		}
	}
	// Tab keys (widget ids) and their English titles match.
	titles := optionsTabTitles()
	for i, key := range optionsTabLabels {
		if titles[i] != key {
			t.Errorf("tab %d: English title %q, key %q", i, titles[i], key)
		}
	}
}

// The update status keeps its English text and follows the language.
func TestI18nCoreUpdateStatusMessages(t *testing.T) {
	var s updateRuntimeState
	s.release.Tag = "v9.9.9"
	s.setMessageID("upd.available_tag")
	if got := s.statusMessage(); got != "UPDATE AVAILABLE: v9.9.9" {
		t.Fatalf("status %q", got)
	}
	s.setMessage("network down")
	if got := s.statusMessage(); got != "network down" {
		t.Fatalf("raw status %q", got)
	}
	s.setMessageID("")
	if got := s.statusMessage(); got != "" {
		t.Fatalf("cleared status %q", got)
	}
}
