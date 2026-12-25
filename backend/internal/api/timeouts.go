package api

import (
	"net/http"
	"strings"
	"time"
)

// Per-request HTTP deadlines for the main server. The server itself only
// bounds the header read (ReadHeaderTimeout) and the keep-alive idle time
// (IdleTimeout): a global ReadTimeout/WriteTimeout would cut uploads,
// downloads, media streaming, terminals and other long-lived answers, so
// the body and answer deadlines are set per request here instead.
//
// Ordinary requests (JSON API, static files, small raw answers) get a
// generous but finite bound: a client trickling a body forever, or never
// reading its answer, cannot hold a handler and a connection forever.
// Streaming, upload, download, websocket and proxy routes get no deadline
// at all — their length is the transfer's, and the client disconnecting
// cancels them. A few long synchronous answers (the assistant, Ceph peer
// operations) keep the read bound but no write bound.
//
// Deadlines are applied with http.ResponseController, so they bind HTTP/1
// connections; HTTP/2 streams are bounded by the server's idle timeout and
// by the client going away. Setting a zero deadline explicitly also clears
// any deadline a previous request on the same connection may have left.
const (
	// httpReadTimeout bounds reading one ordinary request body (capped at
	// 4 MB by wrap) from the moment its headers are in. It is far above
	// the slowest legitimate start (Docker waking up before the body is
	// decoded) and far below forever.
	httpReadTimeout = 2 * time.Minute
	// httpWriteTimeout bounds one ordinary answer, handler included: the
	// longest synchronous operations (restore preview, package removal)
	// budget 10 minutes, so 15 leaves them their margin.
	httpWriteTimeout = 15 * time.Minute
)

// applyHTTPDeadlines sets (or clears) the read and write deadlines of this
// request according to its route.
func applyHTTPDeadlines(w http.ResponseWriter, r *http.Request) {
	read, write := httpDeadlines(r.Method, r.URL.Path)
	applyDeadlines(w, read, write)
}

func applyDeadlines(w http.ResponseWriter, read, write time.Duration) {
	rc := http.NewResponseController(w)
	now := time.Now()
	// Errors are expected where deadlines are unsupported (HTTP/2,
	// httptest recorders): the request then simply has none.
	if read > 0 {
		_ = rc.SetReadDeadline(now.Add(read))
	} else {
		_ = rc.SetReadDeadline(time.Time{})
	}
	if write > 0 {
		_ = rc.SetWriteDeadline(now.Add(write))
	} else {
		_ = rc.SetWriteDeadline(time.Time{})
	}
}

// httpDeadlines returns the read and write deadlines of a route; zero means
// no deadline (streaming, upload, download, websocket, proxy).
func httpDeadlines(method, path string) (read, write time.Duration) {
	if longLivedPath(method, path) {
		return 0, 0
	}
	if longAnswerPath(path) {
		return httpReadTimeout, 0
	}
	return httpReadTimeout, httpWriteTimeout
}

// longLivedPath: transfers and streams whose duration is legitimate
// however long they take — file upload/download/play, WebDAV, the vault
// (restic) proxy, resumable mobile uploads, fleet and cluster transfers,
// media and camera streams, container logs and exec, terminals, consoles
// and VNC (websockets: a deadline set before the hijack would stay on the
// hijacked connection), the MCP streamable transport, wallpaper up/download.
func longLivedPath(method, p string) bool {
	switch p {
	case "/api/files/upload", "/api/files/download", "/api/files/play",
		"/api/files/content", "/api/files/versions/download",
		"/api/files/snapshots/download", "/api/sync/file",
		"/api/restore/download", "/api/office/file",
		"/api/system/support/report", "/api/system/terminal",
		"/api/hdmi/remote", "/api/me/wallpaper", "/api/login/background", "/api/mcp",
		"/api/lists/events":
		return true
	}
	for _, prefix := range []string{
		"/dav/", "/api/media/stream/", "/api/media/music/proxy/",
		"/api/mobile/uploads", "/api/vault/", "/api/fleet/peer/xfer-chunk/",
		"/api/cluster/peer/vmc/", "/api/config/auto/files/",
	} {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	// Public share links: /api/s/{id}/download and /api/s/{id}/upload.
	if strings.HasPrefix(p, "/api/s/") &&
		(strings.HasSuffix(p, "/download") || strings.HasSuffix(p, "/upload")) {
		return true
	}
	// Live chat updates and chat photo/file/voice uploads and downloads.
	if p == "/api/chat/events" || (strings.HasPrefix(p, "/api/chat/conversations/") &&
		(strings.Contains(p, "/files") || strings.HasSuffix(p, "/voice"))) {
		return true
	}
	// Websocket and follow routes under a named object.
	if strings.HasPrefix(p, "/api/docker/containers/") &&
		(strings.HasSuffix(p, "/logs") || strings.HasSuffix(p, "/exec")) {
		return true
	}
	if strings.HasSuffix(p, "/vnc") ||
		(strings.HasPrefix(p, "/api/lxc/") && strings.HasSuffix(p, "/console")) {
		return true
	}
	// Camera streams and recordings (the other NVR routes are ordinary).
	if method == http.MethodGet && strings.HasPrefix(p, "/api/nvr/cameras/") &&
		(strings.HasSuffix(p, "/live.mp4") || strings.HasSuffix(p, "/live.jpg") ||
			strings.HasSuffix(p, "/motion.jpg") || strings.Contains(p, "/recordings/") ||
			strings.Contains(p, "/clips/") || strings.Contains(p, "/frigate/events/")) {
		return true
	}
	return false
}

// longAnswerPath: small request, answer that may legitimately take longer
// than httpWriteTimeout — the assistant thinking (streamed or not) and Ceph
// peer operations (creating an OSD takes minutes). Document previews are
// generated then downloaded, so they belong here too.
func longAnswerPath(p string) bool {
	switch p {
	case "/api/assistant/chat", "/api/assistant/chat/stream",
		"/api/assistant/resume", "/api/files/docpreview":
		return true
	}
	// The words of a chat voice message, written down by speech to text.
	if strings.HasPrefix(p, "/api/chat/conversations/") && strings.HasSuffix(p, "/transcribe") {
		return true
	}
	return strings.HasPrefix(p, "/api/cluster/peer/ceph/")
}
