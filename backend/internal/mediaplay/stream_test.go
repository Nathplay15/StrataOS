package mediaplay

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
)

// fakeFFmpeg fails every GPU conversion with msg and writes a few bytes
// otherwise; it records the encoders it was asked for.
func fakeFFmpeg(msg string, calls *[]string) func(context.Context, *os.File, []string, io.Writer) error {
	return func(_ context.Context, _ *os.File, args []string, out io.Writer) error {
		enc := args[slices.Index(args, "-c:v")+1]
		*calls = append(*calls, enc)
		if enc == "h264_vaapi" {
			return errors.New("ffmpeg: " + msg)
		}
		_, err := out.Write([]byte("fragment"))
		return err
	}
}

func TestStreamFallback(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "v")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	plan := Plan{Mode: Transcode, Video: &Stream{Index: 0, Codec: "mpeg2video"}, Type: "video/mp4"}
	gpu := func() HW { return HW{VAAPI: true, Device: "/dev/dri/renderD128"} }

	// A file the GPU refuses: the CPU converts it, the GPU stays on.
	var calls []string
	var told []string
	p := NewPlayer(1)
	p.Configure(gpu)
	p.OnFallback = func(r string, off bool) { told = append(told, r) }
	p.exec = fakeFFmpeg("No usable encoding entrypoint found for profile VAProfileH264High", &calls)
	w := httptest.NewRecorder()
	if err := p.Stream(w, httptest.NewRequest("GET", "/", nil), f, plan, 0); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(calls, []string{"h264_vaapi", "libx264"}) || w.Body.String() != "fragment" {
		t.Errorf("calls %v body %q", calls, w.Body.String())
	}
	st := p.Status()
	if st.Disabled || st.Fallbacks != 1 || !strings.Contains(st.LastReason, "entrypoint") || st.Encoder != "vaapi" || len(told) != 1 {
		t.Errorf("status %+v told %v", st, told)
	}

	// A broken driver: the GPU is turned off until Configure.
	calls = nil
	p.exec = fakeFFmpeg("Failed to initialise VAAPI connection: -1 (unknown libva error).", &calls)
	if err := p.Stream(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil), f, plan, 0); err != nil {
		t.Fatal(err)
	}
	if err := p.Stream(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil), f, plan, 0); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(calls, []string{"h264_vaapi", "libx264", "libx264"}) {
		t.Errorf("calls after the driver failure: %v", calls)
	}
	st = p.Status()
	if !st.Disabled || st.Fallbacks != 2 || st.CPUStreams != 3 || st.GPUStreams != 2 || len(told) != 2 {
		t.Errorf("status %+v told %d", st, len(told))
	}
	p.Configure(gpu)
	if !p.HW().On() || p.Status().Disabled {
		t.Error("Configure did not try the GPU again")
	}

	// A stream copy never touches the GPU.
	calls = nil
	cp := Plan{Mode: Remux, Video: &Stream{Index: 0, Codec: "h264"}, CopyVideo: true, Type: "video/mp4"}
	if err := p.Stream(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil), f, cp, 0); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(calls, []string{"copy"}) {
		t.Errorf("remux calls %v", calls)
	}
}

// A converted stream tells where it starts and how long the film is.
func TestStreamHeaders(t *testing.T) {
	h := http.Header{}
	StreamHeaders(h, 5400.5, 1800)
	if h.Get("X-Strata-Start") != "1800.000" || h.Get("X-Strata-Duration") != "5400.500" {
		t.Fatalf("headers %v", h)
	}
	h = http.Header{}
	StreamHeaders(h, 60, 90) // past the end: the last second
	if h.Get("X-Strata-Start") != "59.000" {
		t.Fatalf("past the end: %v", h)
	}
	h = http.Header{}
	StreamHeaders(h, 0, 12) // unknown length
	if h.Get("X-Strata-Duration") != "" || h.Get("X-Strata-Start") != "12.000" {
		t.Fatalf("unknown duration: %v", h)
	}
}

// The start offset reaches ffmpeg (-ss before -i: fast seek) and the stream
// is fragmented MP4 that plays from its first byte.
func TestStreamStartOffset(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "v")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var got []string
	p := NewPlayer(1)
	p.Configure(func() HW { return HW{} })
	p.exec = func(_ context.Context, _ *os.File, args []string, out io.Writer) error {
		got = args
		_, err := out.Write([]byte("fragment"))
		return err
	}
	plan := Plan{Mode: Transcode, Video: &Stream{Index: 0, Codec: "mpeg2video"}, Type: "video/mp4"}
	w := httptest.NewRecorder()
	if err := p.Stream(w, httptest.NewRequest("GET", "/?start=1800", nil), f, plan, StartFrom(httptest.NewRequest("GET", "/?start=1800", nil))); err != nil {
		t.Fatal(err)
	}
	ss, in := slices.Index(got, "-ss"), slices.Index(got, "-i")
	if ss < 0 || got[ss+1] != "1800.000" || ss > in || !slices.Contains(got, "frag_keyframe+empty_moov+default_base_moof") {
		t.Fatalf("args %v", got)
	}
	if w.Header().Get("Content-Type") != "video/mp4" || w.Body.String() != "fragment" {
		t.Fatalf("answer %v %q", w.Header(), w.Body.String())
	}
	for _, bad := range []string{"-5", "abc", "2e7"} {
		if StartFrom(httptest.NewRequest("GET", "/?start="+bad, nil)) != 0 {
			t.Errorf("start=%s accepted", bad)
		}
	}
}

func TestWithWhitelist(t *testing.T) {
	for _, args := range [][]string{
		{"-v", "error", "-show_streams", "-i", "fd:"},                                  // probe
		{"-nostdin", "-ss", "12.5", "-i", "fd:", "-map", "0:0", "-f", "mp4", "pipe:1"}, // stream plan
		{"-nostdin", "-i", "fd:", "-map", "0:2", "-c:s", "webvtt", "pipe:1"},           // subtitles
	} {
		got := strings.Join(withWhitelist(args), " ")
		if !strings.Contains(got, "-protocol_whitelist fd,pipe -i fd:") {
			t.Errorf("whitelist not before the input: %s", got)
		}
	}
	// The original slice is left alone.
	args := []string{"-i", "fd:"}
	_ = withWhitelist(args)
	if len(args) != 2 {
		t.Error("withWhitelist mutated its input")
	}
}
