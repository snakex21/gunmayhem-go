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

- **OPEN** - the temporary tunnel is published through the experimental DHT directory and the public Internet-service lists (MQTT and ntfy.sh, see below); this is less reliable than an invite.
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

A fresh `*.trycloudflare.com` name needs a few seconds to tens of seconds before every DNS resolver knows it, and some resolvers (mobile hotspots, VPNs, the Windows DNS cache) keep an early "no such host" answer for a while. The game therefore looks the tunnel name up with the system resolver and with DNS-over-HTTPS (Cloudflare `1.1.1.1` and Google `8.8.8.8`, reached over HTTPS port 443) at the same time and connects to the first address it gets, keeping the real tunnel name for TLS. When no resolver knows the name yet (a resolver asked too early keeps answering "no such host" for about 60 seconds - measured on a home router), it connects to the addresses of `trycloudflare.com` itself: Cloudflare's edge picks the tunnel by its name, so this works about a second after the tunnel starts. The host's own readiness check uses those addresses first, so it never asks DNS for the new name too early. If this PC's DNS server is a local address such as `127.0.0.2` (left by a VPN or DNS-proxy program), the join error says so; set the network's DNS to automatic or `1.1.1.1`, or turn that VPN fully on. DHT router names are resolved the same way. The host shows the `GMT1-...` code only after its own tunnel answers through Cloudflare's edge. A guest whose tunnel is not reachable yet does not fail at once: the join screen says **WAITING FOR THE HOST'S TUNNEL** and retries for up to 90 seconds (ESC cancels). An HTTP(S) proxy set in `HTTPS_PROXY` is used for the WSS connection. If the first cloudflared attempt fails, the host retries with `--protocol http2` (TCP 7844 only), for networks that block UDP. `data/network.log` records each try (`JOIN cloudflare not reachable yet`, `CLOUDFLARE wss connected host=... via=<resolver> <ip>`).

### Join diagnostics on the guest's PC

If a `GMT1-...` code does not work, the guest can run (in a Command Prompt in the game folder, while the host keeps the session open):

```
GunMayhem.exe --net-diag GMT1-XXXX-XXXX.YYYYYYYY
```

The game window does not open. The check takes a few seconds, writes `data\net_diag.txt` and opens it in Notepad. It lists this PC's DNS servers (and warns about a local `127.x` DNS proxy left by a VPN), proxy settings, whether Cloudflare WARP is on, what every resolver answers for the tunnel name (system, DNS-over-HTTPS, plain DNS to 1.1.1.1/8.8.8.8, IPv4 and IPv6), TCP + TLS to every address with timings and the certificate issuer (a foreign issuer means HTTPS interception), the tunnel's `/healthz` answer (204 = the host's tunnel is up, 530 = not connected), the WebSocket upgrade status, and finally a real join that leaves at once (the host briefly sees a player join and leave). Send that file to the host when asking for help.

When joining, the game tries IPv4 addresses first (4 s per address) and IPv6 after them, falls back to the `trycloudflare.com` addresses if the ones from DNS do not connect, tries a direct connection when the `HTTPS_PROXY` proxy fails, and logs every resolver answer, address, TLS result and upgrade status to `data/network.log` (lines starting with `JOIN`).

### Live Internet self-test (developers)

A real end-to-end test of the invite path over the Internet: it starts a host with the bundled cloudflared, waits for the `GMT1-...` code the host would show, joins with only that code (DNS of the fresh name, TLS and WSS out to Cloudflare's edge and back through the tunnel), runs 30 Hz snapshots and inputs, leaves, and logs when the fresh name became resolvable through the system resolver, plain DNS to 1.1.1.1/8.8.8.8 and DNS-over-HTTPS:

```
set GUNMAYHEM_LIVE_TUNNEL_TEST=1
set GUNMAYHEM_CLOUDFLARED=<repo>\build\tools\cloudflared.exe
set GUNMAYHEM_LIVE_RUNS=3
go test ./internal/game -run TestLiveInternetTunnelSelfTest -v -count=1 -timeout 30m
```

Options: `GUNMAYHEM_LIVE_SECONDS` (default 60), `GUNMAYHEM_LIVE_JOIN_EARLY=1` (the guest uses the code as soon as cloudflared prints the name, before it is in DNS), `GUNMAYHEM_LIVE_GUEST_RESOLVERS=doh|system` (limit the guest to one kind of lookup, e.g. to imitate a network whose DNS fails). To run host and guest as two separate processes, start the same command twice with `GUNMAYHEM_LIVE_TUNNEL_ROLE=host` and `GUNMAYHEM_LIVE_TUNNEL_ROLE=guest` and the same `GUNMAYHEM_LIVE_TUNNEL_CODE_FILE=<path>`. A guest on this PC shares this PC's network, so the test proves the tunnel and edge path but not a different ISP's DNS; for that, run the guest role on the other PC.

The public (OPEN) Internet list needs outbound UDP to the Mainline DHT. Some VPNs, mobile hotspots and filtering DNS resolvers block it. The browser then shows one line, "PUBLIC INTERNET LIST UNAVAILABLE", with a **RETRY** button; LAN sessions stay listed and invite codes keep working, because a `GMT1-...` code connects over HTTPS/WSS and never touches the DHT. A host whose OPEN session cannot be listed sees **OPEN LISTING FAILED** in the lobby's SESSION tab together with an invite link to send instead. Even a successfully listed OPEN Internet session shows a **DIRECT LINK** (`GMT1-...`) in the SESSION tab: send it to friends who do not see the session in their browser (typical on mobile hotspots and VPNs). Copy codes with **COPY LINK** / CTRL+C and paste them with CTRL+V rather than retyping them; a hand-typed `0`, `1` or `8` in the part after the dot is read as `O`, `I` or `B`. The game remembers DHT nodes that answered (`data/dht_nodes.json`) and also carries fixed router addresses, so a resolver that refuses the router names alone no longer stops discovery. Details go to `data/network.log` (lines starting with `BROWSER global` and `P2P DHT announce`).

### Public lists over Internet services (MQTT and ntfy.sh)

Many networks block the DHT's UDP. An OPEN Internet session is therefore also announced over ordinary outbound TCP (HTTPS-style, TLS) to two kinds of free, account-less public services, and the server browser reads them alongside the DHT (one row per session; the SOURCE badge says **DHT**, **MQTT**, **HTTPS** or a combination such as **DHT+MQTT**; when a session is on both MQTT and ntfy.sh the badge shows only **MQTT**). The "PUBLIC INTERNET LIST UNAVAILABLE" line appears only when the DHT and both services fail.

1. **MQTT (primary)**: public MQTT brokers reached over secure WebSockets (MQTT v5): `wss://test.mosquitto.org:8081/mqtt` and `wss://broker.emqx.io:8084/mqtt`. The host keeps one connection to each broker and publishes a *retained* message on the topic `gunmayhem-go-7q2x9m/v1/p<protocol>/sessions/<session id>`, which the broker hands at once to every browser that subscribes later. It is refreshed every 30 seconds (early when the player count changes) and expires after 120 seconds (MQTT Message Expiry). When the session closes the host clears it; if the game crashes or loses the connection, the broker publishes the host's "Last Will" (a "closed" message for the same session) by itself. The browser subscribes to `gunmayhem-go-7q2x9m/v1/+/sessions/+` while the server browser is in use (and for 90 seconds after) and merges both brokers. Measured on 2026-11-24: test.mosquitto.org delivers retained messages and the Last Will; broker.emqx.io delivers live updates and the Last Will but does not hand retained messages to new subscribers, so a host seen only on EMQX appears after its next refresh (within 30 s) while the browser stays open. broker.hivemq.com works too but its terms forbid running an application other people rely on, so the game does not use it.
2. **ntfy.sh (fallback)**: one fixed public topic on [ntfy.sh](https://ntfy.sh): `https://ntfy.sh/gunmayhem-go-open-sessions-v1-q7k2x9m4w8r3t6p1z5`. The browser reads the last five minutes of that topic (at most once every 12 seconds, with backoff on errors). The host posts every 25 seconds for the first 5 minutes, then every 75 seconds, and early when the player count changes; ntfy.sh allows about 250 messages a day per IP address without an account, which covers about 5 hours of OPEN hosting a day. When ntfy.sh answers "too many requests" the host waits (2 to 15 minutes); MQTT and the DHT listing continue. When the session closes the host sends a short "closed" message with only the session id.

* **What is sent** (the same small JSON message on both services, at most 1 KB): the app id `gunmayhem-go`, the network protocol and game version, the session's public id (a hash, not the session key), the session name typed on the HOST screen (24 characters at most; the PC name is never sent), the mode (`versus` / `zombie` / `campaign`) with the rules line shown in the browser (for example the campaign set and mission), the player count and capacity, the temporary `*.trycloudflare.com` tunnel name, the time it was sent and an expiry time. **No player names, no IP addresses, no invite codes or session keys.** The services themselves see the IP address of the connecting PC, like any website.
* **When**: only for **INTERNET + OPEN** sessions, only after the tunnel is healthy. **INVITE CODE and LAN sessions are never announced.**
* **Anyone can read and write these topics**, so the browser trusts nothing in them: each entry is checked (format, size, expiry, the session id and protocol in the topic, a real `*.trycloudflare.com` name; at most 256 entries per broker are kept), and the game then connects to the tunnel (the same DNS-over-HTTPS / Cloudflare fallback path as a join) and asks the host for its session id. Only a host that answers as that very session is listed. A host of another game version is listed as **UPDATE** and cannot be joined.
* **Opting out**: Options > GAME > **PUBLIC LIST (INTERNET)**. Off means the game never contacts the MQTT brokers or ntfy.sh (no announcements and no reading); OPEN sessions then rely on the DHT only. `data/network.log` lines start with `MQTT LIST`, `HTTPS LIST`, `BROWSER mqtt` and `BROWSER https`.
* Developers: `GUNMAYHEM_LIVE_MQTT_TEST=1 go test ./internal/game -run TestLivePublicListMQTT -v -count=1` checks every public broker (live delivery, retained delivery, Last Will) under a random **test** topic root. `GUNMAYHEM_LIVE_NTFY_TEST=1 GUNMAYHEM_CLOUDFLARED=<cloudflared.exe> go test ./internal/game -run TestLivePublicListHTTPS -v -count=1` hosts a real OPEN session that announces to a separate random ntfy **test** topic and finds it with the browser code. Test binaries refuse to use the production topics.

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

A guest's own shots are shown at once too: the muzzle flash, the bullet (or flame, rocket, harpoon...), the casing and the gun sound appear on the tick the trigger is pressed, and when the host's copy of the shot arrives it takes the place of the guest's own without a second bullet or sound. Hits, knockback and explosions are still the host's, so they show up a round trip later. A shot the host did not fire after all (for example out of ammo on the host) fades out within a few frames. Harpoons, portal shots, the guided top-attack missile and HIMARS strikes are handed over to the host's projectile as soon as it reaches the guest.

SLOW-MO (crate powerup or the Chaos event SLOW-MO EVERYONE) slows the whole match for everyone, guests included, for 5 seconds. The host decides it; a guest that is moving when it starts sees its own character pause for a moment while the slowed prediction catches up (it is never pulled backwards).

Pausing is the host's: **ESC** on the host opens the pause menu (RESUME, RESTART the round, OPTIONS, END MATCH) and freezes the match for everyone, and guests see PAUSED BY HOST. On a guest, ESC during a match opens its own menu (RESUME, OPTIONS, LEAVE SESSION) while the match keeps running; your player stands still until you close it.

Press **F6** to show the network overlay: frame rate, snapshots per second, arrival jitter and ping; the PLAYOUT line (how far behind the host the other players are drawn, in ticks and ms, and the playout SPEED: 100% is real time, lower means the world is being shown slowed while the buffer refills, with the count of holds and catch-up skips); the PREDICT line (ON/OFF/IDLE, the guest's own simulation rate, which must read 30 tps, the frames not yet confirmed by the host and the LAST CORRection in px); and the SHOTS line (how many of your own shots were shown at once, the **shot latency** from pressing fire to the host's confirmation in ms, and shots the host rejected). On the host each guest's line shows its input queue and how many of its input frames arrived late. **Ctrl+F6** switches the guest's own-player prediction off and on for comparison. A screenshot of the overlay is the most useful thing to send when online play feels slow.

When a guest's input frame reaches the host a moment too late, the host repeats the previous input for that tick and does not count it as the late frame: a jump or turn that arrives late is simulated on the frame the guest pressed it, so the guest's own jump is never corrected downwards (older builds counted it as the late frame, which made jumps over the Internet feel heavy). Options > DISPLAY > SMOOTH MOTION and FRAME RATE control drawing between game ticks on 60/120/144 Hz screens.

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

Internet multiplayer is available as an **experimental** Quick Tunnel path in this build. It is best for temporary tests with a known player, not for public competitive release. There is no master server, relay, UPnP/NAT-PMP port mapping or direct Internet hosting: the only Internet transport is the Cloudflare tunnel, and the Mainline DHT, the public MQTT brokers and the public ntfy.sh topic are used only as directories for OPEN Internet sessions.
