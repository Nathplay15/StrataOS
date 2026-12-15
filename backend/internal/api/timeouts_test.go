package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Ordinary routes are bounded; streaming, upload, download, websocket and
// long-answer routes are not cut.
func TestHTTPDeadlinesClassification(t *testing.T) {
	bounded := []struct{ method, path string }{
		{"GET", "/api/system"}, {"POST", "/api/login"}, {"GET", "/"},
		{"POST", "/api/sync/hashes"}, {"GET", "/api/sync/changes"},
		{"GET", "/api/system/console"}, {"PUT", "/api/system/console"},
		{"POST", "/api/nvr/test"}, {"GET", "/api/nvr/cameras/1/recordings"},
		{"GET", "/caldav/calendars/"}, {"POST", "/api/files/copy"},
	}
	for _, c := range bounded {
		read, write := httpDeadlines(c.method, c.path)
		if read != httpReadTimeout || write != httpWriteTimeout {
			t.Errorf("%s %s: deadlines %v/%v, want bounded", c.method, c.path, read, write)
		}
	}
	unbounded := []struct{ method, path string }{
		{"POST", "/api/files/upload"}, {"GET", "/api/files/download"},
		{"GET", "/api/files/play"}, {"PUT", "/api/files/content"},
		{"GET", "/api/sync/file"}, {"PATCH", "/api/mobile/uploads/abc"},
		{"PUT", "/dav/Docs/big.iso"}, {"GET", "/dav/Docs/big.iso"},
		{"GET", "/api/media/stream/tok/movie.mkv"},
		{"GET", "/api/nvr/cameras/1/live.mp4"},
		{"GET", "/api/nvr/cameras/1/recordings/x.mp4/play"},
		{"GET", "/api/docker/containers/abc/logs"},
		{"GET", "/api/docker/containers/abc/exec"},
		{"GET", "/api/system/terminal"}, {"GET", "/api/vms/vm1/vnc"},
		{"GET", "/api/lxc/ct1/console"}, {"GET", "/api/hdmi/remote"},
		{"POST", "/api/vault/v/c/data/abc"}, {"PUT", "/api/fleet/peer/xfer-chunk/1"},
		{"PUT", "/api/cluster/peer/vmc/lxc-receive"},
		{"GET", "/api/s/abc/download"}, {"POST", "/api/s/abc/upload"},
		{"PUT", "/api/me/wallpaper"}, {"POST", "/api/mcp"}, {"GET", "/api/mcp"},
	}
	for _, c := range unbounded {
		read, write := httpDeadlines(c.method, c.path)
		if read != 0 || write != 0 {
			t.Errorf("%s %s: deadlines %v/%v, want none (streaming/upload)", c.method, c.path, read, write)
		}
	}
	// Long answers: the small request stays bounded, the answer does not.
	for _, path := range []string{"/api/assistant/chat", "/api/assistant/chat/stream",
		"/api/assistant/resume", "/api/cluster/peer/ceph/osd"} {
		read, write := httpDeadlines("POST", path)
		if read != httpReadTimeout || write != 0 {
			t.Errorf("POST %s: deadlines %v/%v, want read bounded only", path, read, write)
		}
	}
}

// On a real connection, a trickling body is cut at the read deadline, a
// slow ordinary answer at the write deadline, and a following long-lived
// request on the same keep-alive connection is not cut by either.
func TestHTTPDeadlinesOnTheWire(t *testing.T) {
	bodyCut := make(chan bool, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/ordinary", func(w http.ResponseWriter, r *http.Request) {
		applyDeadlines(w, 300*time.Millisecond, 300*time.Millisecond)
		if r.Method == http.MethodPost {
			_, err := io.ReadAll(r.Body)
			bodyCut <- err != nil
			if err != nil {
				http.Error(w, "body cut", http.StatusRequestTimeout)
				return
			}
		}
		if r.URL.Query().Get("slow") != "" {
			time.Sleep(700 * time.Millisecond)
		}
		_, _ = io.WriteString(w, "ok")
	})
	mux.HandleFunc("/stream", func(w http.ResponseWriter, r *http.Request) {
		applyDeadlines(w, 0, 0)
		time.Sleep(700 * time.Millisecond)
		_, _ = io.WriteString(w, "streamed")
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	client := &http.Client{Timeout: 10 * time.Second}

	// A body trickled past the read deadline is refused.
	pr, pw := io.Pipe()
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/ordinary", pr)
	go func() {
		_, _ = io.WriteString(pw, "partial")
		time.Sleep(700 * time.Millisecond)
		_ = pw.Close()
	}()
	resp, err := client.Do(req)
	if err == nil {
		// The server may also just close the connection: the client is
		// still uploading when the handler gives up on the body.
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusRequestTimeout {
			t.Fatalf("trickle: status %d body %q, want the body cut", resp.StatusCode, body)
		}
	}
	select {
	case cut := <-bodyCut:
		if !cut {
			t.Fatal("trickle: the handler read the whole body despite the read deadline")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("trickle: the handler never returned")
	}

	// An ordinary answer slower than the write deadline does not arrive.
	resp, err = client.Get(srv.URL + "/ordinary?slow=1")
	if err == nil {
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if string(body) == "ok" {
			t.Fatal("slow ordinary answer arrived despite the write deadline")
		}
	}

	// A fast ordinary request, then a long stream on the same connection:
	// no deadline from the first may cut the second.
	resp, err = client.Get(srv.URL + "/ordinary")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	resp, err = client.Get(srv.URL + "/stream")
	if err != nil {
		t.Fatalf("stream after ordinary: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), "streamed") {
		t.Fatalf("stream after ordinary: body %q", body)
	}
}
