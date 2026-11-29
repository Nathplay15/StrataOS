package mediaplay

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// FuzzSRTtoVTT: any payload converts without panicking to a WebVTT file with
// the same lines, and no SubRip timestamp (comma) left in it.
func FuzzSRTtoVTT(f *testing.F) {
	f.Add([]byte("1\r\n00:00:01,000 --> 00:00:02,500\r\nHello\r\n\r\n2\n00:01:00,000 --> 00:01:02,000\nWorld\n"))
	f.Add([]byte("00:00:01,0000 --> 99:99:99,999\n"))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, srt []byte) {
		out := SRTtoVTT(srt)
		if !bytes.HasPrefix(out, []byte("WEBVTT\n\n")) {
			t.Fatalf("no WEBVTT header: %q", out)
		}
		body := out[len("WEBVTT\n\n"):]
		if got, want := bytes.Count(body, []byte("\n")), bytes.Count(srt, []byte("\n"))+1; got != want {
			t.Fatalf("%d lines out, %d in", got, want)
		}
		// Line by line: only the comma of each SubRip timestamp changes.
		in := strings.Split(string(srt), "\n")
		got := strings.Split(strings.TrimSuffix(string(body), "\n"), "\n")
		for i, l := range in {
			l = strings.TrimRight(l, "\r")
			o := got[i]
			if len(o) != len(l) {
				t.Fatalf("line %d: %q -> %q", i, l, o)
			}
			changed := 0
			for j := range len(l) {
				if l[j] != o[j] {
					if l[j] != ',' || o[j] != '.' {
						t.Fatalf("line %d: %q -> %q", i, l, o)
					}
					changed++
				}
			}
			if want := len(srtTimeRe.FindAllString(l, -1)); changed != want {
				t.Fatalf("line %d: %d timestamps converted of %d in %q", i, changed, want, l)
			}
		}
	})
}

// FuzzSidecars: whatever the file names next to a video, the sidecars found
// are files of that folder named after the video, and SidecarName maps each
// index back to one of them.
func FuzzSidecars(f *testing.F) {
	f.Add("movie.mkv", "movie.fr.srt", "movie.en-US.vtt")
	f.Add("a.b.mp4", "a.b.srt", "a.srt")
	f.Add("x.mkv", "../x.srt", "x..srt")
	f.Fuzz(func(t *testing.T, video, n1, n2 string) {
		if !filepath.IsLocal(video) || strings.ContainsAny(video, "/\x00") {
			return
		}
		dir := t.TempDir()
		vp := filepath.Join(dir, video)
		if os.WriteFile(vp, nil, 0o644) != nil {
			return
		}
		for _, n := range []string{n1, n2} {
			if filepath.IsLocal(n) && !strings.ContainsAny(n, "/\x00") {
				os.WriteFile(filepath.Join(dir, n), nil, 0o644)
			}
		}
		stem := strings.TrimSuffix(video, filepath.Ext(video))
		subs := Sidecars(vp)
		for i, s := range subs {
			if strings.Contains(s.Title, "/") || !strings.HasPrefix(s.Title, stem+".") || s.Title == video {
				t.Fatalf("sidecar %q for %q", s.Title, video)
			}
			if !strings.HasSuffix(s.Title, ".srt") && !strings.HasSuffix(s.Title, ".vtt") {
				t.Fatalf("sidecar %q is not a subtitle", s.Title)
			}
			if n, ok := SidecarName(vp, SidecarBase+i); !ok || n != s.Title {
				t.Fatalf("SidecarName(%d) = %q %v, want %q", SidecarBase+i, n, ok, s.Title)
			}
		}
		if _, ok := SidecarName(vp, SidecarBase+len(subs)); ok {
			t.Fatal("index past the last sidecar resolved")
		}
		if _, ok := SidecarName(vp, SidecarBase-1); ok {
			t.Fatal("container index resolved as a sidecar")
		}
	})
}
