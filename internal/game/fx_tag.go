package game

// FXTag (protocol 31) names the player's shot or throw that created an
// effect: ShooterID is the player (never a double: their effects stay
// untagged), ShotNo the shooter's Player.ShotsFired after the shot (what a
// rocket sets off), ThrowNo the thrower's Player.ThrowsMade after the throw
// (the throwable itself and everything it sets off). The zero tag: not a
// player's shot or throw. An online guest matches the host's effects of its
// own shots and throws against the ones it already showed itself
// (netplay_blast_predict.go).
type FXTag struct {
	ShooterID int `cbor:",omitempty"`
	ShotNo    int `cbor:",omitempty"`
	ThrowNo   int `cbor:",omitempty"`
}

func (t *FXTag) setFXTag(tag FXTag) { *t = tag }
func (t FXTag) fxTag() FXTag        { return t }

// of reports a tag of one of player id's shots or throws.
func (t FXTag) of(id int) bool {
	return id > 0 && t.ShooterID == id && (t.ShotNo > 0 || t.ThrowNo > 0)
}

type fxTagged interface {
	setFXTag(FXTag)
	fxTag() FXTag
}

// tagFXFrom tags list[from:] with tag.
func tagFXFrom[T any, P interface {
	*T
	fxTagged
}](list []T, from int, tag FXTag) {
	if tag == (FXTag{}) {
		return
	}
	for i := from; i < len(list); i++ {
		P(&list[i]).setFXTag(tag)
	}
}

// firstFXTag is the first non-zero tag in list (zero: none).
func firstFXTag[T any, P interface {
	*T
	fxTagged
}](list []T) FXTag {
	for i := range list {
		if tag := P(&list[i]).fxTag(); tag != (FXTag{}) {
			return tag
		}
	}
	return FXTag{}
}

// fxListMarks remembers the lengths of the effect lists a detonation may
// append to (nil lists count as empty), so the new entries can be tagged.
type fxListMarks struct {
	explosions, dynamite, blast, fire, areas int
}

func fxLen[T any](list *[]T) int {
	if list == nil {
		return 0
	}
	return len(*list)
}

func markFXLists(explosions *[]Explosion, dynamite *[]DynamiteEffect, blast *[]BlastEffect, fire *[]FirePatch, areas *[]AreaEffect) fxListMarks {
	return fxListMarks{fxLen(explosions), fxLen(dynamite), fxLen(blast), fxLen(fire), fxLen(areas)}
}

// tag tags everything appended to the lists since the marks.
func (m fxListMarks) tag(tag FXTag, explosions *[]Explosion, dynamite *[]DynamiteEffect, blast *[]BlastEffect, fire *[]FirePatch, areas *[]AreaEffect) {
	if tag == (FXTag{}) {
		return
	}
	if explosions != nil {
		tagFXFrom(*explosions, m.explosions, tag)
	}
	if dynamite != nil {
		tagFXFrom(*dynamite, m.dynamite, tag)
	}
	if blast != nil {
		tagFXFrom(*blast, m.blast, tag)
	}
	if fire != nil {
		tagFXFrom(*fire, m.fire, tag)
	}
	if areas != nil {
		tagFXFrom(*areas, m.areas, tag)
	}
}
