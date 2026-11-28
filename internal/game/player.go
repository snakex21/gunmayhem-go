package game

import (
	"math"
	"math/rand"
)

type PlayerInputState struct {
	Left    bool `cbor:",omitempty"`
	Right   bool `cbor:",omitempty"`
	Up      bool `cbor:",omitempty"`
	Down    bool `cbor:",omitempty"`
	Shoot   bool `cbor:",omitempty"`
	Grenade bool `cbor:",omitempty"`
	Ability bool `cbor:",omitempty"`
}

type Player struct {
	// Every player is copied into each network snapshot, so cbor omitempty
	// keeps the mostly-zero source fields off the Cloudflare WSS link.
	ID       int      `cbor:",omitempty"`
	Name     string   `cbor:",omitempty"`
	Controls Controls `cbor:",omitempty"`

	RemoteControlled bool             `cbor:",omitempty"`
	RemoteInput      PlayerInputState `cbor:",omitempty"`

	X, Y       float64 `cbor:",omitempty"`
	VX, VY     float64 `cbor:",omitempty"`
	Facing     int     `cbor:",omitempty"`
	JumpNum    int     `cbor:",omitempty"`
	JumpHeld   bool    `cbor:",omitempty"`
	DownHeld   bool    `cbor:",omitempty"`
	FreePass   bool    `cbor:",omitempty"`
	Grounded   bool    `cbor:",omitempty"`
	HardLanded bool    `cbor:",omitempty"`

	Lives             int         `cbor:",omitempty"`
	TotalLives        int         `cbor:",omitempty"`
	GameMode          int         `cbor:",omitempty"`
	CurrentLevel      int         `cbor:",omitempty"`
	CurrentGun        int         `cbor:",omitempty"`
	KillSelf          bool        `cbor:",omitempty"`
	Active            bool        `cbor:",omitempty"`
	LastHitBy         int         `cbor:",omitempty"`
	LastDeathBy       int         `cbor:",omitempty"`
	LastDeathX        float64     `cbor:",omitempty"`
	LastDeathY        float64     `cbor:",omitempty"`
	LastDeathMod      int         `cbor:",omitempty"`
	HitByGrenade      bool        `cbor:",omitempty"`
	HitNumber         int         `cbor:",omitempty"`
	HitTimer          int         `cbor:",omitempty"`
	InstagibFrame     int         `cbor:",omitempty"`
	InstagibPlaying   bool        `cbor:",omitempty"`
	CheapTimer        int         `cbor:",omitempty"`
	Kills             int         `cbor:",omitempty"`
	Deaths            int         `cbor:",omitempty"`
	ShotsFired        int         `cbor:",omitempty"`
	ThrowsMade        int         `cbor:",omitempty"` // throwables released, numbering them (FXTag.ThrowNo, protocol 31)
	HitsLanded        int         `cbor:",omitempty"`
	CratesCollected   int         `cbor:",omitempty"`
	PowerupsCollected int         `cbor:",omitempty"`
	Score             int         `cbor:",omitempty"`
	DeathSerial       int         `cbor:",omitempty"`
	DefaultWeapon     int         `cbor:",omitempty"`
	PerkNumber        int         `cbor:",omitempty"`
	Weight            float64     `cbor:",omitempty"`
	Weapon            WeaponState `cbor:",omitempty"`
	Grenades          int         `cbor:",omitempty"`
	ThrowableType     int         `cbor:",omitempty"`
	GrenadeHeld       bool        `cbor:",omitempty"`
	GrenadePower      float64     `cbor:",omitempty"`
	InvisibleTime     int         `cbor:",omitempty"`
	ShieldTime        int         `cbor:",omitempty"`
	ShieldFrame       int         `cbor:",omitempty"`
	ShieldChildFrame  int         `cbor:",omitempty"`
	ShieldPlaying     bool        `cbor:",omitempty"`
	ShieldChildActive bool        `cbor:",omitempty"`
	ShieldAlpha       float64     `cbor:",omitempty"`
	JetFuel           float64     `cbor:",omitempty"`
	JetpackAlpha      float64     `cbor:",omitempty"`
	JetThrusted       bool        `cbor:",omitempty"`
	JetDropped        bool        `cbor:",omitempty"`
	SpeedTime         int         `cbor:",omitempty"`
	BurnTime          int         `cbor:",omitempty"`
	BurnOwnerID       int         `cbor:",omitempty"`
	BurnDirection     int         `cbor:",omitempty"`
	BurnTick          int         `cbor:",omitempty"`
	BurnPower         float64     `cbor:",omitempty"`
	// Burning panic (burn_panic.go). BurnMax (HUD bar reference) and the
	// panic run state (flailing visuals) are synced; the RNG, timers and
	// pat-down counters are host-only simulation state.
	BurnMax             int    `cbor:",omitempty"`
	BurnPanicTime       int    `cbor:",omitempty"` // > 0 while input is overridden
	BurnPanicDir        int    `cbor:",omitempty"`
	BurnRNG             uint32 `cbor:",omitempty" net:"-"`
	BurnJoltTimer       int    `cbor:",omitempty" net:"-"`
	BurnPanicTimer      int    `cbor:",omitempty" net:"-"` // frames until the next panic run
	BurnPatDowns        int    `cbor:",omitempty" net:"-"`
	BurnPatCooldown     int    `cbor:",omitempty" net:"-"`
	BurnIgnitions       int    `cbor:",omitempty" net:"-"`
	FireContactCooldown int    `cbor:",omitempty"`
	PortalNextColor     int    `cbor:",omitempty"`
	PortalCooldown      int    `cbor:",omitempty"`
	// Flashbang blindness (throwable_effects.go). Synced to clients so each
	// one can white out its own screen.
	BlindTime     int     `cbor:",omitempty"`
	BlindMax      int     `cbor:",omitempty"`
	BlindStrength float64 `cbor:",omitempty"`
	// Tear gas coughing: slower, lower jumps, worse aim while > 0.
	TearGasTime int `cbor:",omitempty"`
	// Shock grenade paralysis (throwable_effects.go): no walking, jumping,
	// shooting, throwing or abilities while > 0. Synced for the sparks/HUD.
	StunTime int `cbor:",omitempty"`
	StunMax  int `cbor:",omitempty"`

	// ABILITY / GEAR slot (abilities.go), the second loadout choice next to
	// PerkNumber. The runtime counters are synced for the HUD and visuals.
	AbilityNumber      int  `cbor:",omitempty"`
	AbilityCooldown    int  `cbor:",omitempty"` // DASH / ANCHOR frames until usable
	AbilityCooldownMax int  `cbor:",omitempty"` // HUD fill reference
	DashTime           int  `cbor:",omitempty"` // dash after-image frames left
	DashAirUsed        bool `cbor:",omitempty"` // one air dash per airtime
	AnchorTime         int  `cbor:",omitempty"` // > 0 while anchored (frames held)
	AbilityAirJumps    int  `cbor:",omitempty"` // TRIPLE JUMP extra jumps left
	AbilityShieldUsed  bool `cbor:",omitempty"` // SHIELD spent this life
	AbilityShieldBreak int  `cbor:",omitempty"` // shield break FX frames left
	// ExtraGear: armour worn besides the ability slot (ZOMBIE shop: KEVLAR,
	// BALLISTIC SHIELD), bit 1<<ability id; hasGear reads both (protocol 32).
	ExtraGear int `cbor:",omitempty"`
	// AbilityKeyHeld is host-side edge detection for the ability key.
	AbilityKeyHeld bool `cbor:",omitempty" net:"-"`

	// Second added arsenal (arsenal2_*.go). Synced for the HUD and visuals
	// (protocol 24); the two pending flags are host-only hit-phase state.
	AkimboTime       int  `cbor:",omitempty"` // AKIMBO powerup frames left
	AkimboHand       int  `cbor:",omitempty"` // 1: the next akimbo shot is the off-hand gun's
	ShieldGearPickup bool `cbor:",omitempty"` // BALLISTIC SHIELD crate powerup (this life)
	ShieldGearSpark  int  `cbor:",omitempty"` // ballistic shield ricochet FX frames
	MeleeSwing       int  `cbor:",omitempty"` // bat swing animation frames left
	BlowerTime       int  `cbor:",omitempty"` // leaf blower stream visible frames
	WindTime         int  `cbor:",omitempty"` // being blown by a leaf blower: buffet FX frames
	WindDir          int  `cbor:",omitempty"` // direction of that wind (+1 right / -1 left)
	HarpoonTether    int  `cbor:",omitempty"` // harpoon rope visible frames (victim side)
	HarpoonTetherID  int  `cbor:",omitempty"` // player ID at the rope's other end
	MeleeHitPending  bool `cbor:",omitempty" net:"-"`
	BlowerPulse      bool `cbor:",omitempty" net:"-"`

	// Developed Custom Game modifiers. Zero multipliers mean the original 1x
	// behavior so source/campaign players are unchanged unless a rule enables
	// them explicitly.
	RuleMoveMultiplier   float64 `cbor:",omitempty"`
	RuleJumpMultiplier   float64 `cbor:",omitempty"`
	RuleInfiniteJetpack  bool    `cbor:",omitempty"`
	RuleJetpackSoundLive bool    `cbor:",omitempty"`
	MiniTime             int     `cbor:",omitempty"`
	MiniMulti            float64 `cbor:",omitempty"`
	PlayerScale          float64 `cbor:",omitempty"`
	Alpha                float64 `cbor:",omitempty"`
	PlayerColor          int     `cbor:",omitempty"`
	ShirtNumber          int     `cbor:",omitempty"`
	HatNumber            int     `cbor:",omitempty"`
	EyeNumber            int     `cbor:",omitempty"`
	UseGM2Cosmetics      bool    `cbor:",omitempty"`
	HeadFrame            int     `cbor:",omitempty"`
	VisualHeadY          float64 `cbor:",omitempty"`

	// Source visual state from DefineSprite_697_player. These are MovieClip
	// properties in Flash and are eased every onEnterFrame; keeping them as
	// state avoids inventing positions in Draw().
	VisualBodyY        float64 `cbor:",omitempty"`
	VisualEyesY        float64 `cbor:",omitempty"`
	VisualHand1X       float64 `cbor:",omitempty"`
	VisualHand1Y       float64 `cbor:",omitempty"`
	VisualHand2X       float64 `cbor:",omitempty"`
	VisualHand2Y       float64 `cbor:",omitempty"`
	VisualHand1ChildX  float64 `cbor:",omitempty"`
	VisualHand1ChildY  float64 `cbor:",omitempty"`
	VisualHand2ChildX  float64 `cbor:",omitempty"`
	VisualHand2ChildY  float64 `cbor:",omitempty"`
	VisualHand1Alpha   float64 `cbor:",omitempty"`
	VisualHand2Alpha   float64 `cbor:",omitempty"`
	VisualGunX         float64 `cbor:",omitempty"`
	VisualGunY         float64 `cbor:",omitempty"`
	VisualGunRotation  float64 `cbor:",omitempty"`
	VisualLeg1Rotation float64 `cbor:",omitempty"`
	VisualLeg2Rotation float64 `cbor:",omitempty"`
	IdleTime           int     `cbor:",omitempty"`
	IdleMax            int     `cbor:",omitempty"`
	WalkAnim           int     `cbor:",omitempty"`
	WalkRequested      bool    `cbor:",omitempty"`

	// Flash leg timelines are independent movie clips (Symbol 282 and 189).
	// They play while |vx| > 3 and stop on frame 1 after movement ends.
	LegFrame1   int  `cbor:",omitempty"`
	LegFrame2   int  `cbor:",omitempty"`
	LegPlaying1 bool `cbor:",omitempty"`
	LegPlaying2 bool `cbor:",omitempty"`
	TripleJump  bool `cbor:",omitempty"`

	AI               bool    `cbor:",omitempty"`
	AILeft           bool    `cbor:",omitempty"`
	AIRight          bool    `cbor:",omitempty"`
	AIUp             bool    `cbor:",omitempty"`
	AIDown           bool    `cbor:",omitempty"`
	AIShoot          bool    `cbor:",omitempty"`
	AIGrenade        bool    `cbor:",omitempty"`
	AIAbility        bool    `cbor:",omitempty"`
	AITargetPlayerID int     `cbor:",omitempty"`
	AITargetPlayer   bool    `cbor:",omitempty"`
	AITargetX        float64 `cbor:",omitempty"`
	AITargetY        float64 `cbor:",omitempty"`
	AITargetTimer    int     `cbor:",omitempty"`
	AITargetValid    bool    `cbor:",omitempty"`
	AITargetKind     int     `cbor:",omitempty"`
	AITargetSerial   int     `cbor:",omitempty"`
	AISearchTime     int     `cbor:",omitempty"`
	AISearchX        float64 `cbor:",omitempty"`
	AISearchY        float64 `cbor:",omitempty"`
	AISearchPlayerID int     `cbor:",omitempty"`
	AIFireCadence    int     `cbor:",omitempty"`
	AILockLeft       int     `cbor:",omitempty"`
	AILockRight      int     `cbor:",omitempty"`
	AILockUp         int     `cbor:",omitempty"`
	AIIdleTime2      int     `cbor:",omitempty"`
	AIPrevX          float64 `cbor:",omitempty"`
	AISpecial        int     `cbor:",omitempty"`
	AIFakeDoubleTime int     `cbor:",omitempty"`
	AIFlashAvoid     int     `cbor:",omitempty"` // frames left facing away from a live flashbang
	AIFlashAvoidDir  int     `cbor:",omitempty"`
	// Bot throwables (ai_throw.go). Host-only like every AI* field: the bot
	// throws through AIGrenade, the same input path as a held throw key.
	AIThrowPower      float64 `cbor:",omitempty"` // > 0 while charging: release at this power
	AIThrowCooldown   int     `cbor:",omitempty"`
	AIThrowCheck      int     `cbor:",omitempty"` // frames until the next throw evaluation
	AIThrowTargetID   int     `cbor:",omitempty"` // flashbang victim to push in on
	AIThrowCampID     int     `cbor:",omitempty"`
	AIThrowCampX      float64 `cbor:",omitempty"`
	AIThrowCampY      float64 `cbor:",omitempty"`
	AIThrowCampFrames int     `cbor:",omitempty"`
	// Heavy-weapon fire discipline (ai_fire_discipline.go).
	AIHeavyCooldown int `cbor:",omitempty"`
	AIHeavyBurst    int `cbor:",omitempty"`
	AIHeavyShots    int `cbor:",omitempty"`

	DamageMulti    float64 `cbor:",omitempty"`
	FirepowerMulti float64 `cbor:",omitempty"`
	// AIShotDelay is a data-driven trigger pause (frames) for campaign bots
	// holding their mission weapon (extra_campaign.go ShotDelay). Host-only
	// like every AI* field.
	AIShotDelay int `cbor:",omitempty"`
	// Campaign boss / enemy tuning (extra_campaign_boss.go). Zero means 1x.
	// KnockbackScale scales every external push inside the ability knockback
	// windows; CampaignMoveScale scales walking speed; BossPhase is the
	// current boss phase (0 = first) for the HUD bar.
	KnockbackScale    float64 `cbor:",omitempty"`
	CampaignMoveScale float64 `cbor:",omitempty"`
	BossPhase         int     `cbor:",omitempty"`
	// hitW / hitH override the hitbox of a big campaign enemy body (host
	// only: clients never hit-test).
	hitW, hitH float64
	// slowMoLatch (packNetInput bits, host only) holds the keys a human
	// player pressed on real ticks that SLOW-MO skipped; the next sim step
	// reads them OR-ed with the live keys, so no tap is lost (slowmo.go).
	slowMoLatch uint8
	// windDVX/DVY (host only): leaf blower push applied inside the current
	// knockback window. Wind is never a hit, so it cannot spend the one-hit
	// SHIELD (shieldShouldBlock); cleared when the window closes.
	windDVX, windDVY float64

	Team                   int      `cbor:",omitempty"`
	OwnerPlayerID          int      `cbor:",omitempty"`
	IsDouble               bool     `cbor:",omitempty"`
	DoubleTime             int      `cbor:",omitempty"`
	PersistentDouble       bool     `cbor:",omitempty"`
	WantsDouble            bool     `cbor:",omitempty"`
	DoubleSpawnPositionSet bool     `cbor:",omitempty"`
	DoubleSpawnX           float64  `cbor:",omitempty"`
	DoubleSpawnY           float64  `cbor:",omitempty"`
	PendingSounds          []string `cbor:",omitempty"`
}

func NewPlayer(id int, m Map) *Player {
	p := &Player{
		ID:                id,
		Name:              "Player " + string(rune('0'+id)),
		Team:              id,
		Controls:          OriginalControls(id),
		Facing:            1,
		Lives:             10,
		TotalLives:        10,
		GameMode:          SourceGameModeNormal,
		CurrentLevel:      1,
		CurrentGun:        2,
		Active:            true,
		DefaultWeapon:     1,
		PerkNumber:        7,
		Weight:            1,
		DamageMulti:       1,
		FirepowerMulti:    1,
		Weapon:            NewWeapon(1),
		Grenades:          3,
		ThrowableType:     ThrowableDynamite,
		PortalNextColor:   PortalBlue,
		SpeedTime:         -1,
		MiniTime:          -1,
		MiniMulti:         1,
		PlayerScale:       0.8,
		Alpha:             1,
		ShieldAlpha:       1,
		PlayerColor:       sourceDefaultPlayerColor(id),
		ShirtNumber:       1,
		HatNumber:         1,
		EyeNumber:         1,
		HeadFrame:         rand.Intn(50) + 1,
		VisualBodyY:       -60,
		VisualEyesY:       -46,
		VisualHand1Y:      -35,
		VisualHand2Y:      -25,
		VisualHand1ChildX: -5,
		VisualHand1ChildY: 10.15,
		VisualHand2ChildX: 20,
		VisualHand2ChildY: -3.75,
		VisualHand1Alpha:  1,
		VisualHand2Alpha:  1,
		VisualGunX:        0,
		VisualGunY:        0,
		IdleTime:          40,
		IdleMax:           40,
	}
	p.Respawn(m)
	return p
}

func (p *Player) movementInput() (left, right, up, down bool) {
	if p.AI && !p.RemoteControlled {
		return p.AILeft, p.AIRight, p.AIUp, p.AIDown
	}
	latch := unpackNetInput(p.slowMoLatch)
	if p.RemoteControlled {
		return p.RemoteInput.Left || latch.Left, p.RemoteInput.Right || latch.Right,
			p.RemoteInput.Up || latch.Up, p.RemoteInput.Down || latch.Down
	}
	left = sourceKeyDown(p.Controls.Left) || latch.Left
	right = sourceKeyDown(p.Controls.Right) || latch.Right
	up = sourceKeyDown(p.Controls.Up) || latch.Up
	down = sourceKeyDown(p.Controls.Down) || latch.Down
	return
}

func (p *Player) shootPressed() bool {
	if p.anchored() || p.StunTime > 0 {
		// ANCHOR: planted players cannot shoot.
		return false
	}
	if p.RemoteControlled {
		return p.RemoteInput.Shoot || p.slowMoLatch&netInputBitShoot != 0
	}
	if p.AI {
		return p.AIShoot
	}
	return sourceKeyDown(p.Controls.Shoot) || p.slowMoLatch&netInputBitShoot != 0
}

func (p *Player) grenadePressed() bool {
	if p.RemoteControlled {
		return p.RemoteInput.Grenade || p.slowMoLatch&netInputBitGrenade != 0
	}
	if p.AI {
		return p.AIGrenade
	}
	return sourceKeyDown(p.Controls.Grenade) || p.slowMoLatch&netInputBitGrenade != 0
}

func (p *Player) clearAIInput() {
	p.AILeft = false
	p.AIRight = false
	p.AIUp = false
	p.AIDown = false
	p.AIShoot = false
	p.AIGrenade = false
	p.AIAbility = false
}

func (p *Player) scoreOwnerID() int {
	if p.OwnerPlayerID > 0 {
		return p.OwnerPlayerID
	}
	return p.ID
}

func (p *Player) Update(m Map, beforeMove, afterPhysics func()) {
	p.UpdateWithFire(m, beforeMove, afterPhysics, nil)
}

// UpdateWithFire is Update with the shooting step placed where the
// DefineSprite_697 / playerAI onEnterFrame has it: after the movement keys and
// before `vx *= _root.friction`. The shot's `vx -= recoil * facing` is therefore
// damped by the same frame's friction, exactly like the original. fire is not
// called when the frame ends early (inactive, death or expired double); the
// caller must then fire after the update, as before.
func (p *Player) UpdateWithFire(m Map, beforeMove, afterPhysics, fire func()) {
	if !p.Active {
		return
	}
	p.advanceShieldTimeline()
	p.updateAbilityTimers()
	p.HardLanded = false
	p.JetThrusted = false
	p.JetDropped = false
	if p.FireContactCooldown > 0 {
		p.FireContactCooldown--
	}

	if p.IsDouble && !p.PersistentDouble && p.DoubleTime >= 0 {
		p.DoubleTime--
		if p.DoubleTime <= 30 {
			p.Kill(m)
			return
		}
	}

	if beforeMove != nil {
		beforeMove()
	}

	p.X += p.VX
	p.Y += p.VY
	p.resolvePlatforms(m.Platforms)

	// Original AI checks death bounds before its movement decisions.
	if p.Y > 1000 || p.X < -600 || p.X > 1500 {
		p.Kill(m)
		return
	}
	if afterPhysics != nil {
		afterPhysics()
	}

	left, right, up, down := p.movementInput()
	// Burning panic: short windows where the character runs on its own.
	left, right = p.burnPanicInput(left, right)
	abilityKey := p.abilityPressed()
	if p.StunTime > 0 {
		// Shock grenade: paralysed. Physics (gravity, knockback, friction)
		// still runs; every control is dead.
		left, right, up, down, abilityKey = false, false, false, false, false
	}
	abilityEdge := abilityKey && !p.AbilityKeyHeld
	p.AbilityKeyHeld = abilityKey
	if p.updateAnchor(abilityKey, abilityEdge) {
		// ANCHOR: planted, so no walking, jumping or dropping through.
		left, right, up, down = false, false, false, false
	}
	p.WalkRequested = left || right
	moveMultiplier := p.RuleMoveMultiplier
	if moveMultiplier <= 0 {
		moveMultiplier = 1
	}
	jumpMultiplier := p.RuleJumpMultiplier
	if jumpMultiplier <= 0 {
		jumpMultiplier = 1
	}
	moveSpeed := MoveSpeed * moveMultiplier * tearGasMoveMultiplier(p) * abilityMoveMultiplier(p) * ballisticShieldMoveMultiplier(p)
	if p.CampaignMoveScale > 0 {
		moveSpeed *= p.CampaignMoveScale
	}
	jumpPower := JumpPower * jumpMultiplier * tearGasJumpMultiplier(p) * abilityJumpMultiplier(p) * ballisticShieldJumpMultiplier(p)
	if p.SpeedTime >= 0 {
		moveSpeed *= 2
	}

	// Original: player may drop through a platform only above ground.lowest.
	if down && p.JumpNum == 2 && !p.FreePass && !p.DownHeld && p.Y < m.LowestY {
		p.FreePass = true
		p.VY += 1
		p.Y += 5
		p.JumpNum = 1
		p.DownHeld = true
	} else if !down {
		p.DownHeld = false
	}

	if up && !p.JumpHeld && p.JumpNum > 0 {
		p.JumpHeld = true
		p.burnPatDown() // jumping while burning pats the fire down
		p.JumpNum--
		if p.JumpNum == 1 {
			p.VY = -jumpPower
		} else if p.JumpNum == 0 {
			p.VY = -jumpPower * 0.83
			if p.TripleJump {
				p.JumpNum = 11
				p.TripleJump = false
			}
		}
		if p.JumpNum == 10 {
			p.JumpNum = 0
			if p.VY < -4 {
				p.VY -= jumpPower * 0.2
			} else {
				p.VY = -jumpPower * 0.55
			}
		}
		p.Y--
	} else {
		p.tryTripleJump(up, jumpPower)
	}
	if !up {
		p.JumpHeld = false
	}
	if p.RuleInfiniteJetpack && p.JetFuel < 100 {
		p.JetFuel = 100
		p.JetpackAlpha = 1
	}
	if up && p.JumpNum <= 0 && p.JetFuel > 0 && !p.JumpHeld {
		if p.JetpackAlpha != 1 {
			p.JetpackAlpha = 1
		}
		p.VY += (-15 - p.VY) / 4
		p.JetThrusted = true
		p.JetFuel -= 1.5
	}
	// Source updates the visible fuel bar first, then drops the pack if fuel is
	// exhausted, and otherwise forces the pack alpha to 100.
	if p.JetpackAlpha != 0 && p.JetFuel <= 0 {
		p.JetDropped = true
		p.JetpackAlpha = 0
	}
	if p.JetFuel > 0 && p.JetpackAlpha != 1 {
		p.JetpackAlpha = 1
	}

	if p.PerkNumber == 2 && p.Weight != 1 {
		// Source perk 2 forces weight back to 1 every frame.
		p.Weight = 1
	}
	weight := p.Weight
	if weight <= 0 {
		weight = 1
	}
	if left {
		if p.Facing == 1 {
			p.VisualLeg1Rotation *= -1
			p.VisualLeg2Rotation *= -1
		}
		p.Facing = -1
		if p.JumpNum == 2 {
			p.VX -= moveSpeed * weight
		} else if m.LowFriction {
			p.VX -= moveSpeed / 1.4
		} else {
			p.VX -= moveSpeed / 1.1 * weight
		}
	}
	if right {
		if p.Facing == -1 {
			p.VisualLeg1Rotation *= -1
			p.VisualLeg2Rotation *= -1
		}
		p.Facing = 1
		if p.JumpNum == 2 {
			p.VX += moveSpeed * weight
		} else if m.LowFriction {
			p.VX += moveSpeed / 1.4
		} else {
			p.VX += moveSpeed / 1.1 * weight
		}
	}

	p.tryDash(abilityEdge)

	if fire != nil {
		fire()
	}
	p.VX *= Friction
	if p.VY > 30 {
		p.VY = 30
	}
	if p.VY < -30 {
		p.VY = -30
	}
	if p.VY < 24 {
		p.VY += m.Gravity
	}
	if p.VX > -0.1 && p.VX < 0.1 {
		p.VX = 0
	}

	if p.HitTimer <= 40 {
		p.HitTimer++
	} else {
		p.HitNumber = 0
	}
	if p.CheapTimer < 120 {
		p.CheapTimer++
	}
	p.updatePowerupTimers()
	p.updateBurning()
	p.advanceInstagibTimeline()
	if p.KillSelf {
		// Late source branch: SELFDESTRUCT() clears killself before gotkilled().
		p.KillSelf = false
		p.Kill(m)
	}
}

func (p *Player) igniteWithPower(ownerID, direction, frames int, power float64) {
	if p == nil || !p.Active || p.ShieldTime > 0 || frames <= 0 {
		return
	}
	if power < 4 {
		power = 4
	}
	if power > p.BurnPower {
		p.BurnPower = power
	}
	// BLAST SHIELD halves every burn (Molotov, flare, flamethrower).
	frames = burnFramesFor(p, frames)
	wasBurning := p.BurnTime > 0
	if frames > p.BurnTime {
		p.BurnTime = frames
	}
	if !wasBurning || p.BurnTime > p.BurnMax {
		p.BurnMax = p.BurnTime
	}
	p.BurnOwnerID = ownerID
	if direction == 0 {
		direction = 1
	}
	p.BurnDirection = direction
	if !wasBurning {
		p.BurnTick = 0
		p.startBurnPanic()
		// Make ignition immediately readable in a knockback-based game. Further
		// pulses are applied by updateBurning for the configured duration.
		initial := math.Max(1.5, math.Min(4, p.BurnPower*.15))
		p.VX += initial * float64(direction)
		p.VY -= initial * .45
		p.HitNumber++
		p.HitTimer = 0
		p.LastHitBy = ownerID
	}
}

func (p *Player) applyFireContactKnockback(ownerID, direction int, horizontal, vertical float64, cooldown int) bool {
	if p == nil || !p.Active || p.FireContactCooldown > 0 || horizontal <= 0 || vertical < 0 {
		return false
	}
	if direction == 0 {
		direction = 1
	}
	multi := p.DamageMulti
	if multi <= 0 {
		multi = 1
	}
	if p.ShieldTime > 0 {
		multi *= 0.2
	}
	p.VX += horizontal * multi * float64(direction)
	p.VY -= vertical * multi
	p.LastHitBy = ownerID
	p.HitByGrenade = false
	if cooldown < 1 {
		cooldown = 1
	}
	p.FireContactCooldown = cooldown
	return true
}

func (p *Player) resolvePlatforms(platforms []Rect) {
	landed := false
	hitNow := pointHitsPlatforms(platforms, p.X, p.Y)
	crossedTop, crossed := platformTopCrossed(platforms, p.X, p.Y-p.VY, p.Y)
	if !p.FreePass && p.VY > 0 && (hitNow || crossed) {
		if math.Abs(p.VX) < 3 {
			p.LastHitBy = 0
			p.HitByGrenade = false
		}
		p.JumpNum = 2
		if p.PerkNumber == 3 {
			p.TripleJump = true
		}
		p.refillAbilityOnLanding()

		fallSpeed := p.VY
		if crossed {
			// Flash begins with a point hitTest at the new foot position. Starting
			// GM2 at the wrong Y made a player move farther than a 24px platform in
			// one tick and skip that test completely. Preserve the source contact
			// point, while also accepting the exact platform top crossed this tick.
			p.Y = crossedTop
		} else {
			contactY := p.Y
			p.Y -= fallSpeed * 1.01
			for i := 1; i <= 5; i++ {
				if pointHitsPlatforms(platforms, p.X, p.Y+float64(i)*(fallSpeed/5)) {
					p.Y += fallSpeed / 5 * (float64(i) - 0.5)
					break
				}
			}
			if top, ok := platformTopAtPoint(platforms, p.X, contactY); ok {
				p.Y = top
			}
		}
		if math.Abs(fallSpeed) > 3 {
			p.HardLanded = true
			// Exact visual squash kick from the landing branch. The subsequent
			// player animation eases these values back to their source targets.
			p.VisualEyesY += 10
			p.VisualHand1Y += 10
			p.VisualHand2Y += 8
		}
		p.VY = 0
		p.Grounded = true
		landed = true
	}

	if !landed && p.JumpNum == 2 {
		p.JumpNum = 1
		p.Grounded = false
	}

	// DefineSprite_697_player uses these two hitTests separately.
	if !pointHitsPlatforms(platforms, p.X, p.Y-8) && !pointHitsPlatforms(platforms, p.X, p.Y) {
		p.FreePass = false
	}
	if pointHitsPlatforms(platforms, p.X, p.Y-8) && !p.FreePass {
		p.FreePass = true
	}
}

// platformTopCrossed performs the continuous counterpart of Flash's point
// hitTest for a downward-moving foot point. It only catches a top surface that
// lies between the old and new Y, so jumping upward and dropping through with
// FreePass retain their source behavior.
func platformTopCrossed(platforms []Rect, x, fromY, toY float64) (float64, bool) {
	if toY < fromY {
		return 0, false
	}
	var top float64
	found := false
	for _, r := range platforms {
		if !r.ContainsX(x) || r.Y < fromY || r.Y > toY {
			continue
		}
		if !found || r.Y < top {
			top = r.Y
			found = true
		}
	}
	return top, found
}

func platformTopAtPoint(platforms []Rect, x, y float64) (float64, bool) {
	var top float64
	found := false
	for _, r := range platforms {
		if !r.Contains(x, y) {
			continue
		}
		if !found || r.Y < top {
			top = r.Y
			found = true
		}
	}
	return top, found
}

func (p *Player) Hitbox() Rect {
	// Exact XFL hierarchy:
	// Symbol 691 shape = [-25,+25] x [-35,+35]
	// Symbol 697 instance `frame` = (0,-35), then player _xscale/_yscale.
	if p.hitW > 0 && p.hitH > 0 {
		// Big campaign enemies (mech, gunship): a box of their own size.
		return Rect{X: p.X - p.hitW/2, Y: p.Y - p.hitH, W: p.hitW, H: p.hitH}
	}
	s := p.PlayerScale
	if s <= 0 {
		s = 0.8
	}
	return Rect{X: p.X - 25*s, Y: p.Y - 70*s, W: 50 * s, H: 70 * s}
}

func (p *Player) advanceShieldTimeline() {
	// Child Symbol695 exists only once Symbol696 reaches Flash frame6
	// (zero-based frame5). It is a normal nested movie clip and keeps looping
	// even while the parent shield is stopped on frame22.
	wasChildVisible := p.ShieldFrame >= 5
	if p.ShieldPlaying {
		p.ShieldFrame++
		if p.ShieldFrame >= 30 {
			p.ShieldFrame = 21 // frame30 gotoAndPlay(22), then frame22 stop()
			p.ShieldPlaying = false
		}
		if p.ShieldFrame == 21 {
			p.ShieldPlaying = false // source frame22 stop()
		}
	}
	childVisible := p.ShieldFrame >= 5
	if childVisible {
		if !wasChildVisible || !p.ShieldChildActive {
			p.ShieldChildFrame = 0
			p.ShieldChildActive = true
		} else {
			p.ShieldChildFrame++
			if p.ShieldChildFrame >= 5 {
				p.ShieldChildFrame = 0
			}
		}
	} else {
		p.ShieldChildFrame = 0
		p.ShieldChildActive = false
	}
}

func (p *Player) updateShieldSource() {
	// DefineSprite_697_player late shield block.
	if p.ShieldTime > 0 {
		p.ShieldTime--
		if p.ShieldAlpha < 1 {
			p.ShieldAlpha += 1
			if p.ShieldAlpha > 1 {
				p.ShieldAlpha = 1
			}
		}
		if p.ShieldFrame == 0 {
			p.ShieldPlaying = true // shield.play(); frame advances next tick
		}
		return
	}

	if p.ShieldAlpha > 0 {
		p.ShieldAlpha -= 0.10
		if p.ShieldAlpha < 0 {
			p.ShieldAlpha = 0
		}
	}
	if p.ShieldAlpha <= 0.01 && p.ShieldFrame != 0 {
		// gotoAndPlay(1) immediately enters source frame1 whose script stop()s.
		p.ShieldFrame = 0
		p.ShieldPlaying = false
		p.ShieldChildFrame = 0
		p.ShieldChildActive = false
	}
}

func (p *Player) startInstagibTimeline() {
	// Symbol688 starts stopped on Flash frame1. bullet3 calls instagib.play(),
	// which resumes the existing playhead rather than restarting the effect.
	if p.InstagibFrame == 0 && !p.InstagibPlaying {
		p.InstagibPlaying = true
	}
}

func (p *Player) advanceInstagibTimeline() {
	if !p.InstagibPlaying {
		return
	}
	// Symbol688: zero-based frame1..60 is the visible/delayed-death section;
	// zero-based frame61 executes _parent.SELFDESTRUCT().
	p.InstagibFrame++
	if p.InstagibFrame >= 61 {
		p.InstagibPlaying = false
		p.KillSelf = true
	}
}

func (p *Player) updatePowerupTimers() {
	if p.PortalCooldown > 0 {
		p.PortalCooldown--
	}
	if p.TearGasTime > 0 {
		p.TearGasTime--
	}
	if p.StunTime > 0 {
		p.StunTime--
		if p.StunTime == 0 {
			clearStun(p)
		}
	}
	if p.BlindTime > 0 {
		p.BlindTime--
		if p.BlindTime == 0 {
			clearBlind(p)
		}
	}
	if p.InvisibleTime > 0 {
		p.InvisibleTime--
		p.Alpha -= 0.1
		if p.Alpha < 0 {
			p.Alpha = 0
		}
	} else if p.Alpha < 1 {
		p.Alpha += 0.1
		if p.Alpha > 1 {
			p.Alpha = 1
		}
	}
	p.updateShieldSource()
	p.tickArsenal2Timers()
	if p.JetFuel > 0 {
		// Late source tick: this happens after the jetpack drop/visibility checks.
		// It can make fuel slightly negative; the pack is dropped next frame.
		p.JetFuel -= 0.12
	}
	if p.SpeedTime >= 0 {
		p.SpeedTime--
	}
	if p.MiniTime >= 0 {
		p.MiniTime--
		if p.MiniTime > 260 {
			p.MiniMulti += (0.6 - p.MiniMulti) / 6
			p.PlayerScale += (0.5 - p.PlayerScale) / 3
		}
		if p.MiniTime == 260 {
			p.MiniMulti = 0.6
			p.PlayerScale = 0.5
		}
		if p.MiniTime <= 40 {
			p.MiniMulti += (1 - p.MiniMulti) / 6
			p.PlayerScale += (0.8 - p.PlayerScale) / 3
		}
	} else {
		if p.MiniMulti != 1 {
			p.MiniMulti = 1
		}
		if p.PlayerScale != 0.8 {
			p.PlayerScale = 0.8
		}
	}
}

func (p *Player) Kill(m Map) {
	if !p.Active {
		return
	}
	p.LastDeathBy = p.LastHitBy
	p.LastDeathX = p.X
	p.LastDeathY = p.Y
	p.LastDeathMod = 1
	if p.CheapTimer < 120 {
		p.LastDeathMod = 2
	} else if p.HitByGrenade {
		p.LastDeathMod = 3
	}
	if !p.IsDouble {
		p.Deaths++
	}
	p.DeathSerial++
	p.Lives--
	if p.Lives < 0 {
		p.Lives = 0
	}
	if p.Lives <= 0 {
		p.Active = false
		p.X = 0
		p.Y = 1100
		p.VX = 0
		p.VY = 0
		p.Alpha = 0
		p.ShieldTime = 0
		p.InvisibleTime = 0
		p.JetFuel = 0
		p.SpeedTime = 0
		p.KillSelf = false
		p.InstagibFrame = 0
		p.InstagibPlaying = false
		p.clearBurn()
		clearBlind(p)
		clearStun(p)
		p.TearGasTime = 0
		p.clearArsenal2State()
		return
	}
	p.Respawn(m)
}

func (p *Player) Respawn(m Map) {
	// DefineSprite_697_player.respawn(): weapon branch is chosen before the
	// spawn position/state is reset.
	switch p.GameMode {
	case SourceGameModeInstagib:
		p.EquipWeapon(9)
	case SourceGameModeGunGame:
		p.EquipWeapon(p.CurrentGun)
	default: // source modes 1,3,5
		p.EquipWeapon(p.DefaultWeapon)
	}

	// GM1's player respawn uses -1000. GM2's DefineSprite_823_player source
	// uses exactly -500; retaining the GM1 value gives GM2 twice the fall and
	// enough speed to tunnel through its 24/27px platform shapes.
	p.Y = -1000
	if isGM2MapID(m.Number) {
		p.Y = -500
	}
	p.X = m.SpawnMinX
	width := int(m.SpawnMaxX - m.SpawnMinX)
	if width > 0 {
		// AS2 random(width) is an integer 0..width-1.
		p.X += float64(rand.Intn(width))
	}
	p.VY = 0
	p.VX = 0
	p.JumpNum = 1
	p.FreePass = false
	p.Grounded = false
	p.JumpHeld = false
	p.DownHeld = false
	p.LastHitBy = 0
	p.HitByGrenade = false
	p.HitNumber = 0
	p.HitTimer = 0
	p.InstagibFrame = 0
	p.InstagibPlaying = false
	p.clearBurn()
	p.FireContactCooldown = 0
	p.PortalCooldown = 0
	p.AISearchTime = 0
	p.AISearchPlayerID = 0
	p.AIFireCadence = 0
	p.AIFlashAvoid = 0
	p.CheapTimer = 0
	clearBlind(p)
	clearStun(p)
	p.TearGasTime = 0

	p.Grenades = 3
	if p.PerkNumber == 8 {
		p.Grenades += 2
	}
	if p.AbilityNumber == abilityGrenadier {
		p.Grenades += grenadierBonusThrowables
	}
	p.resetAbilityForLife()
	p.clearArsenal2State()
	p.GrenadeHeld = false
	p.GrenadePower = 0
	if p.PortalNextColor != PortalBlue && p.PortalNextColor != PortalOrange {
		p.PortalNextColor = PortalBlue
	}
	p.PortalCooldown = 0
	p.InvisibleTime = 0
	p.ShieldTime = 0
	p.JetFuel = 0
	if p.RuleInfiniteJetpack {
		p.JetFuel = 100
	}
	if p.AISpecial == sourceAISpecialJetpack {
		// playerAI3.respawn() always restores a full jet pack.
		p.JetFuel = 100
	}
	p.SpeedTime = 0
	p.MiniTime = 0
	p.MiniMulti = 1
	p.PlayerScale = 0.8
	p.Alpha = 1
	p.JetpackAlpha = 0
	p.JetThrusted = false
	p.JetDropped = false
	p.LegFrame1 = 0
	p.LegFrame2 = 0
	p.LegPlaying1 = false
	p.LegPlaying2 = false

	if p.PerkNumber == 9 && p.GameMode != SourceGameModeGunGame && p.GameMode != SourceGameModeInstagib {
		p.EquipWeapon(rand.Intn(57) + 10)
	}
	if p.GameMode == SourceGameModeSurvival {
		p.ShieldTime = 140
	}
}

func sourceDefaultPlayerColor(id int) int {
	// Defaults from DefineSprite_1309/frame_1/DoAction.as.
	switch id {
	case 1:
		return 2
	case 2:
		return 5
	case 3:
		return 8
	case 4:
		return 10
	default:
		return 2
	}
}

func (p *Player) advanceLegTimelines(len1, len2 int) {
	if !p.Active {
		return
	}
	if p.JumpNum != 2 {
		p.LegFrame1, p.LegFrame2 = 0, 0
		p.LegPlaying1, p.LegPlaying2 = false, false
		p.WalkAnim = 0
		return
	}

	movingFast := math.Abs(p.VX) > 3
	// startwalk(): if the leg clip is stopped on Flash frame 1, pressing a
	// movement key executes gotoAndPlay(2) immediately.
	if p.WalkRequested && p.LegFrame1 == 0 && !p.LegPlaying1 {
		if len1 > 1 {
			p.LegFrame1 = 1
			p.LegPlaying1 = true
		}
		if len2 > 1 {
			p.LegFrame2 = 1
			p.LegPlaying2 = true
		}
	} else {
		if movingFast {
			p.LegPlaying1 = true
			p.LegPlaying2 = true
		}
		steps := 1
		if movingFast && p.burnFastLegs() {
			steps = 2 // burning panic: frantic leg cycle
		}
		for i := 0; i < steps; i++ {
			p.LegFrame1, p.LegPlaying1 = advanceFlashStoppedLoop(p.LegFrame1, p.LegPlaying1, movingFast, len1)
			p.LegFrame2, p.LegPlaying2 = advanceFlashStoppedLoop(p.LegFrame2, p.LegPlaying2, movingFast, len2)
			p.updateWalkAnimFromLegs()
		}
	}

	p.updateWalkAnimFromLegs()
	if !movingFast && p.LegFrame1 == 0 {
		p.WalkAnim = 0
	}
}

// updateWalkAnimFromLegs: Symbol 189 frame scripts update parent.walkanim.
func (p *Player) updateWalkAnimFromLegs() {
	if p.LegFrame2 == 5 {
		p.WalkAnim = 2
	}
	if p.LegFrame2 == 14 {
		p.WalkAnim = 1
	}
}

func (p *Player) advanceHeadTimeline(timeline []SourceTransformFrame) {
	if !p.Active || len(timeline) == 0 {
		return
	}
	// Symbol 239 frame 1 executes gotoAndPlay(random(50)+2) on creation.
	// Frame 60 executes gotoAndPlay(2), so the steady loop is zero-based 1..58.
	p.HeadFrame++
	if p.HeadFrame >= 59 || p.HeadFrame >= len(timeline) {
		p.HeadFrame = 1
	}
	if p.HeadFrame >= 0 && p.HeadFrame < len(timeline) && timeline[p.HeadFrame].Valid {
		p.VisualHeadY = timeline[p.HeadFrame].Matrix.TY
	}
}

func (p *Player) updateSourceVisualState() {
	if !p.Active {
		return
	}
	pose := poseForWeapon(p.Weapon.Def.Number)
	anim := sourceWeaponAnim(p.Weapon.Def.Number)

	// idletime is advanced after shooting in the source player.onEnterFrame.
	if p.IdleTime <= p.IdleMax {
		p.IdleTime++
	}
	weaponBeforeFrame40 := p.Weapon.Frame < 39 // Flash _currentframe < 40
	idle := p.IdleTime >= p.IdleMax && p.Weapon.Def.Number != 55 && weaponBeforeFrame40
	if idle {
		p.VisualGunX += (-5.5 - p.VisualGunX) / 3
		p.VisualGunY += (10.85 - p.VisualGunY) / 3
		p.VisualGunRotation += (anim.IdleRotate - p.VisualGunRotation) / 3
	} else {
		p.VisualHand1ChildX += (pose.ShootX - p.VisualHand1ChildX) / 3
		p.VisualHand1ChildY += (pose.ShootY - p.VisualHand1ChildY) / 3
		p.VisualHand2ChildX += (pose.HandX - p.VisualHand2ChildX) / 3
		p.VisualHand2ChildY += (pose.HandY - p.VisualHand2ChildY) / 3
		p.VisualGunX += (pose.ShootX - p.VisualGunX) / 3
		p.VisualGunY += (pose.ShootY - p.VisualGunY) / 3
		p.VisualGunRotation += -p.VisualGunRotation / 3
	}

	// Late idle-hand block from the same source frame.
	if idle {
		switch p.WalkAnim {
		case 1:
			p.VisualHand1ChildX += -p.VisualHand1ChildX / 3
			p.VisualHand2ChildX += (15 - p.VisualHand2ChildX) / 3
		case 2:
			p.VisualHand1ChildX += (-10 - p.VisualHand1ChildX) / 3
			p.VisualHand2ChildX += (25 - p.VisualHand2ChildX) / 3
		default:
			p.VisualHand1ChildX += (-5 - p.VisualHand1ChildX) / 3
			p.VisualHand2ChildX += (20 - p.VisualHand2ChildX) / 3
		}
		p.VisualHand1ChildY += (10.5 - p.VisualHand1ChildY) / 3
		p.VisualHand2ChildY += (-3.75 - p.VisualHand2ChildY) / 3
		if p.Weapon.Def.Number == 178 {
			// The upright compound bow is carried by its riser: the second
			// hand closes above the bow hand instead of floating in front.
			p.VisualHand2ChildX += (-5.5 - p.VisualHand2ChildX) / 3
			p.VisualHand2ChildY += (-11.75 - p.VisualHand2ChildY) / 3
		}
	}
	// Source unconditionally assigns hand1.gun._x = hand1.hand._x here.
	p.VisualGunX = p.VisualHand1ChildX

	if p.VY <= -2 {
		p.VisualLeg1Rotation += (80*float64(p.Facing) - p.VisualLeg1Rotation) / 3
		p.VisualLeg2Rotation += (80*float64(p.Facing) - p.VisualLeg2Rotation) / 3
		p.VisualBodyY += (-70 - p.VisualBodyY) / 5
	} else if p.VY >= 2 {
		p.VisualLeg1Rotation += (-10*float64(p.Facing) - p.VisualLeg1Rotation) / 3
		p.VisualLeg2Rotation += (-10*float64(p.Facing) - p.VisualLeg2Rotation) / 3
		p.VisualBodyY += (-55 - p.VisualBodyY) / 5
	} else {
		p.VisualLeg1Rotation += -p.VisualLeg1Rotation / 1.5
		p.VisualLeg2Rotation += -p.VisualLeg2Rotation / 1.5
		p.VisualBodyY += (-60 - p.VisualBodyY) / 2
	}

	// Exact source target: -46 + body.head.head._y.
	eyesTarget := -46 + p.VisualHeadY
	if math.Abs(eyesTarget-p.VisualEyesY) >= 1 {
		p.VisualEyesY += (eyesTarget - p.VisualEyesY) / 5
		p.VisualHand1Y += (-35 - p.VisualHand1Y) / 5
		p.VisualHand2Y += (-25 - p.VisualHand2Y) / 5
	} else {
		p.VisualEyesY = math.Round(eyesTarget)
	}
	p.burnFlailPose()
}

func advanceFlashStoppedLoop(frame int, playing, keepPlaying bool, length int) (int, bool) {
	if length <= 0 {
		return 0, false
	}
	if frame < 0 || frame >= length {
		frame = 0
	}
	if !playing {
		return frame, false
	}
	frame++
	if frame >= length {
		frame = 0
		// Frame 1 of both leg movie clips executes stop(). While the player is
		// still moving, player.onEnterFrame calls play() again on the next tick.
		if !keepPlaying {
			playing = false
		}
	}
	return frame, playing
}

func (p *Player) EquipWeapon(number int) {
	def, ok := WeaponByNumber(number)
	if !ok {
		return
	}
	p.Weapon = NewWeapon(number)
	p.AkimboHand = 0 // a new gun always starts on the main hand
	// The attached gun's first frame calls adjustrof() after getgun() returns.
	// That leaves waittime at ROF-2 for ordinary guns (or -10 for pistols),
	// so a freshly picked-up weapon needs only the source's short startup delay
	// instead of a full extra ROF cycle.
	if p.FirepowerMulti > 0 && p.FirepowerMulti != 1 {
		p.Weapon.Def.Firepower *= p.FirepowerMulti
	}
	// attachMovie() creates the replacement gun at the hand1 origin.
	p.VisualGunX = 0
	p.VisualGunY = 0
	p.VisualGunRotation = 0
	p.VisualHand1Alpha = 1
	p.VisualHand2Alpha = 1
	if p.PerkNumber == 7 {
		base := p.Weapon.Bullets
		p.Weapon.Bullets += int(math.Ceil(float64(base) * 0.333))
	}
	// A few original gun timelines do not write weight at all; in Flash that
	// leaves the previous player.weight untouched.
	if def.Weight > 0 {
		p.Weight = def.Weight
	}
	if p.PerkNumber == 2 {
		p.Weight = 1
	}
	if p.AISpecial == sourceAISpecialBoss {
		// playerAIboss.adjustrof(): boss weapons always have 4x ammo and weight 1.
		p.Weapon.Bullets *= 4
		p.Weight = 1
	}
}

func (p *Player) ResetRound(m Map) {
	p.configureSourceGameMode(p.GameMode, p.TotalLives, m)
}
