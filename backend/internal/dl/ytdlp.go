// yt-dlp resolution of video pages: a page address (YouTube, PeerTube…) is
// not a file aria2 can fetch, so yt-dlp (component "ytdlp") extracts the
// direct media address first. Only used when the settings allow it.
package dl

import (
	"context"
	"fmt"
	"strings"
	"time"

	"strataos/internal/sys"
)

// NeedsYTDLP tells whether this address looks like a page to resolve (not a
// direct file, magnet or torrent): an http(s) address whose path has no
// common file extension.
func NeedsYTDLP(uri string) bool {
	u := strings.ToLower(uri)
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return false
	}
	if strings.HasPrefix(u, "magnet:") {
		return false
	}
	path := u
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	for _, ext := range []string{".iso", ".zip", ".tar", ".gz", ".tgz", ".bz2", ".xz", ".7z", ".rar", ".deb", ".rpm", ".apk", ".dmg", ".exe", ".msi", ".pdf", ".epub", ".mp3", ".mp4", ".mkv", ".avi", ".mov", ".webm", ".flac", ".ogg", ".wav", ".jpg", ".jpeg", ".png", ".gif", ".webp", ".svg", ".torrent", ".apkg", ".img"} {
		if strings.HasSuffix(path, ext) {
			return false
		}
	}
	return true
}

// runYTDLP is a variable so tests can stub it.
var runYTDLP = func(ctx context.Context, uri string) (string, error) {
	// yt-dlp fetches the page itself: route it through the validating proxy
	// too, so a page address can never reach an internal service (SSRF).
	if err := proxyReady(); err != nil {
		return "", err
	}
	proxyURL, err := ProxyURL()
	if err != nil {
		return "", err
	}
	// yt-dlp parses untrusted pages with site-specific extractors: it runs
	// in the sandbox like the other parsers of untrusted content (never as
	// root), without reading any configuration file (which could add
	// --exec or another proxy) and without a cache.
	out, err := sys.RunOpts(ctx, sys.Opts{Timeout: 90 * time.Second, Sandbox: true}, "yt-dlp", YTDLPArgs(proxyURL, uri)...)
	if err != nil {
		return "", fmt.Errorf("yt-dlp could not resolve this page: %v", err)
	}
	// Several formats may be listed: the first line is the direct media address.
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); strings.HasPrefix(line, "http") {
			return line, nil
		}
	}
	return "", fmt.Errorf("yt-dlp found no direct address for this page")
}

// Resolve turns a page address into a direct media address with yt-dlp; the
// address is returned unchanged when it already looks direct.
func Resolve(ctx context.Context, uri string) (string, error) {
	if !NeedsYTDLP(uri) || !YTDLPInstalled() {
		return uri, nil
	}
	return runYTDLP(ctx, uri)
}

// YTDLPArgs is the yt-dlp command line resolving uri through the proxy.
func YTDLPArgs(proxyURL, uri string) []string {
	return []string{"--ignore-config", "--no-cache-dir", "--no-playlist", "--no-warnings", "--proxy", proxyURL, "--get-url", "--", uri}
}
