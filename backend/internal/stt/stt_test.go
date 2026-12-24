package stt

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestArgs(t *testing.T) {
	a := ExtractAudioArgs("/w/audio.wav")
	joined := strings.Join(a, " ")
	for _, want := range []string{"-protocol_whitelist fd,file -i fd:", "-vn", "-ac 1", "-ar 16000", "-f wav /w/audio.wav"} {
		if !strings.Contains(joined, want) {
			t.Errorf("extract args missing %q: %s", want, joined)
		}
	}
	w := WhisperArgs("/m/ggml-base.bin", "/w/audio.wav", "/v/movie", Options{})
	joined = strings.Join(w, " ")
	for _, want := range []string{"-m /m/ggml-base.bin", "-f /w/audio.wav", "-osrt", "-ovtt", "-otxt", "-of /v/movie", "-l auto", "-pp"} {
		if !strings.Contains(joined, want) {
			t.Errorf("whisper args missing %q: %s", want, joined)
		}
	}
	if slices.Contains(w, "-tr") || !slices.Contains(WhisperArgs("m", "a", "p", Options{Translate: true}), "-tr") {
		t.Error("translation flag")
	}
	// A chosen language and thread count; an unknown language is detected.
	if j := strings.Join(WhisperArgs("m", "a", "p", Options{Language: "fr", Threads: 1}), " "); !strings.Contains(j, "-l fr") || !strings.Contains(j, "-t 1") {
		t.Errorf("language/threads: %s", j)
	}
	if j := strings.Join(WhisperArgs("m", "a", "p", Options{Language: "fr; rm"}), " "); !strings.Contains(j, "-l auto") {
		t.Errorf("unknown language passed: %s", j)
	}
}

func TestParse(t *testing.T) {
	if p, ok := ParseProgress("whisper_print_progress_callback: progress =  45%"); !ok || p != 0.45 {
		t.Errorf("progress %v %v", p, ok)
	}
	if _, ok := ParseProgress("whisper_init: loading"); ok {
		t.Error("not a progress line")
	}
	if l := ParseLanguage([]byte("x\nwhisper_full_with_state: auto-detected language: fr (p = 0.954)\n")); l != "fr" {
		t.Errorf("lang %q", l)
	}
	if ParseLanguage([]byte("nothing")) != "" {
		t.Error("no language")
	}
}

func TestIsMedia(t *testing.T) {
	for _, ok := range []string{".mkv", ".MP4", ".mp3", ".WAV", ".flac"} {
		if !IsMedia(ok) {
			t.Errorf("%s should be media", ok)
		}
	}
	for _, bad := range []string{".txt", ".jpg", "", ".srt"} {
		if IsMedia(bad) {
			t.Errorf("%s should not be media", bad)
		}
	}
}

func TestSidecarNames(t *testing.T) {
	if s := SubtitleName("/share/videos/Movie.2024.mkv", "fr"); s != "/share/videos/Movie.2024.fr.srt" {
		t.Error(s)
	}
	if s := SubtitleName("/share/videos/Movie.2024.mkv", ""); s != "/share/videos/Movie.2024.srt" {
		t.Error(s)
	}
	if s := TranscriptName("/share/videos/Movie.2024.mkv"); s != "/share/videos/Movie.2024.transcript.txt" {
		t.Error(s)
	}
}

// installFake puts a fake whisper-cli and model in temporary folders.
func installFake(t *testing.T) string {
	dir := t.TempDir()
	oldB, oldM := BinDir, ModelDir
	BinDir, ModelDir = filepath.Join(dir, "bin"), filepath.Join(dir, "models")
	t.Cleanup(func() { BinDir, ModelDir = oldB, oldM })
	os.MkdirAll(BinDir, 0o755)
	os.MkdirAll(ModelDir, 0o755)
	os.WriteFile(filepath.Join(BinDir, "whisper-cli"), []byte("#!/bin/sh\n"), 0o755)
	os.WriteFile(filepath.Join(ModelDir, Models[0].File), make([]byte, 2<<20), 0o644)
	return dir
}

func TestModelChoice(t *testing.T) {
	installFake(t)
	if ModelPath() != filepath.Join(ModelDir, Models[0].File) || InUse() != "fast" {
		t.Fatalf("model %q", ModelPath())
	}
	os.WriteFile(filepath.Join(ModelDir, Models[1].File), make([]byte, 2<<20), 0o644)
	if err := SetChosen("better"); err != nil || Chosen() != "better" || InUse() != "better" {
		t.Fatalf("chosen %q %v", Chosen(), err)
	}
	if SetChosen("huge") == nil {
		t.Fatal("unknown model accepted")
	}
	if d := Downloaded(); !d["fast"] || !d["better"] {
		t.Fatal(d)
	}
	if Binary() != filepath.Join(BinDir, "whisper-cli") {
		t.Fatal(Binary())
	}
}

func TestTranscribe(t *testing.T) {
	dir := installFake(t)
	media := filepath.Join(dir, "voice.m4a")
	os.WriteFile(media, []byte("audio"), 0o644)
	work := filepath.Join(dir, "work")
	old := Run
	defer func() { Run = old }()
	var calls [][]string
	Run = func(ctx context.Context, onLine func(string), dir string, input *os.File, name string, args ...string) ([]byte, error) {
		calls = append(calls, append([]string{name}, args...))
		all := strings.Join(args, " ")
		if strings.Contains(all, "16000") {
			os.WriteFile(args[len(args)-1], []byte("wav"), 0o644)
			return []byte("ok"), nil
		}
		for i, a := range args {
			if a == "-of" && i+1 < len(args) {
				prefix := args[i+1]
				os.WriteFile(prefix+".srt", []byte("1\n00:00:01,000 --> 00:00:02,000\nbonjour\n"), 0o644)
				os.WriteFile(prefix+".txt", []byte("bonjour"), 0o644)
			}
		}
		onLine("whisper_print_progress_callback: progress =  50%")
		return []byte("auto-detected language: fr (p = 0.9)\n"), nil
	}
	var prog []float64
	res, err := Transcribe(context.Background(), media, work, Options{Progress: func(p float64) { prog = append(prog, p) }})
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	if len(calls) != 2 || !slices.Contains(calls[1], filepath.Join(BinDir, "whisper-cli")) || !slices.Contains(calls[1], filepath.Join(ModelDir, Models[0].File)) {
		t.Fatalf("calls: %+v", calls)
	}
	if calls[0][0] == "nice" && !slices.Contains(calls[0], "19") {
		t.Fatalf("low priority: %v", calls[0])
	}
	if !strings.Contains(string(res.SRT), "00:00:01,000") || string(res.Text) != "bonjour" || res.Lang != "fr" || len(prog) != 1 || prog[0] != 0.5 {
		t.Errorf("result: %+v %v", res, prog)
	}
	if ents, _ := os.ReadDir(work); len(ents) != 0 {
		t.Errorf("work folder not cleaned: %v", ents)
	}
}

func TestTranscribeFailure(t *testing.T) {
	dir := installFake(t)
	media := filepath.Join(dir, "v.mp4")
	os.WriteFile(media, []byte("x"), 0o644)
	old := Run
	defer func() { Run = old }()
	Run = func(ctx context.Context, onLine func(string), dir string, input *os.File, name string, args ...string) ([]byte, error) {
		return []byte("boom: no model"), &Error{"exit 1"}
	}
	_, err := Transcribe(context.Background(), media, filepath.Join(dir, "w"), Options{})
	if err == nil || !strings.Contains(err.Error(), "no model") {
		t.Errorf("error should carry the tail: %v", err)
	}
	// Not installed: a clear message.
	os.Remove(filepath.Join(BinDir, "whisper-cli"))
	if p, _ := os.LookupEnv("PATH"); p != "" {
		t.Setenv("PATH", t.TempDir())
	}
	if _, err := Transcribe(context.Background(), media, filepath.Join(dir, "w"), Options{}); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Errorf("not installed: %v", err)
	}
}

// The model download is checked against its size and SHA-256 before it is
// put in place; a mismatch is refused and leaves nothing behind.
func TestDownloadModelChecksum(t *testing.T) {
	data := []byte(strings.Repeat("model-bytes ", 1000))
	sum := sha256.Sum256(data)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bad" {
			w.Write(append([]byte("X"), data[1:]...))
			return
		}
		w.Write(data)
	}))
	defer srv.Close()
	dir := t.TempDir()
	good := Model{ID: "t", File: "m.bin", URL: srv.URL + "/good", Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:])}
	var last float64
	if err := DownloadModel(context.Background(), good, dir, func(p float64) { last = p }); err != nil {
		t.Fatal(err)
	}
	if last != 1 {
		t.Errorf("progress %v", last)
	}
	if ok, _ := FileMatches(filepath.Join(dir, "m.bin"), good.SHA256); !ok {
		t.Fatal("model not in place")
	}
	bad := good
	bad.File, bad.URL = "b.bin", srv.URL+"/bad"
	if err := DownloadModel(context.Background(), bad, dir, nil); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("bad download accepted: %v", err)
	}
	short := good
	short.File, short.Size = "s.bin", good.Size+10
	if err := DownloadModel(context.Background(), short, dir, nil); err == nil {
		t.Fatal("short download accepted")
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 {
		t.Fatalf("leftovers: %v", ents)
	}
	// Pinned models: https, a SHA-256 and a size each.
	for _, m := range Models {
		if !strings.HasPrefix(m.URL, "https://") || len(m.SHA256) != 64 || m.Size < 1<<20 {
			t.Errorf("model %s not pinned", m.ID)
		}
	}
}

// whisper.cpp runs as the sandbox account (strata-preview): every folder it
// reads (the program, the model) or writes (the job folder) must be
// traversable by that account. 0.16-0.18.6 kept the model under
// /var/lib/strata, which the package makes 0700: every transcription failed
// with "failed to open model". The folders the packaging makes 0700 are
// read from the maintainer scripts, so a new one is caught too.
func TestSandboxPathsOutsidePrivateFolders(t *testing.T) {
	re := regexp.MustCompile(`(?:chmod 0?700|install -d -m 0?700) (/[^\s;|&]+)`)
	var private []string
	for _, f := range []string{"../../../packaging/debian/postinst", "../../../packaging/scripts/install-stt.sh"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(b), -1) {
			private = append(private, m[1])
		}
	}
	if !slices.Contains(private, "/var/lib/strata") {
		t.Fatalf("the 0700 folders were not found in postinst: %v", private)
	}
	for _, p := range []string{BinDir, ModelDir, WorkDir} {
		for _, d := range private {
			if p == d || strings.HasPrefix(p, d+"/") {
				t.Errorf("%s is under %s (0700): the sandbox account cannot read it", p, d)
			}
		}
	}
	// The install script creates the model folder 0755.
	b, _ := os.ReadFile("../../../packaging/scripts/install-stt.sh")
	if !strings.Contains(string(b), "install -d -m 755 "+ModelDir) {
		t.Errorf("install-stt.sh does not create %s 0755", ModelDir)
	}
}

// A downloaded model is world-readable in a world-traversable folder, even
// when the folder existed with a stricter mode.
func TestDownloadedModelReadableBySandbox(t *testing.T) {
	data := []byte(strings.Repeat("model-bytes ", 1000))
	sum := sha256.Sum256(data)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(data) }))
	defer srv.Close()
	dir := filepath.Join(t.TempDir(), "models")
	os.MkdirAll(dir, 0o700)
	m := Model{ID: "t", File: "m.bin", URL: srv.URL, Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:])}
	if err := DownloadModel(context.Background(), m, dir, nil); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(dir); st.Mode().Perm() != 0o755 {
		t.Errorf("model folder %v", st.Mode().Perm())
	}
	if st, _ := os.Stat(filepath.Join(dir, "m.bin")); st.Mode().Perm() != 0o644 {
		t.Errorf("model %v", st.Mode().Perm())
	}
}

// The models of the old folder move to the new one: pinned models only if
// they still match their checksum, the choice and a hand-installed model
// as they are, nothing replaced, symlinks and strangers left alone.
func TestMigrateModels(t *testing.T) {
	base := t.TempDir()
	oldM, oldL, oldModels := ModelDir, LegacyModelDir, Models
	t.Cleanup(func() { ModelDir, LegacyModelDir, Models = oldM, oldL, oldModels })
	ModelDir, LegacyModelDir = filepath.Join(base, "new"), filepath.Join(base, "old")
	good := []byte(strings.Repeat("good model ", 200000)) // > 1 MB (modelOK)
	gs := sha256.Sum256(good)
	Models = []Model{
		{ID: "fast", File: "fast.bin", SHA256: hex.EncodeToString(gs[:])},
		{ID: "better", File: "better.bin", SHA256: strings.Repeat("0", 64)},
	}
	os.MkdirAll(LegacyModelDir, 0o700)
	os.WriteFile(filepath.Join(LegacyModelDir, "fast.bin"), good, 0o600)
	os.WriteFile(filepath.Join(LegacyModelDir, "better.bin"), []byte("altered"), 0o600)
	os.WriteFile(filepath.Join(LegacyModelDir, legacyModel), []byte("hand"), 0o600)
	os.WriteFile(filepath.Join(LegacyModelDir, "model.json"), []byte(`{"model":"fast"}`), 0o600)
	os.WriteFile(filepath.Join(base, "secret"), []byte("x"), 0o600)
	os.Symlink(filepath.Join(base, "secret"), filepath.Join(LegacyModelDir, "evil.bin"))

	if err := MigrateModels(); err == nil || !strings.Contains(err.Error(), "better.bin") {
		t.Fatalf("altered model not reported: %v", err)
	}
	for _, f := range []string{"fast.bin", legacyModel, "model.json"} {
		st, err := os.Stat(filepath.Join(ModelDir, f))
		if err != nil || st.Mode().Perm() != 0o644 {
			t.Errorf("%s not moved readable: %v %v", f, err, st)
		}
		if _, err := os.Lstat(filepath.Join(LegacyModelDir, f)); err == nil {
			t.Errorf("%s left in the old folder", f)
		}
	}
	if st, _ := os.Stat(ModelDir); st.Mode().Perm() != 0o755 {
		t.Errorf("model folder %v", st.Mode().Perm())
	}
	if _, err := os.Stat(filepath.Join(ModelDir, "better.bin")); err == nil {
		t.Error("model failing its checksum kept")
	}
	if _, err := os.Lstat(filepath.Join(ModelDir, "evil.bin")); err == nil {
		t.Error("unknown file or symlink moved")
	}
	if Chosen() != "fast" || ModelPath() != filepath.Join(ModelDir, "fast.bin") {
		t.Errorf("choice %q path %q", Chosen(), ModelPath())
	}
	// Nothing replaced, and a second run with nothing left is a no-op.
	os.WriteFile(filepath.Join(LegacyModelDir, "model.json"), []byte(`{"model":"better"}`), 0o600)
	if err := MigrateModels(); err != nil {
		t.Fatal(err)
	}
	if Chosen() != "fast" {
		t.Error("the choice in the new folder was replaced")
	}
	os.Remove(filepath.Join(LegacyModelDir, "evil.bin"))
	if err := MigrateModels(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(LegacyModelDir); !os.IsNotExist(err) {
		t.Error("empty old folder kept")
	}
}
