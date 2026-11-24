package game

import (
	"strings"
	"testing"
)

// Every ID built from a data key in the arsenal screens (loadout, gun library,
// abilities, perks, throwables, powerups, generic weapon names) has English
// text in i18n/en.arsenal.json.
func TestI18nArsenalDerivedIDsExistInEnglish(t *testing.T) {
	en := i18nLoad("en")
	if en == nil {
		t.Fatal("no English table")
	}
	var ids []string
	add := func(id string) { ids = append(ids, id) }
	for _, a := range selectableAbilityNumbers() {
		key := abilityKey(a)
		if key == "" {
			t.Fatalf("ability %d has no i18n key", a)
		}
		add("ability." + key + ".name")
		add("ability." + key + ".desc")
		if a != abilityNone && a != abilityRandom {
			add("ability." + key + ".short")
		}
	}
	for _, a := range realAbilityNumbers() {
		if abilityKey(a) == "" {
			t.Fatalf("ability %d has no i18n key", a)
		}
	}
	add("ability.generic.name")
	for n := 1; n <= 9; n++ {
		if perkKeys[n] == "" {
			t.Fatalf("perk %d has no i18n key", n)
		}
		add("perk." + perkKeys[n] + ".desc")
	}
	for kind := 0; kind < throwableTypeCount; kind++ {
		if throwableKeys[kind] == "" {
			t.Fatalf("throwable %d has no i18n key", kind)
		}
		add("throw." + throwableKeys[kind] + ".name")
	}
	for kind := 0; kind < powerupKindCount; kind++ {
		if powerupKeys[kind] == "" {
			t.Fatalf("powerup %d has no i18n key", kind)
		}
		add("pwr." + powerupKeys[kind] + ".name")
		add("pwr." + powerupKeys[kind] + ".desc")
	}
	add("pwr." + powerupKeys[powerupAkimbo] + ".short")
	add("pwr." + powerupKeys[powerupBallisticShield] + ".short")
	for _, id := range weaponNameIDs {
		add(id)
	}
	for _, tab := range organizedGunLibraryTabs {
		add(tab.label)
	}
	ids = append(ids, loadoutTabLabelIDs...)
	ids = append(ids, gunLibraryViewLabelIDs...)
	if len(loadoutTabLabelIDs) != len(loadoutTabLabels) || len(gunLibraryViewLabelIDs) != len(gunLibraryViewLabels) {
		t.Fatal("tab keys and label ids differ in length")
	}
	for _, id := range ids {
		if _, ok := en[id]; !ok {
			t.Errorf("%s has no English text", id)
		}
	}
}

// The English text of the arsenal strings is unchanged by the extraction.
func TestI18nArsenalEnglishText(t *testing.T) {
	checks := map[string]string{
		abilityName(abilityTripleJump):                 "TRIPLE JUMP",
		abilityShortName(abilityBallisticShield):       "B.SHIELD",
		abilityName(abilityRandom):                     "RANDOM",
		abilityName(99):                                "ABILITY",
		powerupName(powerupSlowMo):                     "SLOW-MO",
		powerupShortName(powerupBallisticShield):       "SHIELD",
		throwableDisplayName(ThrowableStielhand):       "GERMAN M24",
		weaponDisplayName(8):                           "Colt M1911A1 (Infinite Ammo)",
		weaponDisplayName(weaponBaseballBat):           "Baseball Bat",
		perkDescription(9):                             loadoutPerkInfo[9],
		throwableLoadoutDescription(ThrowableDynamite): "Explosive. Fuse 1.7 s, blast radius 200, push 70.",
	}
	for got, want := range checks {
		if got != want {
			t.Errorf("got %q want %q", got, want)
		}
	}
	for kind := 0; kind < throwableTypeCount; kind++ {
		if throwableDisplayName(kind) != throwableName(kind) {
			t.Errorf("throwable %d: %q vs %q", kind, throwableDisplayName(kind), throwableName(kind))
		}
		if throwableBehaviorDisplay(kind) != throwableBehaviorLabel(kind) {
			t.Errorf("throwable %d behaviour: %q vs %q", kind, throwableBehaviorDisplay(kind), throwableBehaviorLabel(kind))
		}
	}
	for n := 1; n <= 9; n++ {
		if perkDescription(n) != loadoutPerkInfo[n] {
			t.Errorf("perk %d: %q vs %q", n, perkDescription(n), loadoutPerkInfo[n])
		}
	}
	if line := weaponStatsLine(weaponBaseballBat); !strings.HasPrefix(line, "Melee, ") {
		t.Errorf("bat stats line %q", line)
	}
}
