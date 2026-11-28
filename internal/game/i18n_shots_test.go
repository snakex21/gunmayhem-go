package game

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/hajimehoshi/ebiten/v2"
)

// Localization screenshots (docs/localization.md):
//
//	GUNMAYHEM_ART_SHOTS=<dir> GUNMAYHEM_I18N_SHOTS=pl,de,ja go test ./internal/game -run XXX
//
// renders the key screens in each listed language ("all" = every language)
// as <dir>/<lang>_<screen>.png instead of the art shots.

func i18nShotLanguages() []string {
	v := strings.TrimSpace(os.Getenv("GUNMAYHEM_I18N_SHOTS"))
	if v == "" {
		return nil
	}
	if v == "all" {
		var out []string
		for _, l := range i18nLanguages {
			out = append(out, l.Code)
		}
		return out
	}
	var out []string
	for _, c := range strings.Split(v, ",") {
		if c = strings.TrimSpace(c); c != "" {
			out = append(out, normalizeLanguageCode(c))
		}
	}
	return out
}

type i18nShot struct {
	name string
	draw func(t *testing.T, screen *ebiten.Image)
}

func i18nShots() []i18nShot {
	menu := func(setup func(t *testing.T) *Game) func(t *testing.T, screen *ebiten.Image) {
		return func(t *testing.T, screen *ebiten.Image) {
			g := setup(t)
			g.drawMenu(screen)
			_ = g.CloseNetplay()
		}
	}
	return []i18nShot{
		{"main_menu", menu(func(t *testing.T) *Game { return newMainMenuGame() })},
		{"options", menu(func(t *testing.T) *Game {
			g := New()
			g.screen = screenOptions
			g.runOptionsUpdate(uiInput{X: -10, Y: -10})
			g.optionsUI.focus = "opt.lang"
			g.optionsUI.keyboard = true
			g.runOptionsUpdate(uiInput{X: -10, Y: -10})
			return g
		})},
		{"custom_game", menu(func(t *testing.T) *Game {
			g := newCustomLocalGame(t)
			g.setCustomV2Page(customPageGame)
			g.runCustomLocalUpdate(uiInput{X: -10, Y: -10})
			return g
		})},
		{"loadout", menu(func(t *testing.T) *Game {
			g := newLoadoutGame(t, 0)
			g.customLoadoutTab = loadoutTabPerk
			g.runCustomLocalUpdate(uiInput{X: -10, Y: -10})
			g.runCustomLocalUpdate(uiInput{X: -10, Y: -10})
			return g
		})},
		{"online_browser", menu(func(t *testing.T) *Game { return newOnlineBrowserGame(t, 3) })},
		{"online_lobby", menu(func(t *testing.T) *Game { return newOnlineGuestLobby(t) })},
		{"zombie_setup", menu(func(t *testing.T) *Game {
			g := New()
			g.screen = screenZombieSetup
			g.runZombieSetupUpdate(uiInput{X: -10, Y: -10})
			return g
		})},
		{"campaign_briefing", menu(func(t *testing.T) *Game {
			g, _ := newCampaignUIGame(t, campaignSetExtra)
			g.openCampaignMission(g.campaignNextMission(campaignSetExtra))
			g.runCampaignUpdate(uiInput{X: -10, Y: -10})
			return g
		})},
		{"gun_library", menu(func(t *testing.T) *Game {
			g, _ := newLibraryGame(t)
			return g
		})},
		{"pause", func(t *testing.T, screen *ebiten.Image) {
			g, _ := newPausedMatch(t)
			g.Draw(screen)
		}},
		{"hud", func(t *testing.T, screen *ebiten.Image) {
			g, _ := newPausedMatch(t)
			g.paused = false
			for i := 0; i < 3; i++ {
				_ = g.Update()
			}
			g.Draw(screen)
		}},
		{"zombie_shop", func(t *testing.T, screen *ebiten.Image) {
			g := newZombieTestGame(t, 0, [4]int{1, 0, 0, 0})
			g.players[0].RemoteControlled = false
			g.zombie.hostPlayer(g.players[0].ID).remote = false
			g.zombie.hud.Phase = zombiePhaseBreak
			g.zombieSetShopOpen(g.players[0], true)
			g.zombie.shop[0].browsing = true
			g.Draw(screen)
			g.drawZombieShops(screen)
		}},
		{"post_game", func(t *testing.T, screen *ebiten.Image) {
			g, _ := newPostGame(t, 3)
			g.Draw(screen)
		}},
		{"credits", menu(func(t *testing.T) *Game {
			g := New()
			g.screen = screenCredits
			g.runCreditsUpdate(uiInput{X: -10, Y: -10})
			return g
		})},
	}
}

// shootI18n is called by the art-shot runner when GUNMAYHEM_I18N_SHOTS is set.
func (r *artShotRunner) shootI18n(langs []string) error {
	defer setLanguage("en")
	screen := ebiten.NewImage(ScreenWidth, ScreenHeight)
	for _, lang := range langs {
		setLanguage(lang)
		for _, s := range i18nShots() {
			screen.Clear()
			if err := i18nShotSafely(s, screen); err != nil {
				fmt.Fprintf(os.Stderr, "%s %s: %v\n", lang, s.name, err)
				continue
			}
			if err := r.save(lang+"_"+s.name+".png", screen); err != nil {
				return err
			}
		}
	}
	return nil
}

func i18nShotSafely(s i18nShot, screen *ebiten.Image) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	// The setup helpers only use t for Helper/Fatal; Fatal ends this
	// goroutine-less call with a panic that is reported above.
	s.draw(&testing.T{}, screen)
	return nil
}
