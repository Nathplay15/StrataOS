package api

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"strataos/internal/storage"
	"strataos/internal/store"
	"strataos/internal/sys"
)

// A backup on the disks of the data it copies is lost with them (a failed
// disk, a fire): a new task, or a change of its folders, is refused when
// the destination is on the same volume or the same disks as a source.
// Tasks saved before keep running as they are; ?sameDisk=ok saves anyway
// (scripts, experts who know).

// fsWhere is where a folder's data sits: its file system and the disks
// under it.
type fsWhere struct {
	fs    string   // "uuid:…" or "zfs:<pool>"; "" when unknown
	disks []string // whole disks (sda, nvme0n1); none when unknown
}

// whereIs looks a folder up (the deepest existing parent of a folder not
// created yet). Variable for the tests.
var whereIs = func(p string, vols []*store.Volume) fsWhere {
	for p != "/" && p != "." {
		if _, err := os.Stat(p); err == nil {
			break
		}
		p = filepath.Dir(p)
	}
	out, err := sys.Run("findmnt", "-n", "-o", "SOURCE,FSTYPE,UUID,TARGET", "-T", p)
	if err != nil {
		return fsWhere{}
	}
	f := strings.Fields(strings.Split(out, "\n")[0])
	if len(f) < 2 {
		return fsWhere{}
	}
	src, fstype := f[0], f[1]
	if fstype == "zfs" {
		return fsWhere{fs: "zfs:" + strings.Split(src, "/")[0]}
	}
	var w fsWhere
	if len(f) >= 4 {
		w.fs = "uuid:" + f[2]
	}
	if i := strings.IndexByte(src, '['); i > 0 {
		src = src[:i] // Btrfs sub-volume: /dev/sdb[/sub]
	}
	devs := []string{src}
	// A Btrfs volume on several disks: findmnt names one of them.
	target := f[len(f)-1]
	for _, v := range vols {
		if v.MountPoint == target || strings.HasPrefix(target, v.MountPoint+"/") {
			devs = append(devs, v.Devices...)
		}
	}
	for _, d := range devs {
		if !strings.HasPrefix(d, "/dev/") {
			continue
		}
		o, err := sys.Run("lsblk", "-n", "-s", "-o", "NAME,TYPE", "-r", d)
		if err != nil {
			continue
		}
		for _, l := range strings.Split(o, "\n") {
			if x := strings.Fields(l); len(x) == 2 && x[1] == "disk" && !slices.Contains(w.disks, x[0]) {
				w.disks = append(w.disks, x[0])
			}
		}
	}
	return w
}

// sameDiskErr tells whether a task copies a folder onto its own disks.
func (s *Server) sameDiskErr(t store.BackupTask) error {
	if t.DestType != "local" || t.SourceType != "" || (t.Kind != "rsync" && t.Kind != "restic") || len(t.Sources) == 0 {
		return nil
	}
	var vols []*store.Volume
	names := map[string]string{}
	s.store.Read(func(st *store.State) {
		vols = append(vols, st.Volumes...)
		for _, sh := range st.Shares {
			names[sh.Path] = sh.Name
		}
	})
	dest := whereIs(filepath.Clean(t.DestPath), vols)
	for _, src := range t.Sources {
		w := whereIs(filepath.Clean(src), vols)
		same := w.fs != "" && w.fs == dest.fs
		for _, d := range w.disks {
			if slices.Contains(dest.disks, d) {
				same = true
			}
		}
		if !same {
			continue
		}
		name := names[filepath.Clean(src)]
		if name == "" {
			name = strings.TrimPrefix(src, storage.MountRoot+"/")
		}
		return &Error{Status: http.StatusBadRequest, Msg: fmt.Sprintf("The destination is on the same disks as %s: if these disks fail, the backup is lost with the data. Choose a USB disk, another NAS or the cloud.", name)}
	}
	return nil
}

// sameDiskCheck: the check applies to a new task, or to one whose folders
// or destination change.
func (s *Server) sameDiskCheck(r *http.Request, req store.BackupTask, id string) error {
	if r.URL.Query().Get("sameDisk") == "ok" {
		return nil
	}
	if id != "" {
		changed := true
		s.store.Read(func(st *store.State) {
			if x := st.Backup(id); x != nil {
				changed = x.DestType != req.DestType || filepath.Clean(x.DestPath) != filepath.Clean(req.DestPath) || !slices.Equal(x.Sources, req.Sources)
			}
		})
		if !changed {
			return nil
		}
	}
	return s.sameDiskErr(req)
}

// usbDisk is a USB disk offered as a backup destination: a volume already
// mounted (Path), or a file system found on a plugged disk that can be used
// as it is (Device: imported without formatting).
type usbDisk struct {
	Path   string `json:"path,omitempty"`
	Device string `json:"device,omitempty"`
	Name   string `json:"name"`  // volume name, or the file system's label
	Model  string `json:"model"` // the disk's maker and model
	Size   int64  `json:"size"`
	FSType string `json:"fsType,omitempty"`
	// Free: the free space of a mounted disk (Path).
	Free int64 `json:"free,omitempty"`
	// Blank: a disk without any file system or partition (new from the
	// shop, or wiped): offered to be prepared, which erases it.
	Blank bool `json:"blank,omitempty"`
}

// blankDisk: a whole disk with no file system, partition or other use.
func blankDisk(d storage.BlockDevice) bool {
	return d.Type == "disk" && d.FSType == "" && len(d.Children) == 0 && len(d.Mountpoints) == 0 && d.Size > 0
}

// usbDisks lists the USB disks for "To a USB disk".
func (s *Server) usbDisks() []usbDisk {
	out := []usbDisk{}
	block, err := storage.ListBlock()
	if err != nil {
		return out
	}
	var vols []*store.Volume
	s.store.Read(func(st *store.State) { vols = append(vols, st.Volumes...) })
	for _, d := range block {
		if d.Transport != "usb" {
			continue
		}
		// "WD" + "Elements 2621"; a model that already names its maker is kept as it is.
		model := strings.TrimSpace(d.Model)
		if v := strings.TrimSpace(d.Vendor); v != "" && !strings.HasPrefix(strings.ToLower(model), strings.ToLower(v)) {
			model = strings.TrimSpace(v + " " + model)
		}
		var visit func(b storage.BlockDevice)
		visit = func(b storage.BlockDevice) {
			for _, c := range b.Children {
				visit(c)
			}
			if b.FSType == "" || b.FSType == "swap" || b.FSType == "LVM2_member" || b.FSType == "linux_raid_member" || b.FSType == "zfs_member" || b.FSType == "crypto_LUKS" {
				return
			}
			for _, v := range vols {
				if v.UUID != "" && v.UUID == b.UUID || slices.Contains(v.Devices, b.Path) {
					if storage.IsMountpoint(v.MountPoint) {
						u, _ := storage.StatFS(v.MountPoint)
						out = append(out, usbDisk{Path: v.MountPoint, Name: v.Name, Model: model, Size: b.Size, FSType: b.FSType, Free: u.Free})
					}
					return
				}
			}
			if len(b.Mountpoints) > 0 {
				return // mounted elsewhere (the system): not offered
			}
			switch b.FSType {
			case "ext4", "ext3", "ext2", "xfs", "btrfs", "exfat", "vfat", "ntfs":
				out = append(out, usbDisk{Device: b.Path, Name: b.Label, Model: model, Size: b.Size, FSType: b.FSType})
			}
		}
		if blankDisk(d) {
			out = append(out, usbDisk{Device: d.Path, Model: model, Size: d.Size, Blank: true})
			continue
		}
		visit(d)
	}
	return out
}
