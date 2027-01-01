# Checks on real hardware

The end-to-end suite (`vm/e2e-test.sh`) runs in a virtual machine: no TV, no
radio, no graphics card, no real peers on the Internet. The features below
are only proven on real devices. Run this list once per minor release (and
after a change to one of these features) on your own NAS, TV box, Raspberry
Pi and phone, then keep the filled copy with the release notes or in the
pull request.

How to fill it: for each check, do the steps, compare with "Expected", then
tick **OK**, or tick **Problem** and write what you saw (a screenshot, the
message, and the time it happened). A check that cannot be
done (no such hardware) gets "not tested" and the reason.

| | |
|---|---|
| StrataOS version | |
| Date | |
| Devices (model, CPU, RAM) | NAS: · TV box: · Raspberry Pi: · Phone: |
| Tested by | |

## TV (HDMI)

### 1. TV remote over HDMI-CEC

Device: a NAS or TV box plugged into a TV with HDMI-CEC (Anynet+, Bravia
Sync, SimpLink, EasyLink…). A PC needs a Pulse-Eight USB-CEC adapter; a
Raspberry Pi has CEC built in.

1. On the TV, turn HDMI-CEC on (its name depends on the brand, usually in
   the TV's settings under "External devices" or "HDMI").
2. In StrataOS: Settings → General → **HDMI output (TV)**, install the
   *TV remote and accessories* component, choose the account the TV shows.
3. Switch the TV to the NAS's HDMI input. With the TV's own remote, move
   through the menu (arrows), open a film (OK), pause it (play/pause), go
   back (Back), hold **Back** for two seconds to return to the home screen.
4. Turn on **Switch the TV on** in the card, put the TV in standby, then
   use **Play on the TV** from a film in the web interface.

Expected: every key above acts within a second; the card says a CEC device
is present; the TV wakes up and shows the film in step 4.

Result: [ ] OK  [ ] Problem: ______________________

### 2. Protected video (Widevine)

Device: the TV box or NAS of check 1 (amd64), and a Raspberry Pi 4/5 with a
screen if you have one.

1. Settings → General → **Apps on the TV** → **Turn on protected video**,
   wait for "Protected video is on".
2. Add **Netflix** (or Prime Video, Disney+) to the TV row, open it on the
   TV, sign in with your own account, play any film for one minute.

Expected: the film plays with sound (720p at most is normal on Linux, as
the guide says); no "error M7701" / "missing component" message.

Result: [ ] OK  [ ] Problem: ______________________

### 3. Kodi and RetroArch

1. Settings → General → **Apps on the TV**: install **Kodi**, then
   **RetroArch**, and add both to the TV row.
2. On the TV, open Kodi, play a video of a shared folder, then quit Kodi
   (its power menu → Exit).
3. Open RetroArch with a gamepad (USB or Bluetooth), load a free homebrew
   game (for example from the RetroArch online updater), play a few
   seconds, quit.

Expected: both open full screen, the remote or gamepad works inside them,
and quitting comes back to the StrataOS TV menu (not to a black screen or
a desktop).

Result: [ ] OK  [ ] Problem: ______________________

### 4. Android apps (Waydroid, experimental)

Device: a 64-bit NAS or TV box with 3 GB of memory or more.

1. Settings → **Experimental features**: turn them on (off by default since 0.27).
2. Settings → General → **Apps on the TV** → **Android apps**: read the
   list of prerequisites, then install (this downloads Android, several
   hundred MB).
3. Add **F-Droid** to the TV row, open it on the TV, install a small app
   (for example "NewPipe"), open that app.
4. Copy an `.apk` file into a shared folder, then **Install an APK file of
   the NAS** and open it.

Expected: Android starts in under a minute, F-Droid lists apps, both apps
open and the remote works; leaving the app stops Android (Settings shows
it stopped). On a device that does not qualify, the card explains why
(not an error).

Result: [ ] OK  [ ] Problem: ______________________

## Network

### 5. WiFi hotspot (access point)

Device: a NAS with a WiFi card that can act as an access point (most
Intel/Atheros/MediaTek cards; many Realtek USB sticks cannot). Fixed in
0.18.7 (hostapd keys) but never tested on a real radio.

1. Control Panel → Network → **WiFi access point**: name `Strata-Test`,
   a password of 12 characters or more, WPA2, apply, then **confirm** within
   2 minutes.
2. On the phone, join `Strata-Test` with the password. Open a web page.
3. From the phone, try to open the NAS address (http://<NAS address>:7070)
   and the address of another computer of your home network.
4. **Turn the access point off**.

Expected: the network shows up on the phone, the password is accepted, the
Internet works; the NAS and the home network do **not** answer from the
phone (isolated guest network); after step 4 the network disappears.
Repeat with WPA3 if the phone supports it.

Result: [ ] OK  [ ] Problem: ______________________

### 6. iSCSI from Windows, macOS and Linux, with CHAP

1. Storage → iSCSI → **Create a target**, add a 1 GB LUN (image file),
   turn on **CHAP authentication** (user `test`, a 12-16 character secret).
   Add each computer's initiator name to the allowed initiators (Windows:
   "iSCSI Initiator" → Configuration tab; Linux:
   `/etc/iscsi/initiatorname.iscsi`; macOS: the name shown by your
   initiator app, for example the free *KernSafe* or the paid *ATTO Xtend
   SAN*).
2. Windows: iSCSI Initiator → Discovery → Discover Portal (NAS address),
   Targets → Connect → Advanced → CHAP with the user and secret. Then Disk
   Management: initialise the disk, format it, copy a file onto it.
3. Linux: `sudo iscsiadm -m discovery -t st -p <NAS>`, set
   `node.session.auth.authmethod=CHAP` and the user/secret with
   `iscsiadm -m node --op update`, `--login`, then `mkfs.ext4` and mount it.
4. macOS: connect with your initiator app using CHAP, format it in Disk
   Utility.
5. Try once with a wrong CHAP secret. Disconnect each computer before the
   next one (never two at once on the same LUN).

Expected: each computer sees a 1 GB disk, the copy works; the wrong secret
is refused; the iSCSI page shows the connected session while connected.

Result: Windows [ ] OK [ ] Problem · macOS [ ] OK [ ] Problem · Linux [ ] OK [ ] Problem: ______

### 7. Cloudflare Tunnel to the interface

Needs: a domain on Cloudflare (free plan is fine).

1. In the Cloudflare dashboard: Zero Trust → Networks → Tunnels → Create a
   tunnel (cloudflared), copy the token.
2. StrataOS: Remote access → **Cloudflare Tunnel**, paste the token, save.
3. Back in Cloudflare, add a public hostname `nas.<your domain>` with the
   service `http://localhost:7070`.
4. On the phone **with WiFi off** (mobile data), open
   `https://nas.<your domain>`, sign in, open Files, then sign out.
5. Remote access → **Is it reachable from outside?** with that name.

Expected: the page loads over HTTPS (padlock), sign-in works (no "plain
HTTP refused" message), the reachability test says reachable.

Result: [ ] OK  [ ] Problem: ______________________

## Media and hardware

### 8. Hardware transcoding (GPU)

Device: a NAS with an Intel (Quick Sync), AMD or NVIDIA graphics processor.

1. Control Panel → Hardware → **Graphics processor**: note what is
   detected and what the page says is missing (install it if offered).
2. In the video library, play an MKV in HEVC/H.265 (or any film the
   browser cannot read directly) for two minutes, seek forward.
3. While it plays, look at the live GPU usage on the same page.
4. If Jellyfin is installed: give it the graphics card from the same page,
   turn hardware acceleration on in Jellyfin, play the same film there.

Expected: playback is smooth, the page shows the GPU working (and the
processor stays low), seeking restarts within 2 seconds; no fallback
message to the CPU. Jellyfin's dashboard shows "transcoding (hardware)".

Result: [ ] OK  [ ] Problem: ______________________

### 9. Speech to text after an upgrade from 0.18.6

Device: a NAS that had **Speech to text** installed under 0.18.6 (0.18.7
moved the model to `/usr/local/lib/strata/whisper-models`).

1. Before upgrading, check Settings → General → Speech to text says
   installed (note Fast or Better quality).
2. Upgrade to the new version (Updates).
3. Settings → General → Speech to text: still installed, same model, no
   new download offered.
4. In Files, choose a short video or voice note with speech, **Transcribe**,
   wait for the task.

Expected: the task succeeds and writes `<name>.<language>.srt` and
`<name>.transcript.txt` next to the file; the search finds a word of it.

Result: [ ] OK  [ ] Problem: ______________________

### 10. Downloads with real peers

1. Open **Downloads** (install the component if asked).
2. Add a magnet link of a legal, well-seeded torrent (for example a Debian
   netinst ISO: debian.org → "Download via BitTorrent"), into a shared
   folder you own.
3. Add a `.torrent` file the same way, and one plain HTTPS link.
4. Pause one download, resume it; remove another one before it ends.

Expected: peers are found within a minute and the speed shows; finished
files appear in the chosen folder owned by your account (Files → Properties),
nothing is left of the removed download; the torrent stops sharing once
complete.

Result: [ ] OK  [ ] Problem: ______________________

## Raspberry Pi

### 11. /boot cleanup on a Raspberry Pi

Device: a Raspberry Pi running StrataOS from the image, after at least two
kernel updates (or one release upgrade).

1. Updates → **System space**: note the free space of `/boot/firmware`
   and the old kernels listed.
2. **Free up space**: read the list, confirm, wait for the task.
3. Restart the Pi (the power menu of the interface: **Restart**).

Expected: the list never contains the running kernel nor the newest one;
`/boot/firmware` has more free space afterwards; the Pi starts again
normally (Ethernet and USB work) and the overview shows no alert.

Result: [ ] OK  [ ] Problem: ______________________

## Phone

### 12. Push notifications

1. Android app: install **ntfy** from F-Droid or the Play Store, then in
   the StrataOS app's Settings, **Set up instant notifications**.
2. Browser: on the devices page (account menu), **Notifications on this
   browser** (on iPhone, add the web app to the Home Screen first).
3. Settings → Notifications → the **Test** button; then make a
   real alert, for example unplug a USB disk that holds a backup
   destination, or start a backup to a folder that does not exist.
4. Lock the phone and wait.

Expected: the notification reaches the locked phone within 30 seconds
(Android app and browser); **Mark as read** on it marks it read in the
bell of the web interface.

Result: Android app [ ] OK [ ] Problem · Browser [ ] OK [ ] Problem: ______

## Migration

### 13. DSM / TrueNAS import from a real export

Needs: a real Synology DSM or TrueNAS (or an export file from one).

1. On DSM: Control Panel → Shared Folder → Export (CSV), and Control Panel
   → User → Export. On TrueNAS: export the SMB shares and users as CSV
   (Shares → SMB and Credentials → Users).
2. In StrataOS: **Migration** → import the shared folders, choose the
   volume they go to, look at the preview, run a **dry run**, then
   **Import**.
3. Do the same with the users file.

Expected: the preview lists every folder and user of the export, with the
old paths (`/volume1/...`, `/mnt/<pool>/...`) mapped into the chosen
volume; after Import the folders exist with their descriptions and the
users exist (each sets a new password; no password is imported).

Result: DSM [ ] OK [ ] Problem · TrueNAS [ ] OK [ ] Problem: ______

## TV

### 14. TV mode on a real TV, with real remotes

1. Connect the NAS to a TV over HDMI (a 4K one if possible) and turn TV mode
   on. Note the TV's name and size shown by StrataOS, and the picture mode
   chosen (a 4K TV should get 1080p unless 4K was asked).
2. With an infrared receiver (a USB "mceusb" one, or `gpio-ir` on a
   Raspberry Pi) and a Media Center (RC-6) remote: move, OK, back, volume.
3. With a USB or Bluetooth remote, keyboard or gamepad: pair it from the TV
   (the PIN is shown on the TV), then use it. Press its power key once.
4. With an "air mouse" remote: the pointer moves and the keys work.
5. Scan the welcome screen's QR code with a phone on the same network.
6. Play pictures, songs and videos from **Folders**; use HDMI-CEC to turn
   the TV on and off if it supports it.

Expected: the TV's name and size are right; the remote's keys work once
(the browser does not also see them and the power key does not shut the
NAS down); the air mouse pointer still moves; the QR code opens StrataOS
on the phone; media plays with sound. Remotes whose protocol the kernel
does not decode do not work yet (no "learn my remote").

Result: [ ] OK  [ ] Problem: ______________________

## Added in 0.21

### 15. Spotlight from a real Mac

1. On a Mac, connect to a shared folder of the NAS (Finder → Go → Connect
   to Server, `smb://nas/Documents`).
2. In the Finder window of that folder, search for a word that is only
   inside a document (not in its name), with "Documents" (the share)
   chosen as the place to search, not "This Mac".
3. Sign in with a second account that cannot open part of the folder and
   search again.

Expected: the document is found by its name and by the word inside it;
the second account does not see files it may not open.

Result: [ ] OK  [ ] Problem: ______________________

### 16. Phone: Chat and the app icon (Android app 0.15.2)

1. With the push app of check 12 set up, have someone send you a Chat
   message while the phone is locked; then mute that conversation and
   send another.
2. In Chat in the app, record a voice message (allow the microphone),
   send it and play it on another device.
3. Make something to look at on the NAS (for example a backup that
   fails), then look at the app icon and long-press it.

Expected: the first message arrives as a "Chat messages" notification and
opens the conversation; the muted one stays silent; the voice message
plays with sound; the icon shows a dot or a number, and the long-press
shows the NAS status.

Result: [ ] OK  [ ] Problem: ______________________

### 17. Desktop app 0.17.0 on Windows and macOS

1. Make a backup plan on the NAS (Backup → Computers) and check that a
   Windows PC and a Mac follow it within minutes.
2. Keep a file open in Outlook (or another program that locks its file)
   during a backup; keep a OneDrive or iCloud file that is only in the
   cloud in a backed-up folder.
3. Lock a synced file in Files in the web interface as another account.
4. Look at the tooltip of the tray icon.

Expected: the plan applies; the open file is named and retried, the
cloud-only file is left out and not downloaded; the locked file becomes
read-only on the computer and writable after the unlock; the tooltip shows
the free space, the RAID state and the last backup.

Result: Windows [ ] OK [ ] Problem · macOS [ ] OK [ ] Problem: ______

### 18. Outside services

Needs accounts of your own. Do the ones you can.

1. **Mail server** on a real domain: create the DNS records the page
   lists, send a message to and from a Gmail or Outlook.com address, with
   and without the relay.
2. **Cloud tiering** with a real bucket (Amazon S3, Backblaze B2 or
   Wasabi): move a folder, open a file over SMB, then **Bring back**.
3. **Microsoft 365 and Google backup**: register the app as the wizard
   says, back up one account, restore a file and a mailbox.
4. **Google Photos import** from a real Takeout, and **Dropbox** sign-in
   from the import assistant.

Expected: mail arrives in both directions and is not marked as spam; the
file opens with the right content; the backup copies mail, contacts,
calendars and files; albums and places are kept; note any menu name of
the wizards that no longer matches the provider's site.

Result: Mail [ ] OK [ ] Problem · Tiering [ ] OK [ ] Problem · Microsoft/Google [ ] OK [ ] Problem · Import [ ] OK [ ] Problem: ______

### 19. Rescue stick with the system backup, and Ceph across sites

1. Make the rescue stick with **Put the system backup on the stick too**.
   On a spare machine (or after removing the system disk), start from it,
   choose "Restore a StrataOS system backup" and type the passphrase.
2. If you have three NAS (or two plus a small tiebreaker): Ceph →
   **Sites**, measure the links, set up the sites, then switch off one
   site.

Expected: the NAS comes back with its settings from the stick alone; with
Ceph, the data stays readable while one site is off and the site comes
back when switched on.

Result: Rescue [ ] OK [ ] Problem · Ceph [ ] OK [ ] Problem / not tested: ______
