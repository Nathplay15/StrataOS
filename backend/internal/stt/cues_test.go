package stt

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestParseCues(t *testing.T) {
	srt := "\uFEFF1\r\n00:00:01,000 --> 00:00:02,500\r\n<i>Bonjour</i>\r\nà tous\r\n\r\n2\r\n00:01:02,040 --> 00:01:03,000\r\nle phare\r\n\r\n3\r\nbroken --> timing\r\nx\r\n"
	c := ParseCues([]byte(srt))
	if len(c) != 2 || c[0].Start != 1 || c[0].End != 2.5 || c[0].Text != "Bonjour à tous" || c[1].Start != 62.04 || c[1].Text != "le phare" {
		t.Fatalf("srt: %+v", c)
	}
	vtt := "WEBVTT\n\nNOTE made on the NAS\n\n00:05.100 --> 00:06.000 align:start\nhello\n\ncue-2\n01:00:00.000 --> 01:00:01.000\nworld\n"
	c = ParseCues([]byte(vtt))
	if len(c) != 2 || c[0].Start != 5.1 || c[0].Text != "hello" || c[1].Start != 3600 || c[1].Text != "world" {
		t.Fatalf("vtt: %+v", c)
	}
	if len(ParseCues([]byte("not subtitles"))) != 0 {
		t.Fatal("garbage parsed")
	}
}

func TestSubtitleFileAndLanguages(t *testing.T) {
	if s := SubtitleFile("/v/Film.mkv", "fr", "vtt"); s != "/v/Film.fr.vtt" {
		t.Fatal(s)
	}
	if s := SubtitleFile("/v/Film.mkv", "", "other"); s != "/v/Film.srt" {
		t.Fatal(s)
	}
	if !ValidLanguage("") || !ValidLanguage("fr") || ValidLanguage("xx") || ValidLanguage("-l") {
		t.Fatal("languages")
	}
	ids := map[string]bool{}
	for _, m := range Models {
		if ids[m.ID] || m.RAM <= 0 {
			t.Errorf("model %s: duplicate or no memory need", m.ID)
		}
		ids[m.ID] = true
	}
	if Models[0].ID != "fast" || Models[1].ID != "better" || !ids["tiny"] || !ids["best"] {
		t.Fatal("models")
	}
}

func TestRemoveModel(t *testing.T) {
	installFake(t)
	os.WriteFile(filepath.Join(ModelDir, FindModel("tiny").File), make([]byte, 2<<20), 0o644)
	if err := RemoveModel("fast"); err == nil {
		t.Fatal("model in use removed")
	}
	if err := RemoveModel("tiny"); err != nil || Downloaded()["tiny"] {
		t.Fatalf("tiny not removed: %v", err)
	}
	if RemoveModel("nope") == nil || RemoveModel("best") != nil {
		t.Fatal("unknown or missing model")
	}
}

// A paused transcription stops its process groups, also one started while
// paused, and resumes them.
func TestPauser(t *testing.T) {
	old := signal
	t.Cleanup(func() { signal = old })
	var got []string
	signal = func(pgid int, sig syscall.Signal) {
		got = append(got, map[syscall.Signal]string{syscall.SIGSTOP: "stop", syscall.SIGCONT: "cont"}[sig]+string(rune('0'+pgid)))
	}
	p := &Pauser{}
	ctx := WithPauser(context.Background(), p)
	if pauserOf(ctx) != p || pauserOf(context.Background()) != nil {
		t.Fatal("context")
	}
	p.add(1)
	p.Pause()
	p.Pause()
	p.add(2)
	if !p.Paused() {
		t.Fatal("not paused")
	}
	p.remove(1)
	p.Resume()
	p.Resume()
	want := []string{"stop1", "stop2", "cont2"}
	if len(got) != len(want) {
		t.Fatalf("signals %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("signals %v", got)
		}
	}
}
