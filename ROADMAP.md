# StrataOS roadmap

What comes next, by version. The order inside a version is not a schedule; plans change with feedback.
Released versions are listed on the [releases page](https://github.com/Nathplay15/StrataOS/releases).

## 0.13

Done in 0.13.0 (ticked).

### Sign-in and system

- [x] **Single sign-on (SSO) for apps.** Sign in once to StrataOS and open the installed apps (Jellyfin, Nextcloud…) without signing in again.
- [x] **System disk, your way.** At installation and later, the user chooses where StrataOS lives:
  - on its own disk, as today;
  - mirrored (RAID 1) on a second disk, so the NAS keeps running when one fails;
  - on the data disks themselves, for NAS without a separate system disk.

  The system can be moved from one choice to another later, and backed up and restored.
- [x] **System upgrade (Debian).** The NAS finds the next major Debian release in the Debian archive by itself (14, 15, 16…, no StrataOS release needed) and, once it has had its first point release and the daily compatibility checks pass, asks "Do you want to upgrade the system to Debian N?". Now or in the maintenance window: a restore point, the upgrade as a task with its log, and the way back on its own if anything fails. Failed checks are listed with how to fix them; an administrator can still force the upgrade.

### Files, photos and media

- [x] **Files on demand in the desktop app.** Every file of the NAS shows on the computer at once; its content is only downloaded when you open it.
- [x] **Smart photos.** Search by people, things and places, and find the documents by what they contain.
- [x] **Hardware transcoding.** The graphics card (Intel, AMD or NVIDIA) converts videos for the built-in player, Jellyfin and Plex, with a clear fallback when it cannot.

### Network, power and virtual machines

- [x] **Power.** Scheduled power on and off (daylight saving time and overlaps handled), wake-up by the clock of the motherboard, and Wake-on-LAN that stays set.
- [x] **Virtual networks.** Private networks shared by VMs and containers, managed from the interface.
- [x] **macOS virtual machines:**
  - a button to remove the downloaded recovery images when no macOS VM uses them anymore;
  - a warning in the creation form when the processor cannot start macOS (missing invariant TSC, as when StrataOS itself runs in a VM).

### Monitoring and automation

- [x] **Routines can act, not only notify.** Take a snapshot, start a backup, stop or start a VM or a container, run an app's update.
- [x] **Storage trends:** files hard-linked between shared folders counted once.
- [x] **Task logs in every language** of the interface.

### Quality

- [x] **VM tests in continuous integration.** The end-to-end tests that run on a virtual NAS (about 2000 checks) run on GitHub before each release, not only on the developer's computer.
- [x] **Android lint in continuous integration**, so a broken translation file can no longer reach a release.

## 0.14

- **App for iPhone and iPad.** An installable web app (PWA) with the look of the Android app: files, photos, status and notifications. It needs no App Store.
- **End-to-end encrypted cloud backup.** A simple assistant to back up the NAS to Backblaze, any S3 storage or another StrataOS NAS (at a friend's, for example). The data is encrypted before it leaves the NAS.
- **Shared albums.** Albums shared with other accounts or by link, with a real gallery for visitors and their own uploads if allowed.
- **Disk health dashboard.** Each disk's history (SMART values, temperature, errors) and a warning before a disk is likely to fail.
- **Video surveillance.** Motion detection on cameras, with a notification and a picture.
- **Family mode.** Child accounts, parental control of the apps they can open, and simple quotas.
- **Desktop app redesign**, in the style of the new Android app.

## 0.15

Done in 0.15.0 (ticked).

### Files, photos and media

- [x] **Time Machine in the file browser.** The ZFS snapshots of a share are browsable as read-only folders ("this folder yesterday at 4 am"), and a file or the whole folder is restored in two clicks.
- [x] **File versions.** A modified file on a share keeps its last versions, with a restorable history beside the file.
- [x] **Souvenirs.** "A year ago today" and automatic monthly recaps in the photo gallery.
- [x] **Duplicates and near-duplicates.** Duplicate or similar photos (same scene, bursts) are detected and cleaned up in a review screen.
- [x] **Light photo editor.** Rotate, crop and fix the light of a picture in the gallery, without leaving the NAS.
- [x] **Built-in text editor.** Markdown and plain text files are edited right in the file browser, with a preview.
- [x] **Transcriptions and subtitles.** Voice notes and videos passing through a local speech-to-text model become searchable text and subtitle tracks. *(Installed by StrataOS and searchable since 0.16; finished in 0.21.0: four models, subtitles and transcripts written in the background, transcripts in the players.)*
- [x] **Advanced share links.** A password, an expiry date and a download limit can be set on every share link.
- [x] **Migration assistant.** Import data from another NAS (SMB, NFS or rsync) with a guided assistant.
- [x] **Import from a cloud.** Google Photos and Dropbox in the migration assistant (not delivered in 0.15; delivered in 0.16, and 0.21.0 keeps Google Photos albums, favorites and places and signs in to Dropbox without a computer).

### Accounts, phones and calendars

- [x] **CalDAV and CardDAV.** The calendars and address books of the accounts sync natively with iPhone, Android and Thunderbird, without another server to maintain.
- [x] **Phone backup.** The Android app syncs the folders of the phone (photos, messaging media) to a chosen share, skipping what is already there.

### Cinema

- [x] **Cinema app.** The films and series of the NAS get a real media center: the library fetches posters, synopses, actors and ratings by itself, and everything is watched directly in the desktop interface, the PWA and the mobile app, with the playback position following the viewer from one screen to the next.
- [x] **Subtitles fetched.** The subtitles of a film or an episode are found automatically on OpenSubtitles.
- [x] **Subtitles generated.** A missing track is generated from the audio by a local speech-to-text model installed with StrataOS (0.16; in 0.21.0 for every film of the library without subtitles, in the background).
- [x] **HDMI out.** Plugged to a TV, the NAS shows its cinema menu (films and series) full-screen, driven with a keyboard, a gamepad, the arrows of a TV remote or the remote of the web app.
- [x] **HDMI out, the rest.** Photos and every other media of the NAS on the TV menu; Bluetooth remotes and gamepads paired from the NAS (0.16; 0.21.0 adds every shared folder on the TV and pairing from the TV itself).
- [x] **Cinema interface polish.** A dark "10-foot" look with large cards and zoom/blur hover effects; a permanent "continue watching" row resuming exactly where playback stopped; smart auto-collections (a franchise, "recently watched", "added this week"); the trailer plays on poster hover; subtitle size, color and outline are adjustable; a night mode limits brightness and volume late in the evening; family profiles with kid-only shelves and filtered content; the PWA becomes the remote of the HDMI menu; shared "watch together" lists; a screensaver with a slow wall of posters, clock and weather; instant search as you type; gamepad shortcuts (A = ok, B = back, L/R = shelves).

### Notifications and mobile

- [x] **Web push notifications.** The PWA receives notifications on the lock screen (camera events, disk alerts, finished backups, assistant reports) through web push in the existing service worker; no app store involved.
- [x] **Automatic photo upload in the PWA.** New photos of the phone are sent to a chosen shared folder, with a pause and a rule per folder.
- [x] **Shortcuts.** Long-press shortcuts to Files, Photos and the Assistant.
- [x] **App icon badge.** Free space, RAID state and last backup on the app icon badge (web app in 0.16; desktop and Android apps in 0.21.0).

### Video surveillance

- [x] **Event clips.** A clip is recorded around each motion event (a few seconds before and after), with automatic pruning.
- [x] **Detection zones and filtering.** The zones that matter are drawn in the picture and the rest of the frame is ignored; a light local model tells people and vehicles from trees and shadows.
- [x] **Camera timeline and live view.** Every event sits on a per-camera timeline, and the live stream (HLS) is watched from the interface.
- [x] **Clips in push notifications.** A motion notification carries the clip, not only a picture.

### Assistant

- [x] **Scheduled AI reports.** "Every Monday, summarize the NAS health, the new photos and the failed backups": the assistant runs on a schedule and sends its report as a notification or an email.
- [x] **Questions about your documents.** The assistant answers about the indexed documents and cites the files it read, with clickable references.
- [x] **Scheduled actions in plain language.** "Stop the test VM every evening at 11 pm" creates a routine, confirmed in the interface like any modifying action.
- [x] **Sign in with a ChatGPT account** *(experimental: it uses the client of OpenAI's Codex command-line tool)*: the NAS runs the sign-in flow and refreshes the token itself.
- [x] **Sign in with other AI accounts.** Mistral, DeepSeek, Kimi, Claude, where the provider offers a sign-in for third-party apps (the Mistral sign-in of 0.15.0 was removed in 0.15.2: its endpoints could not be confirmed). *Closed in 0.21.0 without a sign-in: none of these providers documents one that an app installed on your own NAS can use to call its models with your account (Claude's sign-in gives an identity only, and its billing link needs a central server). API keys were made easier instead: steps and key page per provider, pasted keys cleaned, and a plain message when a key is refused.*

### Sign-in and security

- [x] **Passkeys and two-factor sign-in.** Passkeys (WebAuthn) on the sign-in, one-time codes as a fallback, recovery codes, and every app of the SSO benefits from it.
- [x] **WireGuard server and dynamic DNS.** Reach the NAS from outside without exposing a port: a built-in WireGuard server with a QR code to scan, and integrated dynamic DNS for the certificate.
- [x] **Security journal.** Successful and failed sign-ins per user, an alert on a sign-in from a new device, one page to review everything.

### Apps

- [x] **App updates with rollback.** Installed Docker apps update themselves in the maintenance window, and go back to the previous image when the app does not come back up.
- [x] **App health.** A container that crashes repeatedly raises a StrataOS alert, with its recent logs at hand.

### Supervision and energy

- [x] **Monthly report.** A generated letter: disk usage over the month, new photos and albums, failed backups, apps updated.
- [x] **User quotas in the interface.** Each person sees the space left to them on their page, and an alert comes before the quota is reached.
- [x] **Watched NAS fleet.** The fleet dashboard also shows the NAS devices that are not part of a cluster (simple checks, no management).
- [x] **Night energy plan.** Disks spin down on a schedule and the consumption is followed when the hardware reports it.

## 0.15.1

Done in 0.15.1 (ticked).

### Network

- [x] **WiFi.** Network → WiFi tab: scan the networks in range, connect (WPA password asked only for secured networks), forget; the change goes through the trial apply with automatic rollback, and the wpa_supplicant configurations are part of the rollback set.

### Assistant

- [x] **Thinking toggle.** Off by default for local Ollama models (a thinking model like qwen3 reasons for minutes on a small CPU and looks stuck); the assistant page shows the elapsed time and a Stop button while waiting.

### Fixes

- [x] Media page crash right after installing the DLNA app: empty configuration arrays (DLNA folders, music shares, WireGuard links, firewall guests/groups/ipsets) were missing from the API answers; they are now always sent as empty arrays.
- [x] Android 0.12.3 (its own release): the "My apps" launcher opened 127.0.0.1 on the phone (the NAS now sends app addresses with its own host); the NAS-vs-app version banner is removed, the two versions are independent. Desktop app: the Rust glib VariantStrIter advisory is fixed with a vendored patched copy (Tauri 2 pins gtk-rs 0.18).

## 0.15.2

Done in 0.15.2 (ticked): a security and reliability release after a full review of 0.12.2–0.15.1.

- [x] **Security.** Every daemon read and write in a user folder goes through the share's confined root (file versions, subtitles, transcription, photo editor), the HDMI kiosk runs unprivileged and only reaches the cinema, and the cinema only shows each account the videos it may read.
- [x] **Fixed features.** WiFi (the right configuration file, real rollback), CalDAV/CardDAV rebuilt for real clients, the cinema library, shared album downloads, subtitles by file hash, camera offline detection.
- [x] **Local AI that answers fast.** Thinking really off for Ollama, and a light mode for small local models.

## 0.16 — finish what was promised, and reliability

Done in 0.16.0 (ticked); the items not finished moved to 0.17.

### Quality first

- [x] **API contract tests.** Every GET answer checked against the types the web interface expects, so a missing field or an absent empty list can no longer crash a page (the 0.15.1 media page crash was one of a whole class).
- [x] **Full end-to-end suite reliable in CI.** The nightly run on GitHub passes as it does locally, so big releases are not tested blind.
- [x] **Rust dependencies watched.** `cargo audit` in the vulnerability check and Dependabot for the desktop app.

### Delivered for real (announced in 0.15, not finished)

- [x] **Speech-to-text installed by StrataOS.** whisper.cpp and its model as an optional component, downloaded and checked from the interface; transcripts searchable; subtitle tracks generated.
- [x] **Import from a cloud.** Google Photos through a Google Takeout archive (Google's API no longer gives access to a whole library), and Dropbox, in the migration assistant.
- [x] **AI providers in one click.** Presets for Mistral, DeepSeek, Kimi, Claude and others: choose the provider, paste its API key, the address and the model list are filled in. (These providers offer API keys, not a sign-in for other apps.)
- [x] **App icon badge** for the installed web app: free space, RAID state, last backup.

### TV and HDMI

- [x] **TV remote through HDMI-CEC.** The TV's own remote drives the NAS menu, and the NAS can switch the TV on and to its input.
- [x] **Accessories.** Bluetooth remotes, gamepads and keyboards paired from the interface.
- [x] **Every media on the TV.** Photos, albums and music in the TV menu, not only films and series.
- [x] **Screen saver extras.** Weather (configurable source), the clock, and a QR code to open the phone remote.

### Assistant

- [x] **Local models managed in the interface.** Download, update and remove Ollama models.

### Updates

- [x] **Beta channel in the interface.** Choose stable or beta (the APT "testing" suite already exists) from Updates, with the restore point and rollback of every update.

## 0.16.1

Done in 0.16.1 (ticked), with the desktop app StrataOS Sync 0.14.0.

- [x] **Pair a computer with a code.** The NAS shows a 6-digit code; no password typed on the computer.
- [x] **Private backups by default.** The desktop app backs a computer up to a private folder that only its owner can read.
- [x] **12-hour clock** on the TV menu and screen saver.
- [x] **Desktop app 0.14.0.** Problems shown on the tray icon, one-click backup of the computer with restore, photo import from a phone or camera, cinema and music, the assistant, a new look.

## 0.16.2

Done in 0.16.2 (ticked).

- [x] **Space on the system disk.** After each update, old kernels, downloaded packages and old logs are cleaned up safely (the running kernel and a fallback are always kept); a "System space" card shows what takes room and frees it after showing the list; automatic cleanup when the system disk or /boot is nearly full. Made for Raspberry Pi SD cards and small USB sticks.

## 0.17 — the TV box

Done in 0.17.0 (ticked); the items left unticked come in a later 0.17.x.

### Apps on the TV

- [x] **An "Apps" row on the TV home screen**, driven by the TV remote: Netflix, Prime Video, Disney+, Crunchyroll, YouTube (TV interface), Twitch, Arte, France.tv full screen, each keeping its sign-in; the Home key always comes back to the TV menu.
- [x] **Jellyfin, Plex and Emby** on the TV, connected by themselves when the NAS runs them; Kodi as an option.
- [x] **TV app store.** Choose, order and hide the apps of the home row, per account.
- [x] **About 140 apps**, by section (films and series, TV channels and replay of the 8 languages' countries, video, music, sport, cloud games, media servers, Kodi, RetroArch), the NAS's country first, a search usable with the remote, honest notes (may refuse Linux, only in its country, needs a gamepad).
- [x] **A list of apps that updates itself**, published signed with the APT repository and checked every day: new services without a StrataOS release, never an unsigned or older list.
- [x] **Apps kept up to date**: Widevine checked weekly, F-Droid's automatic updates, newer APKs of a NAS folder installed again; Kodi, RetroArch and Waydroid with the system updates.
- [x] **Protected video (Widevine)**, downloaded from Google only when the user turns it on. Browser limit: Netflix and Prime Video play at 720p at most.
- [x] **Android apps (experimental).** Waydroid on capable hardware (3 GB of RAM or more), with F-Droid or an APK from a NAS folder; Android only runs while used. Netflix and similar services usually refuse to run there: use their web apps.

### Network

- [x] **WiFi access point.** The NAS as a hotspot (hostapd) for connected objects, on an isolated guest network (nftables: no access to the LAN or the NAS, DNS/DHCP only) with an optional captive portal redirecting to the web interface (0.18, PR #113).
- [x] **WiFi, more.** Several saved networks per radio with priorities, and WPA3 (SAE) / WPA2+WPA3 transition (0.18, PR #113).

### Assistant

- [x] **Limits per account.** Tokens per user and per month (0.18, PR #114): default quota plus per-account overrides, enforced with a 429 on every chat turn, usage shown in the Memory panel.
- [x] **Memory.** What the assistant learns about each account, visible, editable and erasable by its owner (0.18, PR #114), injected in the system prompt and savable by the model through `memory_remember` after confirmation.

### Video surveillance

- [x] **Real local detection.** People and vehicles detected on the NAS with a local model installed from the interface, then alerts such as "someone at the door". Faces only after that, 100 % local. *(People and vehicles in 0.20; alert rules and opt-in face recognition in 0.21.0.)*

## 0.17.1

Done in 0.17.1 (ticked), with the desktop app StrataOS Sync 0.14.1.

- [x] **Alternative app stores that work.** CasaOS, ZimaOS and Portainer stores added by the address they give (a GitHub page, a `.zip`, a `store.json`, a `templates.json`), suggested stores checked with this version, the public key clearly optional, the previewed version kept as it is, fewer apps rejected and the rejected ones grouped by reason in plain words.
- [x] **Seeking in any film.** A time bar for the whole film in the web player and on the TV, even when the NAS converts it while it plays; subtitles follow, keyboard and remote keys too.
- [x] **Alerts told once.** Not again after a restart or an update; again when worse, or as a reminder at the interval chosen; "I know, stop reminding me" per alert, shown as "Known".
- [x] **Desktop app 0.14.1.** The Cinema page no longer crashes on the positions the NAS sends.

## 0.17.2

Done in 0.17.2 (ticked).

- [x] **Protected video (Widevine) again on the TV.** The updater request now sends the kiosk browser's own version; the answer is read tolerantly; "no update for this browser version" has its own translated sentence.
- [x] **TV components update themselves.** Daily APT check of Kodi, RetroArch and Android, shown in the TV settings, one-click update, optional automatic install.
- [x] **Maintenance without a release.** Dependabot PRs merged automatically when every check is green; gtk-rs 0.18 / Tauri 2 crates ignored until the Tauri 3 migration; the visual CI job fixed.

## 0.18 — features the other NAS OSes have, and the rest of the promises

Done in 0.18.0 (ticked); the items left unticked come in a later 0.18.x.

0.18.1 (PR #122–#126): Widevine on the TV kiosk (the real browser version is sent to Google's update service), live GPU usage per card and per app, fleet routines/backups, DSM/TrueNAS import wizards, PWA install banner and shortcuts.

0.18.7: the full end-to-end suite is the release gate again (0 failures required), downloads run under their own account and are delivered into the shared folder when complete, the speech-to-text model is readable by the sandbox, DSM/TrueNAS imports map the old paths into a chosen volume, plain HTTP through a tunnel on the NAS works, the WiFi hotspot starts (hostapd keys), and the APT repository keeps the newest 4 releases and 4 pre-releases (GitHub Pages limit).

From the comparison with Umbrel, TrueNAS, TerraMaster TOS, Synology DSM and ZimaOS, plus what 0.16/0.17 promised and did not finish:

### What the other NAS OSes have and StrataOS does not (yet)

- [x] **Cloud folders mounted as local folders** (rclone): S3, WebDAV, any remote — `/srv/strata/<name>`, shareable (0.18, PR #102).
- [x] **Backup agent for client computers** (Windows/macOS/Linux push to the NAS, scheduled, file-level restore), like Synology Active Backup for Business / TOS Centralized Backup (0.21.0: backup plans set on the NAS, whole-computer restore, at a date or onto a new computer; no Volume Shadow Copy and no disk image yet).
- [x] **Integrated download manager** (HTTP/FTP/BitTorrent/magnet/.torrent, optional yt-dlp for video pages; queue with pause/resume/remove, global + night speed limits, watched RSS/Atom feeds with a title filter, scheduled pause/resume/limit actions), like Download Station. aria2 runs on the NAS as a component, its RPC API on the loopback interface only with a 0600 secret (0.18, PR #121); since 0.18.7 under its own account, in a staging folder, files delivered into the chosen shared folder once complete.
- [x] **SaaS backup** (Microsoft 365, Google Workspace), like Active Backup for M365 (0.21.0: mail, contacts, calendars and OneDrive / Google Drive; not Teams, SharePoint, OneNote, Google Photos or shared drives).
- [x] **Bare-metal restore of the NAS itself** (system image to a vault, restored from a USB stick) (0.20 rescue stick; 0.21.0: the stick carries the encrypted system backup, and a system backup comes back from an off-site copy).
- [x] **File locking and advanced collaboration** on shares (Synology Drive file locking, shared labels) (0.21.0; Samba itself does not enforce the locks).
- [x] **Cloud tiering**: a dataset folder automatically offloaded to S3 (DSM 7.3 data tiering) (0.21.0, with its own service strata-tierd).
- [x] **Mail server** as a first-class component (not only an app-store container) (0.21.0: Postfix, Dovecot and rspamd from Debian; extras planned for 0.22).
- [x] **Windows ACL editor** in the file manager (getfacl/setfacl, per user/group, validated) (0.18, PR #103).
- [x] **Spotlight search from macOS** (SMB spotlight), and universal search of file contents everywhere (0.21.0: Spotlight from StrataOS's own index, the apps in the global search, inside files in the desktop app).
- [x] **GPU usage per card and per app** (utilization + VRAM of every render node, and the apps using the NVIDIA card with their video memory, live on the Hardware page), like Umbrel's Live Usage (0.18.1, PR #123). Attaching `/dev/dri` to *any* app (not only Jellyfin/Plex) remains for later.

### Still promised

- [x] **WiFi access point** (hostapd) on an isolated guest network, optional captive portal (PR #113).
- [x] **WiFi, more.** Several saved networks with priorities, and WPA3 (PR #113).
- [x] **Assistant limits per account** (tokens per account and per month, enforced on every chat turn with a 429 when reached; usage shown in the Memory panel of the assistant page; per-account overrides in Settings) and **memory** (visible, editable and erasable by its owner, injected in the system prompt, saved by the model through the `memory_remember` tool after the user's confirmation, also exposed to AI clients over MCP).
- [x] **Real local detection** in video surveillance (people and vehicles, model installed from the interface), then faces, 100 % local (0.20 and 0.21.0).
- [ ] **Desktop app on Tauri 3** once stable: newer GTK bindings, and the patched vendored glib removed. *(Checked for 0.21: Tauri 3 is still alpha, 3.0.0-alpha.7; the app stays on Tauri 2.)*
- [ ] **The web app at the level of the Android app** on iPhone and iPad (no native iOS app: it needs a paid Apple developer account). Install banner, iOS home-screen hint and app shortcuts done in 0.18.1 (PR #126); the rest of the parity later.
- [x] **Fleet orchestration**: routines and backups started on several NAS at once (new "actions" permission on each NAS), one aggregated report for the whole fleet (0.18.1, PR #124).
- [x] **Migration from Synology DSM and TrueNAS**: guided wizards importing the users and shared folders (with their rights) from a CSV export, with preview, dry run and a job per import (0.18.1, PR #125).

### Parked, with the reason

- **Backup agent for client computers** and **SaaS backup** (Microsoft 365, Google Workspace): need a signed agent and per-tenant OAuth consents; the NAS's own backups (restic/rsync/ZFS/vault) already cover the server side.
- **Bare-metal restore of the NAS itself**: restore points (snapshots) and config export already exist; a full image restored from a USB stick needs an offline flasher — later.
- **Spotlight search from macOS** (SMB): needs the Spotlight-over-SMB protocol in Samba — later.
- **Cloud tiering** (cold data automatically offloaded to S3): rclone mounts already give S3 as a folder; automatic offload policies are a separate engine — later.
- **Mail server as a first-class component**: stays an app-store container (Mailcow & co).
- **File locking / collaboration labels** (Synology Drive style): SMB locking is on; Drive-style shared locking needs its own client — later.
- **Real local detection in surveillance**: the `strata-detect` hook is ready; the detection model install comes with 0.19.

## 0.19 — simpler for beginners

### Simpler (0.19.2; 0.19.0 and 0.19.1 were tagged but not published)

- [x] **One answer to “is everything OK?”** on the Overview, the desktop widget and the bell, with a **See** button per line.
- [x] **Overview in four cards** (Space, Protection, Updates, Access); a home page for users without administrator rights.
- [x] **Setup never uses a USB disk**; storage creation runs on the NAS and resumes.
- [x] **Plain words in simple mode**, notifications in the reader's language, real plurals, honest 3-2-1.
- [x] **Names from Synology, QNAP, UGREEN and TerraMaster** in the search and in Help.
- [x] **Desktop or Simple style** chosen at setup, kept per account; outside access assistant from the Access card.

### Quality first

- [x] **A faster release gate.** The full end-to-end suite runs in 4 shards in parallel on CI (one runner and one test VM each, split by measured duration, sections that need each other kept together), summed by one job that the release waits for.
- [ ] **Checks on real hardware** before the release: HDMI-CEC remote, Widevine, Kodi/RetroArch, Android apps, WiFi hotspot, iSCSI with CHAP from Windows/macOS/Linux, Raspberry Pi `/boot` cleanup, GPU transcoding, push notifications, Cloudflare Tunnel, downloads with real peers, speech to text after an upgrade, DSM/TrueNAS import — the list to fill is [docs/HARDWARE-CHECKS.md](docs/HARDWARE-CHECKS.md).

## 0.20 — health, protection, TV, Docker and StrataOS apps

Done in 0.20.1 (ticked; 0.20.0 was tagged but not published); what was left out is under Later.

- [x] **Disk health assistant**: what a SMART warning means, what to do, replacement guided step by step.
- [x] **Protection**: 3-2-1 assistant, backup of the family computers, rescue USB key.
- [x] **TV**: profiles per person, kids profiles with screen time, people and vehicles detection for the cameras. Automatic detection of the screen and remote: later.
- [x] **Energy and staged updates (canary)**: consumption, sleep schedules; a release installs 7 days after it comes out (security fixes at once), an early group gets it first.
- [x] **UX batch C** and the App Center: a badge for the kind of app (container, package, StrataOS app), a “StrataOS apps” row, proprietary apps marked.
- [x] **Docker and Compose in depth**: stacks, editing the compose file, logs, updates, networks and volumes, all in advanced mode.
- [x] **Jellyfin and Plex integrated**: libraries, accounts, hardware transcoding and backups set up at install; native install option from their official signed Debian repositories.
- [x] **StrataOS apps** (made in-house, on by default, each can be turned off by an administrator): Agenda and contacts, Notes, Lists, Password vault, Family albums, My papers, Warranties, Recipes, Journal, Budget, TV dashboard, Flathub store on the TV, Emergency vault, Family health record, Home and car upkeep, Family chat, Meal planning, Loans, Family tree, Homework and school, Network parental control, Family music, Shared expenses, Parcel tracking, Plants and garden, Pets, Home library, Babysitter and guests, News reader, Subscriptions.

## 0.21 — mail, cloud tiering, file locking, and the rest of the promises

Done in 0.21.1 (ticked; 0.21.0 was tagged but not published); the older items it delivers are ticked where they were promised.

- [x] **Mail server**: addresses on your domain, DNS records listed and checked, relay for home connections that block port 25, spam filter, DKIM, shared addresses, quotas, Roundcube.
- [x] **Files**: file locking everywhere the NAS writes, who has a file open over SMB, shared labels; Spotlight from a Mac and the apps in the global search.
- [x] **Cloud tiering** to S3-compatible storage, encrypted on the NAS, with placeholders recalled on open.
- [x] **Backups**: Microsoft 365 and Google accounts; backup plans for the computers with whole-computer restore; the rescue stick carrying the system backup and bare-metal restore from an off-site copy; Jellyfin and Plex restored from the interface; Syncthing as a native package.
- [x] **Speech, cameras and imports**: four speech models, subtitles and transcripts in the background; camera alert rules and opt-in local face recognition; Google Photos albums and places kept, Dropbox without a computer.
- [x] **TV**: the TV and its remotes found by themselves, one key map for every remote, Folders on the TV, pairing from the TV.
- [x] **StrataOS apps**: voice messages, search and Android notifications in Chat; a many-generation Family tree chart with printing; music that keeps playing across pages; the app icon badge on Android and the desktop app.
- [x] **Ceph across sites** (advanced): stretch mode, three sites with erasure coding, mirroring between clusters.
- [x] **Desktop app 0.17.0** and **Android app 0.15.2**.

Not verified for 0.21.0, to do before relying on it:

- [ ] **Ceph with several NAS.** The three-VM test (`SITES=1 vm/ceph-test.sh`) could not run (the test network between the VMs did not work on the test machine), and no real multi-site setup was tried: only the single-NAS checks passed.
- [x] **Booting a rescue stick that carries the system backup.** *(Run end to end in a VM for 0.22.0: stick booted on a blank machine, backup restored, old admin signs in; not yet on a real machine.)*
- [ ] **Real outside services**: Microsoft 365 and Google accounts, Amazon S3, Backblaze B2 and Wasabi for cloud tiering, Dropbox and a real Google Takeout, a Mac's Finder, real mail delivery — built from their documentation and tested against local fakes. See [docs/HARDWARE-CHECKS.md](docs/HARDWARE-CHECKS.md).

## 0.22 — mail, the rest; installer in your language; file locking, more

Done in 0.22.0 (ticked).

- [x] **Mail, the rest**: spam learned from what is moved to Junk, out-of-office replies, the Let's Encrypt certificate for mail, the firewall ports opened from the mail page, moving the mail to another volume. *(Checked on Debian's Dovecot 2.4.1. Not done: ManageSieve, which would let a mail app overwrite the out-of-office script.)*
- [x] **Installer in the 8 languages** of the interface, with the keyboard of the language (AZERTY for French). *(The arm64 installer stays in English.)*
- [x] **File locking, more**: lock and unlock from the desktop app (also from the file manager's menu), labels in the global search, WebDAV locks kept across restarts.
- [x] **Installs that wait for apt**: a component installed while Debian's daily update runs waits for it instead of failing.
- [x] **Second download mirror prepared** (Cloudsmith): turned on once the mirror's signing key is published; until then nothing changes.
- [x] **Desktop app 0.18.0**.

Not verified for 0.22.0, to do before relying on it:

- [ ] **The installer in French on UEFI and on arm64**, and the first web setup in French from a browser set to another language (checked in a BIOS VM and by unit tests only).
- [ ] **The rescue stick as a real USB disk**, with the passphrase typed by hand (the VM test attaches it as a CD drive and passes the passphrase on the boot line; it restores end to end).
- [ ] **The macOS Finder menu "Lock or unlock on the NAS"** (built by CI only, not tried on a Mac).

## 0.23 — a new look

Done in 0.23.0 (ticked).

- [x] **A new interface layout**, closer to what people who come from other NAS systems already know (desktop, top bar, control panel grid, phone home), with StrataOS's own names, icons and look. Light by default for new browsers; the classic interface and the other styles stay.
- [x] **A new RAID is not a warning**: its first sync shows as progress.
- [x] **Android app 0.16.0** (password asked to wipe the disks of a volume).

Not verified for 0.23.0:

- [ ] **The new layout on a real NAS with real users**: checked in a VM with a real browser (setup at desktop and phone sizes, icon groups, Files, Control Panel, sign-in with two-factor), not on other browsers than Chromium.
- [ ] **The Android app 0.16.0 and the desktop app against 0.23** (unit tests and builds only).

## 0.24 — accounts, rights inside folders, favourites, disks

Done in 0.24.5 (ticked; 0.24.0 to 0.24.4 were tagged but not published).

- [x] **Password rules and expiry**, a forced change at the next sign-in, and **invitation links** with optional approval.
- [x] **Rights applied inside shared folders** (Merge / Overwrite / This folder only), the same in Files, WebDAV, SMB and SFTP, and a permission viewer from the NAS's own rights.
- [x] **Favourites** in Photos and Videos, per account, kept on the NAS.
- [x] **Disk test plans** with results per disk, and **Eject** for USB disks.
- [x] **Docker's data moved to another volume**, checked copy and automatic roll-back.

Not verified for 0.24.0:

- [ ] Moving Docker to a ZFS volume; a real SMART failure; real USB hardware for eject (VM USB disks only).
- [x] An account whose password change is due can still pair the phone or desktop app with the old password (fixed in 0.25.2).
- [x] SAS/SCSI disks report no self-test result (fixed in 0.25.2).

## 0.25 — pairing gate, Docker back to the system disk, SAS self-tests, backup update source

Done in 0.25.2 (with StrataOS Android 0.17.0; 0.25.0 and 0.25.1 were tagged but not published: release-test checks failed by chance on the CI runners, made more reliable in 0.25.1 and 0.25.2).

- [x] **Pairing waits for a due password change** (the phone and desktop apps refuse the old password and pairing codes until the web sign-in changes it).
- [x] **Docker's data back to the system disk**, with the same checked copy and roll-back as the move to a volume.
- [x] **SAS/SCSI self-test results** and no more false "asleep" for those disks.
- [x] **Backup update source on Cloudsmith** (strata/strataos), signed with its own key, pinned below the main repository.
- [x] **Android favourites** (Photos, Cinema, Favorites tab).
- [x] Fixed: desktop sync no longer brings back files moved to the cloud by cloud tiering.
- [x] App installs and updates try a failed image download again (registry busy, rate-limited or out of reach for a moment), four tries over about two minutes.

Not verified for 0.25.2:

- [ ] The "main server unreachable, backup used" path against the real Cloudsmith repository; real SAS hardware; Android Cinema favourites on a device.

## 0.26 — a real App Center, Files, widgets in place, help with real addresses

Done in 0.26.0.

- [x] **App Center as a store**: install, disable, enable and uninstall for every app, StrataOS's own included (data kept or deleted after a password check); core apps "Built in"; a new NAS starts with a starter set and a "Recommended to start" banner; packages removed or purged as Task Center tasks.
- [x] **Files**: right-click menu with quick buttons and shortcuts, keyboard shortcuts, a name-conflict dialog (keep both, skip, replace) with a default, pages of 200 items, sorting, favourite star, empty-folder state.
- [x] **Desktop**: widgets edited in place, open windows in the top bar, grouped notifications, Task Center tabs, search chips with help results.
- [x] **Control Panel**: "What it does / How to use it" blocks with the NAS's real addresses, one tab per file protocol, hardware rows, update check on open, account security rows, Apply/Cancel at the bottom.
- [x] **Docker and Storage overviews**: container cards with a power switch, new project with a data folder, storage state in one word, bay drawing, disk rows and Locate.
- [x] Fixed: text recognition installs reported as failed; VPN server device list shown twice.
- [x] Development: tests can no longer stop the build machine's services (commands that change the system refuse to run unless StrataOS runs as real root).

Not verified for 0.26.0:

- [ ] Locate on a real enclosure (LED or activity light); the screens on a phone-sized browser.
- [x] Search shortcuts "names from other NAS" can still list the page of an uninstalled app. *(Fixed in 0.26.1, also in Help's "Coming from…" table.)*
- [x] Computer app with the updated D-Bus library (zbus 5.19.2) waits for the next desktop app release. *(Desktop app 0.18.1.)*

Done in 0.26.2:

- [x] Security: a reverse proxy on the NAS published in plain HTTP no longer lets visitors sign in over plain HTTP when plain HTTP access is set to "Local network only" or "HTTPS only".
- [x] Dependencies: web interface, computer app interface, Android build and workflows updated.

## 0.27 — stabilisation, the last step before 1.0

- [x] **Updates**: versioned settings with ordered migrations, updates tested from 0.20.1, 0.24.5, 0.25.2 and 0.26, `docs/UPGRADING.md`.
- [x] **Security review** of the whole system, seven fixes (share links, folder downloads, media, sign-in forms, School calendar, desktop app).
- [x] **Experimental features** behind one setting, off by default.
- [x] **MCP**: the whole state of the NAS, per-domain read tools, redaction.
- [x] **Reliable releases**: causes of the failures seen on release runs fixed, NAS logs printed after a failed section.
- [x] **Everyday ergonomics**: firewall by service, notification kinds, log alerts, backup steps, SSD cache assistant, ports in use.
- [ ] Locate on a real enclosure: not verified on real hardware.

Done in 0.27.1:

- [x] Every built-in app used for real in a browser, links opened from a phone without an account; kept as a permanent test.
- [x] Notes, Guests, Pets, Invitations and iSCSI: freezes and broken pages fixed.
- [x] The NAS Wi-Fi hotspot works in guest mode, next to Docker and after a restart, tested with a simulated phone.
- [ ] The hotspot on real Wi-Fi chips (Raspberry Pi): not verified on real hardware.

## Later

- [x] **Ceph across sites.** Erasure coding and replication between buildings (0.21.0; not yet tried with several NAS, see 0.21).
- [x] **Left out of 0.20** (all in 0.21.0). Automatic detection of the TV screen and remote; a rescue stick that carries the system backup itself; Syncthing as a native package (no signing-key fingerprint published to check); restoring a media-server backup from the interface; voice messages, message search and Android notifications in Chat; a many-generation chart of the Family tree; a music player that keeps playing across pages.
- [ ] **Left out of 0.21.** Volume Shadow Copy for Windows computer backups (needs a privileged helper) and disk-image restore of a computer; locks enforced inside Samba; Teams, SharePoint, OneNote, Google Photos and shared drives in the Microsoft 365 and Google backups; Ceph object storage (RGW) across sites; learning an unknown infrared remote; a StrataOS Dropbox app so nobody has to register their own.
