# Multiplayer / Custom Game

Gun Mayhem Go uses the host player's PC as the authoritative game server. The current build supports **LAN** and an experimental **Internet** path based on Cloudflare Quick Tunnels.

Internet multiplayer is intentionally experimental. Quick Tunnels are useful for testing with friends, but they are temporary public endpoints and are not a production-grade, low-latency matchmaking service.

## Supported multiplayer modes

Open **ONLINE** from the main menu, then **CREATE SESSION**.

The available network reach modes are:

- **LAN ONLY** - players connected to the same local network.
- **INTERNET + LAN** - the host also starts a temporary Cloudflare Quick Tunnel. **INVITE CODE** is recommended.

Internet hosting is shown as an experimental option in the session setup screen. It requires the bundled `cloudflared.exe` (or a binary selected with `GUNMAYHEM_CLOUDFLARED`).

LAN sessions can use either access policy:

- **OPEN** - the session appears automatically in the LAN server browser.
- **INVITE CODE** - the session stays hidden and a joining player must enter the generated `GM-XXXXXX` code.

Internet sessions also support both access policies:

- **OPEN** - the temporary tunnel is published through the experimental DHT directory; this is less reliable than an invite.
- **INVITE CODE** - the host displays a `GMT1-...` code containing the temporary tunnel hostname and session secret. The recipient pastes that code into the normal JOIN CODE field.

Returning from the hosted lobby or match setup to the server browser closes the host session immediately while keeping the Custom Game configuration in memory until the game is closed.

## Joining a LAN session

A player can:

1. open the **LAN SERVER BROWSER**, press **REFRESH**, choose an OPEN session and join it,
2. enter the host's `GM-XXXXXX` invite code for an INVITE CODE session,
3. enter a direct LAN `IP:PORT` address as an advanced fallback.

LAN discovery uses UDP port `7778`. The gameplay listener uses TCP port `7777` by default.

If Windows Firewall asks for permission, allow `GunMayhem.exe` on private networks. On the first launch after moving the portable folder, the game asks for administrator approval once and creates path-specific rules for the current `GunMayhem.exe` and `cloudflared.exe`; moving the folder again causes the path check to recreate them. The only inbound rules are the two LAN rules above, limited to the local subnet with edge traversal off; Internet hosting connects out through `cloudflared` and needs no inbound rule. A rule left behind by older test builds ("Gun Mayhem P2P DHT UDP 7777") is removed automatically.

## OPEN LAN sessions

OPEN sessions advertise themselves locally and are shown in the LAN browser together with player count and available match preview information.

No join code is required. The host remains authoritative for gameplay and connected clients send only their input and character configuration.

## INVITE CODE LAN sessions

INVITE CODE sessions do not appear in the normal open LAN list. The host displays a short `GM-XXXXXX` code.

The code is used for private LAN discovery and authentication. The client proves knowledge of the session key before receiving a player slot.

## Joining an Internet session

For the most reliable experimental Internet flow, the host chooses **INTERNET + INVITE CODE** and sends the displayed `GMT1-...` code to the other player. The player enters it in the same JOIN CODE field used for LAN codes. The host must keep the game running; restarting it creates a different tunnel and invalidates the old code.

The Quick Tunnel uses outbound TCP/UDP `7844` for the tunnel and HTTPS/TCP `443` for the public health check and WSS connection. No router port-forwarding is required. Creating the session no longer waits on the game screen for Cloudflare readiness: the UI returns immediately and publishes an OPEN session only after the public endpoint becomes healthy. The endpoint is temporary and must not be treated as a permanent server address. Internet + OPEN relies on the experimental DHT directory and may fail when UDP/DHT discovery is blocked; use an invite code when possible.

The public (OPEN) Internet list needs outbound UDP to the Mainline DHT. Some VPNs, mobile hotspots and filtering DNS resolvers block it. The browser then shows one line, "PUBLIC INTERNET LIST UNAVAILABLE", with a **RETRY** button; LAN sessions stay listed and invite codes keep working, because a `GMT1-...` code connects over HTTPS/WSS and never touches the DHT. A host whose OPEN session cannot be listed sees **OPEN LISTING FAILED** in the lobby's SESSION tab together with an invite link to send instead. Even a successfully listed OPEN Internet session shows a **DIRECT LINK** (`GMT1-...`) in the SESSION tab: send it to friends who do not see the session in their browser (typical on mobile hotspots and VPNs). Copy codes with **COPY LINK** / CTRL+C and paste them with CTRL+V rather than retyping them; a hand-typed `0`, `1` or `8` in the part after the dot is read as `O`, `I` or `B`. The game remembers DHT nodes that answered (`data/dht_nodes.json`) and also carries fixed router addresses, so a resolver that refuses the router names alone no longer stops discovery. Details go to `data/network.log` (lines starting with `BROWSER global` and `P2P DHT announce`).

Quick Tunnel traffic passes through Cloudflare. Do not share an invite code publicly: possession of the code grants access to the session.

## Zombie co-op

Open **ZOMBIE** from the main menu, choose the mode and the arena, then **HOST ONLINE**. This opens the normal session setup (LAN or Internet, OPEN or INVITE CODE). The lobby shows the zombie settings, and the host may start alone; friends can join while the match is running.

Every player has their own HP, points and shop. The shop opens between waves on each player's own screen. Purchases are requests that the host checks (points, break time, limits), so a guest can never buy what the rules do not allow.

Zombie sessions carry a green **ZOMBIE** badge in the server browser.

On a multi-zone map (OUTBREAK) every player has their own view and walks through the open doors alone: press DOWN at a door to buy it (the host checks the points and that you stand at it) or to pass it. Each guest receives only the zone it is in, so the network traffic does not grow with the size of the map. Teammates in other zones show an "IN <ZONE>" tag on their HUD card. Playing on one shared screen instead, the whole team moves together: every living player has to stand at the door first.

## Campaign co-op

Open **CAMPAIGN**, pick a set (GM1, GM2 or EXTRA) and a mission, then press **HOST ONLINE** in the mission briefing. This opens the normal session setup (LAN or Internet, OPEN or INVITE CODE). In the lobby the MATCH tab shows the campaign set and the mission tiles: the host can pick another mission there, guests see the host's choice read-only. On the PLAYERS tab every player edits only their own loadout (campaign rules: a starting handgun; the EXTRA campaign allows every perk) and guests press **READY**. The host starts the mission when everybody is ready; the host may also start alone.

* **How many players**: up to 4 humans, but a mission needs a player slot for each of its enemy bots, so the limit is 4 minus the enemy bots (for example GM1 mission 6 takes 2 players, most missions 3, EXTRA missions with only drones, mechs or the gunship 4). The lobby says when there are too many players. GM2 missions 1 (tutorial) and 16 (final test) are solo and cannot be hosted online.
* **The host runs the mission**: enemies, bots, waves, hazards, bosses, the win and the loss. Big enemies get the co-op HP bonus for every human (+60 % each).
* **Progress**: completing a mission and its unlocks (GM1 reward weapons) are saved on the **host's** game only. A guest's save never changes; the guest's result says "completed with the host".
* **After a mission** everybody returns to the lobby with the result window (MISSION COMPLETE / MISSION FAILED). The host chooses **RETRY**, **NEXT MISSION** (after a win) or **BACK TO LOBBY**; guests follow (or LEAVE).
* **Joining and leaving**: a player who joins during a mission watches (SPECTATING) and plays from the next mission on. A player who leaves loses their character; the mission goes on.
* The camera is shared, like a local co-op campaign: the arenas are single screens.

Campaign sessions carry an orange **CAMPAIGN** badge in the server browser.

## Smoothness and the network overlay

The host runs the match. A guest draws the other players from a small buffer of host snapshots (smooth even when snapshots arrive unevenly) and predicts its own character from its own keys, so movement answers immediately; the host's result (knockback, deaths, portals) always wins and small differences are blended out over a few frames.

SLOW-MO (crate powerup or the Chaos event SLOW-MO EVERYONE) slows the whole match for everyone, guests included, for 5 seconds. The host decides it; a guest that is moving when it starts sees its own character pause for a moment while the slowed prediction catches up (it is never pulled backwards).

Pausing is the host's: **ESC** on the host opens the pause menu (RESUME, RESTART the round, OPTIONS, END MATCH) and freezes the match for everyone, and guests see PAUSED BY HOST. On a guest, ESC during a match opens its own menu (RESUME, OPTIONS, LEAVE SESSION) while the match keeps running; your player stands still until you close it.

Press **F6** to show the network overlay: frame rate, snapshots per second, arrival jitter, buffer depth, ping and the size of prediction corrections. **Ctrl+F6** switches the guest's own-player prediction off and on for comparison. Options > DISPLAY > SMOOTH MOTION and FRAME RATE control drawing between game ticks on 60/120/144 Hz screens.

## Security model

The host is authoritative for gameplay. Remote clients do not run authoritative combat simulation.

Network hardening includes:

- bounded CBOR frames,
- strict message-type validation,
- protocol-version checks,
- player/configuration range validation,
- handshake timeout before assigning a player slot,
- per-client message-rate limits,
- pending-handshake limits,
- bounded host snapshots,
- no multiplayer messages for files, filesystem paths, shell commands or executable code,
- HMAC challenge-response for INVITE CODE sessions before a remote player receives a slot.

## Internet multiplayer status

Internet multiplayer is available as an **experimental** Quick Tunnel path in this build. It is best for temporary tests with a known player, not for public competitive release. There is no master server, relay, UPnP/NAT-PMP port mapping or direct Internet hosting: the only Internet transport is the Cloudflare tunnel, and the Mainline DHT is used only as the directory for OPEN Internet sessions.
