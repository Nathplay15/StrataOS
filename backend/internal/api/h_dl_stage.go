package api

// Download staging (0.18.7): aria2 runs as strata-dl and downloads into a
// private staging folder on the destination's volume (dl.NewStage); the
// daemon delivers the complete files into the destination as the user who
// added the download (dl.Deliver: through the share's os.Root, never
// following a symlink nor replacing a file, within the user's quota). Before,
// aria2 ran as root and wrote into the share folder itself, following any
// symlink a user had planted there.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"strataos/internal/dl"
	"strataos/internal/storage"
	"strataos/internal/store"
	"strataos/internal/vms"
)

// dlVolumeRoot returns the mounted volume holding abs, where its staging
// folder goes (a variable for tests).
var dlVolumeRoot = func(abs string) (string, error) {
	c := filepath.Clean(abs)
	if !strings.HasPrefix(c, storage.MountRoot+"/") {
		return "", fmt.Errorf("%s is not inside a volume", abs)
	}
	root := vms.VolumeRoot(c)
	if !storage.IsMountpoint(root) {
		return "", fmt.Errorf("the volume %s is not mounted", root)
	}
	return root, nil
}

// dlStage creates the staging folder of one download going to dest (an
// absolute folder the caller may write) for owner, and records it.
func (s *Server) dlStage(dest, owner string) (string, error) {
	vol, err := dlVolumeRoot(dest)
	if err != nil {
		return "", err
	}
	st, err := dl.NewStage(vol)
	if err != nil {
		return "", err
	}
	err = s.store.Update(func(state *store.State) error {
		if state.DLStages == nil {
			state.DLStages = map[string]*store.DLStage{}
		}
		state.DLStages[st.Dir] = &store.DLStage{Dest: dest, Owner: owner, Dev: st.Dev, Ino: st.Ino, Created: time.Now()}
		return nil
	})
	if err != nil {
		_ = dl.RemoveStage(st.Dir)
		return "", err
	}
	return st.Dir, nil
}

// dlDropStage removes a staging folder that was never used (the add failed).
func (s *Server) dlDropStage(dir string) {
	_ = dl.RemoveStage(dir)
	_ = s.store.Update(func(state *store.State) error {
		delete(state.DLStages, dir)
		return nil
	})
}

// dlShowDest rewrites the staging paths of a download to its destination,
// for the queue.
func dlShowDest(x *dl.Status, stages map[string]*store.DLStage) {
	st := stages[x.Dir]
	if st == nil {
		return
	}
	for i := range x.Files {
		if rel, ok := strings.CutPrefix(x.Files[i].Path, x.Dir+"/"); ok {
			x.Files[i].Path = path.Join(st.Dest, rel)
		}
	}
	x.Dir = st.Dest
}

func (s *Server) accountIsAdmin(name string) bool {
	admin := false
	s.store.Read(func(st *store.State) {
		for _, u := range st.Users {
			if u.Username == name {
				admin = u.Role == "admin"
			}
		}
	})
	return admin
}

// dlStageGrace: a staging folder aria2 does not know yet (the add is on
// its way) is left alone that long.
const dlStageGrace = 2 * time.Minute

// dlDeliverAll delivers the staging folders whose download is complete and
// removes the ones whose download failed or was removed.
func (s *Server) dlDeliverAll(ctx context.Context) {
	stages := map[string]store.DLStage{}
	s.store.Read(func(st *store.State) {
		for k, v := range st.DLStages {
			stages[k] = *v
		}
	})
	if len(stages) == 0 {
		return
	}
	act, err := dl.Active(ctx)
	if err != nil {
		return // aria2 unreachable: nothing can be judged
	}
	wait, err := dl.Waiting(ctx, 0, 1000)
	if err != nil {
		return
	}
	stop, err := dl.Stopped(ctx, 0, 1000)
	if err != nil {
		return
	}
	byDir := map[string][]dl.Status{}
	for _, l := range [][]dl.Status{act, wait, stop} {
		for _, x := range l {
			byDir[x.Dir] = append(byDir[x.Dir], x)
		}
	}
	for dir, st := range stages {
		if st.Done {
			// Kept for the queue display while aria2 still lists it.
			if len(byDir[dir]) == 0 && time.Since(st.Created) > dlStageGrace || time.Since(st.Created) > 30*24*time.Hour {
				s.dlForgetStage(dir)
			}
			continue
		}
		state := dl.StageState(byDir[dir])
		if state == "" && time.Since(st.Created) < dlStageGrace {
			continue
		}
		switch state {
		case "running":
			continue
		case "failed":
			s.dlFinishStage(dir, nil, "")
		case "", "complete":
			// "": aria2 lost it (restarted): what is complete is delivered,
			// a partial download (aria2 control files) is dropped.
			if state == "" && dlHasControlFiles(dir) {
				s.store.Log("warning", "downloads", st.Owner, "An interrupted download into "+st.Dest+" was dropped (the download manager restarted)")
				s.dlFinishStage(dir, nil, "")
				continue
			}
			names, err := s.dlDeliver(dir, st)
			if err != nil {
				if err.Error() != st.Error {
					s.store.Log("warning", "downloads", st.Owner, "Download into "+st.Dest+" not delivered: "+err.Error())
					_ = s.store.Update(func(state *store.State) error {
						if r := state.DLStages[dir]; r != nil {
							r.Error = err.Error()
						}
						return nil
					})
				}
				continue
			}
			s.dlFinishStage(dir, names, "")
		}
	}
}

func dlHasControlFiles(dir string) bool {
	found := false
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(d.Name(), ".aria2") {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

// dlDeliver copies the files of one staging folder into its destination,
// as its owner (access to the folder checked again now).
func (s *Server) dlDeliver(dir string, st store.DLStage) ([]string, error) {
	admin := st.Owner == "" || s.accountIsAdmin(st.Owner)
	t, err := s.locateFor(st.Owner, admin, st.Dest)
	if err != nil {
		return nil, err
	}
	if !t.acc.write {
		return nil, errors.New("no write access to the folder any more")
	}
	src, err := dl.OpenStage(dl.Stage{Dir: dir, Dev: st.Dev, Ino: st.Ino})
	if err != nil {
		return nil, err
	}
	defer src.Close()
	dst, err := t.open()
	if err != nil {
		return nil, err
	}
	defer dst.Close()
	if err := dst.MkdirAll(t.rel, 0o755); err != nil {
		return nil, err
	}
	var own func(*os.Root, string)
	if st.Owner != "" {
		own = func(rt *os.Root, rel string) { s.chownTo(st.Owner, rt, rel) }
	}
	free := func(rt *os.Root, dir, name string) (string, error) { return freeName(rt, dir, name) }
	names, skipped, err := dl.Deliver(src, dst, t.rel, snapRestoreRoom(s, st.Owner, admin, t.abs), free, own)
	if len(skipped) > 0 {
		s.store.Log("warning", "downloads", st.Owner, "Download into "+st.Dest+": links and special files not delivered: "+strings.Join(skipped, ", "))
	}
	if err == nil && len(names) > 0 {
		s.store.Log("info", "downloads", st.Owner, "Download delivered into "+st.Dest+": "+strings.Join(names, ", "))
	}
	return names, err
}

// dlFinishStage removes the staging folder and marks the record done.
func (s *Server) dlFinishStage(dir string, delivered []string, msg string) {
	_ = dl.RemoveStage(dir)
	_ = s.store.Update(func(state *store.State) error {
		if r := state.DLStages[dir]; r != nil {
			r.Done, r.Delivered, r.Error = true, delivered, msg
		}
		return nil
	})
}

func (s *Server) dlForgetStage(dir string) {
	_ = s.store.Update(func(state *store.State) error {
		delete(state.DLStages, dir)
		return nil
	})
}
