package game

const (
	onlineMapFixed = iota
	onlineMapRandomGM1
	onlineMapRandomGM2
	onlineMapRandomAll
)

const (
	onlineWeaponsAll = iota
	onlineWeaponsOnlyOne
	onlineWeaponsBlocklist
)

func onlineAllWeaponNumbers() []int {
	out := make([]int, 0, 83+len(developedWeaponCatalog))
	for n := 1; n <= 6; n++ {
		out = append(out, n)
	}
	for n := 10; n <= 86; n++ {
		out = append(out, n)
	}
	out = append(out, availableCustomWeaponNumbers()...)
	return out
}

func onlineWeaponModeLabel(v int) string {
	switch v {
	case onlineWeaponsOnlyOne:
		return tr("rules.weapon_mode.only_one")
	case onlineWeaponsBlocklist:
		return tr("rules.weapon_mode.blocklist")
	default:
		return tr("rules.weapon_mode.all")
	}
}

// onlinePerkKeys are the perk name ids (rules.perk.<key>) by perk number.
var onlinePerkKeys = map[int]string{
	1: "none",
	2: "speed",
	3: "jump",
	4: "mini_gun",
	5: "no_recoil",
	6: "blast_shield",
	7: "extra_ammo",
	8: "extra_nades",
	9: "gun_spawn",
}

// onlinePerkName is the display name of a perk (translated).
func onlinePerkName(n int) string {
	if key := onlinePerkKeys[n]; key != "" {
		return tr("rules.perk." + key)
	}
	return tr("rules.perk.unknown")
}

func (g *Game) blockedOnlinePerkCount() int {
	if g == nil {
		return 0
	}
	count := 0
	for n := 1; n < len(g.onlineBlockedPerks); n++ {
		if g.onlineBlockedPerks[n] {
			count++
		}
	}
	return count
}

func (g *Game) blockedOnlineAbilityCount() int {
	if g == nil {
		return 0
	}
	count := 0
	for n := 1; n < len(g.onlineBlockedAbilities); n++ {
		if g.onlineBlockedAbilities[n] {
			count++
		}
	}
	return count
}

func (g *Game) blockedOnlineWeaponCount() int {
	if g == nil {
		return 0
	}
	count := 0
	for _, n := range onlineAllWeaponNumbers() {
		if n > 0 && n < len(g.onlineBlockedWeapons) && g.onlineBlockedWeapons[n] {
			count++
		}
	}
	return count
}
