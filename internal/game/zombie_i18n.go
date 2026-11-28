package game

import "strings"

// zombie_i18n.go: display text of the ZOMBIE mode data tables. The tables in
// zombie_defs.go / zombie_shop.go keep language-independent keys (the English
// Name fields double as keys and log text); the text shown on screen comes
// from i18n/en.zombie.json through these helpers, at draw time.

// zombieI18nKey turns a table name into an ID part: "SAVANNA GATE" ->
// "savanna_gate".
func zombieI18nKey(name string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(name)), " ", "_")
}

func zombieKindNameID(k zombieKind) string {
	return "zombie.kind." + zombieI18nKey(k.stats().Name)
}

// displayName is the shown name of a zombie kind (boss bar).
func (k zombieKind) displayName() string { return tr(zombieKindNameID(k)) }

func zombieZoneNameID(z *zombieZoneDef) string { return "zombie.zone." + zombieI18nKey(z.Name) }

// displayName is the shown name of a zone (CITY, SAVANNA, ...).
func (z *zombieZoneDef) displayName() string {
	if z == nil {
		return ""
	}
	return tr(zombieZoneNameID(z))
}

func zombieDoorNameID(d *zombieDoorDef) string { return "zombie.door." + zombieI18nKey(d.Name) }

// displayName is the shown name of a door (SAVANNA GATE, ...).
func (d *zombieDoorDef) displayName() string { return tr(zombieDoorNameID(d)) }

func zombieArenaBlurbID(a *zombieArenaDef) string { return "zombie.arena." + a.ID + ".blurb" }

// displayBlurb is the arena description of the setup screen (the arena name
// is a map name and stays English).
func (a *zombieArenaDef) displayBlurb() string { return tr(zombieArenaBlurbID(a)) }

// zombieModeSegmentLabels: the mode switch of the setup screens.
func zombieModeSegmentLabels() []string {
	return []string{trn("zs.mode.survival_waves", zombieSurvivalWaves), tr("zombie.mode.endless")}
}

var zombieModeLabelIDs = [zombieModeCount]string{"zombie.mode.survival", "zombie.mode.endless"}

func zombieModeDisplay(mode int) string {
	return tr(zombieModeLabelIDs[min(max(mode, 0), zombieModeCount-1)])
}

// zombieMsgIDs: the text of the feedback codes (ZombiePlayerState.Msg).
var zombieMsgIDs = map[int]string{
	zombieMsgBought:     "zshop.msg.bought",
	zombieMsgNoPoints:   "zshop.msg.no_points",
	zombieMsgOwned:      "zshop.msg.owned",
	zombieMsgFull:       "zshop.msg.full",
	zombieMsgNoGun:      "zshop.msg.no_gun",
	zombieMsgClosed:     "zshop.msg.closed",
	zombieMsgBoxBusy:    "zshop.msg.box_busy",
	zombieMsgBoxMoved:   "zshop.msg.box_moved",
	zombieMsgTaken:      "zshop.msg.taken",
	zombieMsgDown:       "zshop.msg.down",
	zombieMsgDoorOpened: "zshop.msg.door_opened",
	zombieMsgDoorLocked: "zshop.msg.door_locked",
	zombieMsgDoorNoPath: "zshop.msg.door_no_path",
}

func zombieMsgDisplay(code int) string {
	if id, ok := zombieMsgIDs[code]; ok {
		return tr(id)
	}
	return ""
}

// zombieTabIDs: shop tab labels; zombieTabLabels stay the widget keys.
var zombieTabIDs = [zombieTabCount]string{"zshop.tab.guns", "zshop.tab.throwables", "zshop.tab.gear", "zshop.tab.supplies"}

func zombieTabDisplayLabels() []string {
	out := make([]string, len(zombieTabIDs))
	for i, id := range zombieTabIDs {
		out[i] = tr(id)
	}
	return out
}

func zombieSlotDisplayLabels() []string {
	return []string{tr("common.off"), tr("zs.slot.human"), tr("zs.slot.bot")}
}

// zombieBotName marks an AI teammate: "NAME (BOT)".
func zombieBotName(name string) string { return trf("zombie.bot_name", "name", name) }

// displayName is the shown shop row name (weapon names stay English).
func (it zombieShopItem) displayName() string {
	switch it.Kind {
	case zombieItemWeapon:
		return weaponDisplayName(it.Value)
	case zombieItemThrowable:
		return trf("zshop.item.throwable", "name", throwableName(it.Value))
	case zombieItemGear:
		return abilityName(it.Value)
	case zombieItemHeal:
		return tr("zshop.item.medkit")
	case zombieItemAmmo:
		return tr("zshop.item.ammo")
	case zombieItemToken:
		return tr("zshop.item.token")
	}
	return ""
}

// displayInfo is the shown shop row description.
func (it zombieShopItem) displayInfo() string {
	switch it.Kind {
	case zombieItemWeapon:
		switch it.Value {
		case weaponBaseballBat:
			return tr("zshop.item.bat.info")
		case weaponLeafBlower:
			return tr("zshop.item.blower.info")
		}
		return tr("zshop.item.weapon.info")
	case zombieItemThrowable:
		return tr("zshop.item.throwable.info")
	case zombieItemGear:
		switch it.Value {
		case abilityKevlar:
			return tr("zshop.item.kevlar.info")
		case abilityBallisticShield:
			return tr("zshop.item.riot_shield.info")
		}
		return abilityDescription(it.Value)
	case zombieItemHeal:
		return tr("zshop.item.medkit.info")
	case zombieItemAmmo:
		return tr("zshop.item.ammo.info")
	case zombieItemToken:
		return tr("zshop.item.token.info")
	}
	return ""
}

// zombieEnglish is the English text of id, for status messages stored in
// shared state (g.multiplayerMessage) that the online screens translate at
// display time with trEnglish.
func zombieEnglish(id string) string {
	if m, ok := i18nLoad("en")[id]; ok && m.text != "" {
		return m.text
	}
	return id
}
