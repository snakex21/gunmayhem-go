package game

import "testing"

// TestI18nLobbyGeneratedIDsExist checks the ids the online lobby builds from
// keys (perk names, rules segment labels, tab labels).
func TestI18nLobbyGeneratedIDsExist(t *testing.T) {
	en := i18nLoad("en")
	if en == nil {
		t.Fatal("no English table")
	}
	var ids []string
	for _, key := range onlinePerkKeys {
		ids = append(ids, "rules.perk."+key)
	}
	ids = append(ids, onlineMapRotationLabels...)
	ids = append(ids, onlineWeaponModeLabels...)
	ids = append(ids, onlineLobbyTabIDs...)
	for _, id := range ids {
		if _, ok := en[id]; !ok {
			t.Errorf("missing English text for %q", id)
		}
	}
	if len(onlineLobbyTabIDs) != len(onlineLobbyTabLabels) {
		t.Fatalf("tab ids %d != tab keys %d", len(onlineLobbyTabIDs), len(onlineLobbyTabLabels))
	}
	for i, id := range onlineLobbyTabIDs {
		if got := tr(id); got != onlineLobbyTabLabels[i] {
			t.Errorf("%s = %q, want %q", id, got, onlineLobbyTabLabels[i])
		}
	}
	for n := 1; n <= 9; n++ {
		if onlinePerkName(n) == tr("rules.perk.unknown") {
			t.Errorf("perk %d has no name", n)
		}
	}
}

// TestI18nLobbyStatusMessagesTranslate checks that lobby toasts from the
// English status channel resolve to ids (trEnglish).
func TestI18nLobbyStatusMessagesTranslate(t *testing.T) {
	en := i18nLoad("en")
	for _, msg := range []string{"DISCONNECTED", "WAITING FOR ANOTHER PLAYER OR AI BOT", "COPIED TO CLIPBOARD!"} {
		found := false
		for _, m := range en {
			if m.plural == nil && m.text == msg {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("no English id for status message %q", msg)
		}
	}
}
