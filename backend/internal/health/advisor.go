package health

import (
	"fmt"
	"slices"
	"strataos/internal/i18n"
	"strings"
	"time"

	"strataos/internal/protect"
	"strataos/internal/store"
)

// Facts is what the security advisor knows about the NAS, gathered by the
// API (internal/api/h_health.go). Unknown facts keep their zero value and
// the matching check stays silent.
type Facts struct {
	AdminsNo2FA []string // enabled local administrators without TOTP or passkey

	SSHActive    bool
	SSHPassword  bool   // PasswordAuthentication yes
	SSHRootLogin string // PermitRootLogin value ("" = unknown)
	SFTPOn       bool   // the SFTP file service (its users sign in over SSH)

	SMBMinProto  string
	GuestShares  []string // SMB shares open to guests (read and write)
	EveryoneRW   []string // shares every user can write to
	HasSMBShares bool

	// Exposure lists what is reachable from the Internet (app domains,
	// Cloudflare tunnel, DDNS name, VPN server…).
	Exposure []string
	// Tailscale: the NAS is signed in to Tailscale (reachable from the
	// devices of the account, not from the whole Internet).
	Tailscale    bool
	CertProblems []string // domains without a valid certificate

	SecurityUpdates bool   // Debian security updates installed automatically
	StrataUpdate    string // StrataOS version waiting ("" = none)
	SystemUpdates   int    // other system updates waiting
	UpdatesKnown    bool   // the package lists could be read

	GuardOn  bool
	RansomOn bool

	Backups []BackupFact // enabled backup and cloud sync tasks
	// DisabledBackups names the backup and cloud sync tasks that exist but
	// are disabled.
	DisabledBackups []string

	// Rule321 is where the copies stand (nil: unknown); RestoreFailed lists
	// the backups whose last restore test failed; RestoreTestOff: the monthly
	// tests are turned off while some backup could be tested.
	Rule321        *protect.Rule321
	RestoreFailed  []string
	RestoreTestOff bool

	RestoreSupported bool
	RestoreWhy       string

	// Datastores: backup repositories and their integrity checks.
	Datastores []DatastoreFact

	FailingDisks []string
	WeakDisks    []string
	// DoomedDisks: the disks whose counters grow on their own, with their
	// doubling forecast in days ("~N"). The smallest forecast warns first.
	DoomedDisks []string
	// SystemDisk: redundancy and health of the system disk (nil: unknown).
	SystemDisk *SystemDiskFact

	NTP *bool // automatic time synchronization (nil: unknown)

	Privileged []string // running containers with --privileged
	HostNet    []string // running containers on the host network

	NotifyConfigured bool

	// UnsafeClones: linked clones of VMs that are not templates (made by
	// StrataOS up to 0.12.0), as "clone (source)".
	UnsafeClones []string

	Now time.Time
}

// SystemDiskFact is the state of the disk(s) of the operating system.
type SystemDiskFact struct {
	Mirrored bool     // on mdadm RAID 1
	Degraded bool     // a disk of the mirror is missing or failed
	Failing  bool     // a system disk fails its SMART health check
	Weak     []string // SMART warnings of the system disk(s)
}

// DatastoreFact is a backup repository.
type DatastoreFact struct {
	Name       string
	Created    time.Time
	LastOK     time.Time // last successful check (zero: never)
	LastFailed bool      // the last check failed
	Off        bool      // scheduled checks are off
}

// BackupFact is a backup or cloud sync task.
type BackupFact struct {
	Name       string
	LastOK     time.Time // last success (zero: never)
	LastFailed bool      // the last run failed
	Interval   time.Duration
}

// Severity weights of the score (out of 100).
var weight = map[string]int{"high": 20, "medium": 8, "low": 3}

// Score is 100 minus the weight of each item not ignored.
func Score(items []store.AdvisorItem) int {
	s := 100
	for _, it := range items {
		if !it.Ignored {
			s -= weight[it.Severity]
		}
	}
	return max(s, 0)
}

func list(names []string) string {
	l := slices.Clone(names)
	slices.Sort(l)
	if len(l) > 5 {
		return strings.Join(l[:5], ", ") + fmt.Sprintf(" (+%d)", len(l)-5)
	}
	return strings.Join(l, ", ")
}

// Advise evaluates the checks. ignored lists the item IDs to mark ignored.
func Advise(f Facts, ignored []string) []store.AdvisorItem {
	var out []store.AdvisorItem
	add := func(id, sev, title, detail, fix, link string) {
		out = append(out, store.AdvisorItem{ID: id, Severity: sev, Title: title, Detail: detail, Fix: fix, Link: link, Ignored: slices.Contains(ignored, id)})
	}
	exposed := len(f.Exposure) > 0

	if len(f.AdminsNo2FA) > 0 {
		// Important when the NAS is reachable from outside; at home only,
		// recommended (no red label on a new NAS).
		sev := "medium"
		if exposed || f.Tailscale {
			sev = "high"
		}
		add("admin-2fa", sev, sub("Administrators without two-factor authentication: {0}", list(f.AdminsNo2FA)),
			"A stolen or guessed password is enough to take over the NAS. Each administrator should turn on two-factor authentication or add a passkey from the account menu (top right).", "", "/system/settings#settings-2fa")
	}
	if f.SSHActive && f.SSHRootLogin == "yes" {
		add("ssh-root", "high", "SSH accepts the root account with a password",
			"root is the first account attackers try. The fix keeps root sign-ins with a key only (PermitRootLogin prohibit-password); administrators still use their own account or the web terminal.", "ssh-root", "/system/services")
	}
	if f.SSHActive && f.SSHPassword {
		if f.SFTPOn {
			add("ssh-password", "low", "SSH accepts passwords",
				"Passwords can be guessed by brute force over SSH, the command-line access for experts. The SFTP file service needs it with passwords: keep it, address blocking slows guessing down.", "", "/system/services")
		} else {
			add("ssh-password", "low", "SSH accepts passwords",
				"Passwords can be guessed by brute force over SSH, the command-line access for experts. If nobody uses it, turn it off: the web interface and its terminal keep working. Address blocking slows guessing down.", "ssh-off", "/system/services")
		}
	}
	if f.SMBMinProto == "SMB2" {
		add("smb-proto", "low", "SMB accepts the old SMB 2.0 protocol",
			"SMB 2.0 lacks the protections of later versions. Every system since Windows 7 and macOS 10.9 speaks SMB 2.1 or newer: the fix sets the minimum to SMB 2.1.", "smb-proto", "/system/settings#settings-smb")
	}
	if len(f.GuestShares) > 0 {
		add("smb-guest", "high", sub("Shared folders open to guests: {0}", list(f.GuestShares)),
			"Anyone on the network can read, change and delete these files without a password, including a virus on any computer. Turn guest access off in the folder settings unless it is really needed.", "", "/shares")
	}
	if len(f.EveryoneRW) > 0 {
		add("share-everyone", "low", sub("Shared folders every user can modify: {0}", list(f.EveryoneRW)),
			"Ransomware on the computer of any user can encrypt these folders. Give write access only to those who need it, and keep snapshots.", "", "/shares")
	}
	if exposed {
		add("exposure", "info", sub("Reachable from the Internet: {0}", list(f.Exposure)),
			"This is fine when it is wanted. Keep two-factor authentication, address blocking and updates on, and prefer a VPN or Tailscale to opening ports.", "", "/system/remote")
	}
	if len(f.CertProblems) > 0 {
		add("certificate", "medium", sub("No valid certificate for: {0}", list(f.CertProblems)),
			"Browsers show a warning and the connection can be intercepted without anyone noticing. Check that the domain points to this NAS and that port 80 reaches it for Let's Encrypt.", "", "/system/remote")
	}
	if !f.SecurityUpdates {
		add("security-updates", "medium", "Automatic security updates are off",
			"Debian publishes security fixes several times a month. The fix installs them automatically in the maintenance window (3 AM by default), with a restore point first.", "security-updates", "/system/updates")
	}
	if f.StrataUpdate != "" {
		add("strata-update", "medium", sub("StrataOS {0} is available", f.StrataUpdate),
			"New versions fix bugs and security problems. Read the release notes and update from Updates.", "", "/system/updates")
	}
	if f.UpdatesKnown && f.SystemUpdates > 0 {
		add("system-updates", "low", sub(i18n.Plural(f.SystemUpdates, "{0} system update waiting", "{0} system updates waiting"), f.SystemUpdates),
			"Install them from Updates, or let the maintenance window do it.", "", "/system/updates")
	}
	if !f.GuardOn {
		sev := "medium"
		if exposed {
			sev = "high"
		}
		add("guard", sev, "Address blocking is off",
			"Without it, an attacker can try passwords endlessly. The fix blocks an address for an hour after 5 failed sign-ins in 10 minutes, never the local network.", "guard", "/system/guard")
	}
	if !f.RansomOn && f.HasSMBShares {
		add("ransomware", "medium", "Ransomware protection is off",
			"It spots mass renames and deletions over SMB and alerts you (it can also block the account) before everything is encrypted. The fix turns it on with the default threshold.", "ransomware", "/system/antivirus")
	}
	if len(f.Backups) == 0 && len(f.DisabledBackups) > 0 {
		// Same id as below: ignoring one ignores the other.
		add("backup-none", "high", "No active backup task",
			sub("Backup tasks exist but they are all disabled, so nothing is backed up: {0}. Enable one in Backup or Cloud sync.", list(f.DisabledBackups)), "", "/backup")
	} else if len(f.Backups) == 0 {
		add("backup-none", "high", "No backup task",
			"RAID and snapshots do not protect against theft, fire, ransomware or a mistake on the whole NAS. Back up to another disk, another NAS or the cloud.", "", "/backup")
	} else {
		var failed, old []string
		for _, b := range f.Backups {
			switch {
			case b.LastFailed:
				failed = append(failed, b.Name)
			case b.Interval > 0 && !b.LastOK.IsZero() && f.Now.Sub(b.LastOK) > 2*b.Interval+24*time.Hour:
				old = append(old, b.Name)
			}
		}
		if len(failed) > 0 {
			add("backup-failed", "high", sub("Last backup failed: {0}", list(failed)),
				"Open the task history to see why (destination full or unreachable, password changed…) and run it again.", "", "/backup")
		}
		if len(old) > 0 {
			add("backup-old", "medium", sub("Backups that have not succeeded for a while: {0}", list(old)),
				"The last success is older than twice the task interval. Check that the task is enabled and that its destination is reachable.", "", "/backup")
		}
		if r := f.Rule321; r != nil && !r.OK {
			add("backup-321", "medium", sub("Backups do not follow the 3-2-1 rule: {0} copies, {1} media, {2} off-site", r.Copies, r.Media, r.Offsite),
				"Keep 3 copies of your data (the original counts), on 2 different media (the NAS and a USB disk, another NAS or the cloud), 1 of them off-site so that theft, fire or ransomware cannot reach all of them. Backup shows where you stand and helps add an off-site copy.", "", "/backup")
		}
	}
	if len(f.RestoreFailed) > 0 {
		add("restore-test-failed", "high", sub("Restore test failed: {0}", list(f.RestoreFailed)),
			"A sample of files could not be restored intact from these backups: they may not save you when needed. Open the task to see why, run the backup again, then the restore test.", "", "/backup")
	}
	var dsFailed, dsUnchecked []string
	for _, d := range f.Datastores {
		switch {
		case d.LastFailed:
			dsFailed = append(dsFailed, d.Name)
		case d.Off || (d.LastOK.IsZero() && f.Now.Sub(d.Created) > 48*time.Hour) || (!d.LastOK.IsZero() && f.Now.Sub(d.LastOK) > 35*24*time.Hour):
			dsUnchecked = append(dsUnchecked, d.Name)
		}
	}
	if len(dsFailed) > 0 {
		add("datastore-verify-failed", "high", sub("Backup repository check failed: {0}", list(dsFailed)),
			"Some data of these repositories could not be read back intact: the backups that use it may not restore. Backup → Backup repositories shows the damaged files and the snapshots concerned; run the backups again, then check again.", "", "/backup")
	}
	if len(dsUnchecked) > 0 {
		add("datastore-unverified", "medium", sub("Backup repository not checked: {0}", list(dsUnchecked)),
			"Nobody knows whether these backups can still be read: a disk or a server can damage them silently. Turn the scheduled check on, or run Verify now in Backup → Backup repositories.", "", "/backup")
	}
	if f.RestoreTestOff {
		add("restore-test-off", "low", "Monthly restore tests are off",
			"A backup that cannot be restored is worth nothing, and nobody finds out until the day it is needed. Turn the monthly restore test back on in Backup.", "", "/backup")
	}
	if !f.RestoreSupported {
		add("restore-points", "low", "System restore points are unavailable",
			sub("An update that goes wrong cannot be undone in one click ({0}).", f.RestoreWhy), "", "/system/updates")
	}
	if len(f.FailingDisks) > 0 {
		add("disk-failing", "high", sub("Failing disks: {0}", list(f.FailingDisks)),
			"The disk fails its own SMART health check: replace it now and check your backups.", "", "/storage/disks")
	}
	if len(f.WeakDisks) > 0 {
		add("disk-weak", "medium", sub("Disks showing signs of wear: {0}", list(f.WeakDisks)),
			"Their SMART counters (reallocated sectors, errors, wear) are not zero. Watch the trend in Disks → SMART → History and plan their replacement.", "", "/storage/disks")
	}
	if len(f.DoomedDisks) > 0 {
		add("disk-forecast", "medium", sub("Disks likely to fail: {0}", list(f.DoomedDisks)),
			"Their counters (reallocated sectors, unreadable sectors) grow on their own: dead sectors never heal. Disks → SMART → History shows the prediction; replace the disk with the shortest time left and check that the backups still restore.", "", "/storage/disks")
	}
	if sd := f.SystemDisk; sd != nil {
		const link = "/storage/disks#system-disk"
		switch {
		case sd.Mirrored && sd.Degraded:
			add("system-disk", "high", "The system mirror is degraded",
				"The operating system runs from one disk only: if it fails too, the NAS no longer starts. Replace the missing or failed disk (Storage → Disks → System disk).", "", link)
		case sd.Failing && !sd.Mirrored:
			add("system-disk", "high", "The system disk is failing and has no mirror",
				"The NAS stops starting the day this disk dies. Move the system to a new disk now (Storage → Disks → System disk), and export a system backup.", "", link)
		case len(sd.Weak) > 0 && !sd.Mirrored:
			add("system-disk", "medium", sub("The system disk shows signs of wear and has no mirror ({0})", list(sd.Weak)),
				"Plan its replacement: mirror it onto a second disk, or move the system to a new disk (Storage → Disks → System disk).", "", link)
		case !sd.Mirrored:
			add("system-disk", "low", "The system disk has no redundancy",
				"If it fails, the NAS no longer starts until the system is reinstalled (the data volumes are not affected). Mirror it onto a second disk, or at least keep a system backup and a configuration export (Storage → Disks → System disk).", "", link)
		}
	}
	if f.NTP != nil && !*f.NTP {
		add("ntp", "low", "Time synchronization is off",
			"A wrong clock breaks certificates, two-factor codes and the order of the logs. The fix turns NTP synchronization on.", "ntp", "/system/settings#settings-time")
	}
	if !f.NotifyConfigured {
		add("notify", "medium", "No notification channel",
			"Nobody is told when a disk fails or a backup stops. Set up e-mail, Telegram, ntfy or the mobile app in Settings.", "", "/system/settings#settings-email")
	}
	if len(f.Privileged) > 0 {
		add("docker-privileged", "info", sub("Privileged containers: {0}", list(f.Privileged)),
			"A privileged container has full access to the NAS: a flaw in it compromises everything. Keep it only if the application needs it.", "", "/docker/containers")
	}
	if len(f.HostNet) > 0 {
		add("docker-hostnet", "info", sub("Containers on the host network: {0}", list(f.HostNet)),
			"They can listen on any port of the NAS and see its network traffic. Usual for some apps (Home Assistant, Plex…); otherwise prefer a bridge network.", "", "/docker/containers")
	}
	if len(f.UnsafeClones) > 0 {
		add("vm-linked-clone", "medium", sub("Linked clones of VMs that are not templates: {0}", list(f.UnsafeClones)),
			"These VMs read the disks of another VM. Starting that VM, taking a snapshot of it or backing it up while it runs changes those disks and silently corrupts the clones. Keep it shut down and convert it into a template, or replace each clone with a full copy.", "", "/vms")
	}
	order := map[string]int{"high": 0, "medium": 1, "low": 2, "info": 3}
	slices.SortStableFunc(out, func(a, b store.AdvisorItem) int { return order[a.Severity] - order[b.Severity] })
	return out
}

// AdvisorNews tells what deserves a notification after a run: a lower score
// or a high-severity item that was not there (or was ignored) before.
func AdvisorNews(prev *store.AdvisorRun, cur store.AdvisorRun) (string, bool) {
	known := map[string]bool{}
	if prev != nil {
		for _, it := range prev.Items {
			if it.Severity == "high" && !it.Ignored {
				known[it.ID] = true
			}
		}
	}
	var lines []string
	for _, it := range cur.Items {
		if it.Severity == "high" && !it.Ignored && !known[it.ID] {
			lines = append(lines, "• "+it.Title)
		}
	}
	dropped := prev != nil && cur.Score < prev.Score
	if !dropped && len(lines) == 0 {
		return "", false
	}
	head := sub("Security score: {0}/100", cur.Score)
	if dropped {
		head = sub("Security score: {0}/100 (was {1})", cur.Score, prev.Score)
	}
	if len(lines) > 0 {
		head += "\nNew important items:\n" + strings.Join(lines, "\n")
	}
	return head + "\nDetails in Security advisor", true
}
