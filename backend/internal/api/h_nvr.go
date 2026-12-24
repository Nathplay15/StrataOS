package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"strataos/internal/camfaces"
	"strataos/internal/detect"
	"strataos/internal/docker"
	"strataos/internal/jobs"
	"strataos/internal/mediaplay"
	"strataos/internal/nvr"
	"strataos/internal/storage"
	"strataos/internal/store"
	"strataos/internal/sys"
)

// Surveillance: cameras recorded by the built-in recorder (ffmpeg, stream
// copy) or by Frigate, live view, playback. Administrators only.

var cams = struct {
	mgr    *nvr.Manager
	syncMu sync.Mutex
	// Frigate event polling.
	filter     *nvr.EventFilter
	frigateMu  sync.Mutex
	frigateErr string
}{mgr: nvr.NewManager()}

const maxCameras = 32

func (s *Server) nvrState() (n store.NVR) {
	s.store.Read(func(st *store.State) {
		n = st.NVR
		n.Cameras = nil
		for _, c := range st.NVR.Cameras {
			cc := *c
			n.Cameras = append(n.Cameras, &cc)
		}
		n.Frigate.Objects = append([]string(nil), st.NVR.Frigate.Objects...)
		n.Rules = nil
		for _, r := range st.NVR.Rules {
			rr := *r
			rr.Objects, rr.Days = slices.Clone(r.Objects), slices.Clone(r.Days)
			n.Rules = append(n.Rules, &rr)
		}
	})
	return
}

func (s *Server) nvrCamera(id string) (*store.Camera, store.NVR, error) {
	n := s.nvrState()
	for _, c := range n.Cameras {
		if c.ID == id {
			return c, n, nil
		}
	}
	return nil, n, notFound("camera not found")
}

// nvrFolder validates the recordings folder: inside a mounted volume (never
// the system disk when a volume is missing), reached without symbolic links.
func nvrFolder(p string) (string, error) {
	if p == "" {
		return "", badRequest("choose a recordings folder")
	}
	clean := filepath.Clean("/" + p)
	if !strings.HasPrefix(clean, storage.MountRoot+"/") || strings.ContainsAny(clean, "\n\r\"'$`\\") {
		return "", badRequest("the recordings folder must be on a NAS volume")
	}
	// The deepest existing folder must be its own real path, and some folder
	// above the recordings a mounted volume.
	exist := clean
	for {
		if _, err := os.Lstat(exist); err == nil {
			break
		}
		exist = filepath.Dir(exist)
	}
	if real, err := filepath.EvalSymlinks(exist); err != nil || real != exist {
		return "", badRequest("the recordings folder must not go through a symbolic link")
	}
	if info, err := os.Stat(exist); err != nil || !info.IsDir() {
		return "", badRequest("the recordings folder must be on a NAS volume")
	}
	for d := clean; d != storage.MountRoot && d != "/"; d = filepath.Dir(d) {
		if storage.IsMountpoint(d) {
			return clean, nil
		}
	}
	return "", badRequest("the recordings folder must be on a mounted NAS volume")
}

func camFolder(n store.NVR, c *store.Camera) string {
	if n.Folder == "" {
		return ""
	}
	return filepath.Join(n.Folder, c.ID)
}

// nvrSync makes the running recorders match the cameras.
func (s *Server) nvrSync() {
	cams.syncMu.Lock()
	defer cams.syncMu.Unlock()
	n := s.nvrState()
	if n.AlertMinutes > 0 {
		cams.mgr.SetAlertAfter(time.Duration(n.AlertMinutes) * time.Minute)
	}
	var recs []nvr.Recording
	folder, err := nvrFolder(n.Folder)
	if nvr.Installed() && err == nil {
		for _, c := range n.Cameras {
			if !c.Enabled || c.Engine != "" {
				continue
			}
			detect := c.URL
			if c.SubURL != "" {
				detect = c.SubURL // low resolution: cheaper to decode
			}
			zones, zerr := nvr.ParseZones(c.Zones)
			if zerr != nil {
				slog.Warn("camera zones ignored", "camera", c.Name, "err", zerr)
				zones = nil
			}
			recs = append(recs, nvr.Recording{ID: c.ID, Name: c.Name, Stream: nvr.WithCredentials(c.URL, c.Username, c.Password), Detection: nvr.WithCredentials(detect, c.Username, c.Password),
				Dir: filepath.Join(folder, c.ID), SegmentSeconds: n.SegmentSeconds, Audio: c.Audio, Motion: c.Motion, Zones: zones})
		}
	}
	cams.mgr.Sync(recs)
}

func (s *Server) nvrLoop() {
	cams.mgr.OnDown = func(id, name string, since time.Time, reason string) {
		msg := fmt.Sprintf("Camera %s has been unreachable since %s: %s", name, since.Format("15:04"), reason)
		s.store.Log("warning", "nvr", "", msg)
		s.notify("warning", "Camera offline", msg)
	}
	cams.mgr.OnUp = func(id, name string, down time.Duration) {
		msg := fmt.Sprintf("Camera %s is back online after %d min", name, int(down.Round(time.Minute).Minutes()))
		s.store.Log("info", "nvr", "", msg)
		s.notify("info", "Camera back online", msg)
	}
	cams.mgr.OnMotion = func(id, name string, at time.Time, picture []byte) {
		// With a local classifier installed, label the event's snapshot
		// (person, vehicle…, the faces when on for the camera); the alert
		// rules, or else the labels, decide whether it notifies: anything
		// else (shadow, foliage…) is recorded but does not notify.
		n := s.nvrState()
		var cam *store.Camera
		for _, c := range n.Cameras {
			if c.ID == id {
				cam = c
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		a := s.analyzeMotion(ctx, n, cam, at, picture, true)
		cancel()
		notify, subject, msg, _ := motionAlert(n, id, name, at, a)
		label, filtered := a.Label, a.Filtered
		// A person or a vehicle: a small notification on the TV too.
		if notify && (label == "person" || detect.Vehicle(label)) && n.TVAlerts {
			tvAlert(name, label, at, picture)
		}
		s.store.Log(map[bool]string{true: "warning", false: "info"}[notify], "nvr", "", msg)
		// One picture per event: the newest ones stay, the folder never grows.
		image := ""
		if folder, err := nvrFolder(s.nvrState().Folder); err == nil && len(picture) > 0 {
			dir := filepath.Join(folder, id, "motion")
			if err := os.MkdirAll(dir, 0o755); err == nil {
				f := filepath.Join(dir, at.Format("2006-01-02_15h04m05s")+".jpg")
				if err := os.WriteFile(f, picture, 0o600); err == nil {
					s.nvrMotionPrune(dir, 10)
					image = "/api/nvr/cameras/" + id + "/motion.jpg"
				}
			}
		}
		// The notification goes out once the event clip is cut (a few seconds
		// after the event): it carries the picture and the clip. Filtered
		// events, and those no alert rule matched, keep their clip on the
		// timeline but do not notify.
		go func() {
			clip := s.nvrEventClip(id, at, label, filtered)
			if !notify {
				return
			}
			s.notifyMedia("warning", subject, msg, image, clip)
		}()
	}
	time.Sleep(15 * time.Second)
	for i := 0; ; i++ {
		if len(s.nvrState().Cameras) == 0 {
			<-s.store.Changed() // no camera: nothing to follow until one is added
			continue
		}
		{
			if i%2 == 0 {
				s.nvrSync() // volumes mounted later, ffmpeg installed since
			}
			if i%40 == 0 {
				s.nvrRetention()
				s.nvrClipsPrune()
			}
			s.frigatePoll()
		}
		time.Sleep(15 * time.Second)
	}
}

// Motion pictures of a camera sit in a "motion" subfolder of its recordings.

// latestMotion returns when the newest movement picture was taken (nil: none).
func latestMotion(dir string) *time.Time {
	f := newestMotion(filepath.Join(dir, "motion"))
	if f == "" {
		return nil
	}
	if fi, err := os.Stat(f); err == nil {
		t := fi.ModTime()
		return &t
	}
	return nil
}

// newestMotion returns the path of the newest picture of a motion folder.
func newestMotion(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	best, bestTime := "", time.Time{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jpg") {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		if fi.ModTime().After(bestTime) {
			best, bestTime = filepath.Join(dir, e.Name()), fi.ModTime()
		}
	}
	return best
}

// nvrMotionPrune keeps the newest keep pictures and deletes the rest.
func (s *Server) nvrMotionPrune(dir string, keep int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type pic struct {
		path string
		mod  time.Time
	}
	var pics []pic
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jpg") {
			continue
		}
		if fi, err := e.Info(); err == nil {
			pics = append(pics, pic{filepath.Join(dir, e.Name()), fi.ModTime()})
		}
	}
	if len(pics) <= keep {
		return
	}
	slices.SortFunc(pics, func(a, b pic) int { return b.mod.Compare(a.mod) })
	for _, p := range pics[keep:] {
		_ = os.Remove(p.path)
	}
}

// clipLabel is the sidecar file of a clip (<name>.label), written when a
// local classifier (nvr.ClassifyMotion) labeled the event's snapshot:
// what the model saw, and whether the event was filtered out of the
// notifications as a false positive (shadow, foliage…).
type clipLabel struct {
	Label    string `json:"label,omitempty"`
	Filtered bool   `json:"filtered,omitempty"`
}

func writeClipLabel(clipsDir, name string, l clipLabel) {
	if l.Label == "" && !l.Filtered {
		return
	}
	if b, err := json.Marshal(l); err == nil {
		_ = os.WriteFile(filepath.Join(clipsDir, name+".label"), b, 0o600)
	}
}

func readClipLabel(clipsDir, name string) clipLabel {
	b, err := os.ReadFile(filepath.Join(clipsDir, name+".label"))
	if err != nil {
		return clipLabel{}
	}
	var l clipLabel
	_ = json.Unmarshal(b, &l)
	return l
}

// nvrEventClip cuts the clip around a motion event (a few seconds before and
// after) into the camera's "clips" folder and returns its URL path, or "" when
// it could not be cut (the notification then only carries the picture).
// label/filtered (from the local classifier) are stored as the clip's sidecar.
func (s *Server) nvrEventClip(id string, at time.Time, label string, filtered bool) string {
	n := s.nvrState()
	if !nvr.Installed() {
		return ""
	}
	folder, err := nvrFolder(n.Folder)
	if err != nil {
		return ""
	}
	pre, post := n.ClipPre, n.ClipPost
	if pre <= 0 {
		pre = 10
	}
	if post <= 0 {
		post = 10
	}
	pre, post = min(pre, 120), min(post, 120)
	dir := filepath.Join(folder, id)
	// Close the segment holding the moment before the event, let the "after"
	// part be recorded, close it too, then cut the window from closed files.
	cams.mgr.Roll(id)
	time.Sleep(time.Duration(post) * time.Second)
	cams.mgr.Roll(id)
	time.Sleep(2 * time.Second)
	clipsDir := filepath.Join(dir, "clips")
	if err := os.MkdirAll(clipsDir, 0o755); err != nil {
		return ""
	}
	name := at.Format(nvr.ClipLayout) + nvr.ClipExt(dir)
	out := filepath.Join(clipsDir, name)
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(pre+post+60)*time.Second)
	defer cancel()
	if err := nvr.CutEventClip(ctx, dir, out, at, time.Duration(pre)*time.Second, time.Duration(post)*time.Second); err != nil {
		slog.Warn("event clip failed", "camera", id, "err", err)
		_ = os.Remove(out)
		return ""
	}
	writeClipLabel(clipsDir, name, clipLabel{Label: label, Filtered: filtered})
	slog.Info("event clip recorded", "camera", id, "clip", name)
	if n := nvr.PruneClips(clipsDir, n.ClipKeepDays, 0, time.Now()); n > 0 {
		slog.Info("old event clips deleted", "camera", id, "count", n)
	}
	return "/api/nvr/cameras/" + id + "/clips/" + name
}

// nvrClipsPrune deletes the expired event clips of every camera.
func (s *Server) nvrClipsPrune() {
	n := s.nvrState()
	folder, err := nvrFolder(n.Folder)
	if err != nil {
		return
	}
	for _, c := range n.Cameras {
		dir := filepath.Join(folder, c.ID, "clips")
		if n := nvr.PruneClips(dir, n.ClipKeepDays, 0, time.Now()); n > 0 {
			slog.Info("old event clips deleted", "camera", c.Name, "count", n)
		}
	}
}

// nvrRetention deletes the oldest segments of each camera beyond its limits.
func (s *Server) nvrRetention() int {
	n := s.nvrState()
	folder, err := nvrFolder(n.Folder)
	if err != nil {
		return 0
	}
	deleted := 0
	for _, c := range n.Cameras {
		if c.KeepDays <= 0 && c.MaxGB <= 0 {
			continue
		}
		dir := filepath.Join(folder, c.ID)
		segs, err := nvr.ListSegments(dir, cams.mgr.Recording(c.ID))
		if err != nil {
			continue
		}
		old := nvr.Expired(segs, time.Now(), c.KeepDays, int64(c.MaxGB*(1<<30)))
		if len(old) == 0 {
			continue
		}
		rt, err := os.OpenRoot(dir)
		if err != nil {
			continue
		}
		for _, seg := range old {
			if rt.Remove(seg.Name) == nil {
				deleted++
			}
		}
		rt.Close()
		slog.Info("camera retention", "camera", c.Name, "deleted", len(old))
	}
	return deleted
}

type cameraView struct {
	store.Camera
	Status      nvr.Status `json:"status"`
	Size        int64      `json:"size"`
	Segments    int        `json:"segments"`
	Oldest      *time.Time `json:"oldest,omitempty"`
	FrigateName string     `json:"frigateName,omitempty"`
	// MotionAt is when the newest movement picture was taken.
	MotionAt *time.Time `json:"motionAt,omitempty"`
}

func cameraViewOf(n store.NVR, c *store.Camera, names map[string]string) cameraView {
	v := cameraView{Camera: *c, Status: cams.mgr.Status(c.ID)}
	if v.Password != "" {
		v.Password = masked
	}
	if c.Engine == "frigate" {
		v.FrigateName = names[c.ID]
		if c.Enabled {
			v.Status = nvr.Status{State: "frigate"}
		}
	}
	if !c.Enabled {
		v.Status = nvr.Status{State: "disabled"}
	}
	if d := camFolder(n, c); d != "" {
		v.MotionAt = latestMotion(d)
		if segs, err := nvr.ListSegments(d, false); err == nil {
			v.Segments = len(segs)
			for _, sg := range segs {
				v.Size += sg.Size
			}
			if len(segs) > 0 {
				t := segs[0].Start
				v.Oldest = &t
			}
		}
	}
	return v
}

func frigateNames(n store.NVR) map[string]string {
	var ids, names []string
	for _, c := range n.Cameras {
		ids = append(ids, c.ID)
		names = append(names, c.Name)
	}
	return nvr.FrigateNames(ids, names)
}

type cameraReq struct {
	Name     string  `json:"name"`
	URL      string  `json:"url"`
	SubURL   string  `json:"subUrl"`
	Username string  `json:"username"`
	Password string  `json:"password"`
	Enabled  *bool   `json:"enabled"`
	Engine   string  `json:"engine"`
	Audio    bool    `json:"audio"`
	Motion   bool    `json:"motion"`
	Faces    bool    `json:"faces"`
	Zones    string  `json:"zones,omitempty"`
	KeepDays int     `json:"keepDays"`
	MaxGB    float64 `json:"maxGb"`
}

// apply validates req into c; old is the stored camera (nil when adding).
func (req cameraReq) apply(c, old *store.Camera) error {
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 64 {
		return badRequest("the camera name must have 1 to 64 characters")
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return badRequest("the camera name contains invalid characters")
		}
	}
	main, user, pass, err := nvr.ParseURL(req.URL)
	if err != nil {
		return badErr(err)
	}
	sub := ""
	if strings.TrimSpace(req.SubURL) != "" {
		if sub, _, _, err = nvr.ParseURL(req.SubURL); err != nil {
			return badRequest("sub-stream: " + err.Error())
		}
	}
	// Credentials typed in the URL go to the (masked) fields.
	if req.Username == "" && user != "" {
		req.Username, req.Password = user, pass
	}
	if req.Password == masked {
		req.Password = ""
		if old != nil {
			req.Password = old.Password
		}
	}
	if err := nvr.ValidCredential(req.Username); err != nil {
		return badErr(err)
	}
	if err := nvr.ValidCredential(req.Password); err != nil {
		return badErr(err)
	}
	switch req.Engine {
	case "", "builtin":
		req.Engine = ""
	case "frigate":
	default:
		return badRequest("the engine must be builtin or frigate")
	}
	if req.KeepDays < 0 || req.KeepDays > 3650 || req.MaxGB < 0 || req.MaxGB > 1e6 {
		return badRequest("invalid retention")
	}
	c.Name, c.URL, c.SubURL, c.Username, c.Password = name, main, sub, req.Username, req.Password
	c.Engine, c.Audio, c.KeepDays, c.MaxGB = req.Engine, req.Audio, req.KeepDays, req.MaxGB
	if req.Engine != "" {
		c.Motion = false // motion detection is a built-in engine feature
		c.Zones = ""
		c.Faces = false
	} else {
		c.Motion = req.Motion
		c.Faces = req.Faces
		zones, err := nvr.ParseZones(req.Zones)
		if err != nil {
			return badErr(err)
		}
		if len(zones) == 0 {
			c.Zones = ""
		} else if b, err := json.Marshal(zones); err == nil {
			c.Zones = string(b)
		}
	}
	if req.Enabled != nil {
		c.Enabled = *req.Enabled
	}
	return nil
}

func nameTaken(st *store.State, name, except string) bool {
	for _, c := range st.NVR.Cameras {
		if c.ID != except && strings.EqualFold(c.Name, name) {
			return true
		}
	}
	return false
}

// segmentFile opens a segment of a camera through os.Root (no link leads outside).
func (s *Server) segmentFile(r *http.Request) (*os.File, os.FileInfo, *store.Camera, error) {
	c, n, err := s.nvrCamera(r.PathValue("id"))
	if err != nil {
		return nil, nil, nil, err
	}
	name := r.PathValue("name")
	if _, ok := nvr.ParseSegmentName(name, time.Local); !ok {
		return nil, nil, nil, notFound("recording not found")
	}
	d := camFolder(n, c)
	if d == "" {
		return nil, nil, nil, notFound("recording not found")
	}
	rt, err := os.OpenRoot(d)
	if err != nil {
		return nil, nil, nil, notFound("recording not found")
	}
	defer rt.Close()
	f, err := rt.Open(name)
	if err != nil {
		return nil, nil, nil, notFound("recording not found")
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		return nil, nil, nil, notFound("recording not found")
	}
	return f, info, c, nil
}

func videoType(name string) string {
	if strings.HasSuffix(name, ".mkv") {
		return "video/x-matroska"
	}
	return "video/mp4"
}

func (s *Server) nvrRoutes() {
	s.detectionRoutes()
	s.frigateRoutes()
	s.nvrLiveRoutes()
	s.admin("GET /api/nvr", func(r *http.Request) (any, error) {
		n := s.nvrState()
		names := frigateNames(n)
		list := []cameraView{}
		for _, c := range n.Cameras {
			list = append(list, cameraViewOf(n, c, names))
		}
		folderErr := ""
		if n.Folder != "" {
			if _, err := nvrFolder(n.Folder); err != nil {
				folderErr = err.Error()
			}
		}
		var vols []map[string]any
		for _, t := range s.scanTargets() {
			if t.Kind == "share" {
				continue
			}
			u, _ := storage.StatFS(t.Path)
			vols = append(vols, map[string]any{"path": t.Path, "label": t.Label, "free": u.Free})
		}
		return map[string]any{
			"installed": nvr.Installed(), "folder": n.Folder, "folderError": folderErr,
			"alertMinutes": max(n.AlertMinutes, 0), "segmentSeconds": n.SegmentSeconds,
			"clipPre": n.ClipPre, "clipPost": n.ClipPost, "clipKeepDays": n.ClipKeepDays,
			"cameras": list, "volumes": vols, "frigate": s.frigateView(r.Context(), n),
			// The local object classifier labels the motion events and filters
			// the false positives out of the notifications.
			"classifierInstalled": nvr.ClassifierInstalled(),
			"detection":           s.detectionView(),
		}, nil
	})
	s.admin("PUT /api/nvr/settings", func(r *http.Request) (any, error) {
		var req struct {
			Folder         string `json:"folder"`
			AlertMinutes   int    `json:"alertMinutes"`
			SegmentSeconds int    `json:"segmentSeconds"`
			ClipPre        int    `json:"clipPre"`
			ClipPost       int    `json:"clipPost"`
			ClipKeepDays   int    `json:"clipKeepDays"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		folder, err := nvrFolder(req.Folder)
		if err != nil {
			return nil, err
		}
		if req.AlertMinutes < 0 || req.AlertMinutes > 1440 {
			return nil, badRequest("the alert delay must be 1 to 1440 minutes")
		}
		if req.SegmentSeconds != 0 && (req.SegmentSeconds < 10 || req.SegmentSeconds > 3600) {
			return nil, badRequest("the segment length must be 10 to 3600 seconds")
		}
		for _, v := range []int{req.ClipPre, req.ClipPost} {
			if v != 0 && (v < 2 || v > 120) {
				return nil, badRequest("the clip must start 2 to 120 seconds before and after the event")
			}
		}
		if req.ClipKeepDays != 0 && (req.ClipKeepDays < 1 || req.ClipKeepDays > 3650) {
			return nil, badRequest("the clips must be kept 1 to 3650 days")
		}
		if err := os.MkdirAll(folder, 0o755); err != nil {
			return nil, err
		}
		err = s.store.Update(func(st *store.State) error {
			st.NVR.Folder, st.NVR.AlertMinutes, st.NVR.SegmentSeconds = folder, req.AlertMinutes, req.SegmentSeconds
			st.NVR.ClipPre, st.NVR.ClipPost, st.NVR.ClipKeepDays = req.ClipPre, req.ClipPost, req.ClipKeepDays
			return nil
		})
		if err != nil {
			return nil, err
		}
		s.audit(r, "nvr", "Surveillance recordings folder: "+folder)
		go s.nvrSync()
		return nil, nil
	})

	// ---- Cameras ----
	s.admin("POST /api/nvr/cameras", func(r *http.Request) (any, error) {
		var req cameraReq
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		c := &store.Camera{ID: shortID(), Enabled: true, CreatedAt: time.Now()}
		if err := req.apply(c, nil); err != nil {
			return nil, err
		}
		err := s.store.Update(func(st *store.State) error {
			if len(st.NVR.Cameras) >= maxCameras {
				return badRequest(fmt.Sprintf("at most %d cameras", maxCameras))
			}
			if nameTaken(st, c.Name, "") {
				return badRequest("a camera with this name already exists")
			}
			st.NVR.Cameras = append(st.NVR.Cameras, c)
			return nil
		})
		if err != nil {
			return nil, err
		}
		s.audit(r, "nvr", "Added camera "+c.Name)
		go s.nvrSync()
		if c.Engine == "frigate" {
			s.frigateApply(userOf(r))
		}
		n := s.nvrState()
		return cameraViewOf(n, c, frigateNames(n)), nil
	})
	s.admin("PUT /api/nvr/cameras/{id}", func(r *http.Request) (any, error) {
		var req cameraReq
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		id := r.PathValue("id")
		var name string
		var frigate, forgetFaces bool
		err := s.store.Update(func(st *store.State) error {
			for _, c := range st.NVR.Cameras {
				if c.ID != id {
					continue
				}
				next := *c
				if err := req.apply(&next, c); err != nil {
					return err
				}
				if next.Faces && !st.NVR.Faces {
					next.Faces = false // face recognition is off for the NAS
				}
				forgetFaces = c.Faces && !next.Faces
				if nameTaken(st, next.Name, id) {
					return badRequest("a camera with this name already exists")
				}
				frigate = c.Engine == "frigate" || next.Engine == "frigate"
				*c = next
				name = c.Name
				return nil
			}
			return notFound("camera not found")
		})
		if err != nil {
			return nil, err
		}
		s.audit(r, "nvr", "Changed camera "+name)
		if forgetFaces {
			// Turned off for this camera: what was learned from it goes.
			if err := camfaces.ForgetCamera(id); err != nil {
				slog.Warn("faces of a camera", "err", err)
			}
		}
		cams.mgr.Forget(id) // the live view and recorder restart with the new settings
		go s.nvrSync()
		if frigate {
			s.frigateApply(userOf(r))
		}
		return nil, nil
	})
	s.admin("DELETE /api/nvr/cameras/{id}", func(r *http.Request) (any, error) {
		c, n, err := s.nvrCamera(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		err = s.store.Update(func(st *store.State) error {
			for i, x := range st.NVR.Cameras {
				if x.ID == c.ID {
					st.NVR.Cameras = append(st.NVR.Cameras[:i], st.NVR.Cameras[i+1:]...)
					return nil
				}
			}
			return notFound("camera not found")
		})
		if err != nil {
			return nil, err
		}
		cams.mgr.Forget(c.ID)
		s.forgetCameraDetection(c.ID)
		go s.nvrSync()
		msg := "Deleted camera " + c.Name
		if r.URL.Query().Get("recordings") == "1" {
			if d := camFolder(n, c); d != "" {
				if _, err := nvrFolder(d); err == nil {
					_ = os.RemoveAll(d)
					msg = "Deleted camera " + c.Name + " and its recordings"
				}
			}
		}
		s.audit(r, "nvr", msg)
		if c.Engine == "frigate" {
			s.frigateApply(userOf(r))
		}
		return nil, nil
	})
	// Connection test: one picture of the stream, as JPEG.
	s.adminRaw("POST /api/nvr/test", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		var req struct {
			cameraReq
			ID     string `json:"id"`
			Stream string `json:"stream"` // main | sub
		}
		if err := decode(r, &req); err != nil {
			writeErr(w, err)
			return
		}
		var old *store.Camera
		if req.ID != "" {
			c, _, err := s.nvrCamera(req.ID)
			if err != nil {
				writeErr(w, err)
				return
			}
			old = c
		}
		if !nvr.Installed() {
			writeErr(w, badRequest("ffmpeg is not installed"))
			return
		}
		if req.Name == "" {
			req.Name = "test"
		}
		var c store.Camera
		if err := req.cameraReq.apply(&c, old); err != nil {
			writeErr(w, err)
			return
		}
		stream := c.URL
		if req.Stream == "sub" {
			if c.SubURL == "" {
				writeErr(w, badRequest("no sub-stream"))
				return
			}
			stream = c.SubURL
		}
		img, err := nvr.Snapshot(r.Context(), nvr.WithCredentials(stream, c.Username, c.Password))
		if err != nil {
			writeErr(w, &Error{Status: http.StatusBadGateway, Msg: "connection failed: " + err.Error()})
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(img)
	})
	s.adminRaw("GET /api/nvr/cameras/{id}/live.jpg", func(w http.ResponseWriter, r *http.Request) {
		c, _, err := s.nvrCamera(r.PathValue("id"))
		if err != nil {
			writeErr(w, err)
			return
		}
		if !c.Enabled {
			writeErr(w, badRequest("the camera is disabled"))
			return
		}
		if !nvr.Installed() {
			writeErr(w, badRequest("ffmpeg is not installed"))
			return
		}
		stream, sub := c.URL, false
		if c.SubURL != "" {
			stream, sub = c.SubURL, true
		}
		p, err := cams.mgr.Live(c.ID, nvr.WithCredentials(stream, c.Username, c.Password), sub, 10*time.Second)
		if err != nil {
			writeErr(w, &Error{Status: http.StatusServiceUnavailable, Msg: err.Error()})
			return
		}
		img, err := os.ReadFile(p)
		if err != nil {
			writeErr(w, &Error{Status: http.StatusServiceUnavailable, Msg: "no picture from the camera yet"})
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(img)
	})

	// Motion picture: the newest one taken by the movement detector.
	s.adminRaw("GET /api/nvr/cameras/{id}/motion.jpg", func(w http.ResponseWriter, r *http.Request) {
		c, n, err := s.nvrCamera(r.PathValue("id"))
		if err != nil {
			writeErr(w, err)
			return
		}
		dir := camFolder(n, c)
		if dir == "" {
			writeErr(w, badRequest("no recordings folder"))
			return
		}
		f := newestMotion(filepath.Join(dir, "motion"))
		if f == "" {
			writeErr(w, &Error{Status: http.StatusServiceUnavailable, Msg: "no movement has been detected yet"})
			return
		}
		img, err := os.ReadFile(f)
		if err != nil {
			writeErr(w, err)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(img)
	})

	// ---- Event clips (cut around each motion event) ----
	type clipView struct {
		Name string    `json:"name"`
		At   time.Time `json:"at"`
		Size int64     `json:"size"`
		// Label/Filtered come from the local classifier sidecar (.label): what
		// the model saw in the event's snapshot, and whether it was filtered
		// out of the notifications as a false positive (shadow, foliage…).
		Label    string `json:"label,omitempty"`
		Filtered bool   `json:"filtered,omitempty"`
	}
	s.admin("GET /api/nvr/cameras/{id}/clips", func(r *http.Request) (any, error) {
		c, n, err := s.nvrCamera(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		// Optional ?day=2006-01-02: only the events of that local day.
		var dayStart, dayEnd time.Time
		if day := strings.TrimSpace(r.URL.Query().Get("day")); day != "" {
			t, perr := time.ParseInLocation("2006-01-02", day, time.Local)
			if perr != nil {
				return nil, badRequest("invalid day (expected YYYY-MM-DD)")
			}
			dayStart, dayEnd = t, t.AddDate(0, 0, 1)
		}
		list := []clipView{}
		if d := camFolder(n, c); d != "" {
			if entries, err := os.ReadDir(filepath.Join(d, "clips")); err == nil {
				for _, e := range entries {
					if e.IsDir() {
						continue
					}
					at, ok := nvr.ParseClipName(e.Name())
					if !ok {
						continue
					}
					if !dayStart.IsZero() && (at.Before(dayStart) || !at.Before(dayEnd)) {
						continue
					}
					cv := clipView{Name: e.Name(), At: at}
					if fi, err := e.Info(); err == nil {
						cv.Size = fi.Size()
					}
					if l := readClipLabel(filepath.Join(d, "clips"), e.Name()); l.Label != "" || l.Filtered {
						cv.Label, cv.Filtered = l.Label, l.Filtered
					}
					list = append(list, cv)

				}
			}
		}
		slices.SortFunc(list, func(a, b clipView) int { return b.At.Compare(a.At) })
		return map[string]any{"clips": list}, nil
	})
	// clipPath resolves a clip name to its file (the name pattern forbids any
	// path separator, so the join cannot escape the clips folder).
	clipPath := func(r *http.Request) (string, *store.Camera, error) {
		c, n, err := s.nvrCamera(r.PathValue("id"))
		if err != nil {
			return "", nil, err
		}
		name := r.PathValue("name")
		if _, ok := nvr.ParseClipName(name); !ok {
			return "", nil, notFound("clip not found")
		}
		d := camFolder(n, c)
		if d == "" {
			return "", nil, notFound("clip not found")
		}
		p := filepath.Join(d, "clips", name)
		if fi, err := os.Stat(p); err != nil || !fi.Mode().IsRegular() {
			return "", nil, notFound("clip not found")
		}
		return p, c, nil
	}
	s.adminRaw("GET /api/nvr/cameras/{id}/clips/{name}", func(w http.ResponseWriter, r *http.Request) {
		p, c, err := clipPath(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		f, err := os.Open(p)
		if err != nil {
			writeErr(w, notFound("clip not found"))
			return
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			writeErr(w, err)
			return
		}
		w.Header().Set("Content-Type", videoType(info.Name()))
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
		if r.URL.Query().Get("download") == "1" {
			w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": c.Name + " " + info.Name()}))
		}
		http.ServeContent(w, r, info.Name(), info.ModTime(), f)
	})
	s.admin("DELETE /api/nvr/cameras/{id}/clips/{name}", func(r *http.Request) (any, error) {
		p, _, err := clipPath(r)
		if err != nil {
			return nil, err
		}
		if err := os.Remove(p); err != nil {
			return nil, notFound("clip not found")
		}
		return nil, nil
	})

	// ---- Recordings ----
	s.admin("GET /api/nvr/cameras/{id}/recordings", func(r *http.Request) (any, error) {
		c, n, err := s.nvrCamera(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		segs := []nvr.Segment{}
		if d := camFolder(n, c); d != "" {
			if segs, err = nvr.ListSegments(d, cams.mgr.Recording(c.ID)); err != nil {
				return nil, err
			}
		}
		days := nvr.Days(segs, time.Local)
		day := r.URL.Query().Get("day")
		if day == "" {
			day = time.Now().Format("2006-01-02")
			if len(days) > 0 {
				day = days[0]
			}
		}
		list, err := nvr.Day(segs, day, time.Local)
		if err != nil {
			return nil, badRequest("invalid day")
		}
		return map[string]any{"days": days, "day": day, "segments": list}, nil
	})
	s.adminRaw("GET /api/nvr/cameras/{id}/recordings/{name}", func(w http.ResponseWriter, r *http.Request) {
		f, info, c, err := s.segmentFile(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		defer f.Close()
		w.Header().Set("Content-Type", videoType(info.Name()))
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
		if r.URL.Query().Get("download") == "1" {
			w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": c.Name + " " + info.Name()}))
		}
		http.ServeContent(w, r, info.Name(), info.ModTime(), f)
	})
	// A clip cut out of a segment (stream copy), downloaded as MP4.
	s.adminRaw("GET /api/nvr/cameras/{id}/recordings/{name}/clip", func(w http.ResponseWriter, r *http.Request) {
		f, info, c, err := s.segmentFile(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		p := f.Name()
		f.Close()
		from, to := qInt(r, "from", 0), qInt(r, "to", 0)
		if from < 0 || to <= from || to-from > 3*3600 {
			writeErr(w, badRequest("invalid clip range"))
			return
		}
		cmd := exec.CommandContext(r.Context(), "ffmpeg", nvr.ClipArgs(p, from, to-from)...)
		w.Header().Set("Content-Type", "video/mp4")
		base := strings.TrimSuffix(info.Name(), filepath.Ext(info.Name()))
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": fmt.Sprintf("%s %s +%ds.mp4", c.Name, base, from)}))
		cmd.Stdout = w
		if err := cmd.Run(); err != nil && r.Context().Err() == nil {
			slog.Warn("clip export failed", "err", err)
		}
	})
	// How a segment reaches the browser (hevc=1/av1=1: codecs it decodes).
	s.admin("GET /api/nvr/cameras/{id}/recordings/{name}/info", func(r *http.Request) (any, error) {
		f, info, _, err := s.segmentFile(r)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		pr, err := nvr.ProbeSegment(r.Context(), f, info)
		if err != nil {
			return nil, &Error{Status: http.StatusUnprocessableEntity, Msg: "unreadable recording"}
		}
		plan, err := mediaplay.Decide(pr, info.Name(), mediaplay.CapsFrom(r), -1)
		if err != nil || plan.Video == nil {
			return nil, &Error{Status: http.StatusUnprocessableEntity, Msg: "the recording has no video"}
		}
		audio := ""
		if plan.Audio != nil {
			audio = plan.Audio.Codec
		}
		return map[string]any{"video": plan.Video.Codec, "audio": audio, "duration": pr.Duration, "mode": plan.Mode, "direct": plan.Mode == mediaplay.Native}, nil
	})
	// A segment for the browser: the file itself when it plays as it is,
	// else fragmented MP4 (remux or H.264 transcode) from ?start= seconds.
	s.adminRaw("GET /api/nvr/cameras/{id}/recordings/{name}/play", func(w http.ResponseWriter, r *http.Request) {
		f, info, _, err := s.segmentFile(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		defer f.Close()
		if v := r.URL.Query().Get("start"); v != "" {
			if x, err := strconv.ParseFloat(v, 64); err != nil || x < 0 || x > 24*3600 {
				writeErr(w, badRequest("invalid start"))
				return
			}
		}
		pr, err := nvr.ProbeSegment(r.Context(), f, info)
		if err != nil {
			writeErr(w, &Error{Status: http.StatusUnprocessableEntity, Msg: "unreadable recording"})
			return
		}
		plan, err := mediaplay.Decide(pr, info.Name(), mediaplay.CapsFrom(r), -1)
		if err != nil {
			writeErr(w, &Error{Status: http.StatusUnprocessableEntity, Msg: "the recording has no video"})
			return
		}
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
		if plan.Mode == mediaplay.Native {
			w.Header().Set("Content-Type", plan.Type)
			http.ServeContent(w, r, info.Name(), info.ModTime(), f)
			return
		}
		err = mediaplay.Default.Stream(w, r, f, plan, mediaplay.StartFrom(r))
		switch {
		case errors.Is(err, mediaplay.ErrBusy):
			writeErr(w, &Error{Status: http.StatusServiceUnavailable, Msg: err.Error()})
		case err != nil:
			slog.Warn("recording playback failed", "file", f.Name(), "err", err)
			w.Header().Del("Content-Type")
			writeErr(w, &Error{Status: http.StatusUnprocessableEntity, Msg: "this recording cannot be converted for the browser"})
		}
	})
	s.admin("POST /api/nvr/cleanup", func(r *http.Request) (any, error) {
		return map[string]int{"deleted": s.nvrRetention()}, nil
	})

	// ---- Frigate ----
	s.admin("GET /api/nvr/frigate/config", func(r *http.Request) (any, error) {
		o := s.frigateOptions(s.nvrState())
		return map[string]any{"config": nvr.FrigateConfig(o), "detector": o.Detector}, nil
	})
	s.admin("PUT /api/nvr/frigate", func(r *http.Request) (any, error) {
		var req store.FrigateState
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		switch req.Detector {
		case "", "auto":
			req.Detector = ""
		case "cpu", "openvino", "edgetpu":
		default:
			return nil, badRequest("unknown detector")
		}
		known := map[string]bool{}
		for _, o := range nvr.FrigateObjects {
			known[o] = true
		}
		for _, o := range req.Objects {
			if !known[o] {
				return nil, badRequest("unknown object: " + o)
			}
		}
		if req.NotifyMinutes < 0 || req.NotifyMinutes > 1440 {
			return nil, badRequest("invalid notification interval")
		}
		if err := s.store.Update(func(st *store.State) error { st.NVR.Frigate = req; return nil }); err != nil {
			return nil, err
		}
		s.audit(r, "nvr", "Changed the Frigate options")
		s.frigateApply(userOf(r))
		return nil, nil
	})
	s.admin("POST /api/nvr/frigate/install", func(r *http.Request) (any, error) {
		if err := s.requireDocker(); err != nil {
			return nil, err
		}
		n := s.nvrState()
		folder, err := nvrFolder(n.Folder)
		if err != nil {
			return nil, badRequest("choose the recordings folder first")
		}
		s.audit(r, "apps", "Installing Frigate")
		return s.jobs.Start("app", "Install Frigate", userOf(r), func(ctx context.Context, j *jobs.Job) error {
			cams.frigateMu.Lock()
			defer cams.frigateMu.Unlock()
			return s.frigateDeploy(ctx, j, folder, true)
		}), nil
	})
}

// ---- Frigate ----

func frigateInstalled() bool {
	b, err := os.ReadFile(filepath.Join(docker.StacksDir, docker.FrigateStack, ".strata-app"))
	return err == nil && strings.TrimSpace(string(b)) == "frigate"
}

func (s *Server) frigateOptions(n store.NVR) nvr.FrigateOptions {
	names := frigateNames(n)
	o := nvr.FrigateOptions{Detector: nvr.ResolveDetector(n.Frigate.Detector, nvr.IntelGPU(), nvr.CoralUSB()), Objects: n.Frigate.Objects}
	if len(o.Objects) == 0 {
		o.Objects = []string{"person", "car"}
	}
	for _, c := range n.Cameras {
		if c.Enabled && c.Engine == "frigate" {
			o.Cameras = append(o.Cameras, nvr.FrigateCamera{Name: names[c.ID], Main: c.URL, Sub: c.SubURL, User: c.Username, Pass: c.Password, KeepDays: c.KeepDays})
		}
	}
	return o
}

func (s *Server) frigateView(ctx context.Context, n store.NVR) map[string]any {
	o := s.frigateOptions(n)
	v := map[string]any{
		"installed": frigateInstalled(), "docker": docker.Available(), "detector": n.Frigate.Detector, "resolved": o.Detector,
		"intelGpu": nvr.IntelGPU(), "coral": nvr.CoralUSB(), "objects": o.Objects, "allObjects": nvr.FrigateObjects,
		"notify": n.Frigate.Notify, "notifyMinutes": n.Frigate.NotifyMinutes, "cameras": len(o.Cameras),
	}
	if frigateInstalled() {
		v["running"] = docker.StackRunning(ctx, docker.FrigateStack)
		v["webPort"] = docker.EnvValue(docker.FrigateStack, "WEB_PORT")
		v["mediaDir"] = docker.EnvValue(docker.FrigateStack, "MEDIA_DIR")
	}
	cams.frigateMu.Lock()
	if cams.frigateErr != "" {
		v["error"] = cams.frigateErr
	}
	cams.frigateMu.Unlock()
	return v
}

// frigateWrite writes config.yml and the credential files.
func (s *Server) frigateWrite(configDir string) error {
	o := s.frigateOptions(s.nvrState())
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(nvr.FrigateSecretsDir, 0o700); err != nil {
		return err
	}
	_ = os.Chmod(nvr.FrigateSecretsDir, 0o700)
	secrets := nvr.FrigateSecrets(o)
	old, _ := os.ReadDir(nvr.FrigateSecretsDir)
	for _, e := range old {
		if _, keep := secrets[e.Name()]; !keep && strings.HasPrefix(e.Name(), "FRIGATE_") {
			_ = os.Remove(filepath.Join(nvr.FrigateSecretsDir, e.Name()))
		}
	}
	for k, v := range secrets {
		if err := sys.WriteFileAtomic(filepath.Join(nvr.FrigateSecretsDir, k), []byte(v), 0o600); err != nil {
			return err
		}
	}
	return sys.WriteFileAtomic(filepath.Join(configDir, "config.yml"), []byte(nvr.FrigateConfig(o)), 0o644)
}

// frigateDeploy writes the stack (devices for this hardware), the
// configuration, and starts or restarts Frigate. An App Center install keeps
// its folders and ports.
func (s *Server) frigateDeploy(ctx context.Context, j *jobs.Job, folder string, up bool) error {
	app := docker.FindApp("frigate")
	if app == nil {
		return errors.New("frigate is not in the catalog")
	}
	values := map[string]string{
		"WEB_PORT": "8971", "API_PORT": "5005",
		"CONFIG_DIR": filepath.Join(folder, "frigate", "config"), "MEDIA_DIR": filepath.Join(folder, "frigate", "media"),
	}
	if frigateInstalled() {
		for k := range values {
			if v := docker.EnvValue(docker.FrigateStack, k); v != "" {
				values[k] = v
			}
		}
	}
	env, dirs, err := app.RenderEnv(values)
	if err != nil {
		return err
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	o := s.frigateOptions(s.nvrState())
	var devices []string
	if gpu := nvr.IntelGPU(); gpu != "" {
		devices = append(devices, gpu)
		j.Logf("Intel GPU %s passed through (video decoding, OpenVINO)", gpu)
	}
	if o.Detector == "edgetpu" {
		devices = append(devices, "/dev/bus/usb")
		j.Logf("Coral USB accelerator passed through")
	}
	j.Logf("Detector: %s, %d camera(s)", o.Detector, len(o.Cameras))
	if err := s.frigateWrite(values["CONFIG_DIR"]); err != nil {
		return err
	}
	if err := docker.SaveStack(ctx, docker.FrigateStack, docker.FrigateCompose(devices, 64+32*len(o.Cameras)), env, "frigate"); err != nil {
		return err
	}
	action := "restart"
	if up {
		action = "up"
		j.Logf("Deploying Frigate (large image: the first download takes a while)...")
	}
	return docker.StackAction(ctx, docker.FrigateStack, action, j)
}

// frigateApply regenerates Frigate's configuration and restarts it, when installed.
func (s *Server) frigateApply(user string) {
	if !frigateInstalled() || !docker.Available() {
		return
	}
	s.jobs.Start("app", "Update the Frigate configuration", user, func(ctx context.Context, j *jobs.Job) error {
		cams.frigateMu.Lock()
		defer cams.frigateMu.Unlock()
		dir := docker.EnvValue(docker.FrigateStack, "CONFIG_DIR")
		if !filepath.IsAbs(dir) {
			return errors.New("the Frigate stack has no config folder")
		}
		if err := s.frigateWrite(dir); err != nil {
			return err
		}
		if !docker.StackRunning(ctx, docker.FrigateStack) {
			return nil
		}
		return docker.StackAction(ctx, docker.FrigateStack, "restart", j)
	})
}

// frigateAPI is the address of Frigate's API on the loopback (its internal
// port, without sign-in: StrataOS checks the administrator itself).
func frigateAPI() (string, bool) {
	if !frigateInstalled() {
		return "", false
	}
	port, err := strconv.Atoi(docker.EnvValue(docker.FrigateStack, "API_PORT"))
	if err != nil || port < 1 || port > 65535 {
		return "", false
	}
	return fmt.Sprintf("http://127.0.0.1:%d", port), true
}

// frigateCamera returns a camera recorded by Frigate and its name there.
func (s *Server) frigateCamera(id string) (*store.Camera, string, error) {
	c, n, err := s.nvrCamera(id)
	if err != nil {
		return nil, "", err
	}
	if c.Engine != "frigate" {
		return nil, "", badRequest("this camera is not recorded by Frigate")
	}
	return c, frigateNames(n)[c.ID], nil
}

// frigateRoutes: the recordings of Frigate (events with a clip), listed in
// the Recordings tab and played through StrataOS.
func (s *Server) frigateRoutes() {
	s.admin("GET /api/nvr/cameras/{id}/frigate/events", func(r *http.Request) (any, error) {
		_, name, err := s.frigateCamera(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		day := r.URL.Query().Get("day")
		if day == "" {
			day = time.Now().Format("2006-01-02")
		}
		from, err := time.ParseInLocation("2006-01-02", day, time.Local)
		if err != nil {
			return nil, badRequest("invalid day")
		}
		out := map[string]any{"installed": frigateInstalled(), "day": day, "events": []any{}}
		if p := docker.EnvValue(docker.FrigateStack, "WEB_PORT"); frigateInstalled() && p != "" {
			out["webPort"] = p
		}
		base, ok := frigateAPI()
		if !ok {
			return out, nil
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+nvr.FrigateEventsPath(name, float64(from.Unix()), float64(from.AddDate(0, 0, 1).Unix())), nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			out["error"] = "Frigate does not answer: is it running?"
			return out, nil
		}
		defer resp.Body.Close()
		var events []nvr.FrigateEvent
		if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&events) != nil {
			out["error"] = fmt.Sprintf("unexpected answer from Frigate (HTTP %d)", resp.StatusCode)
			return out, nil
		}
		type ev struct {
			ID    string     `json:"id"`
			Label string     `json:"label"`
			Score float64    `json:"score"`
			Start time.Time  `json:"start"`
			End   *time.Time `json:"end,omitempty"`
		}
		list := []ev{}
		for _, e := range nvr.FrigateClips(events, name) {
			v := ev{ID: e.ID, Label: e.Label, Score: e.Score(), Start: time.UnixMilli(int64(e.StartTime * 1000))}
			if e.EndTime > 0 {
				t := time.UnixMilli(int64(e.EndTime * 1000))
				v.End = &t
			}
			list = append(list, v)
		}
		out["events"] = list
		return out, nil
	})
	// The clip (MP4) or thumbnail of an event, read from Frigate's API.
	s.adminRaw("GET /api/nvr/cameras/{id}/frigate/events/{eid}/{file}", func(w http.ResponseWriter, r *http.Request) {
		c, name, err := s.frigateCamera(r.PathValue("id"))
		if err != nil {
			writeErr(w, err)
			return
		}
		eid, file := r.PathValue("eid"), r.PathValue("file")
		if !nvr.ValidFrigateEventID(eid) || (file != "clip.mp4" && file != "thumbnail.jpg") {
			writeErr(w, notFound("event not found"))
			return
		}
		base, ok := frigateAPI()
		if !ok {
			writeErr(w, notFound("Frigate is not installed"))
			return
		}
		// The event must belong to this camera.
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/events/"+eid, nil)
		resp, err := http.DefaultClient.Do(req)
		var e nvr.FrigateEvent
		if err == nil {
			if resp.StatusCode == http.StatusOK {
				_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&e)
			}
			resp.Body.Close()
		}
		cancel()
		if e.ID != eid || e.Camera != name {
			writeErr(w, notFound("event not found"))
			return
		}
		req, _ = http.NewRequestWithContext(r.Context(), http.MethodGet, base+"/api/events/"+eid+"/"+file, nil)
		if rg := r.Header.Get("Range"); rg != "" {
			req.Header.Set("Range", rg)
		}
		resp, err = http.DefaultClient.Do(req)
		if err != nil {
			writeErr(w, &Error{Status: http.StatusBadGateway, Msg: "Frigate does not answer: is it running?"})
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
			writeErr(w, &Error{Status: http.StatusBadGateway, Msg: fmt.Sprintf("unexpected answer from Frigate (HTTP %d)", resp.StatusCode)})
			return
		}
		h := w.Header()
		for _, k := range []string{"Content-Length", "Content-Range", "Accept-Ranges"} {
			if v := resp.Header.Get(k); v != "" {
				h.Set(k, v)
			}
		}
		if file == "clip.mp4" {
			h.Set("Content-Type", "video/mp4")
		} else {
			h.Set("Content-Type", "image/jpeg")
		}
		h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		if r.URL.Query().Get("download") == "1" {
			at := time.UnixMilli(int64(e.StartTime * 1000)).Format("20060102-150405")
			h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": c.Name + " " + at + " " + e.Label + filepath.Ext(file)}))
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	})
}

// frigatePoll reads Frigate's new events and notifies them.
func (s *Server) frigatePoll() {
	n := s.nvrState()
	if !n.Frigate.Notify || !frigateInstalled() {
		cams.filter = nil
		return
	}
	base, ok := frigateAPI()
	if !ok {
		return
	}
	if cams.filter == nil {
		cams.filter = nvr.NewEventFilter(time.Now())
	}
	f := cams.filter
	url := fmt.Sprintf("%s/api/events?limit=100&include_thumbnails=0&after=%.3f", base, f.After())
	cl := &http.Client{Timeout: 5 * time.Second}
	resp, err := cl.Get(url)
	if err != nil {
		return // Frigate stopped or starting
	}
	defer resp.Body.Close()
	var events []nvr.FrigateEvent
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&events) != nil {
		return
	}
	names := map[string]string{}
	ids := frigateNames(n)
	for _, c := range n.Cameras {
		names[ids[c.ID]] = c.Name
	}
	every := time.Duration(max(n.Frigate.NotifyMinutes, 0)) * time.Minute
	if every == 0 {
		every = 10 * time.Minute
	}
	for _, e := range f.New(events) {
		if !f.ShouldNotify(e.Camera, time.Now(), every) {
			continue
		}
		cam := names[e.Camera]
		if cam == "" {
			cam = e.Camera
		}
		level := "info"
		if e.Label == "person" {
			level = "warning"
		}
		msg := fmt.Sprintf("Frigate detected %s on camera %s (%d%%)", e.Label, cam, int(e.Score()*100))
		s.store.Log(level, "nvr", "", msg)
		s.notify(level, "Surveillance event", msg)
	}
}
