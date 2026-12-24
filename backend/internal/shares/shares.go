// Package shares renders Samba and NFS configuration from StrataOS shares.
package shares

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"strataos/internal/accounts"
	"strataos/internal/crypt"
	"strataos/internal/storage"
	"strataos/internal/store"
	"strataos/internal/sys"
)

const (
	smbConf       = "/etc/samba/smb.conf"
	smbSharesConf = "/etc/samba/strata-shares.conf"
	nfsExports    = "/etc/exports.d/strata.exports"
)

// ValidatePath ensures a share lives inside a StrataOS volume.
func ValidatePath(p string) (string, error) {
	clean := filepath.Clean(p)
	if !strings.HasPrefix(clean, "/srv/strata/") {
		return "", fmt.Errorf("shares must live under /srv/strata (inside a volume)")
	}
	// Quotes and line breaks would break smb.conf/exports lines, a trailing "\\"
	// continues an smb.conf line, and Samba expands %-variables in "path".
	if strings.ContainsAny(clean, "\n\r\"\\%") {
		return "", fmt.Errorf("invalid path (quotes, backslashes and %% are not allowed)")
	}
	return clean, nil
}

var (
	nfsClientRe  = regexp.MustCompile(`^[A-Za-z0-9*?.:\[\]_@/][A-Za-z0-9*?.:\[\]_@/-]{0,254}$`)
	nfsOptionsRe = regexp.MustCompile(`^[A-Za-z0-9_=:.,/@-]{0,512}$`)
)

// nfsClientsOpts returns the clients and options of an NFS export. With no
// client given the export is wildcard ("*"): read-only by default, because NFS
// in AUTH_SYS trusts the UIDs the clients claim — a wildcard write export
// would let any host on the network write as any user. The administrator sets
// explicit clients (and rw in the options) to allow writing.
func nfsClientsOpts(sh *store.Share) ([]string, string) {
	clients := strings.Fields(strings.ReplaceAll(sh.NFSClients, ",", " "))
	wildcard := len(clients) == 0
	if wildcard {
		clients = []string{"*"}
	}
	for _, c := range clients {
		if c == "*" {
			wildcard = true
		}
	}
	opts := sh.NFSOptions
	if opts == "" {
		opts = "rw,sync,no_subtree_check,root_squash"
		if wildcard {
			opts = "ro,sync,no_subtree_check,root_squash"
		}
	}
	has := func(want string) bool {
		for _, o := range strings.Split(opts, ",") {
			if o == want {
				return true
			}
		}
		return false
	}
	// NFS exports read-write when neither ro nor rw is given: explicit options
	// such as "sync,root_squash" must not silently turn a wildcard (or a
	// frozen/full) export writable. Only an explicit rw opts in.
	if (wildcard || sh.ReadOnly()) && !has("rw") && !has("ro") {
		opts = "ro," + opts
	}
	if sh.ReadOnly() {
		opts = strings.Replace(","+opts+",", ",rw,", ",ro,", 1)
		opts = strings.Trim(opts, ",")
	}
	return clients, opts
}

// ValidateNFS checks the client list and option string of an NFS export. Both
// are written to /etc/exports.d: a client starting with "-" sets default options,
// and parentheses, quotes, spaces or line breaks would add exports of their own.
func ValidateNFS(clients, options string) error {
	for _, c := range strings.Fields(strings.ReplaceAll(clients, ",", " ")) {
		if !nfsClientRe.MatchString(c) {
			return fmt.Errorf("invalid NFS client %q", c)
		}
	}
	if !nfsOptionsRe.MatchString(options) || strings.HasPrefix(options, "-") {
		return fmt.Errorf("invalid NFS options %q", options)
	}
	return nil
}

// noSymlinkBelow checks that no existing component of p under /srv/strata is a
// symlink: users can create symlinks inside shares, and the root daemon must
// never re-permission whatever such a link points to.
func noSymlinkBelow(p string) error {
	cur := "/srv/strata"
	for _, part := range strings.Split(strings.TrimPrefix(p, cur+"/"), "/") {
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s is a symbolic link: choose a real folder for the share", cur)
		}
	}
	return nil
}

// Prepare creates the share directory and applies permissions matching the share:
// the owning group (every StrataOS user) gets read-only access when no explicit
// permission is set and no access otherwise; named ACL entries grant the rest.
// This makes NFS and SSH honour the same rules Samba enforces.
func Prepare(sh *store.Share) error {
	if err := noSymlinkBelow(sh.Path); err != nil {
		return err
	}
	if err := os.MkdirAll(sh.Path, 0o775); err != nil {
		return err
	}
	// Work on a file descriptor opened without following symlinks, so a component
	// swapped for a link after the check above cannot redirect the changes.
	if err := noSymlinkBelow(sh.Path); err != nil {
		return err
	}
	fd, err := syscall.Open(sh.Path, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("open share folder: %w", err)
	}
	f := os.NewFile(uintptr(fd), sh.Path)
	defer f.Close()
	if g, err := user.LookupGroup(accounts.BaseGroup); err == nil {
		if gid, err := strconv.Atoi(g.Gid); err == nil {
			_ = f.Chown(-1, gid)
		}
	}
	groupBits := "---"
	if len(sh.Permissions) == 0 {
		groupBits = "r-x"
	}
	other := "---"
	if sh.Guest {
		other = "rwx"
		if sh.ReadOnly() {
			// Frozen (ransomware protection) or over quota: the guest may
			// still read, but the POSIX "other" entry must not stay writable.
			other = "r-x"
		}
	}
	if !sys.Has("setfacl") {
		mode := os.FileMode(0o700) | os.ModeSetgid
		if groupBits != "---" {
			mode |= 0o050
		}
		if sh.Guest {
			mode |= 0o007
			if sh.ReadOnly() {
				mode &^= 0o002
				mode |= 0o005
			}
		}
		return f.Chmod(mode)
	}
	_ = f.Chmod(0o770 | os.ModeSetgid)
	specs := []string{"u::rwx", "g::" + groupBits, "o::" + other, "d:u::rwx", "d:g::" + groupBits, "d:o::" + other}
	for who, perm := range sh.Permissions {
		bits := "---"
		if perm == "rw" && sh.ReadOnly() {
			perm = "ro"
		}
		switch perm {
		case "rw":
			bits = "rwx"
		case "ro":
			bits = "r-x"
		}
		kind, name := "u", who
		if strings.HasPrefix(who, "@") {
			kind, name = "g", who[1:]
		}
		// Domain accounts exist only while the NAS is in the domain: an unknown
		// name would make setfacl reject every entry.
		if strings.Contains(name, `\`) && !resolvable(kind, name) {
			continue
		}
		specs = append(specs, fmt.Sprintf("%s:%s:%s", kind, name, bits), fmt.Sprintf("d:%s:%s:%s", kind, name, bits))
	}
	// Virtual machines may keep their disks or ISO images in a share: QEMU's
	// account may cross the share root (search only, it cannot list it).
	if _, err := user.Lookup("libvirt-qemu"); err == nil {
		specs = append(specs, "u:libvirt-qemu:--x")
	}
	specs = append(specs, "m::rwx", "d:m::rwx")
	// setfacl gets the already-open directory through /proc, never the raw path.
	byFD := fmt.Sprintf("/proc/%d/fd/%d", os.Getpid(), f.Fd())
	if _, err := sys.Run("setfacl", "-b", "-k", "--", byFD); err != nil {
		return err
	}
	_, err = sys.Run("setfacl", "-m", strings.Join(specs, ","), "--", byFD)
	return err
}

// maxFreezeEntries bounds RemoveOtherWrite: a frozen share is an emergency,
// and walking an unbounded tree as root must stay predictable. Entries past
// the bound keep their bits and the caller logs the error.
const maxFreezeEntries = 200000

// RemoveOtherWrite strips the POSIX "other" write bit from a share tree
// (root, existing sub-folders and files) when the share becomes read-only
// (frozen or full). Prepare alone only fixes the root and its default ACL,
// so existing sub-folders would keep the inherited other-rwx. The walk is
// descriptor-based and never follows symlinks: a link planted in the share
// cannot redirect the chmod outside. Default ACLs of existing folders are
// fixed too, so files created later in them do not regain other-write.
// Unfreezing deliberately does not restore other-write in the existing
// tree (Prepare restores the root and the default ACL for new files):
// widening permissions back file by file would also widen entries that
// were never writable.
func RemoveOtherWrite(root string) error {
	fd, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("open share folder: %w", err)
	}
	defer unix.Close(fd)
	n := 0
	return stripOtherWrite(fd, &n)
}

func stripOtherWrite(dirfd int, n *int) error {
	var errs []error
	var st unix.Stat_t
	if err := unix.Fstat(dirfd, &st); err == nil {
		if st.Mode&0o002 != 0 {
			if err := unix.Fchmod(dirfd, st.Mode&^0o002); err != nil {
				errs = append(errs, err)
			}
		}
		stripDefaultACLOther(dirfd)
	}
	dup, err := unix.Dup(dirfd)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	f := os.NewFile(uintptr(dup), "share")
	names, err := f.Readdirnames(-1)
	f.Close()
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	for _, name := range names {
		*n++
		if *n > maxFreezeEntries {
			return errors.Join(append(errs, fmt.Errorf("more than %d entries: other-write not stripped everywhere", maxFreezeEntries))...)
		}
		var cst unix.Stat_t
		if err := unix.Fstatat(dirfd, name, &cst, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			continue // vanished meanwhile
		}
		switch cst.Mode & unix.S_IFMT {
		case unix.S_IFDIR:
			cfd, err := unix.Openat(dirfd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			if err := stripOtherWrite(cfd, n); err != nil {
				errs = append(errs, err)
			}
			unix.Close(cfd)
		case unix.S_IFREG:
			if cst.Mode&0o002 == 0 {
				continue
			}
			cfd, err := unix.Openat(dirfd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			if err := unix.Fchmod(cfd, cst.Mode&^0o002); err != nil {
				errs = append(errs, err)
			}
			unix.Close(cfd)
		}
		// Symlinks and special files are left alone.
	}
	return errors.Join(errs...)
}

// stripDefaultACLOther removes write from the "other" entry of a folder's
// default ACL (when it has one), via setfacl on the open descriptor.
func stripDefaultACLOther(dirfd int) {
	if !sys.Has("setfacl") {
		return
	}
	buf := make([]byte, 4096)
	sz, err := unix.Fgetxattr(dirfd, "system.posix_acl_default", buf)
	if err != nil || sz <= 0 {
		return // no default ACL: the chmod above is enough
	}
	perm, ok := aclOtherPerm(buf[:sz])
	if !ok || perm&0o2 == 0 {
		return
	}
	bits := "---"
	for i, c := range "rwx" {
		if (perm&^0o2)&(0o4>>i) != 0 {
			bits = bits[:i] + string(c) + bits[i+1:]
		}
	}
	byFD := fmt.Sprintf("/proc/%d/fd/%d", os.Getpid(), dirfd)
	_, _ = sys.Run("setfacl", "-m", "d:o::"+bits, "--", byFD)
}

// aclOtherPerm reads the ACL_OTHER entry of a posix_acl xattr value:
// a u32 version then entries of {tag u16, perm u16, id u32}, little-endian.
func aclOtherPerm(b []byte) (uint16, bool) {
	const aclOther = 0x20
	if len(b) < 4 {
		return 0, false
	}
	for off := 4; off+8 <= len(b); off += 8 {
		if binary.LittleEndian.Uint16(b[off:]) == aclOther {
			return binary.LittleEndian.Uint16(b[off+2:]), true
		}
	}
	return 0, false
}

func smbList(sh *store.Share, perm string) []string {
	var out []string
	for who, p := range sh.Permissions {
		if p == "rw" && sh.ReadOnly() {
			p = "ro" // full share: read-only for everyone
		}
		if p == perm {
			out = append(out, who)
		}
	}
	sort.Strings(out)
	return out
}

// NetBIOSName is the host name as Windows sees it (upper case, 15 characters).
func NetBIOSName() string {
	h, _ := os.Hostname()
	h, _, _ = strings.Cut(h, ".")
	h = strings.ToUpper(clean(h))
	if len(h) > 15 {
		h = h[:15]
	}
	if h == "" {
		h = "STRATAOS"
	}
	return h
}

// resolvable asks NSS (getent): the static binary's os/user only reads
// /etc/passwd and /etc/group, not winbind or sssd.
func resolvable(kind, name string) bool {
	db := "passwd"
	if kind == "g" {
		db = "group"
	}
	_, err := sys.Run("getent", db, name)
	return err == nil
}

// smbNames formats a user list; domain names (DOMAIN\user, may contain spaces)
// are quoted.
func smbNames(l []string) string {
	out := make([]string, len(l))
	for i, n := range l {
		if strings.ContainsAny(n, " \\") {
			n = `"` + n + `"`
		}
		out[i] = n
	}
	return strings.Join(out, " ")
}

func smbGlobal(set store.Settings, dir store.Directory) string {
	wg := set.Workgroup
	if wg == "" {
		wg = "WORKGROUP"
	}
	ss := set.ServerString
	if ss == "" {
		ss = "StrataOS"
	}
	proto := set.SMBMinProto
	if proto == "" {
		proto = "SMB2_10"
	}
	role := "   server role = standalone server\n"
	netbios := "%h"
	if dir.Type == "ad" && !dir.JoinedAt.IsZero() {
		wg = dir.Workgroup
		// Member of an Active Directory domain: users and groups come from the
		// domain through winbind; their IDs are derived from the RIDs.
		role = fmt.Sprintf(`   security = ads
   realm = %s
   kerberos method = secrets and keytab
   winbind use default domain = no
   winbind enum users = yes
   winbind enum groups = yes
   winbind refresh tickets = yes
   template shell = /usr/sbin/nologin
   template homedir = /nonexistent
   idmap config * : backend = tdb
   idmap config * : range = 3000-7999
   idmap config %s : backend = rid
   idmap config %s : range = 100000-999999
`, dir.Realm, dir.Workgroup, dir.Workgroup)
		if dir.Server != "" {
			role += "   password server = " + clean(dir.Server) + "\n"
		}
		// A domain member needs a literal NetBIOS name: "%h" breaks the join.
		netbios = NetBIOSName()
	}
	return fmt.Sprintf(`# Managed by StrataOS - manual changes will be overwritten.
[global]
   workgroup = %s
   server string = %s
%s   netbios name = %s
   map to guest = Bad User
   guest account = nobody
   passdb backend = tdbsam
   obey pam restrictions = no
   unix password sync = no
   server min protocol = %s
   smb encrypt = if_required
   log file = /var/log/samba/log.%%m
   max log size = 1000
   logging = file
   log level = 1 auth_json_audit:3@/var/log/samba/strata-auth.log
   load printers = no
   printing = bsd
   printcap name = /dev/null
   disable spoolss = yes
   usershare allow guests = no
   ea support = yes
   vfs objects = catia fruit streams_xattr
   fruit:metadata = stream
   fruit:model = MacSamba
   fruit:aapl = yes
   fruit:posix_rename = yes
   fruit:veto_appledouble = no
   fruit:wipe_intentionally_left_blank_rfork = yes
   fruit:delete_empty_adfiles = yes
%s   include = %s
`, wg, ss, role, netbios, proto, spotlightGlobal(set), smbSharesConf)
}

// SpotlightPort is the port of the Spotlight endpoint of the daemon on the
// loopback interface (internal/spotlight.Addr).
const SpotlightPort = 9230

// spotlightGlobal points Samba's Spotlight server at the daemon's
// Elasticsearch-compatible endpoint (internal/spotlight), which answers from
// the full-text index; Samba checks every result against the user's rights.
func spotlightGlobal(set store.Settings) string {
	if set.SpotlightOff {
		return ""
	}
	return fmt.Sprintf(`   spotlight backend = elasticsearch
   elasticsearch:address = 127.0.0.1
   elasticsearch:port = %d
   elasticsearch:index = strataos
   elasticsearch:ignore unknown attribute = yes
   elasticsearch:ignore unknown type = yes
   elasticsearch:max results = 500
`, SpotlightPort)
}

// clean makes a value safe on a single smb.conf line: no line break, no section
// brackets, and no backslash (a trailing one continues the line).
func clean(s string) string {
	return strings.NewReplacer("\n", " ", "\r", " ", "[", "(", "]", ")", "\\", "/").Replace(s)
}

// SkippedError lists shares left out of the generated configuration (the rest was
// applied normally).
type SkippedError []string

func (e SkippedError) Error() string { return strings.Join(e, "; ") }

// Apply rewrites Samba and NFS configuration and reloads both services.
func Apply(st *store.State) error {
	var b strings.Builder
	b.WriteString("# Managed by StrataOS - manual changes will be overwritten.\n")
	var skipped []string
	for _, sh := range st.Shares {
		if !sh.SMB || (sh.Encrypted && !crypt.Mounted(sh.Path)) {
			continue // a locked encrypted share is never published
		}
		// Never publish a share whose folder is (or goes through) a symlink a user
		// could have planted: Samba would serve whatever it points to.
		if err := noSymlinkBelow(sh.Path); err != nil {
			skipped = append(skipped, fmt.Sprintf("share %s not published: %v", sh.Name, err))
			continue
		}
		fmt.Fprintf(&b, "\n[%s]\n", clean(sh.Name))
		fmt.Fprintf(&b, "   path = %s\n", sh.Path)
		if sh.Description != "" {
			fmt.Fprintf(&b, "   comment = %s\n", clean(sh.Description))
		}
		fmt.Fprintf(&b, "   browseable = %s\n", yesno(sh.Browseable))
		rw, ro := smbList(sh, "rw"), smbList(sh, "ro")
		valid := append(append([]string{}, rw...), ro...)
		if sh.Guest {
			b.WriteString("   guest ok = yes\n   read only = " + yesno(sh.ReadOnly()) + "\n")
		} else {
			b.WriteString("   guest ok = no\n")
			if len(valid) == 0 {
				valid = []string{"@" + accounts.BaseGroup}
			}
			b.WriteString("   read only = yes\n")
			fmt.Fprintf(&b, "   valid users = %s\n", smbNames(valid))
			if len(rw) > 0 {
				fmt.Fprintf(&b, "   write list = %s\n", smbNames(rw))
			}
			denied := append(smbList(sh, "none"), st.Ransom.Blocked...)
			if len(denied) > 0 {
				fmt.Fprintf(&b, "   invalid users = %s\n", smbNames(denied))
			}
		}
		b.WriteString("   create mask = 0664\n   directory mask = 2775\n   inherit acls = yes\n   map acl inherit = yes\n")
		if !st.Settings.SpotlightOff {
			b.WriteString("   spotlight = yes\n")
		}
		vfs := []string{"catia", "fruit", "streams_xattr"}
		// Previous versions (Windows) from the snapshots of the volume.
		shadow := storage.ShadowMount(sh.Path)
		if shadow != "" && storage.SyncVersionLinks(shadow) == nil {
			vfs = append([]string{"shadow_copy2"}, vfs...)
		} else {
			shadow = ""
		}
		if sh.RecycleBin {
			vfs = append(vfs, "recycle")
		}
		if st.Ransom.Enabled {
			vfs = append(vfs, "full_audit")
		}
		fmt.Fprintf(&b, "   vfs objects = %s\n", strings.Join(vfs, " "))
		if st.Ransom.Enabled {
			// Renames and deletions go to the journal (identifier smbd_audit),
			// where StrataOS watches for mass encryption.
			b.WriteString("   full_audit:prefix = %u|%I|%S\n   full_audit:success = renameat unlinkat\n   full_audit:failure = none\n   full_audit:facility = LOCAL5\n   full_audit:priority = NOTICE\n")
		}
		if sh.RecycleBin {
			b.WriteString("   recycle:repository = .recycle/%U\n   recycle:keeptree = yes\n   recycle:versions = yes\n   recycle:touch = yes\n   recycle:touch_mtime = yes\n   recycle:exclude = *.tmp,~$*\n")
		}
		if sh.TimeMachine {
			b.WriteString("   fruit:time machine = yes\n")
			if sh.TimeMachineMaxGB > 0 {
				fmt.Fprintf(&b, "   fruit:time machine max size = %d\n", int64(sh.TimeMachineMaxGB*1e9)) // bytes
			}
		}
		var veto []string
		if sh.RecycleBin {
			veto = append(veto, ".recycle")
		}
		if shadow != "" {
			veto = append(veto, storage.VersionsDirName)
		}
		if len(veto) > 0 {
			fmt.Fprintf(&b, "   veto files = /%s/\n   hide files = /%s/\n", strings.Join(veto, "/"), strings.Join(veto, "/"))
		}
		if shadow != "" {
			// A sub-volume snapshotted on its own shows its snapshots, the
			// others those of the whole volume.
			basedir, snapdir := shadow, shadow+"/"+storage.VersionsDirName
			if d := storage.ShareVersionsDir(shadow, sh.Path); d != "" {
				basedir, snapdir = sh.Path, d
			}
			fmt.Fprintf(&b, "   shadow:mountpoint = %s\n   shadow:basedir = %s\n   shadow:snapdir = %s\n   shadow:sort = desc\n   shadow:crossmountpoints = yes\n", shadow, basedir, snapdir)
		}
	}
	if sys.Has("smbd") || dirExists("/etc/samba") {
		_ = os.MkdirAll("/etc/samba", 0o755)
		if err := ensureSmbConf(st.Settings, st.Directory); err != nil {
			return err
		}
		if err := sys.WriteFileAtomic(smbSharesConf, []byte(b.String()), 0o644); err != nil {
			return err
		}
		if sys.Has("testparm") {
			if _, err := sys.Run("testparm", "-s", smbConf); err != nil {
				return fmt.Errorf("invalid Samba configuration: %w", err)
			}
		}
		_, _ = sys.Run("systemctl", "reload-or-restart", "smbd")
	}

	var n strings.Builder
	n.WriteString("# Managed by StrataOS - manual changes will be overwritten.\n")
	for _, sh := range st.Shares {
		if !sh.NFS || sh.Encrypted || st.Ransom.NFSPaused {
			continue // encrypted shares: SMB, WebDAV, SFTP only
		}
		if err := ValidateNFS(sh.NFSClients, sh.NFSOptions); err != nil {
			skipped = append(skipped, fmt.Sprintf("share %s not exported: %v", sh.Name, err))
			continue
		}
		if err := noSymlinkBelow(sh.Path); err != nil {
			if sh.SMB {
				continue // already reported above
			}
			skipped = append(skipped, fmt.Sprintf("share %s not exported: %v", sh.Name, err))
			continue
		}
		clients, opts := nfsClientsOpts(sh)
		var parts []string
		for _, c := range clients {
			if strings.ContainsAny(c, "()\"") {
				continue
			}
			parts = append(parts, fmt.Sprintf("%s(%s)", c, opts))
		}
		fmt.Fprintf(&n, "\"%s\" %s\n", sh.Path, strings.Join(parts, " "))
	}
	if sys.Has("exportfs") {
		_ = os.MkdirAll("/etc/exports.d", 0o755)
		if err := sys.WriteFileAtomic(nfsExports, []byte(n.String()), 0o644); err != nil {
			return err
		}
		if _, err := sys.Run("exportfs", "-ra"); err != nil {
			return fmt.Errorf("NFS exports: %w", err)
		}
	}
	if len(skipped) > 0 {
		return SkippedError(skipped)
	}
	return nil
}

func ensureSmbConf(set store.Settings, dir store.Directory) error {
	old, _ := os.ReadFile(smbConf)
	if len(old) > 0 && !strings.HasPrefix(string(old), "# Managed by StrataOS") {
		_ = os.WriteFile(smbConf+".pre-strata", old, 0o644)
	}
	return sys.WriteFileAtomic(smbConf, []byte(smbGlobal(set, dir)), 0o644)
}

func yesno(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func dirExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// deletedAt is when a file entered a bin: the later of its access time
// (set by Samba's recycle:touch and by StrataOS, also for the files of a
// deleted folder) and its modification time.
func deletedAt(info fs.FileInfo) time.Time {
	t := info.ModTime()
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		if a := time.Unix(st.Atim.Sec, st.Atim.Nsec); a.After(t) {
			t = a
		}
	}
	return t
}

// PurgeRecycle deletes files older than days from a share's .recycle folder.
// The walk never follows symlinks (users can create them), and a .recycle that
// is itself a symlink is ignored.
func PurgeRecycle(sharePath string, days int) (files int, freed int64) {
	root := filepath.Join(sharePath, ".recycle")
	if fi, err := os.Lstat(root); err != nil || !fi.IsDir() {
		return 0, 0
	}
	limit := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	var dirs []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != root {
				dirs = append(dirs, p)
			}
			return nil
		}
		info, err := d.Info()
		if err != nil || deletedAt(info).After(limit) {
			return nil
		}
		if os.Remove(p) == nil {
			files++
			if d.Type().IsRegular() {
				freed += info.Size()
			}
		}
		return nil
	})
	// Remove now-empty folders, deepest first (Remove fails on non-empty ones).
	for i := len(dirs) - 1; i >= 0; i-- {
		_ = os.Remove(dirs[i])
	}
	return files, freed
}

type Session struct {
	PID      string `json:"pid"`
	Username string `json:"username"`
	Machine  string `json:"machine"`
	Protocol string `json:"protocol"`
}

// SMBSessions lists connected Samba clients.
func SMBSessions() []Session {
	out := []Session{}
	if !sys.Has("smbstatus") {
		return out
	}
	res, err := sys.Run("smbstatus", "-b")
	if err != nil {
		return out
	}
	started := false
	for _, l := range strings.Split(res, "\n") {
		if strings.HasPrefix(l, "----") {
			started = true
			continue
		}
		f := strings.Fields(l)
		if !started || len(f) < 4 {
			continue
		}
		out = append(out, Session{PID: f[0], Username: f[1], Machine: f[3], Protocol: strings.Join(f[4:], " ")})
	}
	return out
}
