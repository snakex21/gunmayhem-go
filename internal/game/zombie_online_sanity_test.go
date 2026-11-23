package game

import (
	"testing"
	"time"
)

// TestZombieOnlineCoopSanity plays online zombie co-op end to end: a real
// host and a real guest over a loopback session, the guest buys in its own
// shop, buys a door with its DOWN input and the team clears a wave; the guest
// sees every result from the host's snapshots.
func TestZombieOnlineCoopSanity(t *testing.T) {
	arena := outbreakArenaIndex(t)
	p := newOnlinePair(t, func(h *Game) {
		h.onlineZombie = true
		h.zombieSetup = zombieSetupConfig{Mode: zombieModeSurvival, Arena: arena, Slots: [4]int{1, 0, 0, 0}}
	})
	h, c := p.host, p.guest
	if !h.startZombieMatch() || h.zombie == nil || !h.onlineMatchSetup {
		t.Fatal("online zombie match did not start")
	}
	p.pump("zombie match on the guest", 400, func() bool {
		return !h.fadeActive && c.screen == screenGameplay && c.zombie != nil && c.zombie.hud.Active && c.playerByID(2) != nil
	})
	m := h.zombie
	gp := h.playerByID(2)
	if gp == nil || !gp.RemoteControlled || m.playerState(2) == nil {
		t.Fatal("the guest has no zombie player on the host")
	}
	zp := m.playerState(2)

	// Shop: the guest buys a pistol on its own screen; the host checks it.
	openZombieBreak(h)
	pistol := shopItemFor(t, zombieItemWeapon, 6)
	p.pump("guest shop open", 200, func() bool {
		return c.zombie.playerState(2) != nil && c.zombie.playerState(2).ShopOpen
	})
	c.queueZombieRequest(netZombieReqBuy, pistol.ID)
	p.pump("guest purchase", 400, func() bool {
		m.hud.PhaseTimer = zombieBreakFrames // the break does not run out
		return zp.Gun == 6 && c.zombie.playerState(2).ReqAck >= 1 && c.zombie.playerState(2).Gun == 6
	})
	if zp.Points != zombieStartPoints-pistol.Price {
		t.Fatalf("guest points after the purchase: %d", zp.Points)
	}

	// The guest closes its shop (READY): its keys reach the game again.
	c.queueZombieRequest(netZombieReqClose, 0)
	p.pump("guest shop closed", 400, func() bool {
		m.hud.PhaseTimer = zombieBreakFrames
		return !zp.ShopOpen && !c.zombie.playerState(2).ShopOpen
	})

	// Door: the guest stands at the first door and presses DOWN (its input
	// goes over the network; the host runs zombieCheckDoor).
	d := m.arena.Doors[0]
	zp.Points = d.Cost
	opened := false
	for i := 0; i < 300 && !opened; i++ {
		m.hud.PhaseTimer = zombieBreakFrames
		if zp.Zone == 0 {
			placePlayer(gp, d.At.X, d.At.Y)
		}
		p.cs.queueInput(PlayerInputState{Down: true})
		if err := h.Update(); err != nil {
			t.Fatal(err)
		}
		opened = m.hud.Doors[0].Open
		time.Sleep(5 * time.Millisecond)
	}
	if !opened || m.hud.Doors[0].BoughtBy != 2 || zp.Points != 0 {
		t.Fatalf("guest door purchase: open=%v by=%d points=%d", opened, m.hud.Doors[0].BoughtBy, zp.Points)
	}
	p.cs.queueInput(PlayerInputState{})
	p.pump("open door on the guest", 300, func() bool {
		return c.zombie.hud.Doors[0].Open
	})

	// Wave clear: a running wave whose last zombie dies ends in a break,
	// with the wave bonus, on both screens.
	holdZombieWave(h)
	wave := m.hud.Wave
	z := spawnTestZombie(h, zombieWalker, 450, 300, 1)
	p.pump("zombie on the host", 50, func() bool { return m.livingZombies() > 0 })
	m.toSpawn = 0
	pointsBefore := zp.Points
	if z.Dead {
		t.Fatal("test zombie died at once")
	}
	p.pump("wave cleared on both screens", 600, func() bool {
		if m.hud.Phase != zombiePhaseWave && m.hud.Phase != zombiePhaseBreak {
			t.Fatalf("zombie phase %d", m.hud.Phase)
		}
		m.toSpawn = 0
		for _, zz := range m.zombies {
			if !zz.Dead {
				h.zombieKill(zz, 2, false, false)
			}
		}
		return m.hud.Phase == zombiePhaseBreak && c.zombie.hud.Phase == zombiePhaseBreak
	})
	if m.hud.Wave != wave || (zp.State == zombiePlayerAlive && zp.Points <= pointsBefore) {
		t.Fatalf("wave clear: wave %d->%d points %d->%d", wave, m.hud.Wave, pointsBefore, zp.Points)
	}
	if c.screen != screenGameplay || c.netplay == nil || p.cs.LastError() != nil || p.hs.LastError() != nil {
		t.Fatalf("session broke: guest screen %d err %v host err %v", c.screen, p.cs.LastError(), p.hs.LastError())
	}
}
