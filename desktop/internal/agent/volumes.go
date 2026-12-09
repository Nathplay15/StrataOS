package agent

// Photos of a phone or a camera plugged into the computer: when a volume
// with a DCIM folder appears, the window asks once "Import the photos to
// the NAS?" and the answer is remembered for that device (always, never).
// The import sends the photos and videos not sent before to
// <photo folder>/<year>/<month>, skipping those the NAS already has
// (POST /api/mobile/exists: same name and size), like the Android app's
// automatic upload; a different file under a taken name gets " (2)".

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"strataos-sync/internal/api"
	"strataos-sync/internal/config"
	"strataos-sync/internal/removable"
)

// volumeEvery: how often the plugged volumes are listed.
var volumeEvery = 5 * time.Second

// currentVolumes is removable.Current (replaced in tests).
var currentVolumes = removable.Current

// Device is a remembered phone or camera.
type Device struct {
	Name     string    `json:"name"`
	Decision string    `json:"decision"` // ask, always, never
	Account  string    `json:"account,omitempty"`
	Imported int       `json:"imported"`
	Last     time.Time `json:"last,omitzero"`
}

// VolumeView is a plugged volume as the window sees it.
type VolumeView struct {
	removable.Volume
	Decision  string `json:"decision"`
	Account   string `json:"account,omitempty"`
	Importing bool   `json:"importing"`
	Imported  int    `json:"imported"`
}

type volumes struct {
	mu        sync.Mutex
	file      string
	dir       string             // imported keys, one file per device
	Devices   map[string]*Device `json:"devices"`
	plugged   []removable.Volume
	importing map[string]bool
}

func (v *volumes) load(root string) {
	v.file = filepath.Join(root, "devices.json")
	v.dir = filepath.Join(root, "imports")
	v.Devices = map[string]*Device{}
	v.importing = map[string]bool{}
	if b, err := os.ReadFile(v.file); err == nil {
		_ = json.Unmarshal(b, v)
		if v.Devices == nil {
			v.Devices = map[string]*Device{}
		}
	}
}

func (v *volumes) saveLocked() {
	if b, err := json.MarshalIndent(v, "", "  "); err == nil {
		_ = os.WriteFile(v.file, b, 0o600)
	}
}

// diff records the volumes plugged now and returns those just plugged.
func (v *volumes) diff(now []removable.Volume) []removable.Volume {
	v.mu.Lock()
	defer v.mu.Unlock()
	before := map[string]bool{}
	for _, x := range v.plugged {
		before[x.ID] = true
	}
	var added []removable.Volume
	for _, x := range now {
		if !before[x.ID] {
			added = append(added, x)
		}
	}
	v.plugged = now
	return added
}

func (v *volumes) device(id string) Device {
	v.mu.Lock()
	defer v.mu.Unlock()
	if d := v.Devices[id]; d != nil {
		return *d
	}
	return Device{Decision: "ask"}
}

func (v *volumes) decide(vol removable.Volume, decision, account string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	d := v.Devices[vol.ID]
	if d == nil {
		d = &Device{}
		v.Devices[vol.ID] = d
	}
	d.Name, d.Decision = vol.Name, decision
	if account != "" {
		d.Account = account
	}
	v.saveLocked()
}

func (v *volumes) views() []VolumeView {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := []VolumeView{}
	for _, x := range v.plugged {
		vv := VolumeView{Volume: x, Decision: "ask", Importing: v.importing[x.ID]}
		if d := v.Devices[x.ID]; d != nil {
			vv.Decision, vv.Account, vv.Imported = d.Decision, d.Account, d.Imported
		}
		out = append(out, vv)
	}
	return out
}

func (v *volumes) find(id string) (removable.Volume, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, x := range v.plugged {
		if x.ID == id {
			return x, true
		}
	}
	return removable.Volume{}, false
}

// keys are the files of a device already imported.
func (v *volumes) keys(id string) map[string]bool {
	out := map[string]bool{}
	b, err := os.ReadFile(filepath.Join(v.dir, id+".json"))
	if err != nil {
		return out
	}
	var l []string
	_ = json.Unmarshal(b, &l)
	for _, k := range l {
		out[k] = true
	}
	return out
}

func (v *volumes) saveKeys(id string, keys map[string]bool) {
	l := make([]string, 0, len(keys))
	for k := range keys {
		l = append(l, k)
	}
	sort.Strings(l)
	if err := os.MkdirAll(v.dir, 0o700); err != nil {
		return
	}
	if b, err := json.Marshal(l); err == nil {
		_ = os.WriteFile(filepath.Join(v.dir, id+".json"), b, 0o600)
	}
}

// watchVolumes follows the plugged volumes until ctx ends.
func (a *Agent) watchVolumes(ctx context.Context) {
	first := true
	for {
		added := a.vols.diff(currentVolumes())
		for _, vol := range added {
			a.events.add(Event{Kind: "changed"})
			d := a.vols.device(vol.ID)
			switch d.Decision {
			case "always":
				if x, err := a.account(d.Account); err == nil && x.app.Paired() {
					_, _ = a.importPhotos(x, vol)
				}
			case "never":
			default:
				// Plugged before the app started: listed, not asked about.
				if !first && vol.Media > 0 {
					a.events.add(Event{Kind: "volume", Title: vol.Name, Body: vol.ID, Page: "computer"})
				}
			}
		}
		first = false
		select {
		case <-ctx.Done():
			return
		case <-time.After(volumeEvery):
		}
	}
}

// photoFolder is the NAS folder the photos of an account go to.
func (a *Agent) photoFolder(ctx context.Context, x *account) (string, error) {
	cfg := x.app.Config()
	if cfg.PhotoDest != "" {
		return cfg.PhotoDest, nil
	}
	c := x.app.Client()
	if c == nil {
		return "", errors.New(a.T("err.notpaired"))
	}
	shares, err := c.Shares(ctx)
	if err != nil {
		return "", err
	}
	if d := photoDest(shares, cfg.User); d != "" {
		return d, nil
	}
	return "", errors.New(a.T("backup.noshare"))
}

// importPhotos sends the new photos of a volume (a transfer).
func (a *Agent) importPhotos(x *account, vol removable.Volume) (*Transfer, error) {
	c := x.app.Client()
	if c == nil {
		return nil, errors.New(a.T("err.notpaired"))
	}
	a.vols.mu.Lock()
	if a.vols.importing[vol.ID] {
		a.vols.mu.Unlock()
		return nil, &httpError{http.StatusConflict, a.T("import.running")}
	}
	a.vols.importing[vol.ID] = true
	a.vols.mu.Unlock()
	dest, err := a.photoFolder(a.ctx, x)
	if err != nil {
		a.vols.mu.Lock()
		delete(a.vols.importing, vol.ID)
		a.vols.mu.Unlock()
		return nil, err
	}
	done := a.vols.keys(vol.ID)
	var todo []removable.Media
	var total int64
	for _, m := range removable.List(vol) {
		if !done[removable.Key(m)] {
			todo = append(todo, m)
			total += m.Size
		}
	}
	name := a.T("import.name", vol.Name)
	tr := a.xfers.start(x, "upload", name, vol.Path, dest, total, func(ctx context.Context, tr *Transfer) error {
		defer func() {
			a.vols.mu.Lock()
			delete(a.vols.importing, vol.ID)
			a.vols.mu.Unlock()
			a.events.add(Event{Kind: "changed"})
		}()
		sent, skipped, err := a.runImport(ctx, c, dest, todo, done, func(n int64) { a.xfers.progress(tr, n) }, func(n int) {
			a.xfers.mu.Lock()
			tr.Files = n
			a.xfers.mu.Unlock()
		})
		a.vols.saveKeys(vol.ID, done)
		a.vols.mu.Lock()
		if d := a.vols.Devices[vol.ID]; d != nil {
			d.Imported += sent
			d.Last = time.Now()
		} else {
			a.vols.Devices[vol.ID] = &Device{Name: vol.Name, Decision: "ask", Account: x.id, Imported: sent, Last: time.Now()}
		}
		a.vols.saveLocked()
		a.vols.mu.Unlock()
		if err == nil && !x.app.Config().NoNotify {
			a.events.add(Event{Kind: "notify", Account: x.id, Title: a.T("import.done.title", vol.Name), Body: a.T("import.done", sent, skipped), Page: "computer"})
		}
		return err
	})
	return tr, nil
}

// runImport sends the media to <dest>/<year>/<month>, recording the keys
// imported (or found on the NAS) in done.
func (a *Agent) runImport(ctx context.Context, c *api.Client, dest string, todo []removable.Media, done map[string]bool, progress func(int64), files func(int)) (sent, skipped int, err error) {
	byFolder := map[string][]removable.Media{}
	var order []string
	for _, m := range todo {
		f := removable.MonthFolder(dest, m.MTime)
		if _, ok := byFolder[f]; !ok {
			order = append(order, f)
		}
		byFolder[f] = append(byFolder[f], m)
	}
	var bytes int64
	n := 0
	var failed []string
	for _, folder := range order {
		list := byFolder[folder]
		for start := 0; start < len(list); start += 1000 {
			batch := list[start:min(start+1000, len(list))]
			exists := existsOnNAS(ctx, c, folder, batch)
			for i, m := range batch {
				if ctx.Err() != nil {
					return sent, skipped, ctx.Err()
				}
				n++
				if exists[i] {
					done[removable.Key(m)] = true
					skipped++
					bytes += m.Size
					progress(bytes)
					files(n)
					continue
				}
				before := bytes
				err := uploadMedia(ctx, c, folder, m, func(d int64) { progress(before + d) })
				bytes += m.Size
				progress(bytes)
				files(n)
				if err != nil {
					if ctx.Err() != nil {
						return sent, skipped, ctx.Err()
					}
					failed = append(failed, m.Name+": "+err.Error())
					if api.StatusOf(err) == http.StatusUnauthorized || api.StatusOf(err) == http.StatusInsufficientStorage {
						return sent, skipped, err
					}
					continue
				}
				done[removable.Key(m)] = true
				sent++
			}
		}
	}
	if len(failed) > 0 {
		if len(failed) > 3 {
			failed = append(failed[:3], fmt.Sprintf("+%d", len(failed)-3))
		}
		return sent, skipped, errors.New(strings.Join(failed, "; "))
	}
	return sent, skipped, nil
}

// existsOnNAS asks which files the folder already has (same name and size).
func existsOnNAS(ctx context.Context, c *api.Client, folder string, batch []removable.Media) []bool {
	type file struct {
		Name    string `json:"name"`
		Size    int64  `json:"size"`
		ModTime int64  `json:"modTime"`
	}
	req := struct {
		Folder string `json:"folder"`
		Files  []file `json:"files"`
	}{Folder: folder}
	for _, m := range batch {
		req.Files = append(req.Files, file{m.Name, m.Size, m.MTime.UnixMilli()})
	}
	var out struct {
		Files []struct {
			Exists bool `json:"exists"`
		} `json:"files"`
	}
	res := make([]bool, len(batch))
	if err := c.Call(ctx, "POST", "/api/mobile/exists", nil, req, &out); err != nil {
		return res // unknown: the upload will tell (a taken name gets " (2)")
	}
	for i := range res {
		if i < len(out.Files) {
			res[i] = out.Files[i].Exists
		}
	}
	return res
}

// uploadMedia sends one file; a different file under its name: " (2)"…
func uploadMedia(ctx context.Context, c *api.Client, folder string, m removable.Media, progress func(int64)) error {
	fh, err := os.Open(m.Path)
	if err != nil {
		return err
	}
	defer fh.Close()
	ext := path.Ext(m.Name)
	stem := strings.TrimSuffix(m.Name, ext)
	for i := 1; i < 20; i++ {
		name := m.Name
		if i > 1 {
			name = fmt.Sprintf("%s (%d)%s", stem, i, ext)
		}
		_, err = c.UploadFile(ctx, api.Upload{Folder: folder, Rel: name, Size: m.Size, MTime: m.MTime.UnixMilli(), IfMatch: "", Body: fh, Progress: progress})
		if _, conflict := api.ConflictOf(err); conflict {
			continue
		}
		return err
	}
	return err
}

func (a *Agent) volumeRoutes(handle func(string, func(*http.Request) (any, error))) {
	handle("GET /v1/volumes", func(r *http.Request) (any, error) { return a.vols.views(), nil })
	// Imports the photos of a plugged volume; remember: "always" (every
	// time it is plugged), "never", or "" (this time only).
	handle("POST /v1/volumes/{vid}/import", func(r *http.Request) (any, error) {
		var req struct {
			Account  string `json:"account"`
			Remember string `json:"remember"`
		}
		if err := decodeBody(r, &req); err != nil {
			return nil, err
		}
		vol, ok := a.vols.find(r.PathValue("vid"))
		if !ok {
			return nil, &httpError{http.StatusNotFound, a.T("import.gone")}
		}
		if req.Remember == "never" {
			a.vols.decide(vol, "never", "")
			return nil, nil
		}
		x, err := a.account(req.Account)
		if err != nil {
			return nil, err
		}
		if req.Remember == "always" {
			a.vols.decide(vol, "always", x.id)
		} else if a.vols.device(vol.ID).Decision == "never" {
			a.vols.decide(vol, "ask", x.id)
		}
		tr, err := a.importPhotos(x, vol)
		if err != nil {
			return nil, err
		}
		return map[string]string{"transfer": tr.ID}, nil
	})
	// Forget what was decided for a device (asked again next time).
	handle("POST /v1/volumes/{vid}/decision", func(r *http.Request) (any, error) {
		var req struct {
			Decision string `json:"decision"`
			Account  string `json:"account"`
		}
		if err := decodeBody(r, &req); err != nil {
			return nil, err
		}
		switch req.Decision {
		case "ask", "always", "never":
		default:
			return nil, errors.New("invalid decision")
		}
		vol, ok := a.vols.find(r.PathValue("vid"))
		if !ok {
			return nil, &httpError{http.StatusNotFound, a.T("import.gone")}
		}
		a.vols.decide(vol, req.Decision, req.Account)
		return nil, nil
	})
	// Where photos of an account go.
	handle("PUT /v1/accounts/{id}/photodest", func(r *http.Request) (any, error) {
		var req struct {
			Dest string `json:"dest"`
		}
		if err := decodeBody(r, &req); err != nil {
			return nil, err
		}
		x, err := a.account(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		d := strings.TrimSpace(req.Dest)
		if d != "" {
			d = path.Clean("/" + d)
			if d == "/" || strings.Contains(req.Dest, "..") {
				return nil, errors.New(a.T("backup.dest"))
			}
		}
		_, err = x.app.UpdateConfig(func(c *config.Config) error { c.PhotoDest = d; return nil })
		return nil, err
	})
	handle("GET /v1/accounts/{id}/photodest", func(r *http.Request) (any, error) {
		x, err := a.account(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		d, err := a.photoFolder(r.Context(), x)
		return map[string]string{"dest": d}, err
	})
}
