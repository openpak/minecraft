# minecraft

OpenPak's one Minecraft (LCE) service for every console, with a stock Java Edition 1.8.9 server as the shared world. Consoles join
through adapters that speak their own session protocol and translate to the Java server as a client. Built clean-room from real
console captures (`docs/provenance.md`). Card openpak/prds#162; PS3/360 adapters follow with the captures on #163.

## State

- `internal/lcechunk`: the console chunk column format, read and written (verified on 400 chunks from a real Wii U).
- `internal/pia5`: PIA 5.7-5.10 packets (AES-GCM) and a host-side station for Minecraft: Wii U Edition (handshake, mesh, reliable).
- `internal/lce`: the game layer: hello, pre-login, login, world sync, chunk stream, position.
- `internal/javamc`: a Java Edition 1.8.9 client (login, compression, chunks, keep alive, position).
- `internal/javaserver`: runs the official server jar (fetched on first start, never shipped).
- `internal/bridge`: a Wii U player in a game a real PS3 hosts (`docs/wiiu-into-ps3.md`, prds#177); `internal/directory` advertises player-hosted games on every console.
- Wii U only; PS3 and 360 plug in beside `internal/lce` once their captures exist.
- Not yet: other players and mobs, chat, console block-change packets (columns are re-sent), the stock friend-list listing.

- `docs/wiiu-join.md`: how a Wii U player finds and joins the world (presence values, what the game does after the join) and what still blocks it.

## Run

`minecraft serve` (default). Ports: block 20270 (HTTP, internal), Wii U transport UDP 22960 (public). Environment:
`MINECRAFT_HTTP_ADDR` (:20270), `MINECRAFT_RELAY_ADDR` (:22960), `MINECRAFT_RELAY_PUBLIC` (the ip:port consoles are given),
`MINECRAFT_DATABASE_URL` (Postgres: `legs`, `sessions`), `MINECRAFT_INTERNAL_KEY` (bearer for `/internal/*`),
`MINECRAFT_JAVA_DIR` (/data, the world volume), `MINECRAFT_JAVA_XMX` (768m), `MINECRAFT_VIEW_DISTANCE` (6),
`MINECRAFT_CORE_ADDRESS` (account core gRPC; with `MINECRAFT_CORE_INTERNAL_KEY`, `MINECRAFT_RESOLVE_URL`, `MINECRAFT_RESOLVE_KEY` it publishes each player in the world to the core's session registry as `minecraft/world`), `MINECRAFT_JAVA_EXTERNAL=1` (use `MINECRAFT_JAVA_ADDR` instead of starting a server). Quadlet sample: `deploy/openpak-minecraft-core.container`.
The nex title `minecraft-wiiu` creates the world's gathering and registers its leg here every minute (`MINECRAFT_SERVICE_URL`).

## Build and test

    GOWORK=off go vet ./... && GOWORK=off go test ./...

`minecraft joinprobe -host ip:port -gathering N -keyfile F` joins a service like a console and prints the join order, chunk count
and whether the first chunk decodes (the verification of the deployed stack without a console).

Live checks: `MC_JAVA_ADDR=127.0.0.1:25565` (a running 1.8.9 server) and `MC_CAPTURE_DIR` (the Wii U capture) enable more tests.

License: AGPL-3.0-only.

## Rootless container user

The image runs as UID and GID 10001. Before updating an existing deployment,
check that the service account owns the world volume and can access
the required files. For rootless Podman, use these settings in the Quadlet
`[Container]` section to map that account to the image user.

```ini
UserNS=keep-id:uid=10001,gid=10001
User=10001:10001
NoNewPrivileges=true
DropCapability=all
```

Test with disposable data first. Verify startup, access to the mounted files
and restart persistence. Keep the old image and unit together for rollback.
Other runtimes need equivalent access for the image UID.

## Nintendo Switch Edition discovery

Run `minecraft switchworlds` with `MINECRAFT_SWITCH_NEX_URL` set to the
internal Switch Edition HTTP listener (port 22312) and `MINECRAFT_SWITCH_KEY`
supplied from its `NX_INTERNAL_KEY`. The command prints one JSON record per
verified host gathering, with occupancy, participation flags, title version,
application buffer size and a Wii U length/version check. Empty output on
success means there were no verified host gatherings. A match checks only
212 bytes and a big-endian 0x0881 prefix. It cannot establish join permission,
transport compatibility or shared gameplay. No worlds are advertised.

The recorded Wii U client replay uses synthetic outbound templates and
requires `game_h2j_chhello-ff.bin` and the .bin and .idx files for host channels 1 and 2 under
`MC_CAPTURE_DIR`. Runtime templates remain separate in `MINECRAFT_LCE_TMPL_DIR`
(default `/data/lce/tmpl`).

Use `minecraft switchworlds -with-wiiu` to include console-hosted Wii U
gatherings. Set `MINECRAFT_NEX_URL` (Wii U port 22742) and
`MINECRAFT_INTERNAL_KEY` in addition to the Switch settings. The command
reads each listener once. The returned platform and gathering together
identify a world. Visibility is observational only. See
[the measured layouts](docs/session-mapping.md#native-survival-worlds).

On Switch rows, `mapped` reports whether the native metadata can be read
as a directory game. A loading world or stale player count can read false.
No account IDs, player names or application buffers are printed.

## Nintendo Switch Edition guest transport test

Run `minecraft joinswitch -gathering ID` from the bridge host with a
dedicated pair of mutually accepted friends. Set `MINECRAFT_SWITCH_NEX_URL`
and `MINECRAFT_INTERNAL_KEY` for the private listener. Supply the host and
guest core account IDs in `MINECRAFT_TEST_HOST` and `MINECRAFT_TEST_GUEST`.
Both accounts need linked Switch identities. The host should be alone in
an open survival world and the guest signed out of Switch Edition.

The command binds a free UDP port in 22970–22979 on the machine advertised by
`MINECRAFT_SERVICE_STATION` (IPv4 address and port). On multi-address hosts, set
`MINECRAFT_RELAY_ADDR` to the Wii U relay’s local IPv4 address and port. The
command uses that address with its own free port so replies leave from the
advertised interface. It requests a guest seat, waits for an authenticated
host probe, and reports packet counts and message sizes.
It releases the seat on exit. The test stops at the station
mesh or after 25 seconds. Mesh admission alone does not verify game login,
chunk delivery or Wii U interoperability. The command never advertises a
Switch world to other platforms.

### Paired Wii U test

Use disposable worlds and dedicated friend accounts only. With the settings
above, `minecraft joinswitch -gathering ID -chunks 8` attempts login as
BridgeTest and requires a spawn position and eight converted columns that
the Wii U decoder can read. The guest can leave player data in the world.

For a real Wii U guest, start `minecraft pairswitch -gathering ID` with
the same two core accounts. It uses both native listeners, the Switch
inspection credential, the Wii U resolver and the account core presence
settings from `serve`. Both accounts need identities on both platforms.
The command temporarily publishes friend presence under the Switch host's
Wii U account. Other friends can see it. Only the paired guest can use
this route. Interrupt normally to withdraw it, or let it expire after
80 seconds. A hard kill may require deleting the bridged gathering.

The relay uses `MINECRAFT_SWITCH_NEX_URL` (default loopback TCP 22312),
`MINECRAFT_INTERNAL_KEY`, the configured relay interface and the existing
641-byte Wii U response template. The Switch host must have a linked
Wii U account. The relay checks the account name and PID together at
join time using the existing Wii U resolver. A shadow entry lacks that
identity. The normal directory does not publish
Switch worlds. The paired route is experimental. See
[session mapping](docs/session-mapping.md#switch-edition-game-transport).

On 2026-12-22, a Quay v688 guest joined a Harbor 1.0.17 survival world
through v0.4.10. The clients showed each other's avatars and name tags.
The host placed sand, the guest mined it, picked it up and replaced it.
After more than five minutes the guest left through the menu. The host
saved and reopened the world. The guest joined the new gathering and
mined the same block again. A later reservation renewal failed with
HTTP 409. This is a controlled two-player test. See the later trials below for reverse hosting and longer sessions.

For an opt-in Switch host with no preselected Wii U guest, use
[`minecraft friendswitch`](docs/session-mapping.md#switch-host-with-direct-friends).
Any eligible direct friend can take the guest slot. Keep using
`pairswitch` or `pairauto` for a specific guest.

To follow either console with one process, run `minecraft pairauto` on
the trusted bridge. Set `MINECRAFT_WIIU_ACCOUNT` and
`MINECRAFT_SWITCH_ACCOUNT` to the two linked core account IDs. Keep them
fixed when the players swap hosts. See [automatic paired discovery](docs/session-mapping.md#automatic-paired-discovery)
for settings, visibility and supported worlds.

For paired discovery across saves, start a single `minecraft pairswitch
-watch` process before opening the world. Use the same credentials,
`MINECRAFT_TEST_HOST` and `MINECRAFT_TEST_GUEST` as the one-shot command.
Do not run both modes for one host. The watch checks Switch worlds every
five seconds, advertises one eligible solo world and renews every 30
seconds. Occupancy, an ambiguous host, a failed lookup or a closed room
withdraws the advertisement. The guest can refresh the Join tab once
the host is alone again. Stop the watch with SIGINT or SIGTERM.

Use the same release on the relay. The watch appends a 16-digit hex
generation to `switch:<gathering>:<guest PID>` for each new advertisement
so returning guests receive a fresh Wii U roster. Refreshes retain the
generation. The guest PID and Switch friendship checks still apply.

In a paired v0.4.11 test, the Wii U guest joined through the Join tab,
disconnected unexpectedly, then found and rejoined the same running
Switch world. Both clients saw the guest mine and the host replace the
same block on both visits. Two earlier attempts in another session
timed out before gameplay.

With v0.4.17 the Quay guest joined a friends-only Harbor survival world.
It drowned, respawned at full health, mined stone, collected dirt and
placed a block without reconnecting. The session carried 420 columns
and lasted over five minutes. Use v0.4.18 or later for horse spawns and
updates in either direction. On the Switch superflat retest, the guest
respawned twice and continued mining and placing blocks past five minutes.
Use v0.4.19 or later for Set Day and Set Night notifications. Teleport
notifications and the superflat preview can still show incorrect text.

For the opposite direction, run [the paired Switch client trial](docs/session-mapping.md#paired-switch-client-trial)
with `minecraft pairwiiu -gathering ID` on a trusted bridge. Use
`minecraft pairwiiu -watch` for repeated joins without a fixed deadline.
Use v0.4.23 or later to show both linked names in the Switch player list.
The watch checks the configured pair every five seconds between sessions.
Stop it with SIGINT or SIGTERM. A Harbor
guest joined a Quay host, mined and placed blocks, and rejoined after a
save and reload. After a fatal fall the guest respawned at full health
and resumed mining and placing blocks in the same session. Only the
tested Peaceful superflat fixture is eligible. Use v0.4.21 or later for
Switch guest inventory clicks, including Quick Move. Earlier versions
can disconnect the guest when moving a stack.
Normal survival terrain can contain unsupported block IDs and secondary
layers. Use compatible blocks only. The bridge checks incoming terrain
during play and disconnects on unsupported terrain without substituting
blocks. As of v0.4.24, both Wii U host watchers skip a rejected gathering
until the process exits. Open a compatible world to continue. Pairing
controls bridge access only. Native friends can still join the host
directly, so isolate test accounts before private trials.

The experimental
`relay.SwitchHostTrial` reserves a private Switch gathering on
`/internal/minecraft/host` and binds one UDP port in 22970–22979.
The caller must validate both accounts, select a saved disposable Peaceful superflat
world and provide test-device presence publication and cleanup. The relay
rechecks admission before joining the Wii U world and every 10 seconds.
It starts the host probe only for an admitted guest whose registered
public endpoint was returned by the matchmaking service.
Run `go test ./internal/relay -run TestSwitchHostTrialUDP` to exercise
both directions with a local Switch transport peer and a simulated game
callback. The trial drops the reservation when a previously admitted guest leaves,
including a disconnect during connection setup.

## Updating an idle relay

Use the Minecraft timer for rootless Podman deployments from v0.4.21.
A registry auto-update can disconnect every player mid-session. For an
existing installation, wait for an idle period, remove `AutoUpdate=registry`
from this Quadlet only and start the v0.4.21 or newer image once. The
running container must be recreated to drop its old auto-update label.
Keep the system-wide Podman update policy for other services.

From the checkout, install the updater as the relay service user.

```sh
install -Dm755 deploy/drain-update.sh "$HOME/openpak/deploy/minecraft/drain-update.sh"
install -Dm644 -t "$HOME/.config/systemd/user" deploy/openpak-minecraft-drain-update.{service,timer}
systemctl --user daemon-reload
systemctl --user enable --now openpak-minecraft-drain-update.timer
```

Every five minutes the timer checks `ghcr.io/openpak/minecraft:latest`.
For a new image it runs `minecraft drain` inside the current container.
This command requires a loopback-accessible HTTP listener and calls the
authenticated `POST /internal/drain` endpoint. A 409 defers the update
while any relay peer is active or pending, during another update, or
within one minute of a join attempt. A 204 pauses new admissions for
45 seconds so the updater can restart the idle unit. The pause expires
if the updater fails. Do not use this command as a health check.
The guard covers relay peers. Keep independent pairing processes outside
the service container. Manual restarts can still interrupt games.

Check `journalctl --user -u openpak-minecraft-drain-update.service` for
a deferred restart or failed health check. Run `deploy/test-drain.sh`
with TMPDIR set to a scratch directory to test the updater with fake
Podman and systemd commands.
