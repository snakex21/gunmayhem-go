# Localization

Gun Mayhem (Go port) ships its menus, HUD and messages in about 30 languages.
**All translations except English were written by an AI model.** They aim
for short, natural game-UI wording, but they may contain mistakes. Fixes from
native speakers are very welcome: edit the language file (see below) and run
the checks.

## Files

| Path | What |
| --- | --- |
| `internal/game/i18n/en.json`, `en.<domain>.json` | English source text (split by screen domain: core, custom, arsenal, online, lobby, zombie, campaign; merged by the loader) = the list of all string IDs |
| `internal/game/i18n/<code>.json` | One file per language (same IDs) |
| `internal/game/i18n/glossary/<code>.md` | Per-language glossary of game terms (lives, round, perk, ability, gear, throwable, host, guest, invite code, wave, shop, mystery box, ...) |
| `internal/game/i18n.go` | Lookup (`tr`, `trf`, `trn`), plural rules |
| `internal/game/i18n_langs.go` | Language list: code, own name, script, RTL |
| `internal/game/i18n_font.go` | Font fallback chains, Arabic right-to-left runs |
| `internal/game/uifonts/i18n/` | Embedded font subsets + their OFL licences |
| `scripts/i18nfonts/` | Regenerates the font subsets |

Language codes: `en ar bg zh-Hans zh-Hant cs da nl fi fr de el hu id it ja ko
no pl pt-PT pt-BR ro ru es es-419 sk sv th tr uk vi`.

## Format

A language file is a flat JSON object `"id": "text"`. IDs are grouped by
screen prefix (`main.`, `opt.`, `cust.`, `lo.`, `ob.`, `on.`, `zs.`, `camp.`,
`lib.`, `pause.`, `res.`, `cred.`, `hud.`, `common.`, ...).

- **Placeholders** `{name}` are filled by the code; keep every placeholder of
  the English text (order may change).
- **Plurals**: counted text is an object of CLDR plural categories, e.g.
  English `{"one": "{n} LIFE", "other": "{n} LIVES"}`. Each language gives
  the categories it uses: Polish `one/few/many`, Russian and Ukrainian
  `one/few/many`, Czech and Slovak `one/few/other`, Romanian `one/few/other`,
  Arabic `zero/one/two/few/many/other`, Japanese/Chinese/Korean/Thai/
  Vietnamese/Indonesian only `other`, most others `one/other`.
- Missing IDs fall back to English, then to the ID itself.
- Keep the style of the English UI: short, upper case where English is upper
  case (languages without letter case just write normally).
- **Thai** has no spaces between words. Put U+200B ZERO WIDTH SPACE between
  words or phrases of long Thai text so it can wrap; it is invisible.
- Weapon proper names (e.g. "Colt M1911A1"), the GUN MAYHEM logo, the debug
  overlays (F1, F6) and `network.log` stay English on purpose. Text inside the
  original Flash raster art is not translated.

## Adding or fixing a language

1. Edit `internal/game/i18n/<code>.json` (new language: merge `en.json` and all `en.*.json` into one file, add an
   entry to `i18nLanguages` in `i18n_langs.go` with its own name and script).
2. Regenerate the font subsets when you used characters that are not yet in
   them (the glyph test tells you):

   ```
   pip install fonttools
   go run ./scripts/i18nfonts -src <dir with the full fonts>
   ```

   The full fonts are the variable TTFs from https://github.com/google/fonts
   (`ofl/robotocondensed`, `ofl/notosansjp`, `ofl/notosanskr`,
   `ofl/notosanssc`, `ofl/notosanstc`, `ofl/notosansthai`,
   `ofl/notosansarabic`). The script instances them (bold / semibold,
   condensed width for Thai and Arabic) and keeps only the used characters,
   with all OpenType layout features for shaping. Equivalent manual command:

   ```
   py -m fontTools.varLib.instancer NotoSansThai[wdth,wght].ttf wght=700 wdth=80 -o inst.ttf
   py -m fontTools.subset inst.ttf --text-file=chars.txt --layout-features=* --no-hinting --desubroutinize --output-file=NotoSansThai-Bold.ttf
   ```

3. Run the checks:

   ```
   go vet ./...
   go test ./internal/game -run I18n
   ```

   They verify that every ID used in the code has English text, that every
   language only uses English IDs with the same placeholders and the plural
   forms its rules need, that every character has a glyph (no boxes), and
   that no screen cuts more labels with "..." in a language than in English
   (the UI kit first shrinks a label that does not fit by up to 22%, then
   shortens it).

4. Look at the screens: `GUNMAYHEM_ART_SHOTS=<dir> GUNMAYHEM_I18N_SHOTS=pl,de go test ./internal/game -run XXX`
   writes screenshots of the main screens in the listed languages.

## Translator notes (shared decisions for all languages)

- **DUCK SURVIVAL** (Custom Game mode, `cust.mode.*`, `camp.mode.survival`):
  survive against waves of enemy **ducks** (the animal; the duck enemies of the
  original Gun Mayhem). Not "dodging" or crouching.
- **ENEMY RETURNS** (`camp.row.returns`, EXTRA briefing): how many times the
  enemies respawn in the mission (enemy respawn count).
- **HUMAN** (`camp.card.human`, `lo.human`): a human player, as opposed to an
  AI bot.
- **EASY / MODERATE / HARD AI** (GM2 mission titles): bot difficulty levels;
  use the same difficulty words as the AI difficulty options in Custom Game.
- **Weapon names**: real model names stay (Colt M1911A1, KS-23, HIMARS,
  Javelin, MG42, ...). Generic nouns are translated: baseball bat, harpoon gun,
  leaf blower (`weapon.baseball_bat.name`, `weapon.harpoon_gun.name`,
  `weapon.leaf_blower.name`). Grenade model designations stay in Latin script
  in every language (F-1, M24, MK 2, RGD-5); only an added country/word may be
  translated.
- **Perks** (`perk.*`, `rules.perk.*`): GUN SPAWN = you respawn holding a
  random gun instead of the starting handgun ("spawn with a gun"; not "gun
  birth"). MINI GUN = one in three crate pickups becomes the minigun (the
  weapon; write it as the normal word for "minigun" in the language, same
  word everywhere). EXTRA NADES = +2 throwables per spawn.
- **Kill-feed verbs** (`killfeed.*`, short, one word if possible, shown as
  "KILLER verb VICTIM"): KILLED = normal knock-off; CHEAPSHOT'd = the victim
  was killed within 4 seconds of respawning (spawn kill, "cheap shot");
  EXPLODED = the victim died from a grenade/explosion hit; GREEDYKILLED =
  the victim was killed while carrying a gun just grabbed from a crate
  (punished for being greedy).
- **Short badges stay verbatim**: `P{n}`, `P{id}`, `R{n}`, `H{humans}/{max}`,
  `AI`, `NET`, `X2`. They are tags, not words.
- **Fixed keyboard keys stay as printed on the key**: ESC, ENTER (as a key),
  TAB, F1-F12, PAGE UP, PAGE DOWN, Q / E.
- **Player controls are translated** with the same words as Options > CONTROLS
  (`ctl.*`): UP, DOWN, LEFT, RIGHT, SHOOT, GRENADE, ABILITY. This covers
  "DOWN: OPEN DOOR" (press your DOWN control), the zombie shop hint
  ("UP/DOWN pick ... SHOOT buy") and menu hints such as "LEFT / RIGHT switch".
- **DOWN as a state** (`zhud.down_timer`, `zombie.player_down`,
  `zshop.msg.down`) means a zombie-mode player who was knocked down and waits
  for a revive ("downed"); it is not the DOWN control.
- Button names quoted inside sentences (JOIN, COPY LINK, READY, ...) and option
  values cited in info texts (AUTO, SHARP, FIT, ...) use exactly the
  translation of that button/option.

The tests also check that no word mixes Latin letters with another script
(typos like "吹き飛baし") and that the badges and fixed keys above are kept.

## Fonts

| Script | Font | Licence |
| --- | --- | --- |
| Latin (incl. Polish, Czech, Turkish, Romanian, Vietnamese, ...) | Barlow Condensed | SIL OFL 1.1 |
| Cyrillic, Greek | Roboto Condensed | SIL OFL 1.1 |
| Japanese, Korean, Chinese (Simplified, Traditional) | Noto Sans JP / KR / SC / TC | SIL OFL 1.1 |
| Thai | Noto Sans Thai (condensed) | SIL OFL 1.1 |
| Arabic | Noto Sans Arabic (condensed) | SIL OFL 1.1 |

The licences are in `internal/game/uifonts/i18n/OFL-*.txt` and ship in the
portable package as `assets/fonts/*-OFL.txt`. Text is drawn with Ebitengine
`text/v2` (go-text HarfBuzz-style shaping), so Thai marks and Arabic joining
forms are shaped correctly. The original HUD font (Tw Cen) is kept for the
scripts it covers; other scripts use the UI font chain.

## Arabic (right to left)

Arabic text is shaped right to left; embedded Latin words and numbers are
laid out as left-to-right runs inside the right-to-left line (a simplified
bidi algorithm: neutral characters between two Latin/number characters stay
with them, otherwise they follow the Arabic text). Labels laid out in a box
(buttons, list rows, paragraphs) are right-aligned.

Limitation: the screen layout itself is not mirrored (lists, tabs, back
button and the HUD keep their left-to-right positions).
