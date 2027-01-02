# Frequently asked questions

Short answers to the questions that come up most. The [user guide](GUIDE.md) has the step-by-step details.

## Installation

### What hardware do I need?

A 64-bit processor (x86-64 or ARMv8) with 2 cores, 2 GB of memory, a 16 GB system disk and at least one data disk. 8 GB of memory and a separate SSD for the system are a comfortable start; ZFS, virtual machines and many Docker apps want more. The [hardware page](HARDWARE.md) lists what has been tested.

### Which file do I download?

- `strataos-<version>-amd64.iso` for a PC or a server (BIOS and UEFI);
- `strataos-<version>-arm64.iso` for a 64-bit ARM board or server that boots in UEFI mode;
- `strataos-<version>-raspberrypi.img.xz` for a Raspberry Pi 5, 500, CM5, 4, 400, CM4 or 3;
- `strataos_<version>_<arch>.deb` to add StrataOS to an existing Debian 13 system.

### Will the installer erase my disks?

Only the system disk. When the machine has several disks, the installer asks which one gets the system; that disk is erased and the others are left untouched. Disks that already hold data can be brought in later with Storage → Volumes → **Import an existing filesystem** (or by importing a ZFS pool), without formatting them.

### Can I install StrataOS in my language?

Yes. The first screen of the boot menu asks the language: English, Français, Español, Deutsch, Italiano, Português (Brasil), Nederlands or 中文. The installer's questions, the keyboard and the first setup in the web interface then follow it. On an arm64 machine the installer itself stays in English (serial consoles cannot show other languages); the NAS and its web setup still use the language you chose.

### Can I install StrataOS on Debian 12, Ubuntu or another distribution?

No. StrataOS is built for Debian 13 (trixie) and its packages. On an existing Debian 13 system, install the `.deb` package with `sudo apt install ./strataos_<version>_<arch>.deb`.

### What about Debian 14?

Debian 14 (forky) is not released yet. The same StrataOS package already installs and runs on its testing version, apart from a few packages Debian itself is missing for now (for example rclone, used by cloud sync). When Debian 14 is released, the move from 13 to 14 will be done by hand, following [DEBIAN-14.md](DEBIAN-14.md); there is no button for it. Stay on Debian 13 until then.

### Where is the web interface?

At `https://<address>:7443` over HTTPS (recommended), or `http://<address>:7070` in plain HTTP from your local network (Settings → Security → *Plain HTTP access to the interface*: local network only by default, HTTPS only, or everywhere). The machine's screen shows the address when it starts. HTTPS uses a self-signed certificate until you import your own or get a Let's Encrypt one, so the browser warns you the first time. The Let's Encrypt certificate is requested with the HTTP-01 challenge (port 80 forwarded) or the DNS-01 challenge (a Cloudflare API token, no port forwarding needed).

### I installed StrataOS but I can't find it on the network.

Check the network cable and look at the machine's screen for its address. Ask your router's device list if the machine has no screen. On a Raspberry Pi, the first boot takes two to three minutes while the system grows to fill the card. From a console, `systemctl status strata` shows whether the service runs.

## Disks and RAID

### Which kind of storage should I choose?

| You have | A good choice |
|---|---|
| 1 disk | A single volume (ext4, XFS or Btrfs). No protection against a disk failure: back it up. |
| 2 disks | RAID 1 (mdadm) or a Btrfs RAID 1 volume: everything is written twice. |
| 3 or more disks | RAID 5 (one disk may fail), or a ZFS RAIDZ pool. |
| 4 or more disks | RAID 6 or RAIDZ2 (two disks may fail), or Btrfs RAID 10. |
| Plenty of memory and want checksums everywhere | ZFS (Storage → ZFS, installed in one click). |

Btrfs and ZFS add snapshots and checksums that detect damaged data. Btrfs also makes good use of disks of different sizes. mdadm RAID uses the size of the smallest disk on every disk.

### Is RAID a backup?

No. RAID keeps the NAS running when a disk fails. It doesn't protect you from a deleted file, ransomware, a fire or a theft. For that you need snapshots and backups (see below).

### Can I add a disk later?

Yes. An mdadm array grows: add the new disk as a spare, then **Expand** the array (reshaping can take hours) and enlarge the volume. A ZFS pool grows by adding another vdev, and LVM volume groups can be extended. Plan the layout from the start when you can: it's simpler.

### How do I know a disk is about to fail?

Each card in Storage → Disks gives a verdict from the disk's SMART history: Healthy, To watch, To replace in the coming weeks, or To replace now, with the reason in one sentence and a 30-day chart. The rules are cautious (old damage that does not grow is only "to watch"). A disk to replace shows in "things to look at" on the Overview, with one notification; **Replace this disk** opens the replacement wizard. No prediction catches every failure: keep your backups.

### How often are my disks tested, and how do I change it?

With the recommended maintenance plan of the first setup: a quick SMART test every Sunday at 4 AM and an extended test on the 22nd of each month at 5 AM. Storage → Disks → **Test plans** shows these plans and lets you change their days, time and disks, add one or pause one; the results of each disk are below, and a failed test sends a notification. A quick test does not wake a sleeping disk tested in the last 30 days.

### How do I replace a failed disk?

Storage → Disks → **Replace** on the disk's card (the same wizard opens from a SMART warning, a degraded array or the security advisor). It tells you what the disk holds and how many more disks can fail, adds the new disk first when the old one still works, shows the rebuild with the time left, then tells you which disk to pull (serial number, and the bay LED when the enclosure supports it). You get one notification when the rebuild starts and one when it ends. Run a **Burn-in test** on new disks before you trust them with data.

### Can I use USB disks?

For backups, yes. For a RAID array, avoid them if you can: some USB enclosures hide SMART data or disconnect under load. On a Raspberry Pi, prefer disks with their own power supply or a powered hub.

### How do I unplug a USB disk safely?

Click **Eject** on it in Storage → External storage, or in the external drives menu of the top bar. StrataOS tells you what it will stop (shared folders on the disk, apps using it) and asks first, then says **You can unplug it**. While a backup is running on the disk it refuses and says why: wait for the backup, or stop it in Backup.

### Why doesn't the wizard offer my USB disk for storage?

On purpose: a USB disk is meant for backups, and putting it in the storage would erase it and limit the space to the smallest disk. USB disks are listed apart, “kept for backups”; Backup → USB disk uses them.

### I closed the tab while the storage was being created.

Nothing is lost: the creation runs on the NAS. Sign in again: the wizard follows it until the end, or offers **Finish** if it was interrupted with the disks ready.

### Can Ceph keep my data in two buildings?

Yes, in advanced mode (Ceph page → **Sites**). Buildings linked by fast fibre (a few milliseconds) can share one Ceph cluster stretched over 2 or 3 sites: losing a building loses nothing. For distant sites, each one gets its own cluster and the volumes, VM disks and CephFS folders are mirrored to the other every few minutes to hours; you switch over by hand with **Take over**. **Measure the links** tells you which one fits. See the guide, section 24.

## Backups

### What is the 3-2-1 rule?

Keep **3** copies of your data, on **2** different kinds of media, with **1** copy off site. With StrataOS, for example: the files on the NAS, snapshots on the NAS for quick undo, a versioned backup to a USB disk, and another one to the cloud or to a second NAS at a friend's place.

### The Overview says "2 good copies" though I have 3 backups.

A copy only counts if it works: a backup whose last run failed, that has not run for a long time or whose USB disk is unplugged is left out, and the Protection card says why in one line. Plug the disk back in or run the backup again: it counts again as soon as it has worked.

### Which backup type should I pick?

- **Versioned backup** (restic): encrypted, deduplicated, with history. The best default, to a folder, a USB disk, an SFTP server, S3 storage or a vault on another StrataOS.
- **File copy** (rsync): a plain mirror you can read anywhere, but with no history.
- **ZFS replication**: for ZFS datasets, to another pool or another ZFS host. Pull mode keeps the backups out of the source's reach.
- **Back up another NAS**: this NAS fetches folders from another NAS (rsync, SSH or SMB).
- **Backup repository**: a versioned backup whose destination several tasks and several NAS share. Virtual machines and containers are stored there as deduplicated images (a second VM made from the same template costs little), the repository is checked on a schedule, and single files can be taken back from a VM disk.

Two-way sync and cloud sync keep folders identical, but they also propagate deletions: they don't replace a backup.

### What happens if I lose the restic password?

The backup can't be restored: nobody, StrataOS included, can decrypt it. Keep the password somewhere safe, outside the NAS. StrataOS also tests a restore of a few files of every backup once a month, and **Restore…** in Backup lets you check by hand.

### Cloud tiering moved my files to the cloud: are they still backed up?

The NAS's own backups leave the files kept in the cloud out: the copies they made before a file moved stay, but new versions are not made while it is in the cloud, so the cloud copy is its only recent copy. Pick a reliable storage, with versioning if it offers it, and keep a configuration backup with its secrets: it holds the encryption key, without which the files in the cloud cannot be read. To have everything on the NAS again, **Bring everything back** (Cloud tiering).

### A file kept in the cloud says "permission denied".

The cloud storage cannot be reached (network, keys, service down), or a program that reads whole folders (rsync, restic, rclone, an antivirus) tried to open it: such programs are refused rather than bringing the whole cloud back. Nothing is lost: the file opens again as soon as the cloud answers. The Cloud tiering page shows the state of the storage and the recent events.

### Do backups include my settings?

Not by default. Settings → **Configuration backup** exports the settings, accounts, shared folders, tasks and apps (not your files), and can make a copy every day. Point it at a shared folder that is itself backed up.

### I'm a beginner: how do I reach 3-2-1 without reading everything?

In Backup, click **Reach 3-2-1** on the 3-2-1 card. The assistant tells you which copy is missing, asks only where it goes (a USB disk, the vault of a friend's StrataOS NAS, or a cloud bucket) and creates an encrypted backup that runs every night. Write down the password it shows you: it is the only way to read the backup if the NAS is lost.

### Can I see from the NAS whether the family computers are backed up?

Yes: Backup → **Computers** lists every computer that backs up here (StrataOS app or Time Machine) with its last backup and its health, and you are notified when one has not backed up for 7 days. From there you can also send a file back to a computer, or download it.

### Can the NAS back up my Gmail, Outlook or OneDrive, or a whole Microsoft 365 / Google Workspace company?

Yes: Backup → **Microsoft 365 and Google accounts**. The NAS reads the mail, contacts, calendars and files through Microsoft's and Google's official interfaces, read-only, and keeps them as ordinary files with earlier versions. You first register a free app in your own Microsoft or Google account (about ten minutes, the wizard shows each step): StrataOS cannot ship one for everybody. See the guide, section 9.

### Why must I register an app at Microsoft or Google myself?

Microsoft and Google only let an app read a mailbox when that app is registered with them. A shared StrataOS app would need a secret that anyone could read in the program, and one decision of Microsoft or Google could cut it for every NAS at once. Your own app belongs to you: only your NAS uses it, and you can withdraw it whenever you like.

### Can I decide from the NAS what the computers back up, without touching each one?

Yes: Backup → **Computers** → **New backup plan**. Choose the folders (Documents, Desktop, Pictures…: found on Windows, Mac and Linux alike), how often, at what hours, how long earlier versions stay and what to leave out, and for which accounts. Every computer with an up-to-date StrataOS app follows its plan within minutes, and the backup turns on by itself, even where nobody had set it up. Lock the plan if its users must not turn it off.

### A computer died: how do I get its files onto the new one?

Pair the new computer with the NAS. Then, on it: "This computer" → **Restore** → **Files of** → the backup of the old computer → **Restore all**; or, from the NAS: Backup → Computers → the new computer → **Restore** → **Files of** the old one → **Restore everything**. Documents go to Documents, Desktop to Desktop; nothing already on the new computer is overwritten.

### What if the system disk of the NAS dies?

Your files on the data disks are safe. Prepare now the **Rescue of the NAS** card in Backup: a weekly system backup on a data disk (and off site), and a rescue USB stick made from the interface. On the day, replace the disk, start from the stick and choose "Restore a StrataOS system backup": the NAS comes back as it was. If the data disks could be lost too (fire, theft), tick **Put the system backup on the stick too** when you make it: the stick then carries the system backup, encrypted with a passphrase you choose, and restores the NAS on its own.

### Are my notes backed up?

The notes of the Notes app are in the **configuration backup** when it includes the secrets (they are encrypted with its passphrase), without their attachments and earlier versions. Turn on the daily configuration backup with secrets, into a shared folder that is itself backed up. You can also download any note as a Markdown file.

### Is my household budget backed up? Does StrataOS connect to my bank?

The budgets of the Budget app are in the **configuration backup** when it includes the secrets (encrypted with its passphrase). StrataOS never connects to a bank and stores no bank password: you download the statements from your bank's website and import the files (CSV, OFX or QIF).

### Can StrataOS remind me when a warranty ends, and help with the insurance?

Yes: **Warranties and invoices** keeps your things with their invoice, serial number and end of warranty, reminds you a month before a warranty ends, and exports a PDF with photos and values for the insurance. See the guide, section 14.

### Are the papers of "My papers" backed up?

Only if their folder is in a backup. An administrator opens My papers → the gear button → **Backup** and adds the papers to a backup of folders in one click. The configuration backup does not hold them (they are files, often large).

### Are my loans (Loans app) backed up?

The loans are in the **configuration backup** when it includes the secrets (they are encrypted with its passphrase), without their photos. Turn on the daily configuration backup with secrets, into a shared folder that is itself backed up.

### Are my upkeep logbooks and invoices backed up?

The logbooks of the Upkeep app (history, reminders, mileage) are in the **configuration backup** when it includes the secrets (encrypted with its passphrase), but not the invoice files. Turn on the daily configuration backup with secrets into a backed-up shared folder, and keep a copy of important invoices in a shared folder too. Each logbook can also be downloaded as a spreadsheet (CSV).

### Can the Kitty app pay people back?

No. The Kitty app only keeps the accounts of shared expenses and says who owes whom, with the fewest payments. You pay each other as usual (cash, bank transfer…), then press **Mark as paid** so the balances are up to date. No bank details are asked for or kept.

### Can StrataOS keep the family's vaccines and medical appointments, privately?

Yes: **Health record** keeps one record per person with vaccines, appointments, prescriptions (with their scans), check-ups and allergies, and emails a reminder before a booster or an appointment. A record is private to the account that made it, administrators included, until its owner shares it (for example with the other parent). It is not medical advice. See the guide, section 14.

### Can StrataOS tell me what our subscriptions cost?

Yes: **Subscriptions** adds up the streaming, phone, internet, insurance and other subscriptions of the family per month and per year, and reminds you before a yearly renewal or the end of a commitment so you can cancel in time. It only keeps track: nothing is paid or cancelled from the NAS. See the guide, section 14.

### Is the family chat private? Is it encrypted?

Only the people in a conversation can read it, administrators included. The messages are kept on the NAS, but they are **not end-to-end encrypted**: whoever manages the NAS's disks or system could read them. The messages (not the photos and files) are in the configuration backup made with the secrets, encrypted with its passphrase.

### Can I send a voice message in the chat, or find an old message?

Yes. When the message box is empty, the microphone button records a voice message (5 minutes at most by default; it needs **https://** or the Android app). If speech to text is installed on the NAS, **Show the words** writes down what was said. The search box above the conversations finds messages in all your conversations, the magnifying glass in a conversation searches only that one. See the guide, section "Family chat".

### Is my home library backed up?

The list (titles, shelves, sharing) is in the **configuration backup** when it includes the secrets (encrypted with its passphrase), without the covers. Turn on the daily configuration backup with secrets, into a shared folder that is itself backed up.

### What does the Home library send to the Internet?

Only the ISBN of a book you scan or type, to Open Library (Internet Archive), to fill in its details and cover. Films, games and anything else are not looked up. An administrator can turn it off in the settings of the Home library page.

### Who sees my children's homework and timetable?

Only you, the child's own account if you linked one, and the people or groups you chose with the share button of the child's profile. Other accounts, administrators included, do not see it in the interface. The school events are also in the Agenda, in a calendar seen by the same people. The profiles are in the **configuration backup** when it includes the secrets (encrypted with its passphrase).

## Updates and rollback

### How do I update StrataOS?

Updates → **Update StrataOS**. StrataOS updates from its signed package repository; Debian updates are listed on the same page. Systems installed with version 0.4 or earlier need the 0.5 package installed once by hand.

### What if an update goes wrong?

A **restore point** is created before each update. Updates → Restore brings the system and its programs back to that point, with a restart. Your data and your StrataOS settings are never touched. On a system installed from the StrataOS ISO, restore points are Btrfs snapshots of the system; on an LVM system, LVM snapshots; elsewhere (the Raspberry Pi image, for example), StrataOS keeps the previous versions of the packages it updates.

### Why did my NAS not install the new StrataOS yet?

Automatic updates install a new version of StrataOS 7 days after its release (you can change the delay, or join the early group, under Updates → Advanced), so that a problem found by the first NAS is fixed first. Security fixes are installed at once. Updates says which version waits and from when it will be installed; "Update StrataOS" installs it now if you prefer.

### What if the update server is down?

When your version of StrataOS has a **backup update source** (Updates → Update channel, advanced settings), the NAS fetches the same updates from a second server (Cloudsmith) until the main one is back. Nothing to do; you can turn it off there.

### How much power does my NAS use?

Control Panel → Power → **Energy report** shows the energy used each month and, once you enter the price of a kWh, what it costs. Without a power sensor or a UPS that reports the load, it is an estimate from the disks; enter the power measured with a plug meter for a better figure. To use less, let the hard disks sleep, or schedule a sleep or a shutdown at night: the phone and desktop apps can wake the NAS again (Wake-on-LAN).

### Are apps updated too?

Apps and containers are updated separately from StrataOS. Every 12 hours StrataOS checks whether a newer image exists; the app or container then shows **Update available**, and **Update** (or **Update all**) recreates it with the same settings, putting the previous version back if the new one doesn't start. Updates can also run on a schedule (Scheduled tasks).

### Where are the Android apps, macOS virtual machines and ChatGPT sign-in?

They are **experimental features**: not finished yet, so hidden by default. An administrator turns them on in Settings → **Experimental features** (the search finds it); they then show an *Experimental* badge, with Btrfs RAID 5/6 too. They may change or stop working in a later version. A NAS that already used one of them before 0.27 keeps them turned on.

## Coming from another NAS

### I have a Synology / QNAP / UGREEN. How do I move my files?

Keep both NAS switched on and open **Migration** here (it is in the menu, in the getting-started list, and the search finds it with "Synology", "QNAP" or "UGREEN"). **New import** copies a shared folder of the old NAS into a shared folder here over SMB, NFS or rsync, as a task you can follow, cancel and repeat on a schedule. Nothing is deleted on the old NAS unless you ask for it. The same page imports the user and shared-folder lists exported as CSV (passwords are not imported). The [guide](GUIDE.md) has the full walk-through, with where File Station, Synology Photos, Hyper Backup, Package Center and QuickConnect went.

### How do I get my photos out of Google Photos, with their albums?

Google no longer lets other apps read a whole Google Photos library, so StrataOS uses **Google Takeout**, Google's own export. **Migration → Import from a cloud → Google Photos** explains the steps: export Google Photos as .zip on takeout.google.com, put the parts on the NAS (or have Google deliver them to Dropbox and import them from there), and start the import. Dates, albums, favorites, descriptions and places are kept; nothing on the NAS is replaced, duplicates are skipped, and a stopped import goes on where it stopped when you start it again. See the [guide](GUIDE.md).

### Why does the Dropbox import ask me to create a "Dropbox app"?

Dropbox lets another program into an account only through an app registered with Dropbox. Creating your own takes about two minutes on dropbox.com/developers (the import assistant lists the clicks), costs nothing, stays private to you and only reads your files: no password goes through the NAS, you sign in on dropbox.com and paste back the code it shows. You can remove the access any time in your Dropbox account settings (Connected apps).

### I prefer windows (or one page at a time). How do I change?

Account menu → **Appearance** → **Change style**: **Desktop** (windows side by side, like Synology DSM) or **Simple** (one page at a time). The choice is kept for your account, on every browser; phones stay in the simple style.

### Where did Hyper Backup, QuickConnect, Hybrid Backup Sync… go?

Help → **Coming from Synology, QNAP, UGREEN or TerraMaster** gives, for each brand, the name you know and where the same thing is here, with a link. You can also type the name in the search (Ctrl+K): "Hyper Backup" opens Backup, "QuickConnect" Remote access, and so does "TNAS.online".

### The menu is short: where are the space analyzer, the Monitor, the network settings?

In simple mode the menu has six places. Storage, Network, Security, Updates and Hardware are inside **NAS settings**; the space analyzer and the duplicates are tabs of **Storage**, Migration a tab of **Backup**, the Monitor a tab of **Hardware**. The search (Ctrl K) finds every page and says where it is.

### Is an App Center app made by StrataOS? Is it open source?

Each card says where the app comes from: **Built into StrataOS** (part of the NAS), **Package** (a Debian package on the system) or **Docker** (a container). Its details (click its name) explain what that means for updates and isolation, and give its license; closed-source apps such as Plex and Emby carry a **Proprietary** badge.

### Should I install Jellyfin or Plex as a package or as an app?

Follow the page's advice (App Center → StrataOS apps → Jellyfin or Plex): it picks the package from the maker's own signed repository wherever there is one for your NAS, since it needs less memory and uses the graphics card directly, and the app (container) otherwise. Either way StrataOS gives it only your media folders, read-only, makes the libraries and turns hardware transcoding on. An app installed earlier can **Move to the package** later, keeping libraries, accounts and what was watched. Plex is proprietary and needs a (free) Plex account.

### How do I sync a folder of the NAS with my phone?

Install **Syncthing** from App Center → StrataOS apps → Syncthing, tick the shared folders to sync, then install the Syncthing app on the phone, add the NAS with the device ID shown on the page (or scan its QR code) and accept the phone on the page. Syncthing copies directly between the NAS and the phone, without a cloud. A Syncthing installed earlier as an app can **Move to the package**, keeping its device ID: the paired devices notice nothing.

### Can the NAS be our family's mail server? Will my mail arrive?

Yes: App Center → StrataOS apps → **Mail server** gives everyone an address on your own domain, kept on the NAS, with a spam filter and a webmail. Whether mail arrives depends on your Internet connection more than on the NAS: most home connections block port 25 and big mail services distrust home addresses, so the assistant offers to send through your provider's server (relay), which is the reliable choice at home. Publish the DNS records the page shows (MX, SPF, DKIM, DMARC) and check them with **Check them**: without them, your mail lands in spam. To receive, port 25 must be forwarded to the NAS on your router; if your provider blocks incoming port 25 too, a mail server at home cannot receive.

### Is the mail backed up?

The mail is in a `.strata-mail` folder of a volume, shown on the Mail server page: add that folder to a backup task. The settings, domains and DKIM signature keys are in the encrypted part of the configuration backup.

### How do I set an out-of-office reply? Can the spam filter learn?

Each person sets their own out-of-office reply in **My mail** (account menu, or the Me page on a phone): a message, and optionally the first and last day; it starts and stops by itself. Administrators cannot see or change it. To teach the spam filter, move a message into the **Junk** folder (it is spam) or out of it (it is not), from any mail app or the webmail.

### The mail volume is full: can I move the mail?

Yes: Mail server → Backing up the mail → **Move the mail to another volume**. The server stops for the copy, every file is checked, then it starts again on the new volume. The old copy stays until you delete it from the same card.

### Can I put the disks of my old NAS into this one?

Not to read them as they are: each brand lays its disks out its own way. Copy over the network (Migration, above) or through a USB disk, then reuse the old disks here once the copy is checked — they will be erased when you create storage on them.

## Remote access

### How do I reach my NAS from outside?

The simplest: the **Access** card of the Overview opens an assistant that picks the method for you, sets it up, tests it and shows at the end a QR code to scan with your phone. The methods, from the safest to the most exposed:

1. **WireGuard VPN** (Remote access): one UDP port forwarded on your router, then each device connects as if it were at home. Turn on Dynamic DNS if your public address changes.
2. **Tailscale**: no port to open; sign in with the same account on the NAS and on your devices.
3. **Cloudflare Tunnel**: publishes chosen web services under your domain, without opening a port.
4. **App domains**: ports 80 and 443 forwarded, each app under its own name with a Let's Encrypt certificate.

### Should I open port 7070 on my router?

Avoid it. Use the VPN, Tailscale or Cloudflare Tunnel instead. By default the interface refuses plain HTTP from the Internet anyway (it redirects to HTTPS on port 7443). If you must publish the web interface, forward 7443 (HTTPS), and turn on two-factor authentication and address blocking.

## Raspberry Pi

### Which Raspberry Pi models work?

The Raspberry Pi 5, 500, CM5, 4, 400 and CM4 handle file sharing, backups and Docker apps; 4 GB of memory or more is recommended. The Raspberry Pi 3 B and 3 B+ are fine for basic file sharing and backups, but with 1 GB of memory and USB 2.0 they aren't suited to Docker apps, ZFS or virtual machines.

### What's different on a Raspberry Pi?

The image is Debian 13 with the Raspberry Pi kernel and firmware. Docker isn't preinstalled (App Center → **Install Docker**), and the iSCSI target isn't available because the Raspberry Pi kernel doesn't include it. The [hardware page](HARDWARE.md) has tips about power supplies, NVMe SSDs on the Pi 5, and 16K memory pages.

## Phones and computers

### I use StrataOS Sync from 0.10. What happens with the new desktop app?

The new StrataOS desktop app replaces it and keeps the same settings folder, so your synchronized folders, settings and pairing are taken over at its first launch. It also turns off the old app's start at login. On Linux, the new `.deb` replaces the `strataos-sync` package. On Windows and macOS, the former app stays installed next to the new one: quit it and uninstall it (Windows: Settings → Apps; macOS: move it to the Trash). Don't let both run at the same time.

### Do I need Google services for the Android app?

No. The app is an APK from the Releases page and updates itself from the signed GitHub releases; instant notifications use UnifiedPush (for example the ntfy app), otherwise the app checks the NAS every 15 minutes.

### What does the number on the app icon mean?

How many things on the NAS need a look: the same number as "2 things to look at" on the Overview. The desktop app's tray tooltip and the Android app's notification (long-press the icon) add the free space, the state of the RAID and the last backup. See [the number on the app icon](GUIDE.md#the-number-on-the-app-icon).

### How do I open a shared folder on my computer?

Shared folders → **Open on my computer** (also in Files and on the home page): it shows the address of the folder (`\\nas\Photos` on Windows, `smb://nas/Photos` on a Mac or Linux), a copy button and the steps for your system. If the name of the NAS does not work, use the IP address listed under *If it does not work*.

### How do I give someone read-only access to one folder inside a shared folder?

In Files, right-click the folder → **Properties** → **Permissions**. Under **Who can open this folder**, add the person (or a group) and choose **Read only**, then pick what happens to what is already inside: **Merge** (recommended) or **Overwrite** (exactly these rights everywhere inside), and **Save rights**. It works the same over the network (SMB), SFTP, WebDAV and in Files. To check, open Control Panel → Users and groups → **Permission viewer**. See [guide section 6](GUIDE.md#6-access-your-files).

### Can I search the NAS from my Mac's Finder (Spotlight)?

Yes. Open a shared folder of the NAS in the Finder and type in its search box: files come up by their name and by the words inside them (text, Office, PDF… once indexed). You only see the files your account may open. Nothing to install on the Mac or on the NAS; an administrator can turn it off in Settings → Advanced → File sharing (SMB). From the web interface, the search at the top (Ctrl+K) finds the same files and also what you keep in the apps (notes, recipes, papers…).

### I deleted a file in Files. Where is it?

In the recycle bin of its shared folder: **Recycle bin** in Files, from any folder of that share. It stays there until it is restored or deleted from the bin. Only a folder without a recycle bin deletes for good, and it asks first.

### Two of us edit the same file. How do we avoid overwriting each other?

Lock it: in Files, right-click the file → **Lock…**. The others then see "Locked by Alice since 10:02" and cannot change, move or delete it from Files, network drives (WebDAV) or the desktop app (it becomes read-only on their computer) until you unlock it, or until it unlocks by itself. Office programs that open the file over a network drive lock it on their own (and keep the lock if the NAS restarts). In the desktop app, select the file in Files → **Lock…**, or right-click it in a synchronized folder → **Lock or unlock on the NAS**. Over SMB, Windows already stops two people writing at once, and Files shows who has the file open. An administrator can break a forgotten lock ([guide section 6](GUIDE.md#6-access-your-files)).

### Can we tag files with colours, like "To check"?

Yes, with **labels**: select files in Files → **Labels**. They are shared by everyone who can open the shared folder, and the filter above the list shows only the files with a label, in the folder or in all its subfolders. The search at the top (Ctrl+K) finds them by their label too.

### Can my family see all my photos if I share an album with them?

No. They see only the photos of that album, and only while the person who added each one can still open it. Your other photos and folders stay closed to them. Take someone out of the album (**Share with the family**) and it disappears from their Photos.

### Can other people see my favourite photos?

No. The heart in Photos and Videos marks a favourite for your account only: it is kept on the NAS (so it follows you on every computer and phone, the Android app included), other accounts — administrators included — never see your favourites in their Photos, and you can only mark photos and videos you may open yourself. See the guide, section 7.

### I forgot my Bitwarden master password. Can the NAS give it back?

No. The family password vault (Passwords, [guide section 14](GUIDE.md#14-apps)) is encrypted by the Bitwarden apps with your master password, which never reaches the NAS: neither the NAS nor an administrator can recover it or read your passwords. An administrator can only remove your account in Vaultwarden's admin page so that you start a new, empty vault. Write the master password down on paper and keep it at home.

### Can the family share a shopping list that updates live?

Yes: open **Lists**, make a shopping list and share it with people or a group. When someone checks an item off in the shop, the others see it at once. Household tasks ("take the bins out every Tuesday") can have someone who does them and a reminder on their phone or browser. See the guide, "Lists and household tasks".

### Is my journal private? Who sees the photos of a memory?

A memory of the Journal is private until you share it with people or groups of the NAS; they can read it but not change it. Its photos stay in Photos and are only shown while you can still open them yourself, so nobody gets into your folders through a memory. See the [guide](GUIDE.md), chapter Photos.

### Can I give the pet-sitter what they need about my cat or dog?

Yes: in **Pets**, open your pet, then **Pet-sitter sheet**. Write your instructions and who to call, then make a guest link (valid 3 to 90 days) and send it, or print the sheet. The pet-sitter sees the food, treatments, vet and instructions without an account; the rest of the health book stays private. See the guide, "Pets".

### Why does StrataOS not follow my La Poste, DHL or UPS parcel by itself?

These carriers let programs read their tracking only with a business account and a key, and their web pages are not meant to be read by programs. StrataOS follows by itself only the carriers that offer a public tracking service without an account (Chronopost today). For the others, the Parcels app keeps a button to the carrier's tracking page and a status you set in one click.

### Can StrataOS remind me to water the plants?

Yes: open **Plants and garden**, add your plants with a photo and how often to water them. On the day, a notification in the morning lists the plants to water, feed or repot, on the phones and browsers where notifications are on; share a plant with the family so they can look after it too. The *Vegetable garden* tab says what to sow, plant and harvest each month. See the guide, "Plants and garden".

### Can I bring my family tree from Geneanet, Heredis or another program?

Yes: save it there as a GEDCOM file (.ged), then in **Family tree** click **Import (GEDCOM)**. People, dates, places, notes and families come in as a new private tree; sources and the photos of the file are left out (add photos from Photos). **Export** makes a .ged file again; choose **To share** to hide the people who may still be alive before giving it to someone. See the [guide](GUIDE.md), "Family tree".

## Docker apps

### Do I need to know Docker?

No. The App Center installs ready-made apps (Jellyfin, Nextcloud, Immich, Home Assistant…) in one click, with a form for their folders and ports. **My apps** lists them, with an Open button.

### Can I run my own containers?

Yes: **Add a custom app** from your own compose file, or add an existing Compose stack to My apps. Only use compose files you trust: containers run with the rights you give them.

### Can I import a stack from Git, convert a docker run command or take over stacks made with Portainer?

Yes, in advanced mode: Docker → Stacks → **New stack** imports a compose file from an address or a public Git repository (optionally fetched again on a schedule or by a webhook), converts a `docker run` command, adopts compose projects started with the command line or Portainer, or restores a stack backup. Each stack has a page with its services, logs, the history of its compose file (with rollback), deploy options and automatic updates. Details in the [guide](GUIDE.md#docker-stacks-and-containers-advanced).

### How do I back up a Docker stack with its data?

Add it to a backup task (Backup page → "Docker stacks"): the compose file, the `.env`, its named volumes and app folders are copied, and New stack → **Restore a backup** brings it back. Your shared folders are backed up as shares, not with the stack.

### The App Center has a MinIO app, and File services has an S3 service. Which one should I use?

The built-in **S3 service** (File services → S3) exposes your existing shared folders as buckets: what you upload over S3 is an ordinary file you also see in Files and over SMB, and the access follows the NAS accounts and shared folder permissions (each user creates access keys from the account menu). Use it for backup software, rclone or scripts that should write into your shared folders. **MinIO** is a separate object store with its own storage folder, users, buckets and console: take it when an application needs a full S3 server of its own (versioning, object lock), which the built-in service doesn't offer.

### Where do apps keep their data?

In the folders shown in the install form (for example `/srv/strata/apps/<app>` for the settings, and your media folders for the content). Keep them on a volume that is backed up.

### Can I move the apps and Docker's data to another volume?

Yes: Docker → Settings → **Move to another volume** (or App Center → settings → **Move the apps to another volume**). The dialog tells you how much room it needs, how much the volume has, and how long the apps stop. Everything is copied and checked before the switch, and put back as it was if anything fails. The old copy stays until you delete it (your password is asked again), so check your apps first. Your shared folders and media do not move. To bring Docker's data back to the system disk (for example before removing its volume), choose **System disk** in the same dialog: the room there is checked first, and the dialog reminds you that the system disk is usually small.

### How do I add an alternative app store (CasaOS, ZimaOS, Portainer)?

App Center → **Community catalogs** → add, and paste the address the store gives, as it is: a CasaOS store's GitHub page or its `.zip`, a ZimaOS store's `store.json`, a Portainer `templates.json`. Leave **Public key** empty: these stores are not signed. Or click one of the suggested stores, checked with this version. StrataOS shows how many apps the store has and keeps exactly that version (its checksum); when the store changes, the new version waits for your approval. Details in the [guide](GUIDE.md#14-apps).

### Why are some apps of a store rejected?

StrataOS checks every app of a store before it can be installed, and leaves out the ones that ask for something it does not allow or cannot check. The dialog groups them by reason, for example: Docker Swarm stacks (they need several servers), apps built from source code on the NAS (only ready-made images are allowed), apps that need an NVIDIA graphics card (not supported for store apps yet), apps that read extra files next to their compose file, or settings the store does not describe. The other apps of the store work normally. Apps that ask for a lot of power (privileged mode, the Docker socket, folders outside `/srv/strata`) are not rejected: you approve each of these when you install them.

## Family apps

### Why can't I uninstall Files?

Files, the Storage Manager, the Control Panel, Backup, the Task Manager, the Logs, Help and the App Center itself are the core of StrataOS: the NAS cannot work without them, so the App Center lists them under **Installed** and **System** with **Built in** and only an **Open** button. Everything else that StrataOS offers (Photos, Videos, Agenda, Notes, Budget, Recipes…) is an app you can install, disable or uninstall in the App Center.

### Disable or uninstall: what is the difference?

**Disable** (the "…" button of an installed app) keeps the app and everything in it: it leaves the menus of the users and stops its reminders and background work, and **Enable** brings it back at once. **Uninstall** removes it for everyone, administrators too: it leaves every menu, desktop and widget, and its pages answer "app not installed". Its data is kept unless you tick **Also delete its data** (your password is asked again); installing it again finds what you kept. Uninstalling Photos, Videos, Music or Downloads never deletes the files in your shared folders.

### I upgraded and all the apps are still there. On a friend's new NAS there are fewer.

An upgraded NAS keeps every app it had (an app you had turned off stays installed and disabled). A new NAS starts with a few everyday apps (Photos, Family albums, Videos, Music, Agenda, Notes, Lists); the others wait in the App Center, and **Recommended to start** installs the usual ones in one click.

### Can a recipe I imported from a website be shared?

Yes: an imported recipe is yours and private, like one you wrote. Share it from the recipe (the share button) with people or a group of the NAS. It stays on your NAS: the site is only read once, when you import it.

### Can the babysitter use the NAS with her guest pass?

No. A guest pass opens one page only: the Wi-Fi, the instructions and the contacts you chose, until its end. It is not an account: it gives no access to the files, photos or settings of the NAS. If the hotspot of the NAS is given, put it in guest mode (Network → Wi-Fi) so that its users only reach the Internet.

### Why does a guest's phone not open the link or QR code I gave?

Most often the phone is not on your Wi-Fi: without an Internet address for the NAS, links only open at home (the window that shows the code says so). Join the Wi-Fi first, then open the page. To make links work everywhere, an administrator can set up **Remote access**. A phone on the NAS hotspot in guest mode cannot open the page either: it only gets the Internet.

### Why does a site I follow in News show only titles?

Some sites put only the title, or a few lines, in their news feed, to bring readers to their pages. **Open on the site** (or "Read the whole article on the site") opens the full article. If a feed shows a warning sign, the NAS could not fetch it the last time: the feed's ⋮ tells why, and the NAS tries again by itself.

### Why does someone see only the name of a meal in the shared meal plan?

Sharing a meal plan does not share its recipes. When a meal is a recipe that person cannot read, they see its name but not the recipe, and its ingredients are not counted in their shopping list. Share the recipe with them (or with the family's group) from the Recipes app.

### Will automatic subtitles slow my NAS down?

No. The subtitles and transcripts made in the background (Settings → General → Speech to text) are done one file at a time at the lowest priority, and only when the NAS is idle: the work pauses while someone watches a converted film, during a backup or another task, when the processor is busy and while the NAS runs on battery, then continues where it stopped. Everything stays on the NAS: no audio is sent to the Internet. In advanced mode you can also limit it to night hours and to a number of processor threads.

## TV box

### Why does Netflix not play in 4K (or HD) on the TV of the NAS?

Netflix, Prime Video, Disney+ and the other paid services protect their videos with Google's **Widevine** module. StrataOS downloads it from Google when you turn on **protected video** (Settings → General → HDMI output (TV)). On Linux, these services only give a browser their lowest protection level, so they play at **720p at most**, sometimes less, never in 4K or HDR: it is a choice of the services, not something StrataOS can change. Without Widevine they do not play at all, and on arm64 boards other than the Raspberry Pi there is no Widevine. YouTube, Twitch, the TV channels, Kodi and your own films (Media) are not limited.

### Do I need Widevine?

Only for the paid streaming services above. Turn it on in Settings → General → HDMI output (TV) → **Turn on protected video**: it is downloaded from Google onto the NAS (checked against the size and SHA-256 Google announces) and checked every week for a newer version.

### Can I install Kodi, VLC, Moonlight or Spotify on the TV of the NAS?

Yes, from Flathub: Settings → General → **Apps from Flathub**. Install the component once, then the apps you want (or from the TV: **Add apps**, *Apps from Flathub*). Every app and update is checked against Flathub's signing key, apps update by themselves every day, and each one says what it can access before you install it. Closed-source apps are marked *Proprietary*. In simple mode only the StrataOS list can be installed; advanced mode can search all of Flathub. Server apps (Jellyfin, Nextcloud…) stay in the App Center.

### I plugged a TV into the NAS: what do I have to set up?

Almost nothing. The NAS finds the TV, chooses the right picture and finds the remote (the TV's own through HDMI-CEC, an infrared, USB or Bluetooth remote, a gamepad). It tells the administrators; in Settings → General → **HDMI output (TV)**, press **Set up the TV mode** and choose whose films, photos and music the TV shows. A Bluetooth remote or gamepad can be paired from the TV itself (**Remotes and gamepads**).

### Can my children use the TV of the NAS on their own?

Yes: add **family profiles** (Settings → General → Family profiles on the TV). A kids profile only shows the films and series certified for its age and the apps you chose, has no app store, and can have a daily screen time. Lock the adult profiles with a 4-digit PIN so a child cannot open them.

### Can I put the family's day on the TV or on a tablet in the kitchen?

Yes: the **Family dashboard** shows the time, the weather, today's agenda, the shopping list and the tasks of the day, a slideshow of the family albums and whether the NAS is fine. On the TV, choose it in the menu; for a wall tablet, open the Family dashboard page, click **Wall tablet** and open the link it makes on the tablet. The link opens only the dashboard, and only what your account may see; remove it from the same page if the tablet is lost.

### Does the people and vehicles detection send my camera pictures anywhere?

No. The model runs on the NAS itself, in a sandboxed process; it only says "person", "car", "dog"… and where they are in the picture. The pictures go only where your notifications go (e-mail, phone…), as before.

### Does the face recognition of the cameras send faces anywhere, or learn on its own?

No. It is off until an administrator turns it on, then only for the cameras chosen, and runs on the NAS. It only knows the people you name; the faces are kept on the NAS (not in the backups) and used for the camera alerts only, never by Photos or the search. Turning it off for a camera deletes the faces learned from it, turning it off in Surveillance → Detection and alerts deletes them all. A name you give can appear in your notifications ("Alice in front of camera Door").

### How do I get "someone at the door" only at night?

Surveillance → **Detection and alerts** → **Add a rule** (or **Someone at the door at night**): people, the door camera, a zone drawn around the door, from 22:00 to 07:00. Once a camera has a rule, it only warns you when a rule matches; the other events stay on its timeline.

### The Music app shows no songs, or names them after their files. Why?

Music reads the shared folder named **Music** (or the folders an administrator chose in its ⚙ settings), and each account only sees the songs of the folders it may open in Files: check that the folder exists and that the account has access to it. New songs appear within a few hours, or at once with **Scan the library now**. Without the media tools the titles come from the file and folder names ("Artist/Album/01 - Title.mp3"): install them from the same settings to read the real titles and covers.

### Can I print my family tree over many generations?

Yes. In **Family tree**, open the tree, then the **Generations** tab: choose how many generations above and below, then **Print**. Pick A4 or A3 and landscape or portrait; "Save as PDF" in the print window makes a file. Keep **To share (recommended)** ticked for a chart given to others: the people who may still be alive then show only their surname.

### Does the music stop when I open another page?

No. Once a song plays, a small player stays at the bottom of every page (in the desktop mode, in the taskbar) until you press **×**. On a phone the lock screen controls it too; a video that starts with sound pauses it.

## Security

### How do I protect the NAS?

- One account per person, administrators with two-factor authentication (an authenticator app, a passkey or a security key). Settings → Two-factor authentication for administrators can require it.
- The **security advisor** (Control Panel → Security advisor), which scores the settings and fixes the safe ones in one click.
- Notifications turned on, so you hear about a failing disk or a blocked attack.
- Snapshots on Btrfs or ZFS, locked if you want them safe from ransomware, and backups off the NAS.
- Ransomware protection with trap files, the antivirus and address blocking (Antivirus and Address blocking pages).
- Updates installed regularly.

### Can the NAS limit my children's Internet time?

Yes, for the devices connected to the NAS's WiFi hotspot: **Parental control** sets bedtime slots, a pause button and a family filter per device. The NAS is not your Internet box, so a device on the box's WiFi, on mobile data or behind a VPN is out of its reach: see the guide (Power, hardware and network) for the details and the limits.

### Why doesn't my security key or passkey work?

Browsers only allow security keys and passkeys on a secure page: open the NAS **by its name over HTTPS** with a certificate the browser accepts (for example `https://strataos.local:7443` or your own domain), not `http://` and not its IP address. A key or passkey also only works on the name it was registered on. The sign-in page says when the address is the problem. Register two keys and keep the recovery codes StrataOS gives you somewhere safe.

### Can people sign in with our company or home accounts (OpenID Connect)?

Yes. Settings → **Sign-in with an identity provider** adds an OpenID Connect provider (Authentik, Keycloak, Authelia, Google Workspace, Microsoft Entra ID…): a "Sign in with …" button appears on the sign-in page. StrataOS can create the accounts at the first sign-in, give the administrator role to a group, map groups, and trust the provider's second factor. The local password sign-in always stays, so an administrator can get in when the provider is down. Accounts created this way have no password until their owner sets one, which they need for SMB and the apps. Active Directory and LDAP directories are set in Settings → Domain / LDAP.

### How can someone get an account without me typing their password?

Send them an invitation link: Users and groups → **Add** → **Invite with a link**. They choose their own login name and password; you choose how long the link works, for how many accounts, their groups, and whether you approve each account yourself (you then get a notification and answer in the **Invitations** tab). The link is shown only once and can be revoked at any time. From outside your home it works only if remote access is set up.

### Can I make passwords stronger, or have them changed from time to time?

Yes, in Users and groups → **Advanced**: a minimum length, refusing common passwords and passwords that contain the login name, a mix of kinds of characters, and an optional expiry. The rules apply to new passwords only: nobody is locked out when you turn them on. Expiry is off by default, because changing passwords often does not make them safer; a long password that is not used anywhere else does. When a new password is due, the person changes it on the web interface first: until then a new phone or computer app cannot be paired, while the apps already paired and the shared folders keep working.

### Does StrataOS send data anywhere?

StrataOS has no telemetry. It contacts its update repository and the Debian mirrors, the Docker registries of the apps you install, and the services you configure (notifications, cloud storage, remote access, Let's Encrypt). Remote access looks up your public address with a public service, and your browser loads the App Center icons from a public CDN.

### Can an administrator read my emergency vault?

Not in the interface: the emergency vault has no administrator view, and it is encrypted on the NAS. An administrator can only turn the app off (the vaults are kept). Someone with full control of the NAS system (root) could, in theory, read the key that the NAS uses to open the vaults by itself at the end of a delay: choose administrators you trust, as for the rest of your files.

### I found a security issue.

Please don't open a public issue: report it privately (see [Contributing and security](../SECURITY.md)).

## Assistant (AI)

### Can I sign in to the assistant with my Mistral, DeepSeek, Kimi or Claude account?

No: none of them offers a sign-in that an app on your own NAS can use with your account, so StrataOS uses an API key. Settings → **Assistant (AI)** → *Add a provider in one click*: choose the provider, open *Where do I get a key?*, create a key, paste it and click **Test the key**. If it is refused, the message says why (incomplete or expired key, no credit left…). The API is often paid separately from a chat subscription. Only a ChatGPT account can be connected, and only experimentally (see the [user guide](GUIDE.md)).

## Reporting bugs

### How do I report a bug?

Open an issue on GitHub with the **Bug report** form. Include the StrataOS version (Updates page), how it was installed (ISO, Raspberry Pi image or package), what you did and what happened. The service logs help a lot: `journalctl -u strata -n 200` on the NAS.

### StrataOS works on my hardware. Should I tell you?

Yes, please: a [hardware report](https://github.com/Nathplay15/StrataOS/issues/new?template=hardware_report.yml) tells others what works, even when everything does.
