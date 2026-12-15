package api

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"strataos/internal/store"
	"strataos/internal/stt"
)

// sttTestServer builds a server with one share at /srv/strata/main holding a
// video and its subtitle sidecars (skipped when /srv cannot be created).
func sttTestServer(t *testing.T) (*Server, *jarClient) {
	t.Helper()
	s := newTestServer(t)
	s.viewerRoutes()
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin"})
		st.Shares = append(st.Shares, &store.Share{Name: "main", Path: "/srv/strata/main", Permissions: map[string]string{}})
		return nil
	})
	root := "/srv/strata/main"
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Skip("cannot create /srv/strata in the test environment")
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	os.WriteFile(filepath.Join(root, "movie.mkv"), []byte("video"), 0o644)
	os.WriteFile(filepath.Join(root, "movie.fr.srt"), []byte("1\n00:00:01,000 --> 00:00:02,500\nBonjour\n"), 0o644)
	os.WriteFile(filepath.Join(root, "movie.vtt"), []byte("WEBVTT\n\n00:00:01.000 --> 00:00:02.500\nHello\n"), 0o644)
	admin := &jarClient{t: t, s: s, host: testHost, jar: map[string]string{cookieName: s.sessions.create("admin", "admin", "192.0.2.9", time.Hour)}}
	return s, admin
}

func TestSubtitleSidecarServed(t *testing.T) {
	_, admin := sttTestServer(t)
	// Sidecars are sorted by name: movie.fr.srt (1000), movie.vtt (1001).
	w := admin.req("GET", "/api/files/subtitle?path=/srv/strata/main/movie.mkv&index=1000", nil)
	if w.Code != 200 || w.Header().Get("Content-Type") != "text/vtt; charset=utf-8" {
		t.Fatalf("sidecar srt: %d %v %s", w.Code, w.Header(), w.Body.String())
	}
	body := w.Body.String()
	if !strings.HasPrefix(body, "WEBVTT") || !strings.Contains(body, "00:00:01.000 --> 00:00:02.500") || !strings.Contains(body, "Bonjour") {
		t.Fatalf("srt not converted to vtt: %q", body)
	}
	// .vtt sidecar served as-is.
	w = admin.req("GET", "/api/files/subtitle?path=/srv/strata/main/movie.mkv&index=1001", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Hello") {
		t.Fatalf("sidecar vtt: %d %s", w.Code, w.Body.String())
	}
	// Out-of-range sidecar index: 404. Container index without ffmpeg: 400.
	if w := admin.req("GET", "/api/files/subtitle?path=/srv/strata/main/movie.mkv&index=1099", nil); w.Code != 404 {
		t.Errorf("bad sidecar index: %d", w.Code)
	}
	if w := admin.req("GET", "/api/files/subtitle?path=/srv/strata/main/movie.mkv&index=0", nil); w.Code == 200 {
		t.Errorf("container track without ffmpeg should not be 200: %d", w.Code)
	}
	// Negative index: 400.
	if w := admin.req("GET", "/api/files/subtitle?path=/srv/strata/main/movie.mkv&index=-1", nil); w.Code != 400 {
		t.Errorf("negative index: %d", w.Code)
	}
}

// fakeSTT makes speech to text "installed" with a fake whisper that speaks
// lang; restored when the test ends.
func fakeSTT(t *testing.T, lang *string) {
	t.Helper()
	oldInst, oldRun, oldBin, oldModel, oldWork := stt.Installed, stt.Run, stt.BinDir, stt.ModelDir, stt.WorkDir
	t.Cleanup(func() {
		stt.Installed, stt.Run, stt.BinDir, stt.ModelDir, stt.WorkDir = oldInst, oldRun, oldBin, oldModel, oldWork
	})
	dir := t.TempDir()
	stt.BinDir, stt.ModelDir, stt.WorkDir = filepath.Join(dir, "bin"), filepath.Join(dir, "models"), filepath.Join(dir, "work")
	os.MkdirAll(stt.BinDir, 0o755)
	os.MkdirAll(stt.ModelDir, 0o755)
	os.WriteFile(filepath.Join(stt.BinDir, "whisper-cli"), []byte("#!/bin/sh\n"), 0o755)
	os.WriteFile(filepath.Join(stt.ModelDir, stt.Models[0].File), make([]byte, 2<<20), 0o644)
	stt.Installed = func() bool { return true }
	stt.Run = func(ctx context.Context, onLine func(string), dir string, input *os.File, name string, args ...string) ([]byte, error) {
		for i, a := range args {
			if a == "-of" && i+1 < len(args) {
				prefix := args[i+1]
				os.WriteFile(prefix+".srt", []byte("1\n00:00:01,000 --> 00:00:02,000\nhi\n"), 0o644)
				os.WriteFile(prefix+".txt", []byte("hi there"), 0o644)
				if onLine != nil {
					onLine("whisper_print_progress_callback: progress = 50%")
				}
				return []byte("auto-detected language: " + *lang + " (p = 0.9)\n"), nil
			}
		}
		return []byte("ok"), nil
	}
}

func TestTranscribeRoute(t *testing.T) {
	s, admin := sttTestServer(t)
	// Without the component: 409 and a clear message.
	if w := admin.req("POST", "/api/files/transcribe", map[string]string{"path": "/srv/strata/main/movie.mkv"}); w.Code != 409 || !strings.Contains(w.Body.String(), "not installed") {
		t.Fatalf("no whisper: %d %s", w.Code, w.Body.String())
	}
	lang := "en"
	fakeSTT(t, &lang)
	// A planted link where the transcript goes is left alone, never followed.
	victim := filepath.Join(t.TempDir(), "victim")
	os.WriteFile(victim, []byte("keep"), 0o644)
	os.Symlink(victim, "/srv/strata/main/movie.transcript.txt")
	w := admin.req("POST", "/api/files/transcribe", map[string]string{"path": "/srv/strata/main/movie.mkv"})
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"text":"hi there"`) || !strings.Contains(w.Body.String(), `"subtitles":"movie.en.srt"`) {
		t.Fatalf("transcribe: %d %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat("/srv/strata/main/movie.en.srt"); err != nil {
		t.Errorf("srt sidecar not written: %v", err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Errorf("transcript written through a planted link")
	}
	// French: movie.fr.srt exists and is never replaced.
	lang = "fr"
	w = admin.req("POST", "/api/files/transcribe", map[string]string{"path": "/srv/strata/main/movie.mkv"})
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"kept":"movie.fr.srt"`) {
		t.Fatalf("existing srt: %d %s", w.Code, w.Body.String())
	}
	if b, _ := os.ReadFile("/srv/strata/main/movie.fr.srt"); !strings.Contains(string(b), "Bonjour") {
		t.Errorf("existing subtitles replaced: %q", b)
	}
	// Not a media file: 400.
	if w := admin.req("POST", "/api/files/transcribe", map[string]string{"path": "/srv/strata/main/movie.fr.srt"}); w.Code != 400 {
		t.Errorf("srt file: %d", w.Code)
	}
	// Unknown path: 404/403.
	if w := admin.req("POST", "/api/files/transcribe", map[string]string{"path": "/srv/strata/main/nope.mkv"}); w.Code == 200 {
		t.Errorf("missing file: %d", w.Code)
	}
	_ = s
}

// Subtitles as a task: the job ends with <name>.<lang>.srt written.
func TestSubtitlesJob(t *testing.T) {
	s, admin := sttTestServer(t)
	s.sttRoutes()
	lang := "de"
	fakeSTT(t, &lang)
	w := admin.req("POST", "/api/stt/subtitles", map[string]any{"path": "/srv/strata/main/movie.mkv"})
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"status":"running"`) {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat("/srv/strata/main/movie.de.srt"); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if b, err := os.ReadFile("/srv/strata/main/movie.de.srt"); err != nil || !strings.Contains(string(b), "hi") {
		t.Fatalf("subtitles not written: %v", err)
	}
	if w := admin.req("GET", "/api/stt", nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"model":"fast"`) {
		t.Fatalf("state: %d %s", w.Code, w.Body.String())
	}
}

// The Takeout import through the API: a crafted archive on the share lands
// in Photos/<year>/<month>; a non-archive is refused.
func TestTakeoutImportRoute(t *testing.T) {
	s, admin := sttTestServer(t)
	s.takeoutRoutes()
	root := "/srv/strata/main"
	os.MkdirAll(filepath.Join(root, "Photos"), 0o755)
	f, _ := os.Create(filepath.Join(root, "takeout-001.zip"))
	zw := zip.NewWriter(f)
	for name, body := range map[string]string{
		"Takeout/Google Photos/Photos from 2020/IMG_9.jpg":      "nine",
		"Takeout/Google Photos/Photos from 2020/IMG_9.jpg.json": `{"title":"IMG_9.jpg","photoTakenTime":{"timestamp":"1590000000"}}`,
		"../evil.jpg": "x",
	} {
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
	zw.Close()
	f.Close()
	if w := admin.req("POST", "/api/migrations/takeout", map[string]any{"archives": []string{root + "/movie.mkv"}, "dest": root + "/Photos"}); w.Code != 400 {
		t.Fatalf("not an archive: %d %s", w.Code, w.Body.String())
	}
	w := admin.req("POST", "/api/migrations/takeout", map[string]any{"archives": []string{root + "/takeout-001.zip"}, "dest": root + "/Photos"})
	if w.Code != 200 {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	want := filepath.Join(root, "Photos", "2020", "05", "IMG_9.jpg")
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if st, err := os.Stat(want); err == nil && st.ModTime().Unix() == 1590000000 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("photo not imported with its date")
}
