package api

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"strataos/internal/storage"
	"strataos/internal/store"
)

// The getting-started list of the Overview on a new NAS (F11 of the ux/016
// walkthrough): storage, a shared folder, a user, a backup and a way to be
// told about problems, then (0.19.1) the phone app, the photo backup of a
// phone, a second copy on a USB disk and access from outside. Each step is
// ticked from the real state of the NAS; the four last ones can be skipped
// ("not for us"). The list shows until it is done (then it hides itself)
// or an administrator hides it. A NAS set up before it existed never shows
// it (state.ui.start is "").

// optionalSteps can be skipped: not every home has an Android phone, a USB
// disk or a need to reach the NAS from outside.
var optionalSteps = []string{"phoneApp", "phoneBackup", "usbCopy", "remoteAccess"}

// startList is the getting-started list of the Overview: each step ticked
// from the real state of the NAS.
type startList struct {
	Show          bool     `json:"show"`
	Storage       bool     `json:"storage"`
	Share         bool     `json:"share"`
	User          bool     `json:"user"`
	Backup        bool     `json:"backup"`
	Notifications bool     `json:"notifications"`
	PhoneApp      bool     `json:"phoneApp"`     // a phone paired with the app
	PhoneBackup   bool     `json:"phoneBackup"`  // a phone sent its photos
	USBCopy       bool     `json:"usbCopy"`      // a backup to a USB disk worked
	RemoteAccess  bool     `json:"remoteAccess"` // the NAS is reachable from outside
	Skipped       []string `json:"skipped"`      // optional steps said not for this home
	Done          bool     `json:"done"`         // every step ticked or skipped
}

// onUSBDisk says whether a folder of this NAS is on a USB disk (a variable
// for the tests).
var onUSBDisk = func(dest string) bool {
	usb, _ := localCopyPlace(dest, storage.IsMountpoint, storage.OnUSB)
	return usb
}

func (s *Server) startList() startList {
	l := startList{Skipped: []string{}}
	var vols bool
	var local []string
	s.store.Read(func(st *store.State) {
		l.Show = st.UI.Start == "show"
		l.Skipped = append(l.Skipped, st.UI.StartSkipped...)
		vols = len(st.Volumes) > 0
		l.Share = len(st.Shares) > 0
		l.User = len(st.Users) > 1
		// Done once a backup really worked: a task that never succeeded
		// (or keeps failing) protects nothing yet.
		for _, b := range st.Backups {
			ok := b.Enabled && succeeded(b.History)
			l.Backup = l.Backup || ok
			if ok && b.DestType == "local" {
				if usbVolumeHolds(st.Volumes, b.DestPath) {
					l.USBCopy = true
				} else {
					local = append(local, b.DestPath)
				}
			}
		}
		for _, c := range st.Clouds {
			l.Backup = l.Backup || (c.Enabled && succeeded(c.History))
		}
		for _, u := range st.Users {
			for _, d := range u.MobileDevices {
				if d.Phone() {
					l.PhoneApp = true
					l.PhoneBackup = l.PhoneBackup || !d.UploadedAt.IsZero()
				}
			}
		}
	})
	for _, d := range local {
		l.USBCopy = l.USBCopy || onUSBDisk(d)
	}
	l.Storage = vols || s.hasZPool()
	l.Notifications = s.notifyConfigured()
	l.RemoteAccess = len(s.remoteAccess()) > 0
	skipped := func(id string) bool {
		return slices.Contains(l.Skipped, id) || id == "phoneBackup" && slices.Contains(l.Skipped, "phoneApp")
	}
	l.Done = l.Storage && l.Share && l.User && l.Backup && l.Notifications &&
		(l.PhoneApp || skipped("phoneApp")) && (l.PhoneBackup || skipped("phoneBackup")) &&
		(l.USBCopy || skipped("usbCopy")) && (l.RemoteAccess || skipped("remoteAccess"))
	// Done: the list hides itself.
	l.Show = l.Show && !l.Done
	return l
}

// usbVolumeHolds: dest is on a volume known as a USB disk (even unplugged).
func usbVolumeHolds(vols []*store.Volume, dest string) bool {
	for _, v := range vols {
		if v.USB && v.MountPoint != "" && (dest == v.MountPoint || strings.HasPrefix(dest, strings.TrimSuffix(v.MountPoint, "/")+"/")) {
			return true
		}
	}
	return false
}

// notePhoneUpload records that a phone's app sent a file (its photo
// backup), at most once an hour.
func (s *Server) notePhoneUpload(user, device string) {
	var stale bool
	s.store.Read(func(st *store.State) {
		if u := st.User(user); u != nil {
			if d := u.MobileDevice(device); d != nil && d.Phone() {
				stale = time.Since(d.UploadedAt) > time.Hour
			}
		}
	})
	if !stale {
		return
	}
	_ = s.store.Update(func(st *store.State) error {
		if u := st.User(user); u != nil {
			if d := u.MobileDevice(device); d != nil {
				d.UploadedAt = time.Now()
			}
		}
		return nil
	})
}

func (s *Server) hasZPool() bool {
	if !storage.ZFSAvailable() {
		return false
	}
	pools, _ := storage.ListZPools(false)
	return len(pools) > 0
}

// hasDataVolume: a volume or a ZFS pool exists to hold data.
func (s *Server) hasDataVolume() bool {
	var vols bool
	s.store.Read(func(st *store.State) { vols = len(st.Volumes) > 0 })
	return vols || s.hasZPool()
}

// notifyConfigured: a channel can tell an administrator that something
// went wrong (e-mail, Telegram, ntfy, webhook, a phone or a browser).
func (s *Server) notifyConfigured() bool {
	var ok bool
	s.store.Read(func(st *store.State) {
		set := st.Settings
		ok = set.WebhookURL != "" || (set.TelegramToken != "" && set.TelegramChatID != "") || set.NtfyURL != "" || (set.SMTPHost != "" && set.NotifyEmail != "")
	})
	if !ok {
		_, devices := s.mobilePushTargets()
		ok = devices > 0
	}
	return ok
}

func (s *Server) startRoutes() {
	s.admin("GET /api/ui/start", func(r *http.Request) (any, error) {
		return s.startList(), nil
	})
	s.admin("PUT /api/ui/start", func(r *http.Request) (any, error) {
		var req struct {
			Hidden *bool `json:"hidden"`
			// Skip / Unskip: an optional step that is not (or again) for this home.
			Skip   string `json:"skip"`
			Unskip string `json:"unskip"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		for _, id := range []string{req.Skip, req.Unskip} {
			if id != "" && !slices.Contains(optionalSteps, id) {
				return nil, badRequest("unknown step")
			}
		}
		err := s.store.Update(func(st *store.State) error {
			if req.Hidden != nil {
				if *req.Hidden {
					st.UI.Start = "hidden"
				} else {
					st.UI.Start = "show"
				}
			}
			if req.Skip != "" && !slices.Contains(st.UI.StartSkipped, req.Skip) {
				st.UI.StartSkipped = append(st.UI.StartSkipped, req.Skip)
			}
			if req.Unskip != "" {
				st.UI.StartSkipped = slices.DeleteFunc(st.UI.StartSkipped, func(x string) bool { return x == req.Unskip })
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		return s.startList(), nil
	})
}

// succeeded: the last run of a task succeeded (history newest first).
func succeeded(h []store.ScheduleRun) bool {
	return len(h) > 0 && h[0].Status == "success"
}
