package syncthing

import (
	"crypto/rand"
	"slices"
	"strings"
)

// Folder types of Syncthing.
const (
	SendReceive = "sendreceive"
	SendOnly    = "sendonly"
)

// Folder is a Syncthing folder as its REST API reads and writes it (the
// fields StrataOS uses; the others keep Syncthing's defaults).
type Folder struct {
	ID          string         `json:"id"`
	Label       string         `json:"label"`
	Path        string         `json:"path"`
	Type        string         `json:"type"`
	IgnorePerms bool           `json:"ignorePerms"`
	Paused      bool           `json:"paused"`
	Devices     []FolderDevice `json:"devices,omitempty"`
}

// FolderDevice is a device a folder is shared with.
type FolderDevice struct {
	DeviceID string `json:"deviceID"`
}

// Want is a folder StrataOS keeps in Syncthing for a shared folder given
// to it.
type Want struct {
	ID    string // the folder ID (kept once made)
	Label string // the share's name
	Path  string // where Syncthing sees it (the bind's Dst)
	Type  string // send only when the share is given read-only
}

// NewFolderID makes a folder ID the way Syncthing does (two groups of five
// letters and digits): unique, so two NAS with a "Documents" share never
// mix their folders on a phone paired with both.
func NewFolderID() string {
	const alphabet = "abcdefghijkmnopqrstuvwxyz23456789"
	b := make([]byte, 10)
	_, _ = rand.Read(b)
	var s strings.Builder
	for i, c := range b {
		if i == 5 {
			s.WriteByte('-')
		}
		s.WriteByte(alphabet[int(c)%len(alphabet)])
	}
	return s.String()
}

// PlanFolders gives the folders to keep for the shared folders given
// (binds with a Share name; a moved container's other folders are its own
// and left as they are). ids maps a share's path to the ID it was given
// before; existing are the folders Syncthing has: a share already synced
// (the same path) keeps its folder and ID, whoever made it.
func PlanFolders(binds []Bind, ids map[string]string, existing []Folder) []Want {
	var out []Want
	for _, b := range binds {
		if b.Share == "" {
			continue
		}
		w := Want{ID: ids[b.Src], Label: b.Share, Path: b.Dst, Type: SendReceive}
		if !b.RW {
			w.Type = SendOnly
		}
		if i := slices.IndexFunc(existing, func(f Folder) bool { return f.Path == b.Dst }); i >= 0 {
			w.ID = existing[i].ID
		}
		if w.ID == "" {
			w.ID = NewFolderID()
		}
		out = append(out, w)
	}
	return out
}

// Stale lists the folders StrataOS made (ids) whose shared folder is no
// longer given: they leave Syncthing (the files stay).
func Stale(binds []Bind, ids map[string]string, existing []Folder) []string {
	var out []string
	for src, id := range ids {
		given := slices.ContainsFunc(binds, func(b Bind) bool { return b.Share != "" && b.Src == src })
		if !given && slices.ContainsFunc(existing, func(f Folder) bool { return f.ID == id }) {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

// DefaultFolder tells whether f is the "Default Folder" Syncthing makes on
// its first start (~/Sync, shared with nobody): removed, it is not a share.
func DefaultFolder(f Folder) bool {
	return f.ID == "default" && len(f.Devices) <= 1 && (f.Path == Home+"/Sync" || f.Path == "~/Sync")
}
