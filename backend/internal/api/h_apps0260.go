package api

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"strataos/internal/market"
	"strataos/internal/storage"
)

// 0.26 Docker and Storage apps: the start/stop switch of a container card,
// the user and group IDs an app's files should get, the data folder of a
// new compose project, and "Locate" on a drive.

// powerSteps returns the Docker calls that bring a container from state to
// running (on) or stopped (off); none when it is already there. A switch
// flicked twice, or by two people at once, does not toggle twice.
func powerSteps(state string, on bool) ([]string, error) {
	switch state {
	case "running", "restarting":
		if on {
			return nil, nil
		}
		return []string{"stop"}, nil
	case "paused":
		if on {
			return []string{"unpause"}, nil
		}
		// Docker does not stop a paused container: resume it first.
		return []string{"unpause", "stop"}, nil
	case "created", "exited":
		if on {
			return []string{"start"}, nil
		}
		return nil, nil
	case "removing", "dead":
		return nil, badRequest("this container is being removed or is broken: it cannot be started or stopped")
	}
	return nil, badRequest("unknown container state")
}

// accountIDs gives the Linux user and group IDs of a NAS account, for the
// PUID/PGID of an app (its files then belong to that account).
func accountIDs(name string) map[string]any {
	u, err := user.Lookup(name)
	if err != nil {
		return map[string]any{"user": name, "found": false}
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	return map[string]any{"user": name, "found": true, "uid": uid, "gid": gid}
}

// errProjectFolder is the plain refusal of a data folder outside the volumes.
var errProjectFolder = badRequest("choose a folder inside a volume of the NAS (under /srv/strata)")

// projectFolderPath checks the shape of the data folder of a new compose
// project: a full path below a volume (/srv/strata/<volume>/…), without
// "..", characters a .env file or compose would read differently, or a
// link leading out of the NAS storage. Empty: no folder.
func projectFolderPath(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", nil
	}
	if !filepath.IsAbs(p) {
		return "", errProjectFolder
	}
	for _, part := range strings.Split(p, "/") {
		if part == ".." {
			return "", errProjectFolder
		}
	}
	if strings.ContainsAny(p, "$\"'\\`") || strings.IndexFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
		return "", badRequest("the folder name contains a character that is not supported here ($, quotes, backslash)")
	}
	c := filepath.Clean(p)
	rel, ok := strings.CutPrefix(c, market.AllowedRoot+"/")
	if !ok || !strings.Contains(rel, "/") {
		return "", errProjectFolder
	}
	if res := market.Resolve(c, ""); res != c && !strings.HasPrefix(res, market.AllowedRoot+"/") {
		return "", badRequest("this folder is a link that leads out of the NAS storage")
	}
	return c, nil
}

// envWithDataDir adds DATA_DIR=<folder> to a project's .env, unless the file
// already sets DATA_DIR (the administrator's own value wins).
func envWithDataDir(env, folder string) string {
	if folder == "" {
		return env
	}
	for _, l := range strings.Split(env, "\n") {
		l = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), "export "))
		if k, _, ok := strings.Cut(l, "="); ok && strings.TrimSpace(k) == "DATA_DIR" {
			return env
		}
	}
	if env != "" && !strings.HasSuffix(env, "\n") {
		env += "\n"
	}
	return env + "DATA_DIR=" + folder + "\n"
}

// prepareProjectFolder checks the data folder of a new project and creates
// it when missing, owned by the account that asks (so PUID/PGID match).
func (s *Server) prepareProjectFolder(r *http.Request, p string) (string, error) {
	dir, err := projectFolderPath(p)
	if err != nil || dir == "" {
		return dir, err
	}
	if !s.pathOnVolume(dir) {
		return "", errProjectFolder
	}
	if fi, err := os.Lstat(dir); err == nil {
		if !fi.IsDir() {
			return "", badRequest("this path is a file, not a folder")
		}
		return dir, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", badErr(err)
	}
	if ids := accountIDs(userOf(r)); ids["found"] == true {
		_ = os.Lchown(dir, ids["uid"].(int), ids["gid"].(int))
	}
	return dir, nil
}

func (s *Server) apps0260DockerRoutes() {
	s.admin("POST /api/docker/containers/{id}/power", func(r *http.Request) (any, error) {
		if err := s.requireDocker(); err != nil {
			return nil, err
		}
		var req struct {
			On *bool `json:"on"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.On == nil {
			return nil, badRequest("say whether the container should run (on: true or false)")
		}
		id := r.PathValue("id")
		ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
		defer cancel()
		var inspect struct {
			State struct {
				Status string `json:"Status"`
			} `json:"State"`
			Config struct {
				Labels map[string]string `json:"Labels"`
			} `json:"Config"`
		}
		if err := s.docker.Call(ctx, "GET", "/containers/"+url.PathEscape(id)+"/json", nil, nil, &inspect); err != nil {
			return nil, err
		}
		steps, err := powerSteps(inspect.State.Status, *req.On)
		if err != nil {
			return nil, err
		}
		if len(steps) == 0 {
			return map[string]any{"state": inspect.State.Status, "changed": false}, nil
		}
		if *req.On {
			// Same check as the Start button: a community app must not have
			// widened its compose file since it was approved.
			if stack := inspect.Config.Labels["com.docker.compose.project"]; stack != "" {
				if err := s.revalidateCommunityStack(ctx, stack); err != nil {
					return nil, err
				}
			}
			s.audit(r, "docker", fmt.Sprintf("Container %s: %s", shortName(id), "start"))
		} else {
			s.audit(r, "docker", fmt.Sprintf("Container %s: %s", shortName(id), "stop"))
		}
		for _, a := range steps {
			if err := s.docker.Call(ctx, "POST", "/containers/"+url.PathEscape(id)+"/"+a, nil, nil, nil); err != nil {
				return nil, err
			}
		}
		state := "exited"
		if *req.On {
			state = "running"
		}
		return map[string]any{"state": state, "changed": true}, nil
	})
	s.admin("GET /api/docker/ids", func(r *http.Request) (any, error) {
		return accountIDs(userOf(r)), nil
	})
}

// ---- Locate a drive ----

// locateSeconds is how long the activity light of a drive is kept busy when
// its bay has no locate LED that ledctl can drive.
const locateSeconds = 30

var locating = struct {
	sync.Mutex
	m map[string]context.CancelFunc
}{m: map[string]context.CancelFunc{}}

// stopLocate stops the activity blinking of a drive (if any).
func stopLocate(dev string) {
	locating.Lock()
	defer locating.Unlock()
	if c := locating.m[dev]; c != nil {
		c()
		delete(locating.m, dev)
	}
}

// blinkActivity reads the drive in short bursts (half a second on, half a
// second off) for locateSeconds, so its activity light blinks. Reads only,
// direct (not from the page cache), moving through the disk.
func blinkActivity(dev string, size int64) {
	stopLocate(dev)
	ctx, cancel := context.WithTimeout(context.Background(), locateSeconds*time.Second)
	locating.Lock()
	locating.m[dev] = cancel
	locating.Unlock()
	go func() {
		defer stopLocate(dev)
		fd, err := unix.Open(dev, unix.O_RDONLY|unix.O_DIRECT|unix.O_CLOEXEC, 0)
		if err != nil {
			return
		}
		defer unix.Close(fd)
		const chunk = 1 << 20
		// O_DIRECT wants an aligned buffer: an anonymous mapping is page-aligned.
		buf, err := unix.Mmap(-1, 0, chunk, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_ANON|unix.MAP_PRIVATE)
		if err != nil {
			return
		}
		defer unix.Munmap(buf)
		var off int64
		for ctx.Err() == nil {
			burst := time.Now().Add(500 * time.Millisecond)
			for time.Now().Before(burst) && ctx.Err() == nil {
				if off+chunk > size {
					off = 0
				}
				if _, err := unix.Pread(fd, buf, off); err != nil {
					return
				}
				off += 64 * chunk // spread the reads: no read-ahead help
			}
			select {
			case <-ctx.Done():
			case <-time.After(500 * time.Millisecond):
			}
		}
	}()
}

func (s *Server) apps0260StorageRoutes() {
	s.admin("POST /api/storage/disks/locate", func(r *http.Request) (any, error) {
		var req struct {
			Device string `json:"device"`
			On     bool   `json:"on"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		disks, _ := storage.ListDisks()
		var size int64 = -1
		for _, d := range disks {
			if d.Path == req.Device {
				size = d.Size
			}
		}
		if size < 0 {
			return nil, notFound("disk not found")
		}
		if req.On {
			s.audit(r, "storage", "Locate disk "+req.Device)
		}
		if err := storage.Locate(req.Device, req.On); err == nil {
			if !req.On {
				stopLocate(req.Device)
			}
			return map[string]any{"method": "led"}, nil
		}
		if !req.On {
			stopLocate(req.Device)
			return map[string]any{"method": "activity"}, nil
		}
		if size < 64<<20 {
			return nil, badRequest("this drive cannot be located")
		}
		blinkActivity(req.Device, size)
		return map[string]any{"method": "activity", "seconds": locateSeconds}, nil
	})
}
