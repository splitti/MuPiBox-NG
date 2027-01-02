# Developing MuPiBox NG

MuPiBox NG uses a Go backend with SQLite, a Qt Quick touchscreen, and
browser-based administration. The source repository is separate from the
official device-release service. User and hardware documentation is maintained
at [docs.mupibox.de](https://docs.mupibox.de/ng/en/).

## Build the core executables

Use a Linux development environment, Git, Bash, GNU core utilities, a C
compiler, and the Go toolchain declared in `go.mod`. The current snapshot
requires Go 1.26.12. For an ARM64 cross-build on an AMD64 Debian/Ubuntu
development system, install the `gcc-aarch64-linux-gnu` cross-compiler and
its ARM64 libc development headers. No production credentials are needed.

Run from the repository root:

```sh
go mod download
go mod verify
scripts/build-source.sh amd64 ./build-amd64
scripts/build-source.sh arm64 ./build-arm64
```

The output path must not already exist. These commands produce the five
core Go executables, the certificate helper, source identity where available, and SHA-256 checksums.
They do not install services, modify the host, create a complete DietPi
image, or sign a release. A cross-built ARM64 executable must be tested on
appropriate ARM64 hardware before use.

The native Community Qt runner has its own CMake project under
`tools/mupi-notes-qt-community/guest-runner/`. Building it requires CMake
3.22 or newer, a C++17 compiler and Qt 6 Core, Gui, Qml and Quick
development packages:

```sh
cmake -S tools/mupi-notes-qt-community/guest-runner -B ./build-qt
cmake --build ./build-qt
```

Do not enable test-only runner hooks for production builds.

## Validation

```sh
go build ./cmd/...
go vet ./...
go test -run '^$' ./...
go test -short ./internal/server ./internal/discovery ./internal/connectivity ./internal/themepacks -run 'Test(GetHostnameEndpoint|PutHostname.*|NativePowerCapability|UnprotectedAdminAPIRejectsCredentialWrites|SafeInstanceName|SetHostname.*|SyntheticSDKFixtureParity|ImportSyntheticSDKFixtureAndReexport)$'
node --check webui/static/admin/admin.js
```

The compile-only test command checks all packages; it does not execute the
test suite. CI runs two workflows:

- **Source CI / Source checks** (every push and pull request) adds the focused Go
  regressions, the updater, rollback and boot recovery packages, the
  packaging and migration tests in `cmd/mupibox`, i18n, and every Node,
  Python and shell/Python syntax check through
  `.github/scripts/run-test-files.sh node|python|syntax`. The script runs one
  process per file, picks up new test files on its own and fails if any file
  fails.
- **Full tests / Full test suite** (pull requests, `develop`, `main`) runs
  `go test ./...`, `go test -race ./...` and the Node test files on Node 22;
  the fast job uses Node 24.

Run the same locally:

```sh
TMPDIR=/tmp go test -count=1 ./...          # short TMPDIR: Unix socket tests
TMPDIR=/tmp go test -race -count=1 ./...
bash .github/scripts/run-test-files.sh node
bash .github/scripts/run-test-files.sh python
bash .github/scripts/run-test-files.sh syntax
python3 -B scripts/check-i18n.py
```

The QML test files (`ui/qtquick/tests/tst_*.qml`) need a Qt 6 test runner
and are not part of CI. Some additional tests require runtime packaging
scripts, Linux services, real hardware or external provider access. Those
are not validated by source CI. Use synthetic data, not production devices
or accounts, in development and tests.

## Spotify activation

Admin requires a saved, explicit Spotify terms confirmation for installations used only by adults.
The provider also has to be enabled. Existing installations and legacy backups do not imply
confirmation. A full backup restore keeps the target installation’s Spotify confirmation and
enablement. The check applies to catalog requests, account connection and both Spotify Connect
playback services. Saving a deactivation stops the Connect services.

The [Spotify Developer Policy](https://developer.spotify.com/policy) governs which products
and services may use the Spotify platform. It excludes products and services aimed at children.

## Community apps in backups

A full backup carries community apps and themes as packages (`files/apps/packages/<id>.mupiapp`,
`files/themes/<id>.mupitheme`), app data, and the settings of the Home Assistant and links
integrations. The archive format stays 2: older versions ignore these paths. Rules:

- Packages go through the same checks as an upload (`Manager.Install`). Nothing is copied raw.
- A restore never replaces an app or theme by an older version and never removes one. App data is
  merged: files of the backup win, files that were saved later stay.
- Revoked permissions are restored before the code. Recording and library access are never approved
  by a backup, and code from a backup loses its camera approval. Two approvals do return: the status
  bar grant, if the declaration of the installed app is the approved one, and the camera approval of
  an app whose installed version equals the one in the backup.
- Not included: the Home Assistant token, registered browsers, Qt runtime approvals, coloring pages
  on the network share, and the package of Lost Notes, whose catalog signature cannot be recreated.
- App photos and the folders in `CommunityApps` on the network share (recordings, own files) need
  `include_media`. A contents-only backup holds no apps and no app data.
- New files below `files/apps/` need a higher `schema` in `index.json`; an older box then asks for an
  update. Unknown files below `files/integrations/` are ignored.
- An app that fails is listed in `apps` of the response. It does not revert the restore.

## HTTPS certificate over DNS-01 (`mupibox-acme`)

Optional and off by default. Four parts, each with only the rights it needs:

| Part | Task |
| --- | --- |
| Admin page and `/api/admin/system/certificate` | Signed-in administrator; changes only over HTTPS or loopback. Credentials are write-only |
| System agent (`internal/certificate`) | Keeps settings and credentials in `/var/lib/mupibox-acme/config.json` (root only), starts the units, enables the timer. Never goes online |
| `mupibox-acme run`, unit `mupibox-acme@test\|issue\|auto.service` | Unprivileged dynamic user without access to box data. Orders the certificate, writes only the TXT record of this order and removes it |
| `mupibox-acme publish`, root, no network | Checks name, key, chain and validity and hands the pair to the web server in `/var/lib/mupibox-tls`, or withdraws it |

Port 8444 answers with this certificate for exactly its own name. Every other
name and port 8443 (Home Assistant, pinned key) keep the box's own
certificate, and without the feature nothing changes. The settings are not in
the database, so neither backups nor diagnostics contain them.

Switching on needs a passed test run with the same settings against the
staging CA. Later changes of credentials or provider keep the feature on, so
the next renewal uses them even if they were not tested; only a new name
switches it off. After a failure the timer waits between 6 hours and 7 days.
A lock in the state directory allows one run at a time.

`cmd/mupibox-acme` is a Go module of its own that uses
[lego](https://github.com/go-acme/lego) as a library with five DNS providers,
so its dependencies stay out of the core. `./...` in the repository root does
not cover it:

```sh
cd cmd/mupibox-acme
go vet ./... && go test ./...
./notices.sh                            # after every dependency change
./lab.sh <pebble binary> <pebble source>  # complete orders without internet
```

`lab.sh` runs against a local [Pebble](https://github.com/letsencrypt/pebble)
in a network namespace without any outside connection. Never use real
credentials or the production CA for development.

## Network contacts

The box works without internet access. This list names the outside hosts the
software contacts, so that a change here is a deliberate one. Update it
together with the code and the user documentation.

**Automatic, on every box with a network address**

| Host | When | What is sent |
| --- | --- | --- |
| `one.one.one.one:443`, then `releases.mupibox.de:443` if the first does not answer | Internet check (`internal/server/internet.go`): every 2 minutes, in standby every 5 minutes, sooner after a network change, a stalled stream or an outage | One TCP connection that is closed at once. No TLS handshake, request, identifier or device data. As with any connection, the host sees the public IP address; the name lookup goes to the DNS server of the network. |

If Spotify is enabled and its terms are confirmed, the check uses
`apresolve.spotify.com:443` first and `one.one.one.one:443` second. Otherwise
no Spotify host is contacted.

**Only after somebody enabled or used the feature**

| Feature | Hosts |
| --- | --- |
| Update check: Admin page in use, or Home Assistant asks; installing an update | `releases.mupibox.de`; release history also `api.github.com` |
| Voluntary statistics (off by default, separate consent) and app ratings | `stat.mupibox.de` |
| Community apps and theme packs: catalog, pictures and downloads (loaded by the box, not by the browser) | `raw.githubusercontent.com`, `github.com` and its download hosts |
| Spotify | Spotify hosts; daily player update only while Spotify is allowed |
| Podcasts, web radio, covers | `itunes.apple.com`, `*.api.radio-browser.info`, and the hosts of the chosen content |
| ARD Sounds | `api.ardaudiothek.de` and its image and audio hosts |
| Audible, TIDAL, Music Assistant, Jellyfin, NAS | The configured service or server |
| Lyrics, disc metadata, weather | `lrclib.net`; `musicbrainz.org`, `coverartarchive.org`; `geocoding-api.open-meteo.com`, `api.open-meteo.com` |
| Online voices | Microsoft Azure or Google, as selected |
| HTTPS certificate (off by default) | `acme-staging-v02.api.letsencrypt.org`, `acme-v02.api.letsencrypt.org`, the API of the chosen DNS provider and the name servers of the domain. The name of the box appears in public certificate logs |
| Telegram, MQTT, remote access | `api.telegram.org`, the configured broker, `app.mupibox.de` |

The operating system adds its own contacts, for example time synchronization
and package updates.

The internet check accepts other evidence: if the box connected to a public
address for a cover, a podcast or ARD Sounds, the next check is postponed.
Only the time of that connection is kept in memory, no host and no address.

## Official installation and updates

Follow the [installation documentation](https://docs.mupibox.de/ng/en/installation/)
for a supported device release. This source snapshot does not contain the
complete official device provisioning, signing or publishing infrastructure.
A locally compiled binary is not an official signed update. Do not copy
credentials, signing keys, personal logs or device configuration into this
repository. See [SECURITY.md](SECURITY.md) for private vulnerability reports.


The included DietPi profiles are first-boot configuration templates, not a
complete image-building system. DHCP is enabled by default; static network
values are documentation examples that must be replaced if static addressing
is enabled. The public initial password and Dropbear settings are retained
for compatibility. See [SECURITY.md](SECURITY.md). Do not use the installation
scripts on a production device for development testing.

### Update recovery state (`internal/updater`)

An update keeps `/opt/mupibox-release/state/pending.json` until a real boot confirms the
candidate or a rollback is verified. The rules the tests pin down:

- The backup is proven before anything is activated. `backup-manifest.json`
  holds the size and SHA-256 of every file, taken while copying, and the
  database copy has to pass an SQLite integrity check. A missing, damaged or
  uncheckable database stops the update; the box keeps its release and data.
  Only a first installation may go on without a database.
- The updater and boot confirmation contain no SQLite. They ask a release's
  backend, `bin/mupibox -check-database <file>`: exit 0 and
  `database integrity: ok`, exit 3 for a damaged database, anything else means
  "not determined". The file is never changed.
- A rollback first compares the backup with its manifest and checks the free
  space. Missing or changed content ends the cycle in `recovery_failed`, and
  the candidate stays active with its own data. A read error or a full card
  proves nothing about the content: nothing is changed, and the next boot tries
  again (three attempts).
- Backups of earlier releases have no manifest. Their database must pass the
  integrity check at rollback time. If no installed release can run it, the
  rollback still happens, but ends as `rolled_back_unverified`.
- The phase moves to `rollback_in_progress` before any service is stopped.
  The backup is never restored while a stop is unconfirmed: a failed stop job
  is accepted only if every unit is `inactive` or `failed`.
- After the restore, the database, its SQLite sidecars and the system config
  are compared with the backup, and `restored_at` is recorded. Later attempts
  never restore again; they health-check the previous release and close the
  cycle as `rolled_back`, `rolled_back_unhealthy` or `rolled_back_unverified`.
  Only the first one counts as a clean rollback in the admin page and the logs.
- The live update always runs the updater of the installed release, while boot
  confirmation comes from the candidate. A change to the live updater therefore
  takes effect one update later than a change to boot confirmation.
- A live rollback closes the cycle only when the previous release passes its
  health check. A listener or optional service that did not come back is
  reported in the status error, not treated as a failed rollback.
- Boot rollbacks are bounded by three attempts. A failed attempt reboots; the
  last one ends in `recovery_failed` and starts the services again.
- `mupibox-boot-confirm.service` allows the 120 s run plus a 30 s reserve, so
  a run that reaches its own deadline still records its result and requests
  the reboot.

Results are written to `/opt/mupibox-release/state/last-boot-confirm.json` and logged as
`boot-confirm: result=...`. All of this is covered by simulated tests only;
power loss, slow SD cards and real systemd stop behavior still need checking
on a recoverable test device.


## Community app browser pairing

In the Admin Community Apps catalog, show a QR code for an installed and
enabled web app. On a second device that can reach the same box address, scan
the two-minute, single-use code and verify the app opens in a browser with no
Admin session. Test app storage, expiry and revocation. The app session lasts
up to two hours. Revoke web access from the catalog to end sessions immediately.

The browser runner reuses the app sandbox and exposes app-local
configuration and storage with the existing grant. An administrator may
additionally opt in to read-only access to the app's approved shared-assets
directories when generating each QR code. The consent is scoped to the paired
session and exact directory declaration; permission revocation or changes
require a fresh pairing. No writes or other app directories are exposed.
The authenticated preview remains unchanged. Access to the general box media,
camera, Home Assistant and touchscreen-only resources requires its respective
existing runner. The browser never receives an Admin or touch session. Pair
over a trusted network, using the box's HTTPS address where configured.

For a device that stays in place, such as a wall tablet, the administrator can
tick "Register this browser permanently" before showing the code. The
time-limited session stays the default. A registration

- covers one app and the folders approved at that moment. If the app declares
  other folders later, reading them needs a new registration;
- survives closing the browser and restarting the box. Closing the app does not
  end it, and while the app is disabled it opens nothing;
- ends when it is revoked in the catalog, when the app is removed, or after
  180 days without use. At most 16 browsers can be registered for all apps
  together;
- is stored in `web-devices.json` in the Community App directory, with the
  SHA-256 of its key only. The file is not part of a backup, because restoring
  one would bring revoked browsers back. The day of the last use is written at
  most once a day.

Anyone who can use a registered browser can open the app. Register only
devices of the household. After replacing the SD card, or restoring a backup on
another box, pair the devices again.

## Recordings in community apps

`audio.recording.play`, `.stop`, `.wait` and `.status` let an app on the touch
display play what a parent recorded on the app's Admin page. Both permissions
`audio` and `shared-assets` are required.

- Only `.ogg` and `.webm` files in the approved folders of the same app are
  played. The host checks the file and plays a private copy, because the folder
  is writable over SMB.
- Recordings and speech output share one slot per app session. A second start
  is answered with 429. Music pauses and continues afterwards, unless somebody
  changed the playback or parental control has locked it meanwhile.
- Every start returns a `request_id`. `wait` blocks for up to 15 seconds and
  reports the end exactly as `completed`, `stopped` or `error`. `stop` with an
  ID ends only that recording.
- A recording ends with the app session, in standby, when parental control
  locks the box, and after three minutes at the latest.

A browser paired with an app plays recordings and speech itself, and the box
stays silent. `tts.speak`, `.stop`, `.wait` and `.status` work there with the
`audio` permission; recordings also need the approved folders in the pairing.

- The browser fetches the spoken text from `POST /plugin-apps/share/{id}/speech`
  with the voice of the box: up to 600 characters and 30 requests a minute per
  browser. Session, permission and parental control are checked before and
  after the voice has worked. The voice works on one text for browsers at a
  time, and a stopped request leaves the queue.
- Recordings and speech share one player; the newer sound replaces the older.
- `tts.prepare` and bundled clips are not available. `afterClip` is not played;
  `after_clip_queued` is `false`.
- Ask `sdk.supports('tts.speak')` and `sdk.tts.status()` before offering speech.

## Development and release separation

The main and develop branches contain the reviewed product source.
Use short-lived feature and fix branches for normal development. Experimental
provider implementations must remain separately reviewed and must not enter
a released runtime without security, licensing and device acceptance.
The official signing credentials and publication infrastructure are never
part of this repository. A successful local build or source commit does
not by itself publish a device release.

## Independent ARM64 device package

The runtime inventory in `release/runtime-inputs.json` defines the complete
device package. No historical release archive or private development
repository is required. All five core programs, both Sendspin executables
and the isolated Qt guest runner are built from source.

Build the C++ receiver and Qt runner in a Debian 12 native ARM64 or AMD64
cross-build environment. For an AMD64 cross build, install the Debian 12
cross compilers, CMake, Make, Patch, Git, pkg-config, ARM64 PipeWire and
DNS-SD development packages (including libavahi-compat-libdnssd-dev), SSL
development headers, ARM64 Qt6 base/declarative development libraries and
native Qt6 host tools. Keep these build dependencies separate from device
runtime installations. The C++ recipe rejects a missing DNS-SD backend,
and both recipes reject an unsupported ARM64/glibc ABI.

Use a clean checkout and new output directories outside it:

```sh
scripts/build-source.sh arm64 ../ng-core-arm64
mkdir ../ng-sendspin
scripts/build-sendspin-player.sh ../ng-sendspin/sendspin-player ../ng-sendspin/sendspin-dependencies.txt
# Run these two recipes in the Debian 12 build environment:
scripts/build-sendspin-cpp-bookworm.sh ../ng-cpp
scripts/build-qt-guest-runner.sh ../ng-qt
# Inspect the actual build outputs against their exact source inputs:
python3 scripts/runtime-build-receipt.py cpp --source-dir . --output-dir ../ng-cpp
python3 scripts/runtime-build-receipt.py qt --source-dir . --output-dir ../ng-qt
python3 scripts/package-device-test.py \
  --core-dir ../ng-core-arm64 --sendspin-dir ../ng-sendspin \
  --cpp-dir ../ng-cpp --qt-dir ../ng-qt --out ../ng-device
python3 scripts/verify-device-package.py \
  ../ng-device/mupibox-ng-$(cat VERSION)-linux-arm64.tar.gz \
  ../ng-device/BUILD-PROVENANCE.json
```

### Unofficial TIDAL service

The app MuPi TIDAL plays TIDAL with the family's own account through the
unofficial Python library `tidalapi`. TIDAL has not approved it; parents use it
at their own risk and confirm that in Admin.

- Nothing runs until an app with the permission `tidal` is enabled and a
  parent agrees in Admin. The system agent then installs the packages from
  `internal/tidalapp/requirements.lock`, each checked against its checksum, and
  starts `mupibox-tidal-app.service` as an unprivileged transient unit. No unit
  file stays on the box.
- The service refuses excerpts and encrypted streams. It does not decrypt
  anything.
- Nothing of `tidalapi` is part of the packages. Test the service with
  `python3 -B scripts/tests/test_tidal_app_service.py`.

If the C++/Qt builds run from a source archive in the isolated environment,
record receipts against that exact archive, then transfer the output
directories and receipts to the clean checkout. The assembler validates
recipe hashes, upstream revisions, notices, ARM64 ELF metadata and output
hashes. These local integrity records are not cryptographic signatures or
a substitute for a trusted build machine.

The package is unsigned. The official signing and publication process
remains separate and private. Use `--stable-build` only for an unsigned
numeric stable version after release acceptance. Never upload local
unapproved artifacts to official update channels.

### GitHub dependency graph

GitHub may retain obsolete module versions from historical Go checksums.
Use the actual selected module graph, never dismiss alerts merely because
a new version appears in go.mod. On a clean checkout of the exact current
remote default branch, after `go mod verify` and vulnerability analysis:

```sh
test "$(git rev-parse HEAD)" = "$(git ls-remote --heads origin main | cut -f1)"
python3 scripts/dependency-snapshot.py > ../go-dependency-snapshot.json
gh api --method POST repos/splitti/MuPiBox-NG/dependency-graph/snapshots \
  --input ../go-dependency-snapshot.json
```

Check the resulting dependency graph and alert state. This manual maintainer
operation deliberately does not grant write credentials to pull request CI.

## Audible progress ownership

Named profiles default to private, locally managed Audible positions. A
protected administrator can opt an inactive profile into the connected
Audible account's existing shared positions. No private checkpoints are
copied, merged or uploaded during the change. Returning to private mode
restores that profile's previous local positions. Changing modes requires
switching away from the profile first so playback has one owner. Favorites,
manual listening-status marks, parental rules and per-profile history resets
remain private; the shared playback position follows the existing Audible
account conflict resolution. Real provider tests must verify switching,
resume, and synchronization without leaking private positions.

## App guests: Lost Notes and the links browser

Two community apps run outside the touch interface as a systemd service of
their own: Lost Notes and the browser of `community.mupi-links`. The interface
embeds their window (`ui/qtquick/game/guest/GuestDisplay.qml`), the system
agent starts them, and the backend holds the session.

**Session.** `POST /api/plugin-apps/touch/links/open` stays open while a page
is shown. The backend asks the agent (`links-guest`), and the agent runs
`systemd-run` until the connection closes. The interface ends a guest with
`POST /api/plugin-apps/touch/guests/close`: `XMLHttpRequest.abort()` keeps the
connection open in Qt, so the guest would run on unseen. Permission, parental
control, standby and approval are checked again every two seconds.

**Removing the display.** The guest has to leave before its compositor is
removed, and the `ShellSurfaceItem` must be declared before the
`WaylandCompositor`. Both are needed; otherwise QtWayland crashes the whole
interface. Neither shows in a test without QtWayland.

**Links browser.** The service has its own user, no network, no devices, and
an empty `/etc`, `/run`, `/var`, `/opt` and `/srv`. Its only way out is the
socket of `internal/linkfilter` in `/run/mupibox-ng/links`: `CONNECT` to port
443 of exactly the approved hosts, never to an address of the home network.
The filter dials the address it has checked. A child may navigate on the host
of the link (with and without `www.`). Further hosts only deliver parts of a
page and are approved per link; those a page asked for in vain are offered to
parents and are kept in memory only. Pages are muted: a route past the volume
limits does not exist.

**Videos in the photo gallery** are off by default. Switching them on starts
`mupibox-gallery-video.service`, which installs `qml6-module-qtmultimedia` and
with it `libqt6multimedia6` (Debian, Qt 6, LGPL-3.0; FFmpeg libraries are used
from Debian). Only `ui/qtquick/VideoClip.qml` imports QtMultimedia, loaded by a
`Loader`, so a box without the package is not affected. Clips are played without
sound and are not transcoded on the box.

Required packages: `qml6-module-qtwebengine` and `qml6-module-qtwayland-compositor`,
Qt 6.8 or newer. Without them the app reports that it is unavailable.

**Memory.** Raspberry Pi OS starts the kernel with `cgroup_disable=memory`.
systemd accepts `MemoryMax=` there without any effect. `internal/memguard`
therefore reads `/proc/meminfo` while a guest is open, more often the less is
left (every 250 to 20 ms), and kills the guest when less than an eighth of the
memory (64 to 200 MB) is available. The agent locks itself in memory for this
(`LimitMEMLOCK=infinity`) and opens everything beforehand. Both matter: with a
fixed interval and an evictable agent, ending a fast memory hog on a Pi 4 with
1 GB took 44 to 129 seconds in four of six runs, with the whole box stalled for
up to two minutes; with them it took two to seven seconds in all 29 runs.
A link only opens with 330 MB available beyond that reserve. Web apps inside the
interface are not covered.

## Community web app timers (initial SDK)

An app declaring the explicitly approved `timers` permission can call
`timer.set` with `{slot: 1, delaySeconds: 60}`, `timer.list` with an empty
object, and `timer.cancel` with `{slot: 1}`. Slots 1 and 2 can be used in
parallel per app and active local profile. Delays range from five seconds
to 30 days. Responses contain `timers` with slot, ISO 8601 dueAt and delivered.
The delivered flag means the native host claimed the one-shot notification;
it does not prove that the app played a sound.
Cancel a due slot once handled. An open app receives the host event
`timer.fired` with its slot; an app opened by a timer must call timer.list
on startup to discover due slots. The app chooses its own sound using its
existing audio grant. No additional background polling is needed.

Timers are persisted in the existing SQLite settings store and survive app exit, core restart and power-off. A due alarm can only launch when the box is running; the existing five-minute grace window prevents stale alarms from launching after long downtime. The claim is persisted before launch to prevent replay after reboot. The active profile, version, permission
and parental policy are verified at delivery. An expired timer can open
its app once during a five-minute grace window, not after a long downtime.
Disable, uninstall, update, profile deletion or timer permission revocation
clears affected timers. Remote previews and paired browser sessions cannot
schedule timers. Standby and hardware power-off are not bypassed. A timed
launch can interrupt the current app/playback, as with RFID app launch.
Physical touchscreen and alarm-audio acceptance is still required.

Touch web sessions may renew an expired token within a bounded 24-hour grace period, only from the same-origin trusted runner. A server rejection before dispatch permits a single retry; revoked or unknown sessions and other errors never replay a write. Native sessions retain their original lifetime.
## Sleep timer actions and timed power-off

The sleep timer always stops playback and locks it until the configured
release. On top of that it can send the box into standby or switch it off. The
action is chosen on the touch display (with the timer PIN, if one is set) or in
an authenticated Admin session (`sleep_action` of
`POST /api/parental-control/action`). Parent apps, MQTT and chat bots start the
timer without an action; it then only stops playback, as before.

There is one sleep timer, run by the parental control monitor, and one Home
Assistant power-off timer. `internal/server/timer_poweroff.go` holds their
common rules:

- The earlier deadline wins and ends the other timer's power-off. The box gets
  one shutdown sound and the system agent one request.
- A new sleep timer replaces the running one together with its action.
- Cancelling on the display, in Admin or from Home Assistant ends every timed
  power-off, also while the shutdown sound plays. A cancel from Home Assistant
  keeps the sleep timer's stop and lock. After the system agent has accepted
  the power-off, a cancel answers 409.
- A power-off that fails is dropped, never repeated.
- The power button, a critical battery and the idle shutdown are not timers and
  wait for none of this.

The display and Home Assistant both show the next timed power-off. A countdown
runs on the boot clock, so setting the wall clock does not shorten or extend
it. A backend restart keeps the action for up to five minutes past the
deadline. After a restart of the box only the stop and the lock remain.

Standby is offered only if something can end it: the power button in standby
mode, or the rotary encoder's push button with the action "standby". Both are
checked in `standbyWakeSources` as they run, not only as they are configured.
RFID cards do not wake the box today and therefore do not count. A new way to
wake the box belongs into that function.

## Portable named-profile archive (schema 1)

The password-protected Admin can export an inactive profile and restore into a new inactive profile, atomically in the existing SQLite schema. The JSON file is limited to 16 MiB and contains private listening and profile data: store it securely. It excludes credentials, PIN hashes, cached artwork, media files, shared provider positions and unscoped records. A previously PIN-protected profile requires a new PIN; account-wide Audible mode defaults to private on restore. Spotify checkpoints for the source's currently connected account are anonymized and may map to the target account only with explicit consent. Local media IDs are derived from relative paths, NAS IDs also include the source ID; matching destination media and restrictions must be configured first. Podcast feed references are hashed and mapped only against the existing target navigation, never fetched from imported URLs. Unsupported or unmapped source references are counted and shown before export; missing target references block restore rather than silently dropping data. URL-based tile restrictions block export pending a safe mapping. Full-box backups, application data and media content are unchanged.
### Experimental dual-HDMI preflight (issue #27)

`python3 scripts/preview-hdmi-mirror.py --primary HDMI-A-1 --secondary HDMI-A-2 --mode 1920x1080` generates a candidate Qt EGLFS KMS JSON configuration on stdout. It reads DRM sysfs only, does not install a configuration or restart the UI, and refuses disconnected, ambiguous, different-card or additional connected outputs. This is not yet a supported installation setting. Both displays need the same advertised mode. Compatible buffer formats and correct Qt screen/touch mapping still require real hardware verification. A separate karaoke/text view and DSI-to-HDMI mirroring are outside this first preflight. See the [Qt EGLFS cloning documentation](https://doc.qt.io/qt-6/embedded-linux.html#cloning-mirroring). Before enabling on a test Pi, verify the default single-display path and recovery with a keyboard/SSH connection, both displays, touch mapping, unplug/replug, standby, updates and removal of the experimental configuration. No automatic activation in the release.

### Mirroring two screens

`scripts/ui-start.sh` writes the Qt KMS configuration for the screen chosen in
the administration. Qt can only clone screens of the same size and has no
scaling for clones (`QEglFSKmsGbmScreen::flip`, Qt 6.8), so the script takes the
first resolution both screens list. Next to an 800x480 DSI panel it gives HDMI
a fixed 800x480 timing instead: 60 Hz at 31.5 kHz, like VGA. `mirrorableOutputs`
in `internal/server/display_output.go` follows the same rules for the hint.

Without a monitor, `echo on > /sys/class/drm/card1-HDMI-A-1/status` makes a Pi
drive the output anyway; `echo detect` undoes it. That shows whether Qt and the
kernel accept the modes, not whether a real monitor shows them.

### Sendspin stall watchdog

`mupibox-sendspin-watchdog.timer` runs only while `mupibox-sendspin.service`
runs: the service starts it (`Wants=`) and takes it down again (`BindsTo=`).
What an administrator can do with it:

| Timer state | Behavior |
| --- | --- |
| enabled (default) or disabled | Runs while Sendspin runs. `systemctl disable` only removes the `timers.target` link, which earlier releases need after a rollback; updates neither restore nor remove it. |
| masked | Never runs, also after updates and rollbacks. Use this to keep the watchdog off. Sendspin itself still works. |

A rollback at boot stops Sendspin and its timer and then reboots. If every
reboot request fails, boot confirmation starts the restored release without a
boot and starts the timer again if it is enabled, as a boot would do.

### Sendspin compatibility gate (issue #36)

Keep the pinned Go and C++ receiver versions until the following matrix has been verified on real receivers with the current and supported older Music Assistant servers. Record the exact server/receiver versions and board model for each run. Required cases: discovery and pairing, availability/state transitions, play/pause/seek/stop, disconnect/reconnect, local/Spotify/MA source handoff, volume, audio clock drift and glitches, CPU/RSS during extended playback, and rollback to the pinned receiver. Automated backend, watchdog, C++ lab and UI polling regression tests cover selected logic only; they do not establish wire protocol or hardware compatibility. Do not infer a passed matrix from these tests.

## Community app store categories and batch updates

The Admin catalog offers category tiles with counts, search by name,
description, author or ID, and combined views for installed apps, recent
publications (30 days) and updates. The default order is category then name.
The optional `storeCategory` metadata in the catalog or app manifest is
independent of the existing touchscreen `category` setting. Accepted values
are `games`, `learning`, `music`, `creative`, `information`, `tools` and
`other`. Older apps retain their existing category or a curated legacy
mapping; no installed child menu settings are migrated.

Update all apps uses the full installed/catalog intersection, regardless of
the active search or filter. It processes one app at a time, verifies the
archive and asks for explicit permission approval per app, then uses the
existing authenticated catalog install path with `update_only: true`.
The manager checks that the app still exists and the version is strictly
newer under its installation lock. A rejected or failed update does not
stop subsequent apps; the result shows updated, skipped and failed counts.
The existing package replacement/rollback and disabled-state behavior are
retained. Do not equate replacement rollback with a post-install health check.

## Maintained headphone jack contact (FR #69)

A second, already available local PipeWire output can be configured under
Hardware → Audio output. The optional jack detector is a maintained GPIO
input under Hardware → Controls, independent of the momentary hardware-button
master switch. Configure only a free BCM header pin (2–27); no pin is assigned
by default. Use an electrically isolated switch contact and 3.3 V-compatible
GPIO wiring, not an audio signal. The detector observes both edges, reads the
initial state and waits for a quiet debounce interval before reading the
logical state again. It calls the same serialized output-policy path as the
manual picker, without periodic GPIO polling, additional services, firmware
changes or dependencies. Manual selection is preserved until the next stable
contact transition (or detector reinitialization). Bluetooth and remote Music
Assistant routes are not taken over. If the detector or secondary output is
unavailable, manual selection remains usable; see Audio output status for the
last detector state/error. Respect the existing parental-control and volume
policy. The software ceiling is not a calibrated sound-pressure limit.

Simulated contact and routing tests do not replace physical acceptance on a
supported Raspberry Pi with a real, verified switched jack. The public user
documentation and screenshots must match the released Admin UI.

## Waveshare 4.3-inch DSI userspace touch driver (classic #187)

On some Waveshare 4.3" DSI panels the FT5x06-compatible controller answers the
kernel `edt_ft5x06` header read with `00 ff ff`, so touch stays dead although
the `waveshare-4.3-dsi-800x480` profile is correct. Admin → Display offers an
opt-in driver for that profile only (`display.waveshare43_touch_driver`, off by
default, changed only through `PUT /api/admin/display/touch-driver`). The
system agent then unbinds the kernel driver from the one controller at 0x38,
reads register 0x02 (touch count) and the first touch record at 0x03 with a
combined I2C transaction and a 2 ms gap, and feeds a single-touch uinput
device named "MuPiBox Waveshare 4.3 Touch". It polls every 20 ms when idle,
10 ms while a finger is down and 60 ms in standby; read errors release a
pressed contact and back off up to 2 s. Turning the option off stops polling
and binds the kernel driver again. The agent remembers the choice in
`/var/lib/mupibox-touch-driver` so the driver starts at boot before the UI;
the backend re-applies the saved setting at every start.

The chip behaviour comes from one reporter's hardware analysis. Tests use a
simulated chip and sysfs only; CPU use and touch behaviour on a real panel
are not measured yet and require confirmation on the affected hardware.

## Retro player

A parent may upload one classic Winamp 2 skin (`.wsz`, at most 8 MB). The box keeps only the bitmaps
`ui/qtquick/RetroPlayer.qml` draws and the colours of `pledit.txt` in `/var/lib/mupibox-ng/retro-skin`
(`MUPIBOX_RETRO_SKIN_DIR`), and ships no skin itself. The view forwards every tap to the functions of the
normal player; without a skin, or after removing it, the normal player is shown. Older versions ignore the folder.

## Round control

`ui/qtquick/RoundControl.qml` replaces the player's seek bar and button rows while the display option
`round_control` is `classic`, `kids` or `neon` (off by default, not with the retro player or Music Assistant, and
only if at least 200 logical pixels are free). It calls the functions of the normal buttons. Winding is the
existing double speed (`holdFast`, box player only); pulling left steps back once. Not taken over from the Classic
media control: 4x, winding back, the winding lock, ejecting a CD, the ring colours and the adjustable hold time.

`internal/server/wifi_watchdog.go` can restart the box when the onboard Wi-Fi chip (`brcmfmac`) has
stopped answering its driver (NG#156). It is off by default (Admin → Network → Advanced). It asks the
chip for its transmit power once a minute, so a box without a known network in reach is left alone. It
acts after five failures in a row, only if the chip has answered since the start, never during
playback, standby, an update or shortly before an alarm, and at most three times a day.

`ui/qtquick/KeyLock.qml` is the key lock (`extras.key_lock`, off by default). It takes all touches until
its padlock is held for three seconds; without a parents' PIN, holding is always enough. The lock is
not stored: a restart of the UI releases it.

## Game sound and a hanging touchscreen UI

- The mixer behind app sound, game sound and piano notes (`internal/server/piano.go`) runs with a 60 ms buffer and writes what is due by the clock, so a late tick leaves no gap. Gain changes must glide; the total is soft limited.
- `StartUIWatchdog` restarts the UI through the system agent after a minute without a request to `/api/ui-state`, not in standby and at most every ten minutes. It cannot see a UI that still asks but ignores touches.
