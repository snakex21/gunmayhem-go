package game

import "testing"

// Every ID the ZOMBIE mode builds from its data tables (zombie_i18n.go) has
// English text; literal tr("...") IDs are covered by
// TestI18nCodeIDsExistInEnglish.
func TestI18nZombieGeneratedIDsExist(t *testing.T) {
	en := i18nLoad("en")
	check := func(id string) {
		t.Helper()
		if _, ok := en[id]; !ok {
			t.Errorf("zombie: %q has no English text", id)
		}
	}
	for k := zombieKind(1); k < zombieKindCount; k++ {
		check(zombieKindNameID(k))
	}
	for i := range zombieArenas {
		a := &zombieArenas[i]
		check(zombieArenaBlurbID(a))
		for zi := range a.Zones {
			check(zombieZoneNameID(&a.Zones[zi]))
		}
		for di := range a.Doors {
			check(zombieDoorNameID(&a.Doors[di]))
		}
	}
	for _, id := range zombieModeLabelIDs {
		check(id)
	}
	for _, id := range zombieTabIDs {
		check(id)
	}
	for code := zombieMsgBought; code <= zombieMsgDoorNoPath; code++ {
		id, ok := zombieMsgIDs[code]
		if !ok {
			t.Errorf("zombie: message code %d has no ID", code)
			continue
		}
		check(id)
	}
	for _, id := range []string{
		"zr.col.points", "zr.col.kills", "zr.col.headshots", "zr.col.downs", "zr.col.revives",
		"zs.msg.configure_session", "zr.msg.disconnected", "zr.msg.match_over",
	} {
		check(id)
	}
}

// The English display text of the data tables is unchanged by the move to
// IDs (names and descriptions the shop showed before).
func TestI18nZombieEnglishText(t *testing.T) {
	prev := currentLanguage()
	setLanguage("en")
	defer setLanguage(prev)
	for _, it := range zombieShopTab(zombieTabSupplies) {
		want := map[int]string{zombieItemHeal: "MEDKIT", zombieItemAmmo: "AMMO REFILL", zombieItemToken: "REVIVE TOKEN"}[it.Kind]
		if got := it.displayName(); got != want {
			t.Errorf("supply item %d: %q, want %q", it.Kind, got, want)
		}
		if it.displayInfo() == "" {
			t.Errorf("supply item %d has no info", it.Kind)
		}
	}
	for tab := 0; tab < zombieTabCount; tab++ {
		for _, it := range zombieShopTab(tab) {
			if it.displayName() == "" || it.displayInfo() == "" {
				t.Errorf("shop item %d (tab %d): empty name or info", it.ID, tab)
			}
		}
		if got := zombieTabDisplayLabels()[tab]; got != zombieTabLabels[tab] {
			t.Errorf("tab %d: %q, want %q", tab, got, zombieTabLabels[tab])
		}
	}
	if got := zombieBoss.displayName(); got != zombieStats[zombieBoss].Name {
		t.Errorf("boss name %q", got)
	}
	for i := range zombieArenas {
		a := &zombieArenas[i]
		for zi := range a.Zones {
			if got := a.Zones[zi].displayName(); got != a.Zones[zi].Name {
				t.Errorf("zone %q shows %q", a.Zones[zi].Name, got)
			}
		}
		for di := range a.Doors {
			if got := a.Doors[di].displayName(); got != a.Doors[di].Name {
				t.Errorf("door %q shows %q", a.Doors[di].Name, got)
			}
		}
	}
	if got := zombieMsgDisplay(zombieMsgNoPoints); got != "NOT ENOUGH POINTS" {
		t.Errorf("message: %q", got)
	}
	if got := trn("zhud.zombies_left", 7); got != "7 ZOMBIES LEFT" {
		t.Errorf("zombies left: %q", got)
	}
}
