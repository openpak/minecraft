# Session directory: one game on every console (card openpak/prds#177)

A player hosts on their own console; players on other consoles join that game. The OpenPak service is an invisible bridge, never a
visible host or player. A game hosted on ANY platform is advertised on EVERY other platform, under the hosting player's name, through
that platform's own discovery. This file is the contract: what the directory holds, what each platform adapter does, and, for every
field, where the mapping comes from. Proof tags: **log** (a real request of the owner's PS3, 2026-11-11 14:12Z, np-matching2 v0.2.21),
**capture** (the 2026-11-07 Wii U capture and docs/provenance.md), **static** (a retail binary, internal-notes notes), **code**
(a deployed server's behaviour that a real console already drove), **guess** (nobody has seen it on the wire or in a binary).

## 1. The directory (`internal/directory`)

One `Game` per player-hosted game: `ID` (`<platform>:<native ref>`), `Platform` (hosting), `Ref` (the platform-native session reference:
a Wii U gathering id, a PS3 matchmaking session id), `HostAcct` (the OpenPak account: every account already has an identity on every
network, so no table of who is who is kept), `Settings`, `Players`, `MaxPlayers`, `State`.

`Adapter` has a source half and a sink half:

| Call | Meaning |
| --- | --- |
| `Hosted` | every game hosted on this platform's real consoles now (bridged games left out); a full snapshot |
| `Advertise(game)` | create or update the advertisement of a game hosted elsewhere; idempotent, repeated by the directory every 30 s (`Renew`), which is what keeps it alive |
| `Withdraw(id)` | remove it |
| `Joins` | the join attempts, probe data and signalling that local consoles sent for advertised games since the last call |

`Directory.Sync` (every 5 s in `minecraft serve`) reads each source, advertises new and changed games on every other platform, withdraws the
ones that vanished, and collects the joins (`GET /internal/directory` on the service shows games and the last 200 joins; bearer
`MINECRAFT_INTERNAL_KEY`). A source that fails keeps its games as they were. A game without a host account is not advertised. A failed
`Withdraw` is not retried (the advertisement then ends by its lease: PS3 room 300 s, PS3 presence 90 s, Wii U presence 90 s; the Wii U
gathering is only unlisted by a successful withdraw).

### A new platform plugs in

Write one `Adapter` and add it to the list in `startDirectory` (`cmd/minecraft/serve.go`). Its `Hosted` reports its consoles' games with
the host's OpenPak account; its `Advertise` creates, in its network's own discovery, a game owned by the host's identity on that network
and keeps the host's friends-visible presence; its `Joins` reports who tried to join. The directory, the other adapters and the neutral
`Settings` do not change. A platform's codec maps `Settings` to its native blobs (section 3 is the pattern); a platform that carries
less than `Settings` simply drops the rest. The two services behind an adapter stay thin: they store and serve what the adapter hands
them (nex `bridged.go`, np-matching2 `agent/bridge.go`, np-community `xmpp/bridge.go`).

## 2. Neutral settings and state

| Neutral field | Wii U (application buffer, 212 bytes) | PS3 (session data, 184 bytes = attributes 0x55+0x56) |
| --- | --- | --- |
| Net version (not neutral; each side writes its own) | `0x0881` at +0, **capture** N1, **static** (`cmpwi 0x881`, rpx 0x03499ab0 and others) | `0x0884` at +0, **log** (first two bytes of 0x55), **static** (0xc86e78, 0xc87dec) |
| `HostName` | NUL-terminated at +0x17 (17 bytes) and again at +0x02 (9 bytes) | NUL-terminated at +0x14 (17 bytes) |
| `Visibility` friends / friends-of-friends | byte +0xc3: `0x8f` friends of friends, otherwise friends | low nibble of byte +0xa7: `0xf` friends of friends, otherwise friends |
| `Players` | byte +0xca | byte +0xae |
| joinable flag | byte +0xc9 = 1 (kept from the template) | byte +0xad = 1 (set) and byte +0xaf = 1 (set; a real host writes 0 in its first update and 1 about 6 s later) |
| `MaxPlayers` | gathering `max_participants` (nex) | Matching2 max slot = core session max members |
| `State` open / closed | `open_participation` of the matchmake session, `registered` of the gathering | a room is listed only while open with a free slot; a full or closed room drops out of `Hosted` and is withdrawn elsewhere |

Proof per field:

* **Net versions**: above. Both builds enforce strict equality, so each side is always given its own value.
* **Host name, PS3 +0x14**: **log** (`PS3Test` at 0x14..0x1a of 0x55, a lone host named PS3Test). The width 17 is a **guess** (the next non-zero byte of the capture is at +0x25; the 01.02 notes say 18 bytes at +0x02, a different layout).
* **Host name, Wii U +0x17 and +0x02**: **capture** (N1: the host row has the name at both places, `OpenPak` in our copy). The widths are a **guess**: the first copy is cut at 9 bytes because the capture has a used byte at +0x0b; a real host's longer name may overlap there, in which case this is wrong.
* **Visibility, Wii U**: **code** (`gameSpecificCanJoinMatchmakeSession` reads `ApplicationBuffer[0xc3] == 0x8F`, from the Pretendo title this fork is based on). The older bridge treats `0x8d` as friends-only. See the native survival measurements below for the conflicting console setting.
* **Visibility, PS3**: **guess**. The captured PS3 byte at +0xa7 is `0x9d`, the twin of the Wii U `0x8d` two bytes into the same `3c 8d` / `3c 9d` pair, at the same distance from the player count; `0xf` low nibble for friends of friends is carried over, nobody has seen a PS3 friends-of-friends game.
* **Players, PS3 +0xae**: **log** (value 1 for the lone host) and **static** (01.02 `ps3-static` §2.4: "u8 player count at +0xae, the popcount of the host's local mask"; 01.84 keeps the offsets). **Players, Wii U +0xca**: **guess** (the same structural position as the PS3 byte; the capture row holds 2). `Hosted` on the Wii U side does not use it: the count is the number of participants nex lists (**code**).
* **Joinable flag, PS3 +0xad**: **log** (1) and **static** (the 01.84 room-list filter at 0xc87dec drops a room whose +0xad is 0). Wii U +0xc9: **capture** (1, template).
* **Loaded flag, PS3 +0xaf**: **log** (all seven hostings in the recorders, 2026-11-11 and 2026-11-13: 0 in the 0x1202 and the first three 0x1207, 1 in the fourth, 6-8 s after creation, never changed back) and **static** (the same 01.84 list build, EB 0xc87b04: entry +0x107 = session +0xaf, dropped when 0). Until 2026-11-13 the golden's first update was copied unchanged, so +0xaf was 0 and the game would have dropped the bridged game from its list even after the list request succeeded.
* **Everything else in both blobs** (PS3 +0x00..0x13, 0x25.., +0xa6, +0xb0 `0x1f`, +0xb4; Wii U +0x0b..0x16, +0xc2, +0xcb, +0xcc `0x0f`) is copied from the real host's bytes (**log**, **capture**) and not translated. Not translated also: world type, difficulty, game mode shown in the Wii U "survival, easy" text (where they live is not mapped), texture pack, host skin.
* **Max players** PS3: **log** (`max_slot=8` in `matching2 room created`); 01.84 computes the slot count, so a host with another value is **static** only ([C] in ps3-0184-vs-wiiu §7). Wii U 8: **capture** N1.

## 3. PS3 native objects the sink writes (np-matching2, np-community)

| Object | Content | Proof |
| --- | --- | --- |
| Room (core session) | kind room, title `minecraft`, compat `lce-ps3-0884`, owner = the host's account (so the room shows the host's NP online id, resolved from the account core when read), max slot, `unique_key` = the game id, attribute `bridge` = the game id (searchable, so real-host listing skips it), no owner migration, ttl 300 s renewed by every PUT | rule from np-matching2 (compat, owner), **code** (core calls); `bridge` attribute and unique key are new |
| 0x55 + 0x56 | the 184-byte session data above, in two 92-byte attributes | **log** (92 + 92) |
| 0x57 + 0x58 | the 256-byte player table, two 128-byte attributes, the host as the only player: name in the first 17 bytes, the rest as the real host wrote it | **log** (128 + 128, name at +0). The four bytes at +0x13..0x16 (`1f a7 32 aa` in the log) are made up per host from its account (**guess**: their meaning is unknown) |
| 0x59 of the host | `00 00 00 01` (one local player) | **log** (`member_bin=0` on create; the 01.84 notes name the 4-byte local-player mask; the probe joins with `00000001`) |
| Host endpoint | none unless the transport leg supplies one (`endpoint` in the PUT) | n/a |
| Presence data blob (56 bytes) | name = session +0x02..+0x13 (18) @0, room id u64 @0x18, server id u16 = 1 @0x20, session +0xa8 u32 @0x24, version u16 @0x28 = 0x0884, session +0xac @0x2a, @0x2b = 0 when joinable, nibbles of session +0xb0 @0x2c/@0x2d, session +0xb4 u32 @0x30 | **log**: byte for byte against the blob the owner's real PS3 published while hosting (2026-11-11 14:58, relayed by np-community; `TestPS3PresenceEqualsRealBlob`). **Not resolved**: both real blobs carry `00 01 00 01 00 00 00 01` at @0x18, not the room id np-matching2 gave that console (0x0001 + 48 bits of the session id); the bridged blob carries the bridged room's real id, which a friend needs to JoinRoom |
| Presence XML around the blob | the children of `<presence>`: `<x stanzatype/>`, `<x ext context="NPWR05636_00"><origin>NPWR05636_00</origin><data inline="base64">blob</data></x>`, `<x presence><mode>game</mode><objectId>NPEB01899_00</objectId><localName>Minecraft: PlayStation®3 Edition</localName><localLang>18</localLang><gameSpecified>…</gameSpecified></x>` | **log**: equal byte for byte to the stanza the real PS3 sent while hosting (mc1.log; `TestHostingChildrenEqualsRealPS3` in np-community). **Guess**: `objectId` of other regions (only EU NPEB01899_00 is known), the `gameSpecified` text with more than one player ("Playing Alone - Enjoying the view!" is the lone-host text). np-community logs every presence a console sets in full (`NP presence xml`, with `blobs_hex`) |

What a friend needs on the PS3 side: the host online (the account's core presence, from whatever console it plays on), the presence data (the
blob above) and the room (JoinRoom by the room id in the blob). A real PS3 signed in on the same account is not disturbed: the bridged
room has no room key and no console connection, the agent's latest-room and room-key lookups never see it, and the bridged presence is
shown unless the real console's own presence carries game data (an `ext` element: it is hosting itself). The real console's plain
sign-in presence (mode=game, no data) does not hide it. A change (PUT with new content, DELETE) is pushed to the viewers already online at
once; a viewer who signs in later gets it with the roster.

### The PS3 joiner's checks, in order (01.84, static + the 2026-11-13 hardware run)

1. **Friend list** (EB 0xc960fc..0xc96150): presence data size 0x38, u16 @0x28 = 0x0884, byte @0x2b = 0. Keeps room id @0x18 (u64) and server id @0x20 (u16).
2. **GetRoomDataExternalList** (EB 0xc94f08): the game asks for attribute ids 0x55 and 0x56; the firmware sends them as `0x2055`, `0x2056` (type nibble << 12 | id) with four ids of its own for the owner info it parses (`0x000b`, `0x100c`, `0x100d`, `0x206c`), and names the room with two u16 of the room id from the blob (`0x29` = bits 47..32, `0x3d` = bits 15..0: 0xced4 and 0xc58c for room 0x0001ced40a83c58c). Reply handler (EB 0xc96560 event 5): result 0, **exactly one room**, and `room.binAttrExternalNum == 2` (the firmware counts the 0x54/0x55/0x56 elements of the item); anything else calls the failure callback, which returns to the list silently. The two attributes are copied by position (EB 0xc896a0: first 0x5c bytes of the first, then of the second; no id or size check beyond the count).
3. **List build** (EB 0xc87b04, entries of 0x40 bytes with the 184 bytes at +0x58): session +0x00 == 0x0884, +0xad != 0, +0xaf != 0, else the entry is dropped. Nothing else is tested here (no name, slot, flag, password or friends-only check; those fields are only displayed or used later).
4. **GetServerInfo(server id from the blob = 1)**: status byte 1 (np-matching2 serves it per title); **CreateServerContext**; **JoinRoom** (roomId from the blob, 0x59 = pad mask).
5. **JoinRoom reply** (event 0x102): own member = member list `me`, room id, the host's table from 0x57/0x58, state 0x1b; then the firmware signals toward the member flagged owner (flag attr 0x80000000), using its NpId (0x0b of the member) and the room's star option (0x6d = `02 00 ..`).

What the 2026-11-13 16:02Z run proved: np-matching2 matched the request to the bridged room and answered with one room, but the item carried no 0x55/0x56 (the reply filtered on the raw ids `0x55`, `0x56` and the request had `0x2055`, `0x2056`), so check 2 failed. Fixed in np-matching2 v0.2.28 (ids matched on their low 12 bits); +0xaf fixed here (check 3).

**NpId a PS3 uses toward a bridged host (decision).** The host has never signed in on a PS3, so its NpId is the one every account without a PS3 login gets: online id from its NP link + 8 option bytes `<cc><cc>ps3` (`cc` = the account's country, `us` when unknown), in the owner's member entry (0x0b) and in the list item. The PS3 addresses signalling to `<online id>@<cc>.<cc>.np.playstation.net/ps3` (seen 2026-11-13 15:49: `PS3Test` to `SwitchTest@gb.gb.np.playstation.net/ps3`, the same derivation), which np-community captures by online-id prefix and now holds without answering (v0.4.13) so the joiner keeps waiting for the transport leg instead of being told the user is unavailable. The host's NP link must exist before the room does (np-community creates it with the presence PUT, which the directory sends right after the room PUT; the room server falls back to a 16-character display name until then).

## 4. Wii U native objects the sink writes (nex minecraft-wiiu, nn-friends)

| Object | Content | Proof |
| --- | --- | --- |
| Gathering | owner = host = the host's Wii U PID (from nn-account `/internal/resolve/account`), max participants, participation policy 95, flags 2560, state 0, description `openpak-bridge:<game id>` (marks it bridged), the host as its only participant, registered | policy 95, flags 2560, state 0: **capture** (gatherings 1-4 on prod, `ensureWorld`); the marker is new |
| Matchmake session | game mode 15, application buffer (section 2), matchmake param (33 bytes, the capture's), progress score 100, random session key | **capture** N1; attribute 0 = `0x881` (without the public marker `0x30881`): **guess** (a friends-only game's value was never captured) |
| Station URL (GetSessionURLs) | the bridge's PIA station address, `PID` = the host's PID, `RVCID` 0xFFF2, `natm=1;natf=1`, `sid=15;stream=10;type=3` | shape **code** (the world's, which real Wii U clients accepted up to the NAT probe), values **guess** until a console joins |
| Friend presence | core session `minecraft` / `g<gathering>` for the host account, rendered by nn-friends as joinFlagMask 1, matchmakeType 2, joinGameId `0x101D9D00`, joinGameMode 1, `PID` = the host's PID, `groupId` = the gathering id, the viewer's own game key, application data `00000000 0881 0001 0f00 fa98 …` (a real host's, 2026-11-11 15:54:52; bytes 6-7 and 10-11 unexplained), and the game key and join game id flagged as changed (a console applies only flagged fields; the plain presence after the game ends is flagged too, so it clears them) | the field set is **capture** (wiiu-join.md §1: what a real host publishes, read from nn-friends' log); using it for a friend whose own console is not the Wii U is new (**guess** until a Wii U friend sees the Join tab entry). The core shows an account the **newest** session that has a title: if the host's own console registers a newer session, the entry is hidden |

A Wii U that joins a bridged gathering: `JoinMatchmakeSessionWithParam` goes through the normal common handler (the title's friends check
runs against the host's friends; a verdict is recorded), then `GetSessionURLs` (recorded with the station handed out), then
`RequestProbeInitiationExt` naming the bridged station (recorded with the joiner's own station URL, the data the transport leg needs).

## 5. Join records

Every adapter's `Joins` returns, per attempt: time, game id, joiner's platform, kind (`join`, `urls`, `probe`, `signal`), who (native id and
OpenPak account when known) and `Data`, verbatim:

* Wii U (nex `GET /internal/minecraft/joins`): `join` {gathering, host_pid}, `urls` {station}, `probe` {target, station}; the joiner's PID.
* PS3 np-matching2 (`GET /internal/bridge/joins`): `join` {room, room_id, host, member_no, member_bin, endpoint, nat, request (the whole JoinRoom request, secrets redacted)}.
* PS3 np-community (`GET /internal/bridge/signaling`): `signal` {from JID, to JID, type, id, stanza (the whole stanza)}: NP signaling addressed to a bridged host's JID, which no console holds. The stanza is then handled as before.

All are also logged in full by the service that saw them.

## Native survival worlds

On 2026-12-22, a Switch Edition 1.0.17 host in Harbor and a Wii U v688
host in Quay each created and reloaded a survival world. With the two
hosts online together each reported one player in its own world. Neither
Join tab showed the other world. The two host accounts had an accepted friendship.

| Native application buffer | Length | First two bytes | Friends of friends off | On |
| --- | ---: | --- | --- | --- |
| Switch Edition, title version 00110000 | 356 | 80 07 | +336 = 89 | +336 = 8d |
| Wii U Edition v688 | 212 | 08 81 | +195 = 89 | +195 = 8d |

Offsets are decimal and bytes hexadecimal. The Switch runs alternated
off/on/off/on while policy stayed 95. Wii U changed from off to on.
The first two Switch bytes are a signature here. Their numeric meaning
has not been verified. The Switch buffer changes while the world loads.

The older bridge convention in section 2 uses 8d/8f. It does not describe
the observed native toggle. Keep native inspection separate from that
convention until the admission checks and existing advertisements can
migrate together. Never forward a native buffer directly to the other
edition. See the later transport verification below.

### Switch Edition player records

A second 1.0.17 client found the test host through its Join tab, entered
the world, left, rejoined, and left again. For the same gathering the
listener's participant count and byte 346 both went 1, 2, 1, 2, 1. The
first 16 bytes at offsets 2 and 39 held the same ASCII host name. The
second player's name appeared at 76 and disappeared when the player left.
Byte 347 was zero during loading and one in the world.

`SwitchWorld.Game` only maps the measured 8-slot, policy 95 layout with
matching host copies, a populated world and consistent occupancy. It
rejects restricted sessions and treats full or closed games as closed.
The account is supplied by the listener. The display name is untrusted.
The observation command prints only the mapping result, never the names.

### Switch Edition game transport

Harbor 1.0.17 accepted an authenticated service guest over the same packet
framing used by Wii U Edition. In the observed exchange a station response
was 840 bytes, the mesh response 164 and the reliable mesh update 612.
After the station response the joiner retries the session request every
300 ms with the same acknowledgement ID until the host answers. It
acknowledges duplicate responses as well. Game traffic waits for both the
session response on port 0 and a complete mesh update on port 1, in either
order.

The station acknowledgement uses the final four bytes. The single-player
FE test greeting uses little-endian 1 at offsets 1 and 5, a 32-byte
synthetic ID at 9 and the name at 137. The FF reply was 1,793 bytes, with
eight 224-byte rows starting at 1. The host and guest PIDs appeared at
17 and 241. Each row has a narrow name at +40 and a UTF-32LE
display name at +76. The first FE player instead has the narrow name
at 137 and the wide name at 281. In the paired test the native Switch
host echoed both fields into the guest FF row. Filling only the narrow
field left a blank guest row on the Switch player list. Limit both
fields to the same complete UTF-8 prefix of up to 16 bytes, stop at NUL
and zero-fill unused bytes. Do not copy padding from console messages.
This describes the two-player case.

The E8/02 exchange confirmed network version 0x0780, big-endian in game
packets. The 02 host record had a 32-byte player ID. The guest reached
login, received D6 spawn and channel 2 chunks. The recorded channel 1
sample walked as 182 packets with no remaining bytes. The Switch host
login tail was 46 bytes. AddEntity, AddMob and TeleportEntity used 32-bit coordinates.
The Wii U conversion handles only positions that fit the signed shorts.
In the recorded survival login, removing bytes 25 through 30 of the
46-byte tail and appending the Wii U sea level (63 as a big-endian
integer) matches the 44-byte Wii U tail. Other world sizes and modes
still need independent verification.

For the reverse direction, WiiUSurvivalLoginToSwitch requires an explicit
six-byte settings field and a session UID map. It rejects a sea level
other than 63. WiiUHostToSwitch sign-extends each short coordinate on
object spawn (0x17), mob spawn (0x18) and teleport (0x22). Replaying a Wii U survival
stream through both encoders reproduced one login, six spawns and 691
teleports byte for byte. The converter also tracks animal IDs across
spawn, removal and reuse. It removes the Wii U-only boolean at index 6
and the additional integer at index 20 for known land animals. A second
conversion produced identical Switch bytes for 158 mob spawns and 618
metadata updates. This checks packet conversion only. See the
paired Switch client trial below for live results.

A full-width 33 column carried variable height, zlib, then run-length
encoding. At height 84 the expanded data had 54,016 bytes, comprising
21,504 block IDs, three half-byte arrays for block data and light, and
256 biome bytes. The decoder assumes Y/Z/X block IDs and X/Z/Y nibble
stores with the lower nibble first. Repacking and parsing checks structural
consistency. Verify orientation, light, biomes and edits in game.

For private capture replay, set `MC_SWITCH_STREAM` to a host channel 1
stream beginning at a packet boundary and including spawn. Run
`go test ./internal/lce/walk -run TestSwitchHostStream`.
`TestSwitchLiveRelay` additionally takes `MC_SWITCH_TRIAL` (gathering ID)
and the guest test settings. Provide `MINECRAFT_RESOLVE_URL` and
`MINECRAFT_RESOLVE_KEY` as for the relay. The test resolves both account
IDs to distinct linked Wii U PIDs and verifies each reverse lookup and
account name. The simulated Wii U client runs on loopback using those
identities. Keep the actual guest offline for the duration.
It requires login, spawn and at least 100 chunk messages within 30 seconds.
Set `MC_SWITCH_HOLD=70s` for a sustained run. The timer starts after
the spawn and chunk threshold. A later channel 1 packet must arrive
with the relay still connected. A disconnect or stream parsing error
fails the run even if the earlier counters met the threshold. Durations
up to 10 minutes are accepted. Allow enough time with `go test -timeout`.
Rendering and game input need both games.

The paired relay records the last session milestones when it disconnects.
`hello` means a Wii U greeting was received. `roster`, `prelogin`,
`login` and `spawn` describe the Switch host's replies. `chunks` counts
host column packets. `positionAck` means the Wii U client sent 87 after
the host sent D6. Check the client screen to confirm rendering.

### Reverse terrain replay

Set `MC_CAPTURE_DIR` to a local capture directory with a Wii U host
channel 2 stream (`game_h2j_ch0002.bin`). Run
`go test -v ./internal/lce/walk -run TestWiiUColumnsCapture`.
The offline encoder writes full-height Switch columns and compares
decoded block states, lighting and biomes to the Wii U input. It reports
layered tiles and IDs above 255 separately. Neither can be represented
faithfully by the current Switch encoder.

Run `go test -v ./internal/lce/walk -run TestWiiULayeredCapture` to
exercise both Wii U layers independently of the Switch format.
`lcechunk.UnpackLayers` reads modes 7 and 9 as a shared palette with two
sets of three or four bit planes. Mode 15 contains two raw arrays.
`LayeredColumn.Pack` writes active secondary states using mode 15.
Uniform states above 0x0fff require a palette because the mode occupies
the high nibble of the tile entry. The 400-column Wii U sample retained
all states, lights and biomes on a Wii U round trip. It contained 989
secondary states in 49 columns. All 49 also contained extended IDs.
Another 110 columns had extended IDs alone, leaving 241 that passed
the Switch conversion check. This test does not advertise a Wii U
host or handle a live Switch guest.

### Switch entity data

In Switch Edition 1.0.17, entity field 6 is a string. Wii U v688 has
a boolean at 6 and the string at 7. The Switch relay shifts indices
from 6 onward by one in AddPlayer (14), AddMob (18) and SetEntityData
(28). Mob types 90, 91, 92, 93, 95 and 100 also have an extra Wii U integer
at 20. Their Switch indices from 19 onward move by two in total.
The relay remembers those types for subsequent updates and forgets
them on removal or ID reuse. Missing fields retain the client's defaults.

For horses (100), native Switch fields 20–23 and Wii U fields 22–25
carry a byte, string, integer and item. Switch field 19 and Wii U field
21 are absent. Keep these gaps when translating sparse updates. Moving
the string to Wii U field 22 instead of 23 assigns a string to a byte
field and can crash the receiving game.

Use one SwitchHost per world. Field values use the serializer selected
by the type byte. A value can contain FF, so the metadata terminator is
recognized only at a field boundary. Packet length alone cannot confirm
that the receiving game expects a particular type at a given index.

For clientbound chat (0x03), Set Day and Set Night use template 93 on
Switch 1.0.17 and 99 on Wii U v688. Both send flexible header 0x100
and one VarInt (1000 or 14000 ticks). Only the template number changes.
Do not apply a global offset to chat IDs. Death messages already agree.

For paired sessions, a packet parsing error includes the last twelve
complete packets on that channel as hexadecimal ID and decimal size in
bytes, in order. Channel 0 is the Wii U guest stream. Channels 1 and 2
are Switch host streams. The fragment size refers to the current input
and the remaining size includes any unconsumed bytes retained from an
earlier fragment. The history excludes payloads. An unknown ID can also
indicate an earlier packet was read at the wrong length.

### Single-block changes

Switch Edition sends 12 bytes for packet 35. The eight-byte position
uses 26 bits for X, 12 for Y and 26 for Z. A two-byte state and a final
byte follow. Wii U uses nine bytes, packing signed X, Y, signed Z and
the low flags into 10, 8, 10 and 4 bits, followed by the primary state
and an empty secondary state. The converter rejects positions and flags
outside those widths. Both captured Wii U vine updates agree with the
block locations in the original columns. Observed Switch air, water and
dirt updates had a zero final byte. Nonzero flags and secondary layers
still need in-game verification.

For offline Wii U host replay, `WiiUTerrainToSwitch` accepts full
columns and single-block changes. Packet 35 sign-extends X and Z,
retains the four flag bits and rejects a nonempty secondary state or a
primary ID above 255. With `MC_CAPTURE_DIR` set, run
`go test -v ./internal/lce/walk -run TestWiiUBlockChangesCapture` to
check channel 1 changes against a byte-for-byte round trip. This checks
encoding only. See the paired client trial below for live discovery.

### Switch multi-block changes

Switch Edition 1.0.17 packet 34 starts with two signed big-endian
16-bit chunk coordinates (X, Z). The next byte has a seven-bit count.
When its high bit is set, all block data values are zero and the data
bytes are absent. Each entry starts with X and Z in the high and low
nibbles, a control byte, then Y. Control bit 7 supplies a new block ID
byte. Otherwise reuse the preceding ID within this packet. A data byte
follows the optional ID when the batch carries data.

The relay expands the entries in order into nine-byte Wii U packet 35
changes. It rejects missing initial IDs, unknown control bits, data
outside the nibble range and positions outside the Wii U world format.
One Switch packet can therefore yield multiple Wii U packets.

Regression cases include the 23-byte four-change batch with data and
the 17-byte three-change batch without data. Live Switch tests with a
simulated guest exercised both forms as water spread through a channel
in sand. The test checks stream continuity. Verify visible changes in
both games separately.

### Reverse channel 1 replay

With MC_CAPTURE_DIR set to a Wii U survival capture, run
`go test -v ./internal/lce/walk -run TestWiiUHostPacketsCapture`.
All 15,009 packets in the sample produced stable Switch bytes after
conversion back to Wii U and a second pass. This uses the shared layout
table for 03, 09, 1F, 20, 21, 26, 32, 3E, A4, D5 and EA. The Switch
reader in this test shares those assumptions. Native Switch acceptance
of these packets is unverified. TestWiiUHostCaptureToSwitch exercises
the same stream through login, spawn and guest acknowledgement, with
fragmented input on both sides.

TestSwitchHostStream checks the opposite round trip with the original
UID pairs and six world settings from MC_SWITCH_STREAM. The 182-packet
sample reproduced all 181 non-column packets byte for byte. Columns
and expanded multi-block updates have separate tests.

### Wii U host with a simulated Switch guest

`ConsoleJoin.RunSwitch` is internal. It requires a preauthorized pair,
a specific gathering, a matching owner and host, an open eight-seat
world and one current participant. It checks the host again after joining.
The Switch guest submits reliable game messages via `SwitchSeat.Incoming`.
Closing that channel ends the session. A single event loop owns the UID
map and the three fragment buffers. Both Switch login directions have a 46-byte
tail. Wii U uses 44 bytes. A 174-byte Switch login can precede a
two-byte position acknowledgement and a 34-byte movement packet.
The 857-byte FE identifies the guest by the little-endian account at
offset 25. Each 224-byte FF roster slot has the same account at offsets
16 and 32. The pre-login string is the host account formatted as 16
hexadecimal UTF-16BE characters. A Wii U display name in that field
causes Switch Edition to reject even a confirmed friend.

In the opposite direction the native Wii U capture repeats the host
account name from FF in 02. Each 80-byte FF row has a PID at +28, a
narrow account name at +32 and a separate UTF-16BE display name at +54.
The Switch nickname belongs in the display field. At attachment resolve
the Switch host's linked Wii U name using
`GET /internal/wiiu-nnid?account_id=...` on `MINECRAFT_RESOLVE_URL`
with the existing resolver key. Require the returned PID to match the
advertised host. A missing link, shadow record or PID mismatch stops the
join. Use the verified account name in the roster and 02. Preserve UID
mapping, friendship checks and flags.

During the v0.4.15 control, a Wii U guest saw a friends-only error after
02 on both a Switch superflat world and a normal survival world. The
session ended with `prelogin=true`, `login=false` and zero columns.
Separate connection timeouts occurred before the roster arrived.

The default Quay superflat test used byte C9 at offset 195 on creation
and 88 on reload at Peaceful difficulty. The caller must explicitly
select superflat. Its login ends in sea level 4. Normal survival requires
63. These observations do not change the public discovery rules.

Wii U 34 starts with a big-endian word. Bits 10–19 and 0–9 are signed
chunk X and Z, bits 20–27 are the count. Only the zero upper nibble is
handled. Each record starts with flags. Bit 6 starts a new state using
six low bits followed by seven-bit continuation groups. Without bit 6,
bit 5 resets the ID to zero, otherwise the previous ID is retained.
The low nibble replaces the data. A local X/Z byte follows, then a new
Y when bit 7 is set. The converter emits explicit IDs in groups of up
to 127 Switch records. It rejects unrepresentable states.

For an isolated live trial use a disposable online world and two linked
test accounts authorized for the trial. Supply the internal Wii U listener
and key in MINECRAFT_NEX_URL and MINECRAFT_INTERNAL_KEY, the public station
in MINECRAFT_SERVICE_STATION and the corresponding free local UDP address
in MC_WIIU_BIND. Set MC_WIIU_TEMPLATES to the private client template
directory, MC_WIIU_TRIAL to the gathering, MC_WIIU_HOST and MC_WIIU_GUEST
to the respective Wii U PIDs and MC_WIIU_SUPERFLAT=1 for default superflat.
Run `go test -count=1 -v ./internal/relay -run '^TestWiiUHostLiveSwitchSeat$'`.
The guest may leave player data. Verify that the roster returns to one.

On 2026-12-23 the reopened superflat world delivered 400 decodable
columns and 1,438 channel 1 packets in 30 seconds. The simulated guest
received five air changes during host mining. Normal terrain stopped at
an extended block ID after 189 columns. This simulation publishes no listing and makes no claim about Switch rendering.

### Paired Switch client trial

Use the saved Peaceful superflat fixture (3e 88) and the Wii U settings
above. Run only on a trusted bridge with the private Switch matchmaking
and account listeners on loopback TCP 22312 and 20070. Resolve the host
and guest Wii U PIDs from their respective linked core accounts before
setting MC_HOST_ACCOUNT and MC_GUEST_ACCOUNT to those account IDs. Supply
MC_SWITCH_BRIDGE_KEY and NX_INTERNAL_KEY from the secret store. Set
MC_SWITCH_CLIENT_TRIAL=1 and run
`go test -count=1 -v ./internal/relay -run '^TestWiiUHostLiveSwitchClient$'`.

The relay uses the Switch identities and gathering returned by the
reservation for the guest-only listing. It renews both every ten seconds.
The game session starts after the paired guest's first game message and
a fresh admission check. The trial runs for up to five minutes. Confirm
both the guest's rendered world and the Wii U roster before reporting
gameplay. The transport tests use both active and passive guests.
A Switch station response may be 840 bytes long, with the acknowledgement
ID in the last four bytes.

For the command, set MINECRAFT_TEST_HOST and MINECRAFT_TEST_GUEST to
the linked Wii U host and Switch guest core account IDs. Supply
MINECRAFT_RESOLVE_URL and MINECRAFT_RESOLVE_KEY for Wii U identity lookup.
Use MINECRAFT_LCE_TMPL_DIR for the private template directory. Keep
MC_WIIU_BIND on a specific relay IPv4 interface with a free local UDP
port. Configure the station, listener and bridge keys as above.
The command resolves both PIDs itself. Connect both games online, enable
Online Game on Wii U and run `minecraft pairwiiu -gathering ID` with the
current Wii U gathering ID. Reopen Play Game on Switch and select Join.
Each run covers one guest session with a five-minute deadline including
discovery. Run again for a rejoin. A reloaded host gets a new ID.

For automatic rediscovery use `minecraft pairwiiu -watch` instead of
selecting a gathering. Start one process per pair on the trusted bridge.
Between sessions the command resolves both accounts and polls the Wii U
listener every five seconds. It requires a single open solo world for the
configured host with the saved Peaceful superflat flags. A second listing
for that host prevents selection. The watch checks the source again
before renewing an unoccupied listing. When a session ends, it releases
the reservation and withdraws presence before selecting another world.
Watch mode has no five-minute limit. Idle and admission checks remain
active. Stop it with SIGINT or SIGTERM.

On 2026-12-23 Harbor 1.0.17 and Quay Wii U Edition v688 exchanged block
changes in both directions. The Switch guest mined, collected and placed
dirt. The guest rejoined the running world and joined after a save and
reload. Each completed run received 400 columns. The command rejected the
stale gathering and completed with 544 packets against the current one.
The host returned to one participant after exit. The preview showed
Peaceful but described the level as Normal. Earlier builds lost the
Switch connection when the guest respawned.
General discovery, extended play and normal terrain remain unverified.

On 2026-12-23 the watch found a newly opened Quay world. Both clients
showed a Wii U block break after five minutes. A second watch process
served two successive visits to one gathering, withdrew the listing
when Quay closed it and accepted the same guest on a new gathering
after a save and reload. The process stayed running across all three
visits. Harbor sometimes needed Play Game reopened to refresh Join.

### Respawn interoperability

In packet `09`, Switch Edition 1.0.17 includes six world settings after
the level type, seed and next four bytes. Use the same settings as login.
Wii U v688 instead appends a big-endian level value (4 for the tested
flat world, 63 for default). Preserve the optional 32-byte position and
rotation. In the flat case with position, the next packet (`D6`) starts
at byte 77 on Wii U and 79 on Switch. Both offsets count from the ID.

On 2026-12-23 Harbor joined a saved Peaceful superflat Quay world.
After a fatal fall the guest sent `CD`, received the converted respawn
and position, acknowledged with `87` and moved with `0D`. Health returned
to 20. The guest mined, collected and placed dirt before leaving normally.
The session delivered 400 columns. The bridge also forwards in-world
guest sound events (`3E`) and host global entity events (`47`).

In the other direction a diagnostic guest joined a Switch host with zero
health. The host sent a 79-byte respawn followed by position and restored
health to 20. The converted login and respawn parsed as complete Wii U
packets with level 4. In live trials a Quay guest respawned after drowning
on v0.4.17 and twice in a Switch superflat world on v0.4.18. The guest
continued mining and placing blocks in both sessions.

### Switch host with direct friends

Run one `minecraft friendswitch` on the trusted bridge with the same
listener, inspection, resolver and account core settings as
`pairswitch -watch`. Set `MINECRAFT_SWITCH_ACCOUNT` to the host core ID.
Unset `MINECRAFT_TEST_GUEST` and `MINECRAFT_WIIU_ACCOUNT`. Stop other
watchers for this host first. Both players need linked identities on
both systems. Use this only when the host wants any direct friend to join.

Every five seconds the watcher looks for one eligible solo Switch world.
The Wii U gathering stays friends-only. Its presence title is
`g<gathering>` and the session endpoint is
`minecraft:bridge:g<gathering>:switch:<world>:friends:<generation>`.
Refreshes retain the generation. Withdrawal and relisting create a new one.
The relay binds the gathering supplied by the Wii U listener, checks
both linked names, direct friendship and the current session endpoint
before attempting a Switch reservation. Missing or stale data denies
admission. Switch still checks access and capacity. Occupancy withdraws
the listing without ending play. Interrupt normally to stop discovery.
Wii U hosts still require a configured Switch guest.

On 2026-12-23, v0.4.22 listed a Harbor 1.0.17 Easy survival world for
a Quay v688 friend without a configured guest. Quay joined from the
Join tab, mined dirt and placed it elsewhere. Harbor showed both players.
The relay returned `busy` to a drain request during gameplay. When the
guest left, the watcher listed the same world again. The Join tab was
initially empty. Reopening it after about 30 seconds showed the new listing.
Quay rejoined at full health with the edit intact. Both sessions reached
position acknowledgement and ended through the guest menu.

### Automatic paired discovery

Run one `minecraft pairauto` process on the trusted bridge instead of
running the two directional watchers together. It takes no gathering ID.
Set `MINECRAFT_WIIU_ACCOUNT` and `MINECRAFT_SWITCH_ACCOUNT` to the core
account IDs of the players using those consoles. Both must have linked
identities on both platforms and be mutual friends. Keep this pairing
private. Other Wii U friends may see the Switch host's presence, but only
the configured Wii U guest can use the route.

Use the Wii U trial's listener, station, bind address, template and key
settings. Supply `MINECRAFT_CORE_ADDRESS`, `MINECRAFT_CORE_INTERNAL_KEY`
and `MINECRAFT_SWITCH_KEY` for presence and Switch world inspection.
This mode uses the local Switch Edition listener on TCP 22312 and local
Switch presence on TCP 20070. The regular relay must be running for Wii U
guests. No general Switch mirroring or PS3 discovery is enabled by this command.

The process polls every five seconds between sessions. When one player
hosts, the other opens Play Game and selects Join. Close the world before
swapping hosts. Conflicting hosts, ambiguous listings, occupied rooms and
unsupported settings prevent selection. A Wii U host must use the tested
saved Peaceful superflat fixture. A Switch host can use a supported
survival save. Stop the watcher with SIGINT or SIGTERM.

In a paired test, Harbor joined Quay's save, received 380 columns and
mined and replaced dirt after an initial network error. The same process
then discovered Harbor's normal survival save. Quay joined and mined
stone without restarting either game. Allow time for the Join tab to
refresh. It took about a minute in this test.

### Exact terrain policy for Wii U hosts

From v0.4.24 the paired Switch guest path rechecks the full Wii U
selection just before attachment, including the saved 3e 88 flags,
ownership, occupancy and absence of another room for the same host.
Login must match sea level 4. Selection cannot preflight unloaded chunks.
Fail the session on conversion errors in login or terrain packets 33,
34 or 35. This includes extended IDs, active secondary states and
unverified six-byte updates following a compressed column. Never send
the failed conversion or replace unsupported blocks.

Both `pairauto` and `pairwiiu -watch` remember rejected gathering IDs in
memory until exit. A network failure alone still allows retries. Correct
the incompatibility before reopening a save. The host can receive a new
ID even for an unchanged save. A 400-column Wii U replay passed 241
columns unchanged after decoding and rejected 159. This measures the
individual column filter. A live session ends at the first rejection.

### Paired inventory

A Switch guest in a Wii U world sends container clicks (0x66) after
entering the game. Quick Move sent 11 bytes. A manual slot move used
16 and 11 bytes. The Wii U host acknowledged the clicks with 0x6a
(five bytes). Closing the inventory sent 0xe0 and the host returned
0x68 with the updated inventory. Forward the complete parsed packets.
The guest confirmation (0xdf) is covered by stream tests. Retain the
pre-spawn guard even when an inventory click is split across messages.

The paired test moved dirt to the inventory, reopened it, moved the
stack between slots, returned it to the hotbar and placed it. In the
opposite direction the Wii U guest moved gravel to another slot and
placed it after ten minutes in a normal Switch survival world.
