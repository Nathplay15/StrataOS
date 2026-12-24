package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"strataos/internal/rootio"
	"strataos/internal/store"
	"strataos/internal/stt"
)

func writePS(t *testing.T, dir, name string, kv map[string]string) {
	t.Helper()
	d := filepath.Join(dir, name)
	os.MkdirAll(d, 0o755)
	for k, v := range kv {
		os.WriteFile(filepath.Join(d, k), []byte(v+"\n"), 0o644)
	}
}

// A NAS on mains, on a laptop unplugged, on a laptop without an adapter
// entry; a wireless mouse battery never counts.
func TestPowerOnBattery(t *testing.T) {
	dir := t.TempDir()
	if powerOnBattery(dir) || powerOnBattery(filepath.Join(dir, "none")) {
		t.Fatal("no power supply: not on battery")
	}
	writePS(t, dir, "hidpp_battery_0", map[string]string{"type": "Battery", "scope": "Device", "status": "Discharging"})
	if powerOnBattery(dir) {
		t.Fatal("a mouse battery counted")
	}
	writePS(t, dir, "BAT0", map[string]string{"type": "Battery", "status": "Discharging"})
	if !powerOnBattery(dir) {
		t.Fatal("discharging laptop battery without adapter entry")
	}
	writePS(t, dir, "AC", map[string]string{"type": "Mains", "online": "1"})
	if powerOnBattery(dir) {
		t.Fatal("adapter online")
	}
	writePS(t, dir, "AC", map[string]string{"type": "Mains", "online": "0"})
	if !powerOnBattery(dir) {
		t.Fatal("adapter offline")
	}
}

func TestSpeechWantedAndFolders(t *testing.T) {
	set := store.Speech{Auto: false, VoiceFolders: []string{"/srv/strata/main/Voice"}}
	if speechWanted(set, "/srv/strata/main/Films/a.mkv") || !speechWanted(set, "/srv/strata/main/Voice/memo.m4a") || speechWanted(set, "/srv/strata/main/Voice2/memo.m4a") {
		t.Fatal("wanted")
	}
	set.Auto = true
	if !speechWanted(set, "/srv/strata/main/Films/a.mkv") {
		t.Fatal("films")
	}
	for _, bad := range []string{"relative/dir", "/etc", "/srv/strata", "/srv/strata/../etc"} {
		if _, err := validVoiceFolders([]string{bad}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if out, err := validVoiceFolders([]string{"", " "}); err != nil || len(out) != 0 {
		t.Fatalf("empty entries: %v %v", out, err)
	}
	if _, err := validVoiceFolders(make([]string, maxVoiceFolders+1)); err == nil {
		t.Fatal("too many folders")
	}
}

// sttWrite writes the format of the settings, never over a subtitle file of
// that language in either format, and the transcript; sttTranscript gives
// it back with the timed lines of the matching subtitle file only.
func TestSTTWriteFormatAndTranscript(t *testing.T) {
	s := newTestServer(t)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "talk.mp4"), []byte("video"), 0o644)
	tg := target{root: dir, rel: "talk.mp4", abs: filepath.Join(dir, "talk.mp4"), acc: access{read: true, write: true}}
	res := &stt.Result{Lang: "en", SRT: []byte("1\n00:00:01,000 --> 00:00:02,000\nHello there\n"),
		VTT: []byte("WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nHello there\n\n00:00:03.000 --> 00:00:04.000\nthe lighthouse\n"), Text: []byte(" Hello there\n the lighthouse\n")}
	out, err := s.sttWrite(tg, rootio.NoOwner, res, "vtt")
	if err != nil || out.Subtitles != "talk.en.vtt" || out.Transcript != "talk.transcript.txt" {
		t.Fatalf("vtt: %+v %v", out, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "talk.en.vtt")); !strings.HasPrefix(string(b), "WEBVTT") {
		t.Fatalf("vtt content %q", b)
	}
	// The same language again as srt: the .vtt is kept, no second track.
	out, err = s.sttWrite(tg, rootio.NoOwner, res, "srt")
	if err != nil || out.Kept != "talk.en.vtt" || out.Subtitles != "" {
		t.Fatalf("kept: %+v %v", out, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "talk.en.srt")); err == nil {
		t.Fatal("second track written")
	}
	// Subtitles fetched in another language do not become the timed transcript.
	os.WriteFile(filepath.Join(dir, "talk.de.srt"), []byte("1\n00:00:01,000 --> 00:00:02,000\nHallo\n"), 0o644)
	v, err := s.sttTranscript(tg)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(v)
	var got struct {
		Text   string    `json:"text"`
		Cues   []stt.Cue `json:"cues"`
		Source string    `json:"source"`
		Lang   string    `json:"lang"`
	}
	json.Unmarshal(b, &got)
	if !strings.Contains(got.Text, "lighthouse") || got.Source != "talk.en.vtt" || got.Lang != "en" || len(got.Cues) != 2 || got.Cues[1].Start != 3 {
		t.Fatalf("transcript: %s", b)
	}
	// No transcript: nothing, even with subtitle files.
	os.Remove(filepath.Join(dir, "talk.transcript.txt"))
	v, _ = s.sttTranscript(tg)
	if b, _ := json.Marshal(v); !strings.Contains(string(b), `"text":""`) || !strings.Contains(string(b), `"cues":[]`) {
		t.Fatalf("no transcript: %s", b)
	}
}

// Settings: validated, administrators only, the background state shown to
// them only; a model in use cannot be removed.
func TestSpeechSettingsRoutes(t *testing.T) {
	s := newTestServer(t)
	s.sttRoutes()
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin"}, &store.User{Username: "alice", Role: "user"})
		return nil
	})
	admin := &jarClient{t: t, s: s, host: testHost, jar: map[string]string{cookieName: s.sessions.create("admin", "admin", "192.0.2.9", time.Hour)}}
	alice := &jarClient{t: t, s: s, host: testHost, jar: map[string]string{cookieName: s.sessions.create("alice", "user", "192.0.2.10", time.Hour)}}
	for _, bad := range []map[string]any{{"language": "xx"}, {"format": "ass"}, {"limits": map[string]any{"hours": "25:00-26:00"}}, {"voiceFolders": []string{"/etc"}}} {
		if w := admin.req("PUT", "/api/stt/settings", bad); w.Code != 400 {
			t.Errorf("%v accepted: %d %s", bad, w.Code, w.Body.String())
		}
	}
	// Background work needs the component.
	if w := admin.req("PUT", "/api/stt/settings", map[string]any{"auto": true}); w.Code != 409 {
		t.Fatalf("auto without component: %d %s", w.Code, w.Body.String())
	}
	lang := "en"
	fakeSTT(t, &lang)
	if w := admin.req("PUT", "/api/stt/settings", map[string]any{"language": "fr", "format": "vtt", "auto": true, "limits": map[string]any{"threads": 1, "anyLoad": true}}); w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	set := s.speechSettings()
	if set.Language != "fr" || set.Format != "vtt" || !set.Auto || set.Limits.Threads != 1 || set.Limits.AnyLoad {
		t.Fatalf("saved %+v", set)
	}
	if w := alice.req("PUT", "/api/stt/settings", map[string]any{}); w.Code != 403 {
		t.Errorf("member changed the settings: %d", w.Code)
	}
	w := admin.req("GET", "/api/stt", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"background"`) || !strings.Contains(w.Body.String(), `"languages"`) || !strings.Contains(w.Body.String(), `"sha256"`) {
		t.Fatalf("admin state: %s", w.Body.String())
	}
	if w := alice.req("GET", "/api/stt", nil); w.Code != 200 || strings.Contains(w.Body.String(), `"background"`) || strings.Contains(w.Body.String(), `"settings"`) {
		t.Fatalf("member state: %s", w.Body.String())
	}
	if w := admin.req("DELETE", "/api/stt/models/fast", nil); w.Code != 409 {
		t.Errorf("model in use removed: %d %s", w.Code, w.Body.String())
	}
	if w := admin.req("DELETE", "/api/stt/models/huge", nil); w.Code != 404 {
		t.Errorf("unknown model: %d", w.Code)
	}
	if w := alice.req("DELETE", "/api/stt/models/tiny", nil); w.Code != 403 {
		t.Errorf("member removed a model: %d", w.Code)
	}
}

// The candidates: voice notes without a transcript under the folders,
// newest first, skipping hidden and recycle folders, videos, and files
// already done in this version.
func TestSpeechCandidates(t *testing.T) {
	s := newTestServer(t)
	dir := t.TempDir()
	mk := func(rel string, age time.Duration) string {
		p := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x"), 0o644)
		at := time.Now().Add(-age)
		os.Chtimes(p, at, at)
		return p
	}
	old := mk("memo-old.m4a", 2*time.Hour)
	recent := mk("sub/memo-new.opus", time.Hour)
	mk("done.m4a", time.Hour)
	mk("done.transcript.txt", time.Hour)
	mk(".hidden/x.m4a", 0)
	mk("#recycle/y.m4a", 0)
	mk("clip.mp4", 0)
	mk("notes.txt", 0)
	tried := mk("broken.wav", 3*time.Hour)
	fi, _ := os.Stat(tried)
	known := map[string]speechItem{tried: {Mod: fi.ModTime().Unix(), Size: fi.Size(), Done: "failed"}}
	got := s.speechCandidates(store.Speech{VoiceFolders: []string{dir}}, known)
	if len(got) != 2 || got[0].path != recent || got[1].path != old {
		t.Fatalf("candidates %+v", got)
	}
	// A changed file is tried again.
	os.WriteFile(tried, []byte("longer"), 0o644)
	if got := s.speechCandidates(store.Speech{VoiceFolders: []string{dir}}, known); len(got) != 3 {
		t.Fatalf("changed file not retried: %+v", got)
	}
}
