package api

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
)

// What a paste (POST /api/files/copy) does with a name already taken in the
// destination folder: keep both ("rename", the default: "name (2).ext"),
// leave the existing item and skip the pasted one ("skip"), or put the
// pasted item in its place ("replace": the existing one goes to the recycle
// bin of its shared folder when it has one, else it is deleted).
const (
	pasteRename  = "rename"
	pasteSkip    = "skip"
	pasteReplace = "replace"
)

func validPasteMode(m string) bool {
	return m == "" || m == pasteRename || m == pasteSkip || m == pasteReplace
}

// pastePlan decides where an item named name lands in the folder dir of rt.
// to is the name to write (a free name); skip: nothing to do; replace: once
// the item is written under to, the existing name must be discarded and to
// renamed to name. Writing under a free name first means the existing item
// is only touched after the copy or move succeeded.
func pastePlan(rt *os.Root, dir, name, mode string) (to string, skip, replace bool, err error) {
	_, err = rt.Lstat(path.Join(dir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return name, false, false, nil
	}
	if err != nil {
		return "", false, false, err
	}
	switch mode {
	case pasteSkip:
		return "", true, false, nil
	case pasteReplace:
		to, err = freeName(rt, dir, name)
		return to, false, err == nil, err
	}
	to, err = freeName(rt, dir, name)
	return to, false, false, err
}

// pasteReplaceExisting finishes a "replace" paste in the folder dir (dstAbs
// on disk) of rt: the existing name goes to the recycle bin (or is deleted
// when its shared folder has none), then the item written under tmp takes
// its name. recycled tells which of the two happened.
func (s *Server) pasteReplaceExisting(user string, rt *os.Root, dstAbs, dir, tmp, name string) (recycled bool, err error) {
	oldAbs := filepath.Join(dstAbs, name)
	if sp := s.recycleShare(oldAbs); sp != "" && !inRecycleBin(sp, oldAbs) {
		if recycled, err = s.trashFile(user, oldAbs); err != nil {
			return false, err
		}
	} else if err = rt.RemoveAll(path.Join(dir, name)); err != nil {
		return false, err
	}
	s.fileMetaGone(oldAbs)
	if err := rt.Rename(path.Join(dir, tmp), path.Join(dir, name)); err != nil {
		return recycled, err
	}
	s.fileMetaMoved(filepath.Join(dstAbs, tmp), oldAbs)
	return recycled, nil
}
