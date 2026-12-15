package photos

import (
	"context"
	"os"
	"time"

	"strataos/internal/sys"
)

// The picture tools (vipsthumbnail, vipsheader, exiftool, ffmpeg) decode
// untrusted files: they run as the sandbox account, at the lowest priority,
// and never on a path inside a share. The daemon opens the file without
// following a final symbolic link (a photo swapped for a link after the
// scan must not make a tool read elsewhere), then feeds the open file to
// ffmpeg or copies the picture into a private work folder of the sandbox
// account, like preview does.

// maxImageBytes bounds the copy handed to libvips: a picture past it gets
// no thumbnail or hash rather than filling the data volume with a copy.
const maxImageBytes = 1 << 30

// WorkDir holds the private folder of one tool run. Not under Dir: the
// daemon's folders are 0700 and the sandbox account could not traverse
// them. /var/cache/strata is the preview cache's home, made search-only.
var WorkDir = "/var/cache/strata/photos"

func workDir() (string, error) {
	return sys.SandboxWorkDir(WorkDir, "work-")
}

// runTool runs one picture tool sandboxed in dir, at low priority; input,
// when set, is the open picture or video itself.
func runTool(ctx context.Context, dir string, input *os.File, name string, args ...string) (string, error) {
	argv := append([]string{"-n19", "ionice", "-c3", name}, args...)
	o := sys.Opts{Timeout: time.Minute, Sandbox: true, Dir: dir, Env: sys.SandboxEnv(dir)}
	if input != nil {
		if _, err := input.Seek(0, 0); err != nil {
			return "", err
		}
		o.Input = input
	}
	return sys.RunOpts(ctx, o, "nice", argv...)
}

// copyIn copies the open picture into dir for libvips/exiftool, which need
// a seekable file of their own.
func copyIn(f *os.File, dir, ext string) (string, error) {
	return sys.CopyToSandbox(f, dir, "in"+ext, maxImageBytes)
}
