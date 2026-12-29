package api

// Backup source of StrataOS updates (0.22, system/aptmirror.go): written
// at start, before each refresh of the package lists (a restored
// configuration is followed) and when the administrator turns it off or on
// (Updates → Update channel, advanced settings).

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"strataos/internal/jobs"
	"strataos/internal/store"
	"strataos/internal/sys"
	"strataos/internal/system"
)

var mirrorMu sync.Mutex

// mirrorWritable: only the daemon running as root on a real system writes
// APT files (not the tests, not a development run).
var mirrorWritable = func() bool {
	if os.Geteuid() != 0 {
		return false
	}
	_, err := os.Stat("/run/systemd/system")
	return err == nil
}

// syncMirror writes or removes the backup source as the settings say.
func (s *Server) syncMirror() {
	if !mirrorWritable() {
		return
	}
	mirrorMu.Lock()
	defer mirrorMu.Unlock()
	var off bool
	s.store.Read(func(st *store.State) { off = st.Updates.MirrorOff })
	if err := system.SyncMirror(off); err != nil {
		s.store.Log("warning", "system", "", fmt.Sprintf("The backup source of StrataOS updates could not be written: %s", err))
	}
}

// mirrorView is what the Updates page shows (advanced settings).
func mirrorView(c store.AutoUpdates) map[string]any {
	m, ok := system.ReadMirror()
	if !ok {
		return map[string]any{"available": false}
	}
	return map[string]any{"available": true, "enabled": !c.MirrorOff, "active": system.MirrorEnabled(), "url": m.URL}
}

// aptUpdate refreshes the package lists. When one of the two sources of
// StrataOS (the main repository or the backup) fails and nothing else
// does, the other one still has StrataOS: the update goes on, with a
// warning in the task and the log.
func (s *Server) aptUpdate(ctx context.Context, j *jobs.Job) error {
	s.syncMirror()
	out, err := aptRunOut(ctx, j, "apt-get", "update")
	if err != nil {
		if !system.MirrorEnabled() {
			return err
		}
		m, ok := system.ReadMirror()
		if !ok {
			return err
		}
		failed, ok := system.AptUpdateDegraded(out, system.StrataRepoURL(), m.URL)
		if !ok {
			return err
		}
		if failed == m.URL {
			j.Logf("The backup source of StrataOS updates (%s) cannot be read: updates come from the main repository.", failed)
			s.store.Log("warning", "system", "", fmt.Sprintf("The backup source of StrataOS updates (%s) cannot be read: updates come from the main repository.", failed))
		} else {
			j.Logf("The StrataOS update repository (%s) cannot be read: the backup source is used.", failed)
			s.store.Log("warning", "system", "", fmt.Sprintf("The StrataOS update repository (%s) cannot be read: the backup source is used.", failed))
		}
	}
	if err := s.mirrorConflict(ctx, j); err != nil {
		return err
	}
	s.noteUpdateCheck(time.Now())
	return nil
}

// mirrorConflict leaves the backup source out until the next refresh when
// it offers a version of StrataOS with other files than the main
// repository (apt would then see two versions with the same number).
func (s *Server) mirrorConflict(ctx context.Context, j *jobs.Job) error {
	if !system.MirrorEnabled() {
		return nil
	}
	policy, _ := sys.Run("apt-cache", "policy", "strataos")
	dups := system.DuplicateVersions(policy)
	if len(dups) == 0 {
		return nil
	}
	v := strings.Join(dups, ", ")
	j.Logf("The backup source of StrataOS updates offers StrataOS %s with other files than the main repository: it is left out.", v)
	s.store.Log("warning", "system", "", fmt.Sprintf("The backup source of StrataOS updates offers StrataOS %s with other files than the main repository: it is left out.", v))
	s.notify("warning", "Backup update source", fmt.Sprintf("The backup source of StrataOS updates offers StrataOS %s with other files than the main repository: it is left out.", v))
	mirrorMu.Lock()
	err := system.SyncMirror(true)
	mirrorMu.Unlock()
	if err != nil {
		return err
	}
	return aptRun(ctx, j, "apt-get", "update")
}

func (s *Server) mirrorRoutes() {
	// Turns the backup source off or on, then refreshes the package lists.
	s.admin("PUT /api/system/updates/mirror", func(r *http.Request) (any, error) {
		var req struct {
			Enabled bool `json:"enabled"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if _, ok := system.ReadMirror(); !ok {
			return nil, badRequest("this version of StrataOS has no backup update source")
		}
		_ = s.store.Update(func(st *store.State) error {
			st.Updates.MirrorOff = !req.Enabled
			return nil
		})
		s.syncMirror()
		if req.Enabled {
			s.audit(r, "system", "Backup update source turned on")
		} else {
			s.audit(r, "system", "Backup update source turned off")
		}
		if s.updateRunning() {
			return nil, nil
		}
		return s.jobs.Start("apt", "Checking for updates", userOf(r), s.updateJob("check", false)), nil
	})
}
