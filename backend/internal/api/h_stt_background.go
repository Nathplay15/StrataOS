package api

// Speech to text in the background (0.21): the films of the cinema library
// that have no subtitle track at all get one generated from their audio,
// and the voice notes of the folders an administrator chose are
// transcribed, so the search finds them by their words. One file at a time,
// at the lowest priority, with the threads and hours of the settings; the
// work pauses (its processes are stopped, then resumed where they were)
// while the NAS is busy (load, a task, a film being converted, a
// transcription someone waits for), runs on battery (UPS or laptop), or
// before a scheduled shutdown. A file is tried once per version: a failure
// is not retried until the file changes.

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"strataos/internal/cinema"
	"strataos/internal/mediaplay"
	"strataos/internal/rootio"
	"strataos/internal/storage"
	"strataos/internal/store"
	"strataos/internal/stt"
	"strataos/internal/sys"
	"strataos/internal/ups"
)

// maxVoiceFolders and maxVoiceFiles bound the voice-note folders and what a
// pass looks at in them.
const (
	maxVoiceFolders = 20
	maxVoiceFiles   = 20000
	maxVoiceDepth   = 6
)

// speechState is the background work of this process.
type speechState struct {
	once sync.Once
	kick chan struct{}

	mu        sync.Mutex
	running   bool
	paused    string // why it waits ("" when it works)
	current   string
	done      int
	total     int
	generated int
	lastErr   string
	cancel    context.CancelFunc // stops the file in progress
	pauser    *stt.Pauser
}

var speechBg speechState

func (b *speechState) init() {
	b.once.Do(func() { b.kick = make(chan struct{}, 1) })
}

func (b *speechState) kickNow() {
	b.init()
	select {
	case b.kick <- struct{}{}:
	default:
	}
}

// settingsChanged stops the file in progress when its source was turned
// off, and looks for work again.
func (b *speechState) settingsChanged(set store.Speech) {
	b.mu.Lock()
	cur, cancel, p := b.current, b.cancel, b.pauser
	b.mu.Unlock()
	if cur != "" && cancel != nil && !speechWanted(set, cur) {
		if p != nil {
			p.Resume() // a stopped process would not see the end signal
		}
		cancel()
	}
	b.kickNow()
}

func (b *speechState) status() map[string]any {
	b.mu.Lock()
	defer b.mu.Unlock()
	return map[string]any{"running": b.running, "paused": b.paused, "current": b.current, "done": b.done,
		"total": b.total, "generated": b.generated, "error": b.lastErr}
}

func (b *speechState) set(f func(b *speechState)) {
	b.mu.Lock()
	f(b)
	b.mu.Unlock()
}

// speechWanted tells whether the settings still ask for a file: a video of
// the library (films) or an audio file under a voice-note folder.
func speechWanted(set store.Speech, p string) bool {
	if cinema.IsVideo(p) {
		return set.Auto
	}
	return slices.ContainsFunc(set.VoiceFolders, func(f string) bool { return strings.HasPrefix(p, f+"/") })
}

// validVoiceFolders checks the voice-note folders an administrator typed:
// absolute folders of the NAS storage, no duplicates.
func validVoiceFolders(in []string) ([]string, error) {
	if len(in) > maxVoiceFolders {
		return nil, badRequest("too many voice-note folders")
	}
	out := []string{}
	for _, f := range in {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		c := filepath.Clean(f)
		if !filepath.IsAbs(f) || !strings.HasPrefix(c, storage.MountRoot+"/") {
			return nil, badRequest("a voice-note folder must be a folder of the NAS storage")
		}
		if st, err := os.Stat(c); err != nil || !st.IsDir() {
			return nil, badRequest("voice-note folder not found: " + c)
		}
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out, nil
}

// powerSupplyDir is where the kernel lists the power supplies (replaced in
// tests).
var powerSupplyDir = "/sys/class/power_supply"

// powerOnBattery reads the power supplies: true when there is a mains
// adapter and none is online, or no adapter but a discharging battery
// (a NAS on a laptop). A UPS battery is read from the UPS (onBattery).
func powerOnBattery(dir string) bool {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	read := func(name, f string) string {
		b, _ := os.ReadFile(filepath.Join(dir, name, f))
		return strings.TrimSpace(string(b))
	}
	mains, online, discharging := false, false, false
	for _, e := range ents {
		switch read(e.Name(), "type") {
		case "Mains":
			mains = true
			if read(e.Name(), "online") == "1" {
				online = true
			}
		case "Battery":
			if read(e.Name(), "scope") == "Device" {
				continue // a mouse or a keyboard
			}
			if read(e.Name(), "status") == "Discharging" {
				discharging = true
			}
		}
	}
	if mains {
		return !online
	}
	return discharging
}

// onBattery reports a NAS running on battery: its UPS says so (OB), or its
// own power supply.
func (s *Server) onBattery() bool {
	if c := s.upsConfig(); c.Mode != "off" && ups.Installed() {
		if v, err := ups.Status(c); err == nil && strings.HasPrefix(v["ups.status"], "OB") {
			return true
		}
	}
	return powerOnBattery(powerSupplyDir)
}

// speechWait returns why the background work must wait now ("" when it may
// run): the background limits (hours, shutdown, load minus own threads),
// "battery", or "busy" (a task, a RAID or scrub, a film being converted, a
// transcription someone waits for).
func (s *Server) speechWait(own int) string {
	set := s.speechSettings()
	l := set.Limits
	l.AnyLoad = false
	var sched time.Time
	s.store.Read(func(st *store.State) { sched = st.Energy.Schedule.NextShutdown(time.Now()) })
	if r := backgroundWait(l, time.Now(), loadAverage(), runtime.NumCPU(), own, sched); r != "" {
		return r
	}
	if s.onBattery() {
		return "battery"
	}
	if sttDemand.Load() > 0 || mediaplay.Default.Active() > 0 || s.maintenanceBusy() != "" {
		return "busy"
	}
	return ""
}

// speechLoop runs the background work: at start (after a while), every 15
// minutes and when kicked (settings, a new film, the scan button).
func (s *Server) speechLoop() {
	speechBg.init()
	select {
	case <-speechBg.kick:
	case <-time.After(3 * time.Minute):
	}
	for {
		set := s.speechSettings()
		if (set.Auto || len(set.VoiceFolders) > 0) && stt.Installed() {
			if err := s.speechPass(); err != nil && !errors.Is(err, context.Canceled) {
				slog.Warn("speech to text", "err", err)
				speechBg.set(func(b *speechState) { b.lastErr = err.Error() })
			}
		}
		select {
		case <-speechBg.kick:
		case <-time.After(15 * time.Minute):
		}
	}
}

// speechItem is a file of the background work, remembered by version.
type speechItem struct {
	Mod  int64  `json:"mod"`
	Size int64  `json:"size"`
	Done string `json:"done"` // "generated" | "has" (a track was there) | "failed"
	Err  string `json:"err,omitempty"`
}

func (s *Server) speechStatePath() string { return filepath.Join(s.dataDir, "speech-background.json") }

func (s *Server) loadSpeechState() map[string]speechItem {
	m := map[string]speechItem{}
	if b, err := os.ReadFile(s.speechStatePath()); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

func (s *Server) saveSpeechState(m map[string]speechItem) {
	if b, err := json.Marshal(m); err == nil {
		_ = sys.WriteFileAtomic(s.speechStatePath(), b, 0o600)
	}
}

// speechCandidate is a file the background work may do.
type speechCandidate struct {
	path string
	mod  int64
	size int64
}

// speechCandidates lists the films of the library and the voice notes of
// the folders, newest first, that were not done in this version.
func (s *Server) speechCandidates(set store.Speech, known map[string]speechItem) []speechCandidate {
	var out []speechCandidate
	add := func(p string, fi fs.FileInfo) {
		if k, ok := known[p]; ok && k.Mod == fi.ModTime().Unix() && k.Size == fi.Size() {
			return
		}
		out = append(out, speechCandidate{p, fi.ModTime().Unix(), fi.Size()})
	}
	if set.Auto {
		statePath, _, _ := s.cinemaPaths()
		for _, it := range cinema.LoadState(statePath).Items {
			if fi, err := os.Lstat(it.Path); err == nil && fi.Mode().IsRegular() {
				add(it.Path, fi)
			}
		}
	}
	seen := 0
	for _, dir := range set.VoiceFolders {
		_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || seen >= maxVoiceFiles {
				return filepath.SkipDir
			}
			name := d.Name()
			if d.IsDir() {
				depth := strings.Count(strings.TrimPrefix(p, dir), "/")
				if p != dir && (strings.HasPrefix(name, ".") || strings.HasPrefix(name, "#") || strings.HasPrefix(name, "@") || depth > maxVoiceDepth) {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() || cinema.IsVideo(name) || !stt.IsMedia(filepath.Ext(name)) {
				return nil
			}
			seen++
			if _, err := os.Lstat(stt.TranscriptName(p)); err == nil {
				return nil // already transcribed
			}
			if fi, err := d.Info(); err == nil {
				add(p, fi)
			}
			return nil
		})
	}
	slices.SortStableFunc(out, func(a, b speechCandidate) int { return int(b.mod - a.mod) })
	return out
}

// hasSubtitleTrack tells whether a video already has subtitles: a file
// next to it or a track inside.
func hasSubtitleTrack(ctx context.Context, p string) bool {
	if len(mediaplay.Sidecars(p)) > 0 {
		return true
	}
	if !mediaplay.Installed() {
		return false
	}
	f, _, err := sys.OpenRegularNoFollow(p)
	if err != nil {
		return false
	}
	defer f.Close()
	pctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	info, err := mediaplay.Probe(pctx, f)
	return err == nil && len(info.Subtitles()) > 0
}

// speechPass does the files waiting, one at a time.
func (s *Server) speechPass() error {
	known := s.loadSpeechState()
	set := s.speechSettings()
	todo := s.speechCandidates(set, known)
	speechBg.set(func(b *speechState) { b.running, b.done, b.total, b.lastErr = true, 0, len(todo), "" })
	defer speechBg.set(func(b *speechState) { b.running, b.current, b.paused = false, "", "" })
	// Forget the files gone from the disk.
	for p := range known { // deleting while ranging is allowed
		if _, err := os.Lstat(p); err != nil {
			delete(known, p)
		}
	}
	defer s.saveSpeechState(known)
	ctx := context.Background()
	for _, c := range todo {
		set = s.speechSettings()
		if !speechWanted(set, c.path) || !stt.Installed() {
			continue
		}
		if err := s.speechGate(ctx); err != nil {
			return err
		}
		item, err := s.speechOne(ctx, c, set)
		if err != nil {
			return err
		}
		known[c.path] = item
		speechBg.set(func(b *speechState) {
			b.done++
			if item.Done == "generated" {
				b.generated++
			}
		})
		if len(known)%20 == 0 {
			s.saveSpeechState(known)
		}
	}
	return nil
}

// speechGate waits until the background work may run.
func (s *Server) speechGate(ctx context.Context) error {
	for {
		r := s.speechWait(0)
		speechBg.set(func(b *speechState) { b.paused = r })
		if r == "" {
			return nil
		}
		t := time.NewTimer(30 * time.Second)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-speechBg.kick:
			t.Stop()
			speechBg.kickNow() // keep the kick for the loop
			return context.Canceled
		case <-t.C:
		}
	}
}

// speechOne transcribes one file; a user-readable failure is recorded for
// the file, anything else stops the pass.
func (s *Server) speechOne(ctx context.Context, c speechCandidate, set store.Speech) (speechItem, error) {
	item := speechItem{Mod: c.mod, Size: c.size}
	video := cinema.IsVideo(c.path)
	if video && hasSubtitleTrack(ctx, c.path) {
		item.Done = "has"
		return item, nil
	}
	t, err := s.locateFor("", true, c.path)
	if err != nil || !t.acc.write || t.protected() {
		item.Done, item.Err = "failed", "not writable here"
		return item, nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	p := &stt.Pauser{}
	ctx = stt.WithPauser(ctx, p)
	threads := threadsOf(set.Limits)
	speechBg.set(func(b *speechState) { b.current, b.cancel, b.pauser, b.paused = c.path, cancel, p, "" })
	defer speechBg.set(func(b *speechState) { b.current, b.cancel, b.pauser = "", nil, nil })
	// Pause and resume while it runs.
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		tk := time.NewTicker(30 * time.Second)
		defer tk.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tk.C:
			}
			own := threads
			if p.Paused() {
				own = 0
			}
			if r := s.speechWait(own); r != "" {
				p.Pause()
				speechBg.set(func(b *speechState) { b.paused = r })
			} else {
				p.Resume()
				speechBg.set(func(b *speechState) { b.paused = "" })
			}
		}
	}()
	res, err := stt.Transcribe(ctx, c.path, stt.WorkDir, stt.Options{Language: set.Language, Threads: threads})
	p.Resume()
	if err != nil {
		var se *stt.Error
		if errors.As(err, &se) {
			item.Done, item.Err = "failed", se.Msg
			return item, nil
		}
		return item, err
	}
	out, err := s.sttWrite(t, rootio.NoOwner, res, set.Format)
	if err != nil {
		item.Done, item.Err = "failed", err.Error()
		return item, nil
	}
	item.Done = "generated"
	if out.Subtitles != "" {
		s.store.Log("info", "stt", "", "Subtitles written in the background: "+out.Subtitles)
	} else {
		s.store.Log("info", "stt", "", "Transcript written in the background: "+path.Base(c.path))
	}
	return item, nil
}

// sttTranscript reads the transcript of a media file and the timed lines of
// the subtitle file written with it (the one whose first line is in the
// transcript: subtitles fetched in another language are not shown as the
// transcript). Empty when the media has no transcript.
func (s *Server) sttTranscript(t target) (any, error) {
	type out struct {
		Text   string    `json:"text"`
		Cues   []stt.Cue `json:"cues"`
		Source string    `json:"source,omitempty"` // subtitle file name
		Lang   string    `json:"lang,omitempty"`
	}
	o := out{Cues: []stt.Cue{}}
	rt, err := t.open()
	if err != nil {
		return nil, err
	}
	defer rt.Close()
	b, err := rootio.ReadFile(rt, stt.TranscriptName(t.rel), 4<<20)
	if err != nil {
		return o, nil
	}
	o.Text = strings.ToValidUTF8(string(b), "\uFFFD")
	dir := path.Dir(t.rel)
	norm := func(x string) string { return strings.Join(strings.Fields(strings.ToLower(x)), " ") }
	text := norm(o.Text)
	for _, sc := range mediaplay.Sidecars(t.abs) {
		b, err := rootio.ReadFile(rt, path.Join(dir, sc.Title), 8<<20)
		if err != nil {
			continue
		}
		if cues := stt.ParseCues(b); len(cues) > 0 && strings.Contains(text, norm(cues[0].Text)) {
			o.Cues, o.Source, o.Lang = cues, sc.Title, sc.Lang
			break
		}
	}
	return o, nil
}
