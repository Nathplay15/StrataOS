package api

// Speech to text (0.16): the component (whisper.cpp and a model, installed
// and checked from the interface), subtitles generated as a task, and the
// transcription of a voice note. One transcription runs at a time, at low
// priority; the outputs are written next to the media and never over an
// existing file (a subtitle file already there is kept as it is).

import (
	"context"
	"errors"
	"net/http"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"strataos/internal/events"
	"strataos/internal/jobs"
	"strataos/internal/rootio"
	"strataos/internal/store"
	"strataos/internal/stt"
	"strataos/internal/sys"
	"strataos/internal/system"
)

// sttMu: one transcription asked for by someone at a time (the model takes
// the processor). The background work (h_stt_background.go) does not take
// it: it pauses while sttDemand counts a transcription someone waits for.
var (
	sttMu     sync.Mutex
	sttDemand atomic.Int32
)

var errSTTMissing = &Error{Status: http.StatusConflict, Msg: "speech to text is not installed: an administrator can install it in Settings → Speech to text"}

// sttTarget checks that p is a video or audio file the caller may write
// next to, and a regular file inside its share.
func (s *Server) sttTarget(r *http.Request, p string) (target, error) {
	t, err := s.locate(r, p)
	if err != nil {
		return t, err
	}
	if !t.acc.write || t.protected() || t.rel == "." {
		return t, errForbidden
	}
	if !stt.IsMedia(filepath.Ext(t.abs)) {
		return t, badRequest("not a video or audio file")
	}
	rt, err := t.open()
	if err != nil {
		return t, err
	}
	defer rt.Close()
	f, _, err := rootio.OpenRegular(rt, t.rel)
	if err != nil {
		return t, notFound("file not found")
	}
	f.Close()
	return t, nil
}

// sttOutputs are what a transcription wrote next to the media.
type sttOutputs struct {
	Subtitles  string `json:"subtitles,omitempty"`  // name of the new .srt ("" when one was there)
	Transcript string `json:"transcript,omitempty"` // name of the transcript
	Lang       string `json:"lang,omitempty"`
	Kept       string `json:"kept,omitempty"` // an existing subtitle file left alone
	Text       string `json:"text"`
}

// speechSettings are the speech-to-text settings.
func (s *Server) speechSettings() store.Speech {
	var sp store.Speech
	s.store.Read(func(st *store.State) {
		sp = st.Speech
		sp.VoiceFolders = slices.Clone(st.Speech.VoiceFolders)
	})
	return sp
}

// sttWrite writes the subtitles and the transcript of t without replacing
// anything: <stem>.<lang>.srt (or .vtt, the format of the settings) and
// <stem>.transcript.txt. A subtitle file of that language in either format
// is kept as it is. fallback owns the new files when the media's owner
// cannot be read.
func (s *Server) sttWrite(t target, fallback rootio.Owner, res *stt.Result, format string) (sttOutputs, error) {
	out := sttOutputs{Lang: res.Lang, Text: string(res.Text)}
	rt, err := t.open()
	if err != nil {
		return out, err
	}
	defer rt.Close()
	owner := fallback
	if cur, _, ok := rootio.OwnerOf(rt, t.rel); ok {
		owner = cur
	}
	data := res.SRT
	if format == "vtt" && len(res.VTT) > 0 {
		data = res.VTT
	} else {
		format = "srt"
	}
	sub := stt.SubtitleFile(t.rel, res.Lang, format)
	other := stt.SubtitleFile(t.rel, res.Lang, map[string]string{"srt": "vtt", "vtt": "srt"}[format])
	if _, err := rt.Lstat(other); err == nil {
		out.Kept = path.Base(other)
	} else {
		switch err := rootio.WriteNew(rt, sub, data, 0o644, owner); {
		case errors.Is(err, rootio.ErrExists):
			out.Kept = path.Base(sub)
		case err != nil:
			return out, err
		default:
			out.Subtitles = path.Base(sub)
		}
	}
	if len(res.Text) > 0 {
		txt := stt.TranscriptName(t.rel)
		if err := rootio.WriteNew(rt, txt, res.Text, 0o644, owner); err == nil || errors.Is(err, rootio.ErrExists) {
			out.Transcript = path.Base(txt)
		} else {
			return out, err
		}
	}
	return out, nil
}

func (s *Server) sttRoutes() {
	// State of the component, for the settings and the players.
	s.user("GET /api/stt", func(r *http.Request) (any, error) {
		type model struct {
			stt.Model
			Downloaded bool `json:"downloaded"`
		}
		dl := stt.Downloaded()
		ms := []model{}
		for _, m := range stt.Models {
			ms = append(ms, model{m, dl[m.ID]})
		}
		out := map[string]any{
			"installed": stt.Installed(), "binary": stt.Binary() != "", "ffmpeg": sys.Has("ffmpeg"),
			"model": stt.InUse(), "models": ms, "slow": stt.Slow(), "arch": runtime.GOARCH,
			"memory": system.MemInfo()["MemTotal"],
		}
		if isAdmin(r) {
			set := s.speechSettings()
			// The page reads voiceFolders as a list: the stored field is
			// left out when empty (omitempty), so it is sent explicitly.
			type settingsOut struct {
				store.Speech
				VoiceFolders []string `json:"voiceFolders"`
			}
			folders := set.VoiceFolders
			if folders == nil {
				folders = []string{}
			}
			out["settings"], out["languages"], out["threads"] = settingsOut{set, folders}, stt.Languages, threadsOf(set.Limits)
			out["background"] = speechBg.status()
		}
		return out, nil
	})

	// Settings: language, subtitle format, background work and its limits.
	s.admin("PUT /api/stt/settings", func(r *http.Request) (any, error) {
		var req store.Speech
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if !stt.ValidLanguage(req.Language) {
			return nil, badRequest("unknown language")
		}
		if req.Format != "" && req.Format != "srt" && req.Format != "vtt" {
			return nil, badRequest("the subtitle format must be srt or vtt")
		}
		req.Limits.AnyLoad = false // never while the NAS is busy
		if err := validLimits(req.Limits); err != nil {
			return nil, err
		}
		folders, err := validVoiceFolders(req.VoiceFolders)
		if err != nil {
			return nil, err
		}
		req.VoiceFolders = folders
		if (req.Auto || len(folders) > 0) && !stt.Installed() {
			return nil, errSTTMissing
		}
		if err := s.store.Update(func(st *store.State) error { st.Speech = req; return nil }); err != nil {
			return nil, err
		}
		s.audit(r, "stt", "Speech to text settings changed")
		speechBg.settingsChanged(req)
		return nil, nil
	})

	// Look again now for films and voice notes to do.
	s.admin("POST /api/stt/background/scan", func(r *http.Request) (any, error) {
		speechBg.kickNow()
		return nil, nil
	})

	// Remove a downloaded model that is not in use (frees its space).
	s.admin("DELETE /api/stt/models/{id}", func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		if stt.FindModel(id) == nil {
			return nil, notFound("unknown model")
		}
		componentMu.Lock()
		defer componentMu.Unlock()
		if err := stt.RemoveModel(id); err != nil {
			var se *stt.Error
			if errors.As(err, &se) {
				return nil, &Error{Status: http.StatusConflict, Msg: se.Msg}
			}
			return nil, err
		}
		s.audit(r, "system", "Speech to text: model "+id+" removed")
		events.Publish(events.Components, "stt")
		return nil, nil
	})

	// The transcript of a video or voice note, with its timed lines (from
	// its subtitle file) for the players: empty when there is none yet.
	s.user("GET /api/stt/transcript", func(r *http.Request) (any, error) {
		t, f, _, err := s.openRead(r, r.URL.Query().Get("path"))
		if err != nil {
			return nil, err
		}
		f.Close()
		if !stt.IsMedia(filepath.Ext(t.abs)) {
			return nil, badRequest("not a video or audio file")
		}
		return s.sttTranscript(t)
	})

	// Install (or change the model of) the component: the pinned whisper.cpp
	// build and ffmpeg through install-stt.sh, then the model, checked
	// against its SHA-256.
	s.admin("POST /api/stt/install", func(r *http.Request) (any, error) {
		var req struct {
			Model string `json:"model"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.Model == "" {
			req.Model = "fast"
		}
		m := stt.FindModel(req.Model)
		if m == nil {
			return nil, badRequest("unknown model")
		}
		s.audit(r, "system", "Installing component stt ("+m.ID+")")
		return s.jobs.Start("install", "Install speech to text", userOf(r), s.sttInstallJob(*m)), nil
	})

	// Generate subtitles for a video: a task with progress. The subtitle file
	// is <name>.<lang>.srt in the spoken language (English with translate).
	s.user("POST /api/stt/subtitles", func(r *http.Request) (any, error) {
		var req struct {
			Path      string `json:"path"`
			Translate bool   `json:"translate"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if !stt.Installed() {
			return nil, errSTTMissing
		}
		t, err := s.sttTarget(r, req.Path)
		if err != nil {
			return nil, err
		}
		inner := r.Clone(context.Background())
		return s.jobs.Start("stt", "Generate subtitles: "+path.Base(t.rel), userOf(r), func(ctx context.Context, j *jobs.Job) error {
			j.SetProgress(-1)
			if !sttMu.TryLock() {
				j.Logf("Waiting for the transcription in progress to finish")
				sttMu.Lock()
			}
			defer sttMu.Unlock()
			j.SetProgress(0)
			set := s.speechSettings()
			res, err := stt.Transcribe(ctx, t.abs, stt.WorkDir, stt.Options{Translate: req.Translate, Language: set.Language, Progress: func(p float64) { j.SetProgress(p * 99) }})
			if err != nil {
				return err
			}
			out, err := s.sttWrite(t, s.ownerFor(inner), res, set.Format)
			if err != nil {
				return err
			}
			switch {
			case out.Subtitles != "":
				j.Logf("Subtitles written: %s", out.Subtitles)
			case out.Kept != "":
				j.Logf("A subtitle file %s was already there: it was kept, nothing replaced", out.Kept)
			}
			s.audit(inner, "stt", "subtitles generated: "+req.Path)
			return nil
		}), nil
	})
}

// sttInstallJob installs whisper.cpp then downloads and checks the model.
func (s *Server) sttInstallJob(m stt.Model) func(ctx context.Context, j *jobs.Job) error {
	return func(ctx context.Context, j *jobs.Job) error {
		componentMu.Lock()
		defer componentMu.Unlock()
		defer events.Publish(events.Components, "stt")
		j.SetProgress(-1)
		if stt.Binary() == "" || !sys.Has("ffmpeg") {
			if _, err := sys.RunOpts(ctx, sys.Opts{Output: j, Timeout: time.Hour, Env: []string{"DEBIAN_FRONTEND=noninteractive", "APT_LISTCHANGES_FRONTEND=none"}}, "/bin/bash", scriptsDir+"/install-stt.sh"); err != nil {
				return err
			}
		}
		j.Logf("Downloading the %s model (%d MB), checked against its SHA-256", m.ID, m.Size>>20)
		if err := stt.DownloadModel(ctx, m, stt.ModelDir, func(p float64) { j.SetProgress(p * 99) }); err != nil {
			return err
		}
		if err := stt.SetChosen(m.ID); err != nil {
			return err
		}
		j.Logf("Speech to text is ready (model %s)", m.ID)
		return nil
	}
}
