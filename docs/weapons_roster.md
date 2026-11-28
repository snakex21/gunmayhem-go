# Weapons roster: second added arsenal and near-duplicate review

Code: `internal/game/arsenal2_defs.go` (numbers, rules), `arsenal2_combat.go`
(gameplay), `arsenal2_visuals.go` (procedural art), `arsenal2_ai.go` (bots),
`developed_weapon_identity.go` (near-duplicate tweaks). Tests:
`arsenal2_test.go`, `developed_weapon_identity_test.go`.

Units: the game runs at 30 ticks per second. Damage is knockback: one impulse
`F` slides a target about `F / (1 - 0.93) = 14.3 F` px. "Push per tick" is
the sustained push of a held weapon (a starter pistol sustains about 1.0-1.6,
an assault rifle about 5.5; walking against a push gives 0.64).

## The package

| Item | Kind | Numbers | Notes |
|---|---|---|---|
| HARPOON GUN (179) | crate weapon, two-handed | 3 hooks, fire delay 40, direct push 3, recoil 2.5, bolt speed 22 (flat) | A hit **pulls** the victim toward the shooter: impulse `(distance - 70) * 0.07`, clamped 7..23 (it stops about 70 px from the shooter; 23 is about 330 px), plus a 4.5 hop (more when the shooter stands higher, up to +6). The rope is drawn in code and is cut when the shooter dies. The reel scales with the hook's firepower (DOUBLE KNOCKBACK, campaign firepower). The bolt stops on platforms, so it never hooks through level geometry. ANCHOR blocks the pull, HEAVY / LIGHT scale it, the one-hit SHIELD absorbs it, the shield powerup bubble leaves 1/3. It hooks a BALLISTIC SHIELD (and the campaign shield-bearer's plate) and reels the bearer in: the harpoon is the shield counter. Replaces the old plain-bolt harpoon (1 round, push 78). |
| LEAF BLOWER (232) | crate weapon, two-handed | 180 ticks of fuel (6 s), cone 280 px long, about 23 degrees half-angle | Hold: per-tick push 2.2 at the nozzle, falling to 0.15 at the end of the cone, plus 0.10 lift (from 80 px a standing target slides ~400 px; a walker is pushed back within ~230 px and only gains ground at the end of the stream; see "Fire weapons and the leaf blower" below). A blown player shows wind streaks and leaves (`WindTime`/`WindDir`, synced). Wind is not a "hit" (no hit counter, and the one-hit SHIELD never spends itself on wind: `Player.windDVX/DVY`) but it credits a ring-out. Throwables in the cone get +1.1 (x 0.4..1) horizontal per tick and float; launcher grenades too; incoming rockets (RPG, PIAT, Javelin, ...) are **turned around** and become the blower's. Zombie mode: it pushes zombies (with its own wind share, not their bullet knockback resistance) and staggers them, but deals no damage (crowd control); campaign enemies are pushed without a hit flash or HP loss. The campaign shield-bearer's plate halves it. Never through a platform (line of sight from the nozzle). |
| BASEBALL BAT (233) | starter option and crate pickup, one-handed melee | push 26 plus a 4.5 pop-up, one swing every 15 ticks (2/s), reach 66 px in front, 80 px tall | DOUBLE KNOCKBACK doubles it (also the blower and the harpoon reel). Hits everyone in reach once per swing (1.7 push per tick sustained: the top of the starter band, but only up close). A starter bat never breaks; a crate bat lasts 20 swings. Bats grenades back (speed 15, lift 7, the grenade becomes the batter's) and reflects rockets in reach. Into a raised BALLISTIC SHIELD: 50%; into the campaign shield-bearer's plate: 50% and no hit. Never through a platform. Zombie mode: +16 bonus damage per hit (a wave-1 walker, 40 HP, drops in one swing). No muzzle flash. |
| BALLISTIC SHIELD | gear (ability 13) and crate powerup (kind 8) | front bullets 22%, run x0.90, jump x0.93 | Always raised, no key. In front with one-handed weapons (pistols, the bat), **on the back** with every two-handed weapon and during AKIMBO; it comes back to the front when the player is on a pistol or the bat again. A covered hit is mostly horizontal (steeper than about 50 degrees from above is not covered) and comes at the shield's side. Bullets, pellets, bolts and flares (no ignition) are covered; the de-materializer's instagib kill, explosions, fire, gas, the blower and the harpoon are not. Zombie claws into the shield: half damage, 40% push. Drawn in code like the campaign shield-bearer's plate; it does not replace the hat. The crate pickup lasts until death. |
| AKIMBO | crate powerup (kind 7) | 360 ticks (12 s) | Dual handguns: the fire delay is halved (rounded up), shots alternate between the two guns, and the off-hand gun has its own magazine (so the reload count stays the same). A source handgun can fire its second gun while the first one's shot timeline plays (never during a reload); that shot ejects its own casing. A new gun always starts on the main hand. With any non-pistol (a two-handed pickup or the bat) the effect is **suspended while the timer keeps running**; back on a pistol it resumes if time is left. Both hands are busy, so a BALLISTIC SHIELD goes on the back. |
| SLOW-MO | crate powerup (kind 9), Chaos event SLOW-MO EVERYONE | 150 real ticks (5 s) at half speed | The **whole match** runs at 50 %: every player including the picker, bots, bullets, grenades, knockback, zombies, campaign enemies and effects. Another pickup while active restarts the 5 s (never slower than half). Feedback: a cool grey-blue tint with a blue vignette, a top-centre SLOW-MO timer bar, gameplay sounds played at 72 % speed (lower pitch) and a deep half-speed EMP cue on pickup. Details below. |
| THERMAL GOGGLES vs invisibility | existing gear | bots: 420 px (normally 135) | A thermal viewer (online: each guest for itself; local: when there is one human) sees invisible enemies as a faint orange heat **outline**, not a silhouette. On a shared local screen with several humans, a thermal wearer marks invisible enemies with a small heat ripple in the wearer's colour (like the smoke chevrons). Bots with thermal goggles detect invisible players at 420 px. |

The new powerups only spawn when the developed arsenal is in the match's crate
pool (Custom Game, EXTRA campaign missions with powerups on): after the source
roll, 3 in 10 spawns become AKIMBO, BALLISTIC SHIELD or SLOW-MO (1 in 10
each). The GM1 campaign keeps the exact source roll. Zombie mode has no
powerups (and does not sell SLOW-MO), but the effect works there when
triggered.

### SLOW-MO (`slowmo.go`, `slowmo_visuals.go`)

* Update keeps its fixed 30 TPS; the gameplay simulation (the arena step and
  the match rules around it: zombie input masks/box, zombie waves, win
  checks) advances through a step accumulator. While slowed every real tick
  adds 0.5 and a sim step runs when it reaches 1, so the game simulates
  every other tick. Nothing scales velocities or timers by hand: physics,
  AI and balance are bit-identical per sim step (a test checks that 2N slowed
  ticks equal N normal ticks, knockback and a bullet hit included). Menus,
  the pause screen, the zombie shop UI and the network run at the real rate;
  the 5 s are counted in real gameplay ticks (pause stops them).
* Input: a key (or remote input frame) seen on a skipped tick is latched
  and OR-ed into the next sim step, so a tap between two steps is never
  lost. A release and re-press within one sim step (66 ms) collapse into one
  press.
* Render interpolation draws between the last two sim steps (a skipped tick
  restores the previous capture) with `alpha = phase + f * 0.5`, so motion
  stays smooth at 60/144 Hz.
* Chaos timers, powerup/crate timers and the zombie wave timers are sim
  timers: they also run at half speed. Once the match is decided (GameWin /
  team win) the slow motion ends, so the win screen runs at normal speed.
* Only sounds emitted inside a sim step are slowed; menus, the pause screen
  and the zombie shop keep their normal sound.

### Online (protocol 26)

`netSnapshot.SlowMoTicks` / `SlowMoAcc` (the host clock after the tick,
bounded by `validSimClock`), powerup kind 9, Chaos event 45 and
`netSFXEvent.Rate` (only the two SLOW-MO rates are accepted; anything else
plays at normal speed).
On a skipped tick the host does not advance the guest's `InputAck` (the
consumed frame is latched, not simulated yet). The guest replays its
unacknowledged frames from the clock of the host's last sim step, OR-ing
them in the same groups, and draws an incomplete group as a partial step,
so its character still moves every real tick. The start of a slow motion
cannot be predicted (frames already shown at full speed): that one
correction is blended while the character holds still, never pulled
backwards. Predict harness (`TestPredictionSlowMoUnderLatency`, three
windows, one refreshed): no snaps or backward steps; start corrections LAN
11.6 px, RTT 80 ms 26 px, RTT 150 ms 34 px. In a steady slow motion the
corrections are LAN 0.65 px, RTT 80/150 ms with 30 ms jitter 5.4/6.7 px
(jumping included; normal speed with jumps: 8.2 px).

### Bots

* Bat: approach to about 30 px (edge limit 90 px instead of 200), swing only
  when the target is inside the bat's reach, turn around on a target right
  behind.
* Blower: keep about 95 px, blow when a target is in the cone, and also at
  incoming enemy grenades and rockets even without a target.
* Flamethrowers: keep about 130 px and only open fire at a target within
  290 px and 70 px of their own height (`ai_fire_discipline.go`), in bursts
  when the tank is endless.
* Burning: from skill 0.3 bots pat the fire down by jumping, from 0.5 they
  also steer away from an edge (`aiHandleBurning`), and every bot walks out
  of (and around) Molotov fire.
* Harpoon: keep about 230 px, never hook under 120 px; the last hook only
  across a gap (a likely ring-out).
* A bot with a raised shield closes in to about 100 px and turns to face a
  projectile about to hit its unprotected back.
* Against a raised shield, a bot with a bullet weapon jumps over the bearer
  (only when there is ground behind it) and scores throwables higher ("throw
  over it").
* AKIMBO and shield powerups are picked up like any powerup.

### Zombie shop

| Item | Price | Tab |
|---|---|---|
| Baseball Bat | 450 | GUNS |
| Leaf Blower | 700 | GUNS (bots never buy it: no damage; holds walkers off and staggers them) |
| BALLISTIC SHIELD | 1100 | GEAR |

The harpoon is box-only (reeling zombies in is rarely wanted). AKIMBO is not
sold: a timed powerup would run out during the break.

### Online (protocol 24)

New synced `Player` fields: `AkimboTime`, `AkimboHand`, `ShieldGearPickup`,
`ShieldGearSpark`, `MeleeSwing`, `BlowerTime`, `WindTime`, `WindDir`, `HarpoonTether`,
`HarpoonTetherID`; host-only (`net:"-"`): `MeleeHitPending`, `BlowerPulse`.
`Bullet.ShooterID` (the rope anchor). New enum values: projectile kinds
`Harpoon` / `Gust`, ability 13, powerup kinds 7-8, weapons 232-233 (so the
`OnlineBlockedWeapons` / `OnlineBlockedAbilities` arrays grew). No new
snapshot list. `validateNetSnapshot` bounds every new field, the powerup kinds
and the projectile kinds. The rope, the swing and the gust are drawn from
synced state. The harpoon itself is an ordinary bullet, so render
interpolation covers it (a new harpoon snaps, then slides), and the reel is a
velocity change, so a reeled player keeps being interpolated.

## Play-test v0.17 weapon fixes (sizes, nail, Javelin top attack, SMG sounds)

No wire change (protocol untouched), no source weapon stats, sprites or
sounds changed.

### Sizes and grips

Reference: in the source art an AK-47 is about the character's height (110
px sprite, 88 px in game at player scale 0.8), so added weapons keep that
toy-like ratio, not life size. `customWeaponScaleOverrides`
(`developed_weapons.go`) scales the sprite; the grip origin is a fraction of
the sprite, and the WeaponPose / muzzle of `developed_weapon_fit.go` were
rescaled around the grip (support hand and flash on the same sprite pixel,
bore on the -38 bullet line). Sizes are the opaque sprite before / after.

| # | Weapon | Scale | Opaque px before | after | Why |
|---|---|---|---|---|---|
| 181 | Flare Gun | .70 -> .50 | 52x42 | 37x30 | a flare pistol is no longer than a big service pistol |
| 117 | Skorpion vz. 61 | 1 -> .70 | 85x47 | 60x33 | 27 cm with the stock folded: shorter than the MP5K (72 px) |
| 118 | PP-2000 | 1 -> .80 | 83x49 | 66x39 | 34 cm: about an MP5K |
| 187 | M2 Flamethrower | fit -> .80 fit | 129x41 | 103x33 | the gun group about an AK's length (the tanks are not drawn) |
| 188 | Flammenwerfer 35 | fit -> .80 fit | 130x39 | 104x31 | same ("35" in the feedback is this one) |
| 189 | Portal Gun | fit -> .86 fit | 122x43 | 105x37 | a little shorter than a rifle |
| 178 | Compound Bow | 1 -> 1.20 | 55x66 | 66x79 | held at arm's length (grip hand ShootX 6 -> 30), draw hand on the nock; when idle the second hand holds the riser instead of floating in front (`updateSourceVisualState`) |

Contact sheet: `GUNMAYHEM_ART_STEP=scale GUNMAYHEM_ART_SHOTS=<dir> go test
./internal/game -run XXX` (`weapon_scale_shots_test.go`: idle and aiming
poses, both facings, next to source references, plus the nail round).

### Nail Gun round

The Nail Gun fired the arrow/bolt sprite. Its round is now a toon steel nail
(`nailArt`, `arsenal2_visuals.go`, about 24x8 px). A nail is told apart from
an arrow by the synced `Bullet.Gravity` (`nailGunGravity` = .03, no other
bolt is that flat), so every screen draws it without a new wire field.

### Javelin top attack (`javelin_top_attack.go`)

The Javelin used to steer straight at its target after a short climb (and
on the stacked GM maps the soft launch often struck the platform above).
Now, after the 10-tick soft launch, it flies one of two profiles:

* **Top attack** (target 120+ px away horizontally on the first guided tick,
  open sky): it climbs toward a waypoint 170 px over the target's chest, one
  dive run short of it, then pitches over and dives (about 52 degrees) in a
  straight, committed line at where the target will be if it keeps its
  speed. The climb re-checks the path (14 px clearance from every platform)
  each tick and lowers the arc under a ceiling (22 px steps, at least 80 px
  of room). A dive that misses the body strikes the floor with a shaped
  charge: 45 % of the blast radius (225 -> 101 px). A committed dive shows
  an amber impact ring where it will land.
* **Direct attack** (the old guided flight with its 130 px committed
  terminal phase): close targets, no room for the arc (low ceiling, roofed
  target, missile under the target's floor), and a soft launch that would
  strike a platform levels off and flies direct.

Flight times on a flat map: 1.0 s at 300 px, 1.3 s at 500 px, 1.6 s at 700
px. Standing targets (`TestJavelinTopAttackDodgeable`, 10 trials each):

| Target | 150 px (direct) | 300 px | 500 px |
|---|---|---|---|
| standing | 10 | 10 | 10 |
| running away | 10 | 10 | 10 |
| starts running at the tip-over | 10 | 0 | 0 |
| turns back at the tip-over | 7 | 0 | 0 |
| zigzag + hop (logged) | 10 | 10 | 0 |
| jump at 110 px (logged) | 10 | 0 | 0 |

On all 22 source maps (every pair of platforms >= 200 px apart, standing
target, `TestJavelinOnSourceMaps`): 644 shots, 417 hits (78 by top attack,
339 direct; before: 220 hits, most misses were the launch striking the
platform above). The source maps stack platforms ~90 px apart, so the top
attack only flies under open sky; it never missed there.

Online: the profile is host state (unexported `Bullet.seekMode`). Guests
draw the host's missile from the snapshot; a guest's own shot is predicted
by its local copy running the same code against the drawn players until the
host's missile reaches the playout (`netShotHandover`, unchanged). The
impact ring uses only synced position and velocity.

### Unsuppressed firearm reports

The Annihilator (230), M3 Grease Gun (214), Type 100 (217), SMG 08/18 (223,
"PM 08/18") and the other early automatics shared a 60 ms click at 0.36 peak
(-25.6 dB RMS; a source SMG report is about -4 dB and plays on the
half-volume path), which sounded suppressed. The added pistols and assault
rifles shared a 0.18-peak shot (-26.7 dB); the historical pistol and shotgun
reports were low-passed and started 128 / 147 ms late (energy onset; the
shot itself about 165 / 140 ms in). `scripts/punch_gun_sounds.py` now builds
every added firearm report from the recordings in `scripts/sound_sources`
(not shipped) plus generated layers, starting at the shot. Sources, authors
and licences: `assets/custom/sounds/LICENSES.txt`; the two freesound CC0
recordings ("Thompson SMG Shot" by wadaltmon, 258198, and "smgshoot2.wav" by
tehlordoswag420, 249779) were downloaded as HQ previews for this pass.

"In match" = RMS of the first 150 ms + the mix path (generated reports: loud
path, gain 1; trim-only reports keep the developed 1.85 lift; a source SMG
on its half-volume path is -10.6 dB). Onset = 2 ms energy reaching 25 % of
its maximum; ">2 kHz" = FFT energy share above 2 kHz in the first 150 ms (the test uses a one-pole high-pass, so its numbers differ).

| File | Weapons | Before (in match / >2 kHz / onset) | After | Built from |
|---|---|---|---|---|
| `dev_smg_45.wav` | 214, 230 (.45 ACP) | -20.3 dB / 59 % / 12.7 ms (old click) | -11.0 dB / 13 % / 0 ms | Thompson crack + smgshoot2 shot |
| `dev_smg_9mm.wav` | 194, 195, 196, 197, 202, 212, 217, 223 | same click | -11.2 dB / 20 % / 0 ms | Thompson crack + smgshoot2 + gunfire |
| `dev_rifle_auto.wav` | 211, 213, 222 and every added rifle without its own report | -21.4 dB / 15 % / 0 ms (n4 shot) | -11.0 dB / 44 % / 0 ms | n4 shot |
| `dev_pistol_9mm.wav` | added pistols 98-102, 105-110 | -21.4 dB / 15 % / 0 ms (n4 shot) | -12.8 dB / 37 % / 0 ms | n4 shot |
| `dev_pistol_45.wav` | 103, 104 | same | -11.4 dB / 19 % / 0 ms | n4 shot + smgshoot2 |
| `dev_pistol_magnum.wav` | 111, 112 | same | -11.0 dB / 9 % / 0 ms | n4 shot + smgshoot2 boom |
| `dev_historical_pistol.wav` | 190, 206, 207, 216, 219, 231 | -21.0 dB / 0 % / 128 ms | -11.0 dB / 23 % / 0 ms | cz (CC BY 3.0) + n4 crack |
| `dev_historical_shotgun.wav` | 204, 229 | -14.7 dB / 17 % / 147 ms | -11.0 dB / 16 % / 0 ms | shotty (CC BY 3.0) + n4 crack |
| `dev_historical_lmg.wav` | 198-201, 203, 220, 221 | -11.2 dB / 11 % / 9.4 ms | -11.0 dB / 14 % / 0 ms | KuraiWolf LMG (CC BY 4.0) + n4 crack |
| `dev_historical_rifle.wav` | 191, 205, 215, 227, 228 | -10.2 dB / 28 % / 46 ms | -10.1 dB / 27 % / 0 ms | onset trim only |
| `dev_sks.wav` | 208-210, 218, 224-226 | -11.7 dB / 34 % / 45 ms | -11.7 dB / 33 % / 0 ms | onset trim only |
| `dev_musket.wav` | 182, 193 | -7.3 / -4.1 dB / 6 % / 101 ms | -7.3 / -4.1 dB / 6 % / 0 ms | onset trim only (black powder stays the loudest) |

The added SMGs without their own report reuse the source `smg3.wav`, the
added shotguns the source shotgun reports; the source Thompson (22) keeps
its `smg4.wav`, and no source sound changed. Only the integrally suppressed
AS Val (139) keeps the source `silenced1.wav`.
`TestAddedFirearmReportsAreUnsuppressed` checks every added pistol, SMG,
rifle, sniper, shotgun and machine gun: within 6 dB of a source SMG in the
match, more than 8 % above 2 kHz (musket excepted) and an onset within 5 ms.
The generated files are 30-53 KB each (`dev_auto_rifle.wav` and
`dev_firearm.wav` moved to `scripts/sound_sources` as inputs).

## Fire weapons and the leaf blower (v0.17 buff)

Play-tests found the fire weapons and the leaf blower too weak. All of them
are added weapons/throwables (no source weapon ignites), so only added
numbers changed; the burn panic applies to every fire source (Molotov, flare,
flamethrowers, Chaos fire rain). Tunables only: no wire change, protocol stays
29. Code: `burn_panic.go`, `developed_weapons.go` (flare, flamethrowers),
`combat.go` (flame stream, flare proximity / splash), `grenade.go` (Molotov),
`arsenal2_defs.go` / `arsenal2_combat.go` (blower), `zombie_ai.go` (stagger),
`ai_fire_discipline.go` / `arsenal2_ai.go` (bots). Harness and assertions:
`fire_balance_test.go` (`GUNMAYHEM_FIRE_REPORT=1 go test ./internal/game -run
TestFireBalanceReport -v` prints the full table).

### What changed

| Item | Before | After |
|---|---|---|
| Flamethrower stream (M2 187, Flammenwerfer 35 188) | contact push 6.0 every 3 ticks (2.0/tick), lift 2.2; particles 13 / 12 px/tick for 20 ticks (~250 px), not inheriting the operator's speed (walking with it shrank the reach to ~220 px); weight 0.72; recoil 0.18 / 0.22; burn 50 % of IgniteFrames | contact push 5.8 x firepower every 2 ticks (M2 8.4 = 4.2/tick, F35 10.4 = 5.2/tick, both under the rifle cap 5.5), lift 1.6; 15 / 14 px/tick for 22 ticks (~320 px) plus the operator's speed (max 8); weight 0.84; recoil 0.12 / 0.15; burn 65 % |
| Flare Gun (181) | 14 px/tick, drop 0.20; ignites only on a body hit | push 35 and 4 rounds unchanged; 17 px/tick, drop 0.14; catches a target it passes within 9 px of; a flare striking a platform lights anybody within 40 px of the impact (90-tick burn, no direct push) |
| Molotov | ignition radius 100; 7 patches 28 px apart (~240 px strip), 300 ticks in the middle; contact burn 125, pop 5.5 | radius 125; 9 patches (~290 px strip), 360 ticks; contact burn 135, pop 6.5 (impact burn 165 unchanged) |
| Burn panic | jolts 3.0-4.2 every 10-15 ticks, 65 % away from the fire; panic runs every 20-36 ticks | jolts 3.4-4.8, 72 % away; panic runs every 16-30 ticks (pat-down by jumping, BLAST SHIELD x0.5 unchanged) |
| Leaf Blower (232) | 150 ticks fuel, cone 200 px, push 1.25 -> 0.25 | 180 ticks (6 s), cone 280 px, push 2.2 -> 0.15. Zombies take the wind at 3x their knockback scale (walker 0.48, runner 0.7, brute 0.18, boss 0.075, instead of 0.16 / 0.26 / 0.06 / 0.025) and stagger while blown (no advance, a claw wind-up is cancelled; not the boss). Still no damage. Wind never spends the one-hit SHIELD |
| Bots | flame fire at a target within 280 px horizontally (any height) | within 290 px and 70 px of their height; flame bots keep 130 px |

### Measurements (real `Game.Update`, map 1, 30 TPS)

Shooter and target on the top platform (a ledge extends it to the left so a
shooter can stand 500 px away). "push/s": shooter and target pinned, the
target's velocity read and zeroed each tick. "idle": shooter pinned, target
idle in the middle (455 px from the edge). "chase": short-range weapons walk
after the target (flamethrowers keep 130 px, blower 90 px) and only fire in
reach. "resist": the target walks back toward its spot. "duel": vs a real bot
with a starter pistol from 150 px, decided while the pickup lasts (a crude
scripted pilot, so only the comparison counts). "edge": idle target 120 px
from the edge, shooter 150 px behind. Zombie: a pinned wave-1 walker, HP lost
per pickup. Times in seconds, "no" = not within the pickup.

| Weapon | push/s @60 / 150 / 250 | per pickup @150 | idle ring-out 150 / 300 / 500 | chase 150 / 300 / 500 | resist 150 / 300 | duel win / lost | edge | zombie HP @80 |
|---|---|---|---|---|---|---|---|---|
| reference: 177 Crossbow | 80 / 80 / 60 | 320 | 1.52 / 1.76 / 2.09 | = idle | 2.04 / 2.28 | 0 % / 0 % | 0.90 | 320 |
| reference: 22 Thompson (SMG, zombie shop 1000) | 145 / 134 / 125 | 660 | 1.60 / 1.80 / 2.07 | = idle | 1.72 / 1.88 | 10 % / 0 % | 1.0 | 950 |
| reference: 13 Sawed-off (shotgun) | 84 / 84 / 84 | 560 | 1.7 / no / no | 1.67 / 3.5-3.9 / no | 1.9-2.7 / 3.4-3.7 | 50 % / 30-50 % | 0.86 | 600 |
| reference: 11 PSG-1 (sniper) | 58 / 59 / 59 | 414 | 1.11 / 1.30 / 1.58 | = idle | 1.14 / 1.35 | 100 % / 0 % | 0.83 | 620 |
| 181 Flare Gun before | 49 / 41 / 44 | 234 | 1.71 / 2.08 / 2.54 | = idle | 2.76 / 3.44 | 30 % / 40 % | 0.97 | 258 |
| 181 Flare Gun after | 50 / 41 / 50 | 268 | 1.64 / 1.94 / 2.34 | = idle | 2.58 / 2.77 | 80 % / 0 % | 0.90 | 258 |
| 187 M2 Flamethrower before | 72 / 55 / 61 | 567 | no / no / no | 3.79 / 5.01 / 5.90 | 3.93 / 5.15 | 0 % / 100 % | 1.21 | 648 |
| 187 M2 Flamethrower after | 139 / 126 / 113 | 1303 | 2.93 / no / no | 2.58 / 3.07 / 4.05 | 2.56 / 3.18 | 50 % / 40 % | 1.00 | 1384 |
| 188 Flammenwerfer 35 before | 73 / 65 / 62 | 545 | no / no / no | 4.01 / 5.48 / 6.22 | 4.62 / 5.84 | 0 % / 90 % | 1.13 | 565 |
| 188 Flammenwerfer 35 after | 170 / 156 / 143 | 1390 | 3.43 / no / no | 2.63 / 3.56 / 4.09 | 2.69 / 3.44 | 60 % / 40 % | 0.93 | 1454 |
| 232 Leaf Blower before | 36 / 23 / 8 | 152 | no / no / no | 2.91 / 3.57 / 4.43 | 4.46 / 5.31 | 0 % / 100 % | 1.38 | 0 |
| 232 Leaf Blower after | 64 / 45 / 23 | 356 | no / no / no | 2.49 / 3.24 / 4.07 | 3.01 / 3.67 | 0 % / 100 % | 1.13 | 0 |

Push beyond the stream: the flamethrowers push 92-124/s at 300 px and 0 at
380 px (before: 0 past ~270 px). Per pickup they now match a box weapon (the
zombie HP per pickup is 1.4-1.5x the Thompson's; the flamethrowers are
mystery-box only).

| Leaf blower | Before | After |
|---|---|---|
| standing target slide from 80 / 150 px | 270 / 178 px | 399 / 297 px |
| walker's gain over 2 s from 70 / 150 / 190 / 230 / 300 px | -115 / -36 / +21 / +66 / +146 px | -204 / -119 / -77 / -37 / +38 px |
| zombie walker starting 80 px away | reaches the player in 7.1 s (never pushed back) | held off for the whole 10 s test, pushed out to ~375 px; stagger cancels a claw |

A standing target slides about 400 px from 80 px: the cone length (not the
fuel) caps a stationary blower, so the example target of 450-550 px is reached
by a blower that keeps following its target (it then rings any idle target
out, about 2.5 s from 150 px).

| Flare Gun ignitions per flare | Before (standing / hopping-strafing target) | After |
|---|---|---|
| 150 px | 100 % / 52 % | 100 % / 52 % |
| 300 px | 100 % / 19 % | 100 % / 42 % |
| 500 px | 83 % / 15 % | 100 % / 21 % |

| Molotov | Before | After |
|---|---|---|
| bottle breaks 0 / 40 / 80 / 120 / 150 px from a target (thrower's side, target 140 px from the edge): ignited | 6 / 6 / 6 / 0 / 0 of 6 | 6 / 6 / 6 / 6 / 0 of 6 |
| ... and rung out | 6 / 6 / 6 / 0 / 0 of 6 | 6 / 6 / 6 / 6 / 0 of 6 |
| fire strip | ~240 px, 10 s | ~290 px, 12 s |

| Burn panic alone (flare burn 4.5 s, aimed at the edge), rung out of 12 | Before: idle / fighting it | After: idle / fighting it |
|---|---|---|
| 60 px from the edge | 92 % / 58 % | 100 % / 83 % |
| 120 px from the edge | 92 % / 8 % | 83 % / 25 % |
| 200 px from the edge | 83 % / 0 % | 100 % / 0 % |

"Fighting it" = walking back toward the spot whenever pushed. A burning
player is in real trouble near an edge but survives from mid-platform by
fighting the panic, and can still shoot (aim shake 8 degrees) and pat the fire
down by jumping.

Tests: `TestFlamethrowerPushBand` (push/s within 0.75x of the Thompson to
~300 px, none at 380 px, chase ring-out under 3 s, stream under the rifle
cap), `TestLeafBlowerPushBand`, `TestLeafBlowerZombieCrowdControl`,
`TestFireWeaponsZombieDamagePerPickup`, `TestFlareProximityAndFloorSplashIgnite`,
`TestMolotovWiderFireAndReliableIgnition`,
`TestBurnPanicPushesTowardEdgesButIsFightable`, `TestFlameBotsFireOnlyInReach`,
`TestFlamethrowerGuestPredictionMatchesHost` and
`TestLeafBlowerGuestPredictionMatchesHost` (guest prediction = host, protocol
29), plus the updated blower / flame / flare tests in `arsenal2_*_test.go`,
`burn_panic_test.go`, `developed_*_test.go` and `specials_balance_test.go`.

## Hold-to-fire (protocol 27)

Every weapon fires while the fire button is held, like the source weapons
(the AS only tests `Key.isDown(shoot) && waittime >= rof`). The added
semi-auto, bolt, pump, lever and break actions, launchers, the harpoon and
the AF2011-A1 used to need a trigger release between shots (humans only;
bots were exempt); now a held trigger fires again as soon as `Def.ROF`
allows, so they keep their practical-rate cadence (`developed_fire_rates.go`)
and a held burst weapon repeats its burst after the post-burst pause. The
blower and the bat were already hold-to-fire. The removed
`WeaponState.TriggerLatched` field is why the protocol went to 27. Tests:
`held_fire_test.go` (source counts pinned, added weapons vs their rate,
human = bot cadence, AKIMBO, guest prediction = host).

## Weapon handedness (BALLISTIC SHIELD rule)

Source 8 (COOL PISTOL INFINITY) is one-handed, 9 (DE-MATERIALIZER) is
two-handed.

| Class | One-handed (shield stays in front) |
|---|---|
| Pistol | 1 Colt M1911A1, 2 Desert Eagle, 3 Glock 17, 4 Taurus Raging Bull M444, 5 FN Forty-Nine, 6 Colt Python, 98 FN Five-seveN, 99 Glock 18C, 100 Beretta 92FS, 101 SIG Sauer P226, 102 CZ 75, 103 H&K USP .45, 104 H&K Mark 23, 105 Walther P99, 106 Browning Hi-Power, 107 Tokarev TT-33, 108 Makarov PM, 109 Luger P08, 110 Mauser C96, 111 S&W Model 29, 112 Mateba 6 Unica, 190 Lancaster Howdah Pistol, 206 Colt Model 1903 Hammerless, 207 Frommer Stop, 216 Nambu Type 14, 219 AF2011-A1 Double Barrel, 231 Peacekeeper |
| Special | 181 Flare Gun |
| Melee | 233 Baseball Bat |

| Class | Two-handed (shield goes on the back) |
|---|---|
| Rifle | 10, 17, 20, 56, 58, 59, 60, 61, 62, 63, 72, 73, 74, 75, 76, 91, 92, 93, 124, 125, 126, 127, 128, 129, 130, 131, 132, 133, 134, 135, 136, 137, 138, 139, 154, 208, 209, 210, 211, 213, 218, 222, 224, 225, 226 |
| Sniper | 11, 14, 16, 33, 34, 35, 36, 37, 38, 39, 40, 41, 42, 43, 77, 78, 79, 80, 81, 150, 151, 152, 153, 155, 156, 157, 158, 159, 160, 161, 186, 191, 192, 193, 205, 215, 227, 228 |
| SMG | 12, 19, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 67, 68, 69, 70, 71, 96, 97, 113, 114, 115, 116, 117, 118, 119, 120, 121, 122, 123, 194, 195, 196, 197, 202, 212, 214, 217, 223, 230 |
| Shotgun | 13, 15, 18, 44, 45, 46, 47, 48, 49, 50, 51, 52, 53, 54, 82, 83, 84, 85, 86, 162, 163, 164, 165, 166, 167, 183, 204, 229 |
| LMG | 55, 57, 64, 65, 66, 94, 95, 140, 141, 142, 143, 144, 145, 146, 147, 148, 149, 198, 199, 200, 201, 203, 220, 221 |
| Launcher | 87, 88, 89, 90, 168, 169, 170, 171, 172, 173, 174, 175, 176, 184 |
| Special | 177, 178, 179, 180, 182, 185, 187, 188, 189, 232 |

## Near-duplicate review

Method: every pair of weapons in the same class with the same projectile and
pellet count, the same fire delay, push within 10%, magazine within 20% and
recoil within 25% was listed (265 pairs). The strict subset that plays the
same (push within 1, magazine within 2, recoil within 0.1, and the same
weight, accuracy and velocity) and involves an added weapon was fixed below.
`TestAddedWeaponsHaveNoNearIdenticalTwin` keeps it that way.

Fire delays of added real firearms follow their real cyclic rate
(`developed_fire_rates.go`) and were not changed. Every tweak stays inside the
class caps (sustained push, self-recoil, LMG magazine 60, starter pistol
band). Weight is the run-speed multiplier while the gun is held; spread is the
vertical scatter in px; speed is the projectile speed in px per tick.

### Original weapons (report only, not changed)

The source games themselves contain these near-identical groups (fire delay /
push / recoil / magazine):

| Class | Weapons (ROF / push / recoil / mag) |
|---|---|
| Rifle | 10 AK-47 (4 / 22 / 0.8 / 30); 56 H&K G36C (4 / 20 / 0.8 / 30); 60 Colt M4A1 (4 / 20 / 0.8 / 30) |
| Sniper | 11 H&K PSG-1 (31 / 60 / 10 / 5); 33 Accuracy International AWM-F (31 / 63 / 10 / 5); 35 Barrett M95 (31 / 63 / 10 / 5); 36 DSR-1 (31 / 60 / 10 / 5) |
| SMG | 12 H&K MP5K-PDW (4 / 17 / 0.8 / 30); 22 Thompson SMG (4 / 20 / 0.8 / 25); 23 H&K UMP45 (4 / 21 / 0.8 / 25); 24 Steyr AUG A3 Para (4 / 20 / 0.8 / 30); 25 H&K MP5A3 (4 / 18 / 0.8 / 30); 27 Beretta M12 (4 / 15 / 0.8 / 32); 29 AKS-74U (4 / 22 / 1 / 25); 70 Daewoo K7 (4 / 20 / 0.6 / 30); 71 B&T APC (4 / 21 / 0.6 / 30) |
| Shotgun | 13 Winchester Model 1200 Sawed-Off (25 / 8 / 5 / 7); 48 PM-5-350 (PM-12) (25 / 7 / 5 / 10); 49 Remington 870 Marine Magnum (25 / 8 / 5 / 7); 53 Fallout Combat Shotgun (SPAS-97) (25 / 9 / 5 / 6); 84 Benelli M3 Super 90 (25 / 8 / 5 / 5) |
| Shotgun | 15 USAS-12 (6 / 5 / 0.8 / 12); 47 Pancor Jackhammer MK3A2 (6 / 8 / 0.8 / 10); 82 Origin-12 (6 / 7 / 0.8 / 10) |
| Rifle | 17 Ruger Mini-14 (5 / 30 / 0.8 / 15); 72 CETME Rifle (5 / 28 / 1 / 20) |
| Rifle | 20 Bushmaster M17S (4 / 22 / 0.5 / 30); 62 FN F2000 (4 / 25 / 0.2 / 30); 74 OTs-14 Groza (4 / 24 / 0.4 / 30) |
| SMG | 28 MAS-38 (3 / 15 / 0.8 / 32); 32 MAS-48 (3 / 15 / 0.8 / 32) |
| SMG | 30 KRISS Vector (3 / 16 / 0.2 / 28); 31 B&T MP9 (3 / 15 / 0.5 / 30); 67 CZ Scorpion EVO 3 A1 (3 / 15 / 0.4 / 30); 69 ST Kinetics CPW (3 / 16 / 0.5 / 30) |
| Sniper | 34 PGM Hecate II (31 / 70 / 10 / 5); 79 ArmaLite AR-50 (31 / 70 / 10 / 1) |
| Sniper | 37 Steyr SSG 69 (25 / 60 / 10 / 5); 38 Blaser R93 LRS2 (25 / 60 / 10 / 5) |
| Shotgun | 52 Saiga-20 (12 / 6 / 2 / 7); 86 Browning Auto-5 (12 / 8 / 2 / 4) |
| LMG | 57 RPK-74 (3 / 20 / 0.8 / 40); 66 Steyr AUG HBAR (3 / 18 / 0.8 / 42) |
| Rifle | 58 SIG SG 552 (5 / 22 / 0.8 / 30); 59 IMI Galil ARM (5 / 25 / 0.8 / 35); 73 StG 44 (5 / 28 / 1 / 30) |
| Rifle | 61 H&K HK33 (7 / 32 / 2 / 20); 63 FN SCAR-H (7 / 34 / 2 / 20) |

The closest cases: PSG-1 / DSR-1 and AWM-F / M95 are exact twins
(31 / 60-63 / 10 / 5), SSG 69 / LRS2 are exact twins, MAS-38 / MAS-48 are
exact twins, and the Model 1200 / KSG-12 / 870 pump shotguns differ by one
frame at most.

### Added weapons (changed)

Values: fire delay / push / recoil / magazine / weight / spread / speed.

| # | Weapon | Class | Before (ROF / push / recoil / mag / weight / spread / speed) | After | Why |
|---|---|---|---|---|---|
| 94 | PKP Pecheneg | LMG | 3 / 20 / 0.8 / 60 / 0.7 / 4 / 26 | 3 / 20 / 0.8 / 60 / 0.7 / 2.5 / 26 | PKP: forced-air barrel, accurate |
| 95 | RPD | LMG | 3 / 20 / 0.75 / 60 / 0.7 / 4 / 26 | 3 / 19 / 0.75 / 50 / 0.78 / 4 / 26 | RPD: light, drum of 50 |
| 101 | SIG Sauer P226 | Pistol | 8 / 19 / 0.8 / 15 / 0.95 / 2.5 / 25 | 8 / 19 / 0.85 / 15 / 0.95 / 1.8 / 28 | P226: tighter and faster than the 92FS |
| 102 | CZ 75 | Pistol | 8 / 18 / 0.75 / 16 / 0.95 / 2.5 / 25 | 8 / 18 / 0.6 / 16 / 0.95 / 2 / 25 | CZ 75: soft-shooting |
| 109 | Luger P08 | Pistol | 10 / 21 / 0.9 / 8 / 0.95 / 2.5 / 25 | 10 / 21 / 0.7 / 8 / 0.95 / 1 / 29 | Luger: precise, fast round (vs Colt M1911A1) |
| 114 | Uzi | SMG | 5 / 19 / 0.8 / 32 / 0.9 / 3.5 / 25 | 5 / 18 / 0.8 / 32 / 0.95 / 4.2 / 25 | Uzi: light, sprays |
| 115 | Micro Uzi | SMG | 2 / 12 / 0.5 / 32 / 0.9 / 3.5 / 25 | 2 / 12 / 0.5 / 25 / 0.9 / 3 / 25 | Micro Uzi: shorter magazine, tighter |
| 116 | MAC-11 | SMG | 2 / 11 / 0.5 / 32 / 0.9 / 3.5 / 25 | 2 / 11 / 0.5 / 32 / 0.9 / 4.8 / 25 | MAC-11: pure spray |
| 119 | SIG MPX | SMG | 3 / 17 / 0.45 / 30 / 0.9 / 3.5 / 25 | 3 / 17 / 0.4 / 30 / 0.9 / 2.4 / 25 | SIG MPX: accurate (vs ST Kinetics CPW) |
| 121 | Sterling L2A3 | SMG | 5 / 19 / 0.7 / 34 / 0.9 / 3.5 / 25 | 5 / 19 / 0.7 / 34 / 0.9 / 2.2 / 25 | Sterling: accurate |
| 122 | Sten Mk II | SMG | 5 / 19 / 0.8 / 32 / 0.9 / 3.5 / 25 | 5 / 18 / 0.8 / 32 / 0.9 / 4.8 / 25 | Sten: crude |
| 123 | PPS-43 | SMG | 5 / 19 / 0.7 / 35 / 0.9 / 3.5 / 25 | 5 / 20 / 0.7 / 35 / 0.9 / 3.5 / 25 | PPS-43: hardest-hitting of the WWII SMGs |
| 127 | FN FAL | Rifle | 7 / 34 / 2 / 20 / 0.8 / 2.5 / 27 | 7 / 35 / 2 / 20 / 0.74 / 2 / 27 | FAL: heavier and harder than the SCAR-H |
| 129 | AEK-971 | Rifle | 3 / 18 / 0.6 / 30 / 0.8 / 2.5 / 27 | 3 / 18 / 0.4 / 30 / 0.8 / 3 / 27 | AEK-971: balanced recoil |
| 130 | AK-12 | Rifle | 4 / 23 / 0.7 / 30 / 0.8 / 2.5 / 27 | 4 / 24 / 0.9 / 30 / 0.8 / 3.2 / 27 | AK-12: hits harder, kicks and wanders |
| 131 | AK-74 | Rifle | 5 / 22 / 0.8 / 30 / 0.8 / 2.5 / 27 | 5 / 22 / 0.6 / 30 / 0.8 / 3.2 / 27 | AK-74: soft recoil, loose (vs SIG SG 552) |
| 134 | IWI Tavor TAR-21 | Rifle | 3 / 18 / 0.55 / 30 / 0.8 / 2.5 / 27 | 3 / 17 / 0.55 / 30 / 0.86 / 2 / 27 | Tavor: compact bullpup |
| 136 | L85A2 | Rifle | 4 / 23 / 0.65 / 30 / 0.8 / 2.5 / 27 | 4 / 22 / 0.65 / 30 / 0.74 / 1.4 / 27 | L85A2: very accurate, heavy |
| 137 | SIG SG 550 | Rifle | 4 / 24 / 0.65 / 30 / 0.8 / 2.5 / 27 | 4 / 24 / 0.65 / 20 / 0.8 / 1.6 / 30 | SG 550: precise, 20-round magazine |
| 138 | H&K XM8 | Rifle | 4 / 22 / 0.55 / 30 / 0.8 / 2.5 / 27 | 4 / 21 / 0.45 / 30 / 0.86 / 2.5 / 27 | XM8: light carbine |
| 140 | PKM | LMG | 3 / 20 / 0.8 / 60 / 0.7 / 4 / 26 | 3 / 19 / 0.7 / 60 / 0.7 / 4.5 / 26 | PKM: loose spray |
| 141 | MG42 | LMG | 2 / 13 / 0.35 / 50 / 0.7 / 4 / 26 | 2 / 13 / 0.35 / 50 / 0.7 / 4.5 / 26 | MG42: wilder |
| 142 | MG3 | LMG | 2 / 13 / 0.45 / 50 / 0.7 / 4 / 26 | 2 / 13 / 0.45 / 60 / 0.7 / 3 / 26 | MG3: belt of 60, tighter than the MG42 |
| 144 | M240B | LMG | 3 / 20 / 0.8 / 60 / 0.7 / 4 / 26 | 3 / 20 / 0.6 / 60 / 0.64 / 3 / 26 | M240B: heavy, steady |
| 148 | Lewis Gun | LMG | 4 / 24 / 1 / 47 / 0.7 / 4 / 26 | 4 / 24 / 1 / 47 / 0.66 / 3 / 26 | Lewis: cooling shroud, heavy |
| 151 | Mosin-Nagant M91/30 | Sniper | 25 / 56 / 7 / 5 / 0.72 / 1.2 / 32 | 25 / 57 / 8 / 5 / 0.7 / 1.6 / 32 | Mosin: kicks, heavier |
| 156 | M40A5 | Sniper | 27 / 62 / 8 / 5 / 0.72 / 1.2 / 32 | 27 / 64 / 8.5 / 5 / 0.72 / 1.2 / 34 | M40A5: hotter round than the M24 |
| 164 | Winchester Model 1887 | Shotgun | 18 / 8 / 5 / 5 / 0.78 / 8 / 25 | 18 / 8 / 5 / 5 / 0.78 / 8 / 25 (pellet fan 1.4 deg) | full-length 1887: tighter pattern than the sawed-off (18) |
| 195 | MP 28 | SMG | 5 / 19 / 0.75 / 32 / 0.9 / 3.5 / 25 | 5 / 19 / 0.75 / 50 / 0.86 / 3.5 / 25 | MP 28: 50-round magazine, heavier |
| 196 | Erma EMP | SMG | 5 / 19 / 0.7 / 32 / 0.9 / 3.5 / 25 | 5 / 20 / 0.6 / 32 / 0.9 / 3 / 25 | Erma EMP: steady |
| 199 | Maxim MG 08/15 | LMG | 4 / 24 / 1 / 60 / 0.7 / 4 / 26 | 4 / 24 / 0.8 / 60 / 0.6 / 2.5 / 26 | Maxim: water-cooled, steady, very heavy |
| 200 | MG 15 n.A. | LMG | 4 / 24 / 1 / 60 / 0.7 / 4 / 26 | 4 / 23 / 1 / 50 / 0.76 / 4.5 / 26 | MG 15: light aircraft gun |
| 204 | Sjögren Inertial | Shotgun | 12 / 6.8 / 2 / 5 / 0.78 / 8 / 25 | 12 / 6.8 / 2 / 5 / 0.78 / 8 / 25 (pellet fan 3 deg) | Sjogren: wide pattern (vs Saiga-20) |
| 205 | Springfield M1903 | Sniper | 25 / 58 / 7 / 5 / 0.72 / 1.2 / 32 | 25 / 58 / 7.5 / 5 / 0.72 / 1 / 34 | Springfield: flat and precise |
| 206 | Colt Model 1903 Hammerless | Pistol | 9 / 18 / 0.7 / 8 / 0.95 / 2.5 / 25 | 9 / 17 / 0.7 / 8 / 1 / 2.5 / 25 | Colt 1903: pocket pistol, no slowdown |
| 212 | H&K UMP9 | SMG | 4 / 18 / 0.65 / 30 / 0.9 / 3.5 / 25 | 4 / 18 / 0.65 / 30 / 0.88 / 2.5 / 25 | UMP9: accurate, heavier than the Vityaz |
| 214 | M3 Grease Gun | SMG | 6 / 23 / 0.8 / 30 / 0.9 / 3.5 / 25 | 6 / 23 / 0.6 / 30 / 0.9 / 4 / 25 | Grease Gun: slow, soft, loose |
| 215 | Type 99 Arisaka | Sniper | 25 / 58 / 7 / 5 / 0.72 / 1.2 / 32 | 25 / 56 / 6 / 5 / 0.76 / 1.2 / 32 | Arisaka: mild 6.5/7.7 mm, lighter |
| 216 | Nambu Type 14 | Pistol | 9 / 16 / 0.65 / 8 / 0.95 / 2.5 / 25 | 9 / 16 / 0.65 / 8 / 0.95 / 3.5 / 22 | Nambu: slow, wandering round |
| 218 | M1941 Johnson Rifle | Rifle | 9 / 31 / 1.2 / 10 / 0.8 / 2.5 / 27 | 9 / 30 / 1.2 / 10 / 0.8 / 1.6 / 27 | Johnson: accurate |
| 225 | Mondragón M1908 | Rifle | 9 / 31 / 1.3 / 10 / 0.8 / 2.5 / 27 | 9 / 32 / 1.6 / 8 / 0.8 / 3 / 27 | Mondragon: 8 heavy, kicking rounds |
| 231 | Peacekeeper | Pistol | 22 / 36 / 5 / 6 / 0.95 / 2.5 / 25 | 22 / 34 / 4.5 / 6 / 0.95 / 1.2 / 30 | Peacekeeper: long-barrel accuracy, less push than the Python |
