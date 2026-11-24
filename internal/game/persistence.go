package game

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hajimehoshi/ebiten/v2"
)

const persistenceVersion = 10

// AppConfig contains machine/user preferences. It is deliberately separate
// from campaign progress so settings can evolve without touching save data.
type AppConfig struct {
	Version             int     `json:"version"`
	WindowWidth         int     `json:"window_width"`
	WindowHeight        int     `json:"window_height"`
	WindowX             int     `json:"window_x"`
	WindowY             int     `json:"window_y"`
	WindowPositionSaved bool    `json:"window_position_saved"`
	Fullscreen          bool    `json:"fullscreen"`
	MusicOn             bool    `json:"music_on"`
	SoundOn             bool    `json:"sound_on"`
	MusicVolume         float64 `json:"music_volume"`
	SoundVolume         float64 `json:"sound_volume"`
	LoudnessEQ          bool    `json:"loudness_eq"`
	AllowCheats         bool    `json:"allow_cheats"`
	Quality             int     `json:"quality"`
	// Version 7 display settings (local presentation only, see ui_display.go).
	ScalingMode   int `json:"scaling_mode"`
	ScalingFilter int `json:"scaling_filter"`
	// VSync mirrors FrameRate == VSYNC so an older build reading this file
	// keeps a sensible setting; version 8 reads FrameRate.
	VSync        bool        `json:"vsync"`
	FrameRate    int         `json:"frame_rate"`    // version 8: displayFrameRate*
	SmoothMotion bool        `json:"smooth_motion"` // version 8: render interpolation
	ScreenShake  bool        `json:"screen_shake"`
	PowerSave    bool        `json:"power_save"`
	Monitor      int         `json:"monitor"`
	Controls     [4]Controls `json:"controls"`
	// PublicListHTTPS (version 9): OPEN Internet sessions are announced to,
	// and the browser reads, the public HTTPS list on ntfy.sh.
	PublicListHTTPS bool `json:"public_list_https"`
	// Language (version 10): UI language code (i18n_langs.go). Empty until
	// the first load, which picks the Windows UI language.
	Language string `json:"language,omitempty"`
}

// GM2ChallengeProgress mirrors arena2gamedata.challenge[i]: medal is 0..3 and
// BestTimeMS stores Flash getTimer() elapsed milliseconds (0 means no result).
type GM2ChallengeProgress struct {
	Medal      int `json:"medal"`
	BestTimeMS int `json:"best_time_ms"`
}

// SaveData contains game progress only. GM1 and GM2 are deliberately kept as
// separate campaigns: GM2's sixteen missions are a different campaign, not an
// append-only continuation of the ten GM1 missions.
type SaveData struct {
	Version             int                            `json:"version"`
	CampaignLevels      [10]int                        `json:"campaign_levels"`
	CampaignGuns        [57]bool                       `json:"campaign_guns"`
	GM2CampaignLevels   [16]int                        `json:"gm2_campaign_levels"`
	GM2Challenges       [7]GM2ChallengeProgress        `json:"gm2_challenges"`
	ExtraCampaignLevels [extraCampaignMissionCount]int `json:"extra_campaign_levels"`
	// ZombieRecords: best wave / score per "<arena id>/<mode>" (zombie_menu.go).
	ZombieRecords map[string]ZombieRecord `json:"zombie_records,omitempty"`
}

// ZombieRecord is the best result of one zombie arena and mode.
type ZombieRecord struct {
	BestWave  int `json:"best_wave"`
	BestScore int `json:"best_score"`
	Wins      int `json:"wins"`
	Games     int `json:"games"`
}

func DefaultAppConfig() AppConfig {
	cfg := AppConfig{
		Version:      persistenceVersion,
		WindowWidth:  ScreenWidth,
		WindowHeight: ScreenHeight,
		MusicOn:      true,
		SoundOn:      true,
		MusicVolume:  1,
		SoundVolume:  1,
		LoudnessEQ:   false,
		AllowCheats:  false,
		Quality:      2,
		VSync:        true,
		FrameRate:    displayFrameRateVSync,
		SmoothMotion: true,
		ScreenShake:  true,
		// The HTTPS public list is on by default (Options > GAME).
		PublicListHTTPS: true,
		// LoadAppConfig replaces it with the system language on first run.
		Language: "en",
	}
	for i := range cfg.Controls {
		cfg.Controls[i] = OriginalControls(i + 1)
	}
	return cfg
}

func defaultCampaignState() ([10]int, [57]bool) {
	var levels [10]int
	var guns [57]bool
	levels[0] = 1
	levels[1] = 1
	for i := range guns {
		guns[i] = true
	}
	for _, i := range []int{18, 19, 20, 21, 22, 29, 30, 31, 32, 33, 40, 41, 42, 43, 44, 52, 53, 54, 55, 56} {
		guns[i] = false
	}
	return levels, guns
}

func defaultGM2CampaignState() [16]int {
	var levels [16]int
	// arena2gamedata defaults: missions 1 and 2 are available, 3..16 locked.
	levels[0] = 1
	levels[1] = 1
	return levels
}

// normalizeExtraCampaignLevels upgrades saves made with fewer EXTRA
// missions: missions appended later decode as locked (0), so the one after
// the last completed mission is unlocked again. Mission 1 is always open.
func normalizeExtraCampaignLevels(levels [extraCampaignMissionCount]int) [extraCampaignMissionCount]int {
	if levels[0] == 0 {
		levels[0] = 1
	}
	for i := 1; i < len(levels); i++ {
		if levels[i] == 0 && levels[i-1] == 2 {
			levels[i] = 1
		}
	}
	return levels
}

func defaultExtraCampaignState() [extraCampaignMissionCount]int {
	var levels [extraCampaignMissionCount]int
	levels[0] = 1
	return levels
}

func DefaultSaveData() SaveData {
	levels, guns := defaultCampaignState()
	return SaveData{
		Version:             persistenceVersion,
		CampaignLevels:      levels,
		CampaignGuns:        guns,
		GM2CampaignLevels:   defaultGM2CampaignState(),
		ExtraCampaignLevels: defaultExtraCampaignState(),
	}
}

func persistentDataDir() (string, error) {
	if dir := os.Getenv("GUNMAYHEM_DATA_DIR"); dir != "" {
		return dir, nil
	}
	executable, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(executable), "data"), nil
}

func persistentPath(name string) (string, error) {
	dir, err := persistentDataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, name), nil
}

func loadJSON(path string, dst any) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return fmt.Errorf("decode %s: %w", filepath.Base(path), err)
	}
	return nil
}

func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	// Windows does not consistently allow replacing an existing file via
	// Rename, so remove the old tiny JSON only after the replacement is ready.
	_ = os.Remove(path)
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func normalizeConfig(cfg AppConfig) AppConfig {
	defaults := DefaultAppConfig()
	oldVersion := cfg.Version
	if oldVersion < 3 {
		if cfg.MusicOn {
			cfg.MusicVolume = 1
		} else {
			cfg.MusicVolume = 0
		}
		if cfg.SoundOn {
			cfg.SoundVolume = 1
		} else {
			cfg.SoundVolume = 0
		}
	}
	if oldVersion < 7 {
		// Version 7 added the DISPLAY tab. Older files never stored these, so
		// they start from the defaults (FIT, AUTO filter, vsync and shake on).
		cfg.ScalingMode = defaults.ScalingMode
		cfg.ScalingFilter = defaults.ScalingFilter
		cfg.VSync = defaults.VSync
		cfg.ScreenShake = defaults.ScreenShake
		cfg.PowerSave = defaults.PowerSave
		cfg.Monitor = defaults.Monitor
	}
	if oldVersion < 8 {
		// Version 8 replaced the VSYNC toggle with FRAME RATE and added
		// SMOOTH MOTION (on). VSYNC OFF used to mean uncapped.
		if cfg.VSync {
			cfg.FrameRate = displayFrameRateVSync
		} else {
			cfg.FrameRate = displayFrameRateUnlimited
		}
		cfg.SmoothMotion = defaults.SmoothMotion
	}
	if oldVersion < 9 {
		// Version 9 added the HTTPS public session list (on by default).
		cfg.PublicListHTTPS = defaults.PublicListHTTPS
	}
	if oldVersion < 10 {
		// Version 10 added Options > GAME > LANGUAGE; LoadAppConfig fills an
		// empty language with the system language.
		cfg.Language = ""
	}
	if cfg.Language != "" {
		cfg.Language = normalizeLanguageCode(cfg.Language)
	}
	cfg.Version = persistenceVersion
	if cfg.FrameRate < 0 || cfg.FrameRate >= displayFrameRateCount {
		cfg.FrameRate = defaults.FrameRate
	}
	cfg.VSync = displayFrameRateVSyncOn(cfg.FrameRate)
	if cfg.ScalingMode < 0 || cfg.ScalingMode >= displayScalingCount {
		cfg.ScalingMode = defaults.ScalingMode
	}
	if cfg.ScalingFilter < 0 || cfg.ScalingFilter >= displayFilterCount {
		cfg.ScalingFilter = defaults.ScalingFilter
	}
	if cfg.Monitor < 0 || cfg.Monitor > 15 {
		cfg.Monitor = defaults.Monitor
	}
	if cfg.WindowWidth < 480 || cfg.WindowWidth > 7680 {
		cfg.WindowWidth = defaults.WindowWidth
	}
	if cfg.WindowHeight < 270 || cfg.WindowHeight > 4320 {
		cfg.WindowHeight = defaults.WindowHeight
	}
	if cfg.MusicVolume < 0 || cfg.MusicVolume > 1 {
		cfg.MusicVolume = defaults.MusicVolume
	}
	if cfg.SoundVolume < 0 || cfg.SoundVolume > 1 {
		cfg.SoundVolume = defaults.SoundVolume
	}
	cfg.MusicOn = cfg.MusicVolume > 0
	cfg.SoundOn = cfg.SoundVolume > 0
	if cfg.Quality < 1 || cfg.Quality > 3 {
		cfg.Quality = defaults.Quality
	}
	for i := range cfg.Controls {
		c := cfg.Controls[i]
		if c.Up <= 0 || c.Left <= 0 || c.Down <= 0 || c.Right <= 0 || c.Shoot <= 0 || c.Grenade <= 0 {
			cfg.Controls[i] = defaults.Controls[i]
		}
	}
	// Configs saved before the ABILITY key existed have Ability=0.
	migrateAbilityKeys(&cfg.Controls)
	return cfg
}

func normalizeSave(save SaveData) SaveData {
	defaults := DefaultSaveData()
	save.Version = persistenceVersion
	for i, state := range save.CampaignLevels {
		if state < 0 || state > 2 {
			save.CampaignLevels[i] = defaults.CampaignLevels[i]
		}
	}
	// GM1 levels 1 and 2 are available from a fresh game and should never
	// become inaccessible due to a damaged/old save file.
	if save.CampaignLevels[0] == 0 {
		save.CampaignLevels[0] = 1
	}
	if save.CampaignLevels[1] == 0 {
		save.CampaignLevels[1] = 1
	}

	for i, state := range save.GM2CampaignLevels {
		if state < 0 || state > 2 {
			save.GM2CampaignLevels[i] = defaults.GM2CampaignLevels[i]
		}
	}
	// Exact GM2 SharedObject defaults from frame_2/DoAction.as.
	if save.GM2CampaignLevels[0] == 0 {
		save.GM2CampaignLevels[0] = 1
	}
	if save.GM2CampaignLevels[1] == 0 {
		save.GM2CampaignLevels[1] = 1
	}
	for i, state := range save.ExtraCampaignLevels {
		if state < 0 || state > 2 {
			save.ExtraCampaignLevels[i] = defaults.ExtraCampaignLevels[i]
		}
	}
	// EXTRA is our own continuation and remains independently playable even
	// when loading an older save that did not contain this progress array.
	if save.ExtraCampaignLevels[0] == 0 {
		save.ExtraCampaignLevels[0] = 1
	}
	// Versions 5 and 6 extend EXTRA first from 8 to 12, then to 20 missions.
	// A completed former final mission must immediately expose the appended
	// continuation instead of leaving it behind zero-filled array entries.
	for i := 0; i < len(save.ExtraCampaignLevels)-1; i++ {
		if save.ExtraCampaignLevels[i] == 2 && save.ExtraCampaignLevels[i+1] == 0 {
			save.ExtraCampaignLevels[i+1] = 1
		}
	}
	for key, rec := range save.ZombieRecords {
		if key == "" || len(key) > 64 || rec.BestWave < 0 || rec.BestScore < 0 || rec.Wins < 0 || rec.Games < 0 {
			delete(save.ZombieRecords, key)
		}
	}
	for i, challenge := range save.GM2Challenges {
		if challenge.Medal < 0 || challenge.Medal > 3 {
			save.GM2Challenges[i].Medal = 0
		}
		if challenge.BestTimeMS < 0 {
			save.GM2Challenges[i].BestTimeMS = 0
		}
	}
	return save
}

func LoadAppConfig() (AppConfig, error) {
	cfg := DefaultAppConfig()
	path, err := persistentPath("config.json")
	if err != nil {
		return cfg, err
	}
	if err := loadJSON(path, &cfg); err != nil {
		cfg = DefaultAppConfig()
		cfg.Language = detectSystemLanguage()
		return cfg, err
	}
	cfg = normalizeConfig(cfg)
	if cfg.Language == "" {
		cfg.Language = detectSystemLanguage()
	}
	return cfg, nil
}

func LoadSaveData() (SaveData, error) {
	save := DefaultSaveData()
	path, err := persistentPath("save.json")
	if err != nil {
		return save, err
	}
	if err := loadJSON(path, &save); err != nil {
		return DefaultSaveData(), err
	}
	return normalizeSave(save), nil
}

func SaveAppConfig(cfg AppConfig) error {
	path, err := persistentPath("config.json")
	if err != nil {
		return err
	}
	return writeJSON(path, normalizeConfig(cfg))
}

func SaveGameData(save SaveData) error {
	path, err := persistentPath("save.json")
	if err != nil {
		return err
	}
	return writeJSON(path, normalizeSave(save))
}

// ApplyWindowConfig must be called before RunGame. The logical game surface
// remains 900x600; only the desktop window changes size.
func ApplyWindowConfig(cfg AppConfig) {
	cfg = normalizeConfig(cfg)
	ebiten.SetWindowSizeLimits(displayMinWindowW, displayMinWindowH, -1, -1)
	if cfg.Monitor > 0 {
		if monitors := ebiten.AppendMonitors(nil); cfg.Monitor < len(monitors) {
			ebiten.SetMonitor(monitors[cfg.Monitor])
		}
	}
	ebiten.SetWindowSize(cfg.WindowWidth, cfg.WindowHeight)
	if cfg.WindowPositionSaved {
		ebiten.SetWindowPosition(cfg.WindowX, cfg.WindowY)
	}
	ebiten.SetFullscreen(cfg.Fullscreen)
	ebiten.SetVsyncEnabled(displayFrameRateVSyncOn(cfg.FrameRate))
	ebiten.SetScreenClearedEveryFrame(!cfg.PowerSave)
}

func NewPersistent(cfg AppConfig, save SaveData) *Game {
	g := New()
	cfg = normalizeConfig(cfg)
	save = normalizeSave(save)
	g.persistent = true
	g.windowedWidth = cfg.WindowWidth
	g.windowedHeight = cfg.WindowHeight
	g.windowedX = cfg.WindowX
	g.windowedY = cfg.WindowY
	g.windowPositionSaved = cfg.WindowPositionSaved
	g.musicOn = cfg.MusicOn
	g.soundOn = cfg.SoundOn
	g.musicVolume = cfg.MusicVolume
	g.soundVolume = cfg.SoundVolume
	g.loudnessEQ = cfg.LoudnessEQ
	g.allowCheats = cfg.AllowCheats
	g.quality = cfg.Quality
	g.displayScaling = cfg.ScalingMode
	g.displayFilter = cfg.ScalingFilter
	g.displayFrameRate = cfg.FrameRate
	g.displaySmoothMotion = cfg.SmoothMotion
	g.publicListHTTPS = cfg.PublicListHTTPS
	setLanguage(cfg.Language)
	g.displayScreenShake = cfg.ScreenShake
	g.displayPowerSave = cfg.PowerSave
	g.displayMonitor = cfg.Monitor
	g.controlConfigs = cfg.Controls
	g.players[0].Controls = g.controlConfigs[0]
	g.players[1].Controls = g.controlConfigs[1]
	g.campaignLevels = save.CampaignLevels
	g.campaignGuns = save.CampaignGuns
	g.gm2CampaignLevels = save.GM2CampaignLevels
	g.gm2Challenges = save.GM2Challenges
	g.extraCampaignLevels = normalizeExtraCampaignLevels(save.ExtraCampaignLevels)
	g.zombieRecords = make(map[string]ZombieRecord, len(save.ZombieRecords))
	for k, v := range save.ZombieRecords {
		g.zombieRecords[k] = v
	}
	setSourceRenderQuality(g.quality)
	g.startAutomaticUpdateCheck()
	return g
}

func (g *Game) captureWindowedState() {
	if g == nil || !g.persistent || ebiten.IsFullscreen() {
		return
	}
	w, h := ebiten.WindowSize()
	x, y := ebiten.WindowPosition()
	if w >= 480 && h >= 270 {
		g.windowedWidth = w
		g.windowedHeight = h
	}
	g.windowedX = x
	g.windowedY = y
	g.windowPositionSaved = true
}

func (g *Game) trackWindowPersistence() {
	if g == nil || !g.persistent || ebiten.IsFullscreen() {
		return
	}
	w, h := ebiten.WindowSize()
	x, y := ebiten.WindowPosition()
	if w < 480 || h < 270 {
		return
	}
	changed := w != g.windowedWidth || h != g.windowedHeight || !g.windowPositionSaved || x != g.windowedX || y != g.windowedY
	if changed {
		g.windowedWidth = w
		g.windowedHeight = h
		g.windowedX = x
		g.windowedY = y
		g.windowPositionSaved = true
		if g.displayPresetIndex() < 0 {
			// Remember a dragged size as the Options WINDOW SIZE "CUSTOM" choice.
			g.displayCustomW, g.displayCustomH = w, h
		}
		// Debounce disk writes while the user is actively dragging/resizing.
		g.windowPersistCountdown = 30
		return
	}
	if g.windowPersistCountdown > 0 {
		g.windowPersistCountdown--
		if g.windowPersistCountdown == 0 {
			_ = g.saveConfig()
		}
	}
}

func (g *Game) currentAppConfig() AppConfig {
	cfg := DefaultAppConfig()
	cfg.MusicOn = g.musicOn
	cfg.SoundOn = g.soundOn
	cfg.MusicVolume = g.musicVolume
	cfg.SoundVolume = g.soundVolume
	cfg.LoudnessEQ = g.loudnessEQ
	cfg.AllowCheats = g.allowCheats
	cfg.Quality = g.quality
	cfg.ScalingMode = g.displayScaling
	cfg.ScalingFilter = g.displayFilter
	cfg.FrameRate = g.displayFrameRate
	cfg.VSync = displayFrameRateVSyncOn(g.displayFrameRate)
	cfg.SmoothMotion = g.displaySmoothMotion
	cfg.PublicListHTTPS = g.publicListHTTPS
	cfg.Language = currentLanguage()
	cfg.ScreenShake = g.displayScreenShake
	cfg.PowerSave = g.displayPowerSave
	cfg.Monitor = g.displayMonitor
	cfg.Controls = g.controlConfigs
	if g.persistent {
		g.captureWindowedState()
		cfg.WindowWidth = g.windowedWidth
		cfg.WindowHeight = g.windowedHeight
		cfg.WindowX = g.windowedX
		cfg.WindowY = g.windowedY
		cfg.WindowPositionSaved = g.windowPositionSaved
		cfg.Fullscreen = ebiten.IsFullscreen()
	}
	return cfg
}

func (g *Game) currentSaveData() SaveData {
	return SaveData{
		Version:             persistenceVersion,
		CampaignLevels:      g.campaignLevels,
		CampaignGuns:        g.campaignGuns,
		GM2CampaignLevels:   g.gm2CampaignLevels,
		GM2Challenges:       g.gm2Challenges,
		ExtraCampaignLevels: g.extraCampaignLevels,
		ZombieRecords:       g.zombieRecords,
	}
}

func (g *Game) saveConfig() error {
	if g == nil || !g.persistent {
		return nil
	}
	return SaveAppConfig(g.currentAppConfig())
}

func (g *Game) saveProgress() error {
	if g == nil || !g.persistent {
		return nil
	}
	return SaveGameData(g.currentSaveData())
}

// SavePersistentState is called on normal exit and can also be used by future
// pause/menu actions. It captures the latest desktop window state as well as
// settings and campaign progress.
func (g *Game) SavePersistentState() error {
	if g == nil || !g.persistent {
		return nil
	}
	if err := g.saveConfig(); err != nil {
		return err
	}
	return g.saveProgress()
}
