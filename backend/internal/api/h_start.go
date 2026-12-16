package api

import (
	"net/http"

	"strataos/internal/storage"
	"strataos/internal/store"
)

// The getting-started list of the Overview on a new NAS (F11 of the ux/016
// walkthrough): storage, a shared folder, a user, a backup and a way to be
// told about problems, each ticked from the real state of the NAS and
// shown until an administrator hides it. A NAS set up before it existed
// never shows it (state.ui.start is "").

// startList is the getting-started list of the Overview: each step ticked
// from the real state of the NAS.
type startList struct {
	Show          bool `json:"show"`
	Storage       bool `json:"storage"`
	Share         bool `json:"share"`
	User          bool `json:"user"`
	Backup        bool `json:"backup"`
	Notifications bool `json:"notifications"`
	Done          bool `json:"done"` // every step ticked
}

func (s *Server) startList() startList {
	var l startList
	var vols bool
	s.store.Read(func(st *store.State) {
		l.Show = st.UI.Start == "show"
		vols = len(st.Volumes) > 0
		l.Share = len(st.Shares) > 0
		l.User = len(st.Users) > 1
		// Done once a backup really worked: a task that never succeeded
		// (or keeps failing) protects nothing yet.
		for _, b := range st.Backups {
			l.Backup = l.Backup || (b.Enabled && succeeded(b.History))
		}
		for _, c := range st.Clouds {
			l.Backup = l.Backup || (c.Enabled && succeeded(c.History))
		}
	})
	l.Storage = vols || s.hasZPool()
	l.Notifications = s.notifyConfigured()
	l.Done = l.Storage && l.Share && l.User && l.Backup && l.Notifications
	return l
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
			Hidden bool `json:"hidden"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		err := s.store.Update(func(st *store.State) error {
			if req.Hidden {
				st.UI.Start = "hidden"
			} else {
				st.UI.Start = "show"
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
