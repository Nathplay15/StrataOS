package api

// Cloud tiering (0.21): files of chosen folders that nobody used for a
// while move to an S3-compatible bucket, encrypted on the NAS, and leave a
// placeholder that brings them back when opened. The work is done by its
// own service (strata tierd, internal/tiering); this side keeps the
// settings in the state, writes the service's configuration (credentials
// resolved, root-only) and relays the actions and the report.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"strataos/internal/cloudmount"
	"strataos/internal/storage"
	"strataos/internal/store"
	"strataos/internal/sys"
	"strataos/internal/tiering"
)

// tieringClient is the client of the service (a variable for tests).
var tieringClient = func() *tiering.Client { return tiering.NewClient(tiering.Socket) }

// tieringRoot is where rule folders live (a variable for tests).
var tieringRoot = storage.MountRoot

// tieringService starts (and enables) the service.
var tieringService = func() error {
	_, err := sys.Run("systemctl", "enable", "--now", tiering.Unit)
	return err
}

// tieringRevive starts the service when it is not running (not while it
// starts or reloads); it answers whether it had to.
var tieringRevive = func() bool {
	out, _ := sys.RunOpts(context.Background(), sys.Opts{AllowCodes: []int{-2}}, "systemctl", "is-active", tiering.Unit)
	switch strings.TrimSpace(out) {
	case "active", "activating", "reloading", "deactivating":
		return false
	}
	_, _ = sys.Run("systemctl", "reset-failed", tiering.Unit)
	_, _ = sys.Run("systemctl", "start", tiering.Unit)
	return true
}

// tieringProbe checks that a folder can hold placeholders (extended
// attributes of the system class, not a FUSE mount) and answers whether
// the volume records when files are opened.
var tieringProbe = func(dir string) (atime bool, err error) {
	var sfs unix.Statfs_t
	if err := unix.Statfs(dir, &sfs); err != nil {
		return false, err
	}
	if sfs.Type == 0x65735546 { // FUSE: cloud folders, encrypted folders
		return false, errors.New("this folder cannot use cloud tiering: it is not on a disk of the NAS")
	}
	f, err := os.CreateTemp(dir, ".strata-tier-probe-*")
	if err != nil {
		return false, err
	}
	name := f.Name()
	f.Close()
	defer os.Remove(name)
	if err := unix.Setxattr(name, tiering.XattrName, []byte("{}"), 0); err != nil {
		return false, errors.New("this folder cannot use cloud tiering: its volume does not keep extended attributes")
	}
	return sfs.Flags&unix.ST_NOATIME == 0, nil
}

// tieringEnableAtime turns on access times (relatime) on the ZFS dataset
// of a folder; it answers false when the folder is not on ZFS.
var tieringEnableAtime = func(dir string) bool {
	out, err := sys.Run("zfs", "list", "-H", "-o", "name", dir)
	if err != nil {
		return false
	}
	ds := strings.TrimSpace(out)
	if ds == "" || strings.Contains(ds, "\n") {
		return false
	}
	_, err = sys.Run("zfs", "set", "atime=on", "relatime=on", ds)
	return err == nil
}

var (
	bucketRe       = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	tierPrefixRe   = regexp.MustCompile(`^[A-Za-z0-9._/-]{0,100}$`)
	tierRegionRe   = regexp.MustCompile(`^[a-z0-9-]{0,40}$`)
	tieringRuleIDs = regexp.MustCompile(`^[a-z0-9]{8,32}$`)
)

// tieringTarget resolves the bucket: credentials from the cloud sync task
// or cloud folder named by Source, or given here.
func tieringTarget(st *store.State, t store.TieringTarget) (tiering.Target, error) {
	out := tiering.Target{Endpoint: t.Endpoint, Region: t.Region, Bucket: t.Bucket, Prefix: strings.Trim(t.Prefix, "/"), AccessKey: t.AccessKey, SecretKey: t.SecretKey}
	kind, id, _ := strings.Cut(t.Source, ":")
	switch kind {
	case "":
	case "cloudsync":
		c := st.Cloud(id)
		if c == nil {
			return out, errors.New("the cloud sync task of these credentials no longer exists")
		}
		switch c.Provider {
		case "s3":
			out.AccessKey, out.SecretKey = c.Params["access_key_id"], c.Secrets["secret_access_key"]
			if out.Endpoint == "" {
				out.Endpoint = c.Params["endpoint"]
			}
			if out.Region == "" {
				out.Region = c.Params["region"]
			}
		case "b2":
			out.AccessKey, out.SecretKey = c.Params["account"], c.Secrets["key"]
			if out.Endpoint == "" {
				return out, errors.New("Backblaze B2: give the S3 address of the bucket (e.g. https://s3.eu-central-003.backblazeb2.com)")
			}
		default:
			return out, errors.New("these credentials are not for an S3-compatible storage")
		}
	case "cloudmount":
		i := slices.IndexFunc(st.CloudMounts, func(m store.CloudMount) bool { return m.Name == id })
		if i < 0 || st.CloudMounts[i].Type != "s3" {
			return out, errors.New("the cloud folder of these credentials no longer exists")
		}
		m := st.CloudMounts[i]
		out.AccessKey, out.SecretKey = m.AccessKey, m.SecretKey
		if out.Endpoint == "" {
			out.Endpoint = m.Endpoint
		}
		if out.Region == "" {
			out.Region = m.Region
		}
	default:
		return out, errors.New("unknown credentials")
	}
	if out.Endpoint == "" {
		// Amazon S3 itself.
		r := out.Region
		if r == "" {
			r = "us-east-1"
		}
		out.Endpoint = "https://s3." + r + ".amazonaws.com"
	}
	if !strings.HasPrefix(out.Endpoint, "http") {
		out.Endpoint = "https://" + out.Endpoint
	}
	if err := cloudmount.EndpointOK(out.Endpoint); err != nil {
		return out, fmt.Errorf("invalid cloud storage address: %v", err)
	}
	u, _ := url.Parse(out.Endpoint)
	out.PathStyle = !strings.HasSuffix(u.Hostname(), ".amazonaws.com")
	if !bucketRe.MatchString(out.Bucket) {
		return out, errors.New("invalid bucket name")
	}
	if !tierPrefixRe.MatchString(out.Prefix) || strings.Contains("/"+out.Prefix+"/", "/../") {
		return out, errors.New("invalid folder in the bucket")
	}
	if !tierRegionRe.MatchString(out.Region) {
		return out, errors.New("invalid region")
	}
	if out.AccessKey == "" || out.SecretKey == "" {
		return out, errors.New("the access key and the secret key are required")
	}
	return out, nil
}

// tieringConfig is the service's configuration made from the state.
func tieringConfig(st *store.State) (tiering.Config, error) {
	t := st.Tiering
	tgt, err := tieringTarget(st, t.Target)
	if err != nil {
		return tiering.Config{}, err
	}
	cfg := tiering.Config{Target: tgt, Key: t.Key, RunHour: t.RunHour, GraceDays: 30, Paused: t.Paused, Rules: []tiering.Rule{}}
	for _, r := range t.Rules {
		cfg.Rules = append(cfg.Rules, tiering.Rule{ID: r.ID, Folder: r.Folder, Days: r.Days, MinSize: r.MinSize, Basis: r.Basis, Since: r.Since, Enabled: r.Enabled})
	}
	return cfg, nil
}

// tieringApply writes the service's configuration, starts the service and
// makes it read the configuration again.
func (s *Server) tieringApply(ctx context.Context) error {
	var cfg tiering.Config
	var err error
	s.store.Read(func(st *store.State) { cfg, err = tieringConfig(st) })
	if err != nil {
		return err
	}
	data, _ := json.MarshalIndent(cfg, "", "  ")
	if err := os.MkdirAll(tiering.Dir, 0o700); err != nil {
		return err
	}
	if err := sys.WriteFileAtomic(tiering.ConfigFile, data, 0o600); err != nil {
		return err
	}
	c := tieringClient()
	if err := c.Reload(ctx); err != nil {
		if err := tieringService(); err != nil {
			return fmt.Errorf("the cloud tiering service does not start: %v", err)
		}
		for i := 0; i < 20; i++ {
			time.Sleep(250 * time.Millisecond)
			if err = c.Reload(ctx); err == nil {
				break
			}
		}
		return err
	}
	return nil
}

func maskTiering(t store.Tiering) store.Tiering {
	t.Key = ""
	if t.Target.SecretKey != "" {
		t.Target.SecretKey = masked
	}
	if t.Rules == nil {
		t.Rules = []store.TieringRule{}
	}
	return t
}

// tieringSources are the credentials the NAS already has.
func tieringSources(st *store.State) []map[string]string {
	out := []map[string]string{}
	for _, c := range st.Clouds {
		if c.Provider == "s3" || c.Provider == "b2" {
			bucket, _, _ := strings.Cut(c.RemotePath, "/")
			out = append(out, map[string]string{"id": "cloudsync:" + c.ID, "label": c.Name, "kind": c.Provider, "bucket": bucket, "endpoint": c.Params["endpoint"]})
		}
	}
	for _, m := range st.CloudMounts {
		if m.Type == "s3" {
			bucket, _, _ := strings.Cut(m.Path, "/")
			out = append(out, map[string]string{"id": "cloudmount:" + m.Name, "label": m.Name, "kind": "cloudmount", "bucket": bucket, "endpoint": m.Endpoint})
		}
	}
	return out
}

func (s *Server) tieringView(ctx context.Context) map[string]any {
	var t store.Tiering
	var sources []map[string]string
	s.store.Read(func(st *store.State) {
		t = st.Tiering
		t.Rules = slices.Clone(t.Rules)
		sources = tieringSources(st)
	})
	out := map[string]any{"config": maskTiering(t), "sources": sources, "configured": t.Key != ""}
	if t.Key == "" {
		return out
	}
	sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	st, err := tieringClient().Status(sctx)
	if err != nil {
		out["status"] = tiering.Status{Running: false}
		out["serviceError"] = err.Error()
	} else {
		out["status"] = st
	}
	return out
}

// tieringFiles answers the number of files in the cloud (of a rule, or all
// when rule is ""); -1 when the service does not answer.
func (s *Server) tieringFiles(ctx context.Context, rule string) int64 {
	st, err := tieringClient().Status(ctx)
	if err != nil {
		return -1
	}
	var n int64
	for id, t := range st.Totals {
		if rule == "" || id == rule {
			n += t.Files
		}
	}
	return n
}

func newTieringID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

type tieringRuleReq struct {
	Folder  string `json:"folder"`
	Days    int    `json:"days"`
	MinSize int64  `json:"minSize"`
	Enabled *bool  `json:"enabled"`
}

func validTieringRule(r *tieringRuleReq) error {
	if r.Days < 1 || r.Days > 3650 {
		return errors.New("the number of days must be between 1 and 3650")
	}
	if r.MinSize < 0 {
		return errors.New("invalid minimum size")
	}
	return nil
}

func (s *Server) tieringRoutes() {
	s.admin("GET /api/tiering", func(r *http.Request) (any, error) {
		return s.tieringView(r.Context()), nil
	})
	// The bucket: tested before it is saved. The bucket and its folder
	// cannot change while files are in it.
	s.admin("PUT /api/tiering/target", func(r *http.Request) (any, error) {
		var req store.TieringTarget
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		var prev store.Tiering
		var tgt tiering.Target
		var err error
		s.store.Read(func(st *store.State) {
			prev = st.Tiering
			if req.SecretKey == masked {
				req.SecretKey = prev.Target.SecretKey
			}
			tgt, err = tieringTarget(st, req)
		})
		if err != nil {
			return nil, badRequest(err.Error())
		}
		if prev.Key != "" && (prev.Target.Bucket != req.Bucket || strings.Trim(prev.Target.Prefix, "/") != strings.Trim(req.Prefix, "/")) {
			if n := s.tieringFiles(r.Context(), ""); n != 0 {
				return nil, &Error{Status: http.StatusConflict, Msg: "files are kept in the current bucket: bring them back before changing the bucket"}
			}
		}
		if err := tieringTest(r.Context(), tgt); err != nil {
			return nil, badRequest(err.Error())
		}
		if err := s.store.Update(func(st *store.State) error {
			st.Tiering.Target = req
			st.Tiering.Target.Prefix = strings.Trim(req.Prefix, "/")
			if st.Tiering.Key == "" {
				k := make([]byte, 32)
				if _, err := rand.Read(k); err != nil {
					return err
				}
				st.Tiering.Key = hex.EncodeToString(k)
				st.Tiering.RunHour = 2
			}
			return nil
		}); err != nil {
			return nil, err
		}
		if err := s.tieringApply(r.Context()); err != nil {
			return nil, err
		}
		s.audit(r, "system", "Cloud tiering: storage set to "+req.Bucket)
		return s.tieringView(r.Context()), nil
	})
	s.admin("POST /api/tiering/test", func(r *http.Request) (any, error) {
		var req store.TieringTarget
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		var tgt tiering.Target
		var err error
		s.store.Read(func(st *store.State) {
			if req.SecretKey == masked {
				req.SecretKey = st.Tiering.Target.SecretKey
			}
			tgt, err = tieringTarget(st, req)
		})
		if err != nil {
			return nil, badRequest(err.Error())
		}
		if err := tieringTest(r.Context(), tgt); err != nil {
			return nil, badRequest(err.Error())
		}
		return map[string]bool{"ok": true}, nil
	})
	s.admin("PUT /api/tiering/settings", func(r *http.Request) (any, error) {
		var req struct {
			RunHour int  `json:"runHour"`
			Paused  bool `json:"paused"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.RunHour < 0 || req.RunHour > 23 {
			return nil, badRequest("invalid hour")
		}
		if err := s.tieringUpdate(func(t *store.Tiering) error {
			t.RunHour, t.Paused = req.RunHour, req.Paused
			return nil
		}); err != nil {
			return nil, err
		}
		if err := s.tieringApply(r.Context()); err != nil {
			return nil, err
		}
		return s.tieringView(r.Context()), nil
	})
	s.admin("POST /api/tiering/rules", func(r *http.Request) (any, error) {
		var req tieringRuleReq
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := validTieringRule(&req); err != nil {
			return nil, badRequest(err.Error())
		}
		folder := filepath.Clean(req.Folder)
		if !strings.HasPrefix(folder, tieringRoot+"/") || strings.ContainsAny(folder, "\n\r") {
			return nil, badRequest("the folder must be inside a volume (/srv/strata/...)")
		}
		real, err := filepath.EvalSymlinks(folder)
		if err != nil || real != folder {
			return nil, badRequest("folder not found")
		}
		if fi, err := os.Stat(folder); err != nil || !fi.IsDir() {
			return nil, badRequest("folder not found")
		}
		atime, err := tieringProbe(folder)
		if err != nil {
			return nil, badRequest(err.Error())
		}
		// Access times: recorded already (relatime), switched on now (ZFS:
		// files count as unused only from now on), or not recorded (the
		// last change counts).
		basis, since := "changed", time.Time{}
		switch {
		case atime:
			basis = "opened"
		case tieringEnableAtime(folder):
			basis, since = "opened", time.Now()
		}
		rule := store.TieringRule{ID: newTieringID(), Folder: folder, Days: req.Days, MinSize: req.MinSize, Basis: basis, Since: since, Enabled: req.Enabled == nil || *req.Enabled}
		if err := s.tieringUpdate(func(t *store.Tiering) error {
			if t.Key == "" {
				return &Error{Status: http.StatusConflict, Msg: "choose the cloud storage first"}
			}
			for _, x := range t.Rules {
				if x.Folder == folder || strings.HasPrefix(folder+"/", x.Folder+"/") || strings.HasPrefix(x.Folder+"/", folder+"/") {
					return badRequest("this folder is already in a cloud tiering rule (or contains one)")
				}
			}
			t.Rules = append(t.Rules, rule)
			return nil
		}); err != nil {
			return nil, err
		}
		if err := s.tieringApply(r.Context()); err != nil {
			return nil, err
		}
		s.audit(r, "system", "Cloud tiering: rule added for "+folder)
		return s.tieringView(r.Context()), nil
	})
	s.admin("PUT /api/tiering/rules/{id}", func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		var req tieringRuleReq
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := validTieringRule(&req); err != nil {
			return nil, badRequest(err.Error())
		}
		if err := s.tieringUpdate(func(t *store.Tiering) error {
			i := slices.IndexFunc(t.Rules, func(x store.TieringRule) bool { return x.ID == id })
			if i < 0 {
				return notFound("no such cloud tiering rule")
			}
			t.Rules[i].Days, t.Rules[i].MinSize = req.Days, req.MinSize
			if req.Enabled != nil {
				t.Rules[i].Enabled = *req.Enabled
			}
			return nil
		}); err != nil {
			return nil, err
		}
		if err := s.tieringApply(r.Context()); err != nil {
			return nil, err
		}
		return s.tieringView(r.Context()), nil
	})
	s.admin("DELETE /api/tiering/rules/{id}", func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		if !tieringRuleIDs.MatchString(id) {
			return nil, notFound("no such cloud tiering rule")
		}
		if n := s.tieringFiles(r.Context(), id); n != 0 {
			if n < 0 {
				return nil, &Error{Status: http.StatusConflict, Msg: "the cloud tiering service is not running"}
			}
			return nil, &Error{Status: http.StatusConflict, Msg: "files of this folder are still in the cloud: bring them back first"}
		}
		var folder string
		if err := s.tieringUpdate(func(t *store.Tiering) error {
			i := slices.IndexFunc(t.Rules, func(x store.TieringRule) bool { return x.ID == id })
			if i < 0 {
				return notFound("no such cloud tiering rule")
			}
			folder = t.Rules[i].Folder
			t.Rules = slices.Delete(t.Rules, i, i+1)
			return nil
		}); err != nil {
			return nil, err
		}
		if err := s.tieringApply(r.Context()); err != nil {
			return nil, err
		}
		s.audit(r, "system", "Cloud tiering: rule removed for "+folder)
		return s.tieringView(r.Context()), nil
	})
	action := func(pattern string, do func(ctx context.Context, c *tiering.Client, id string) error, what string) {
		s.admin(pattern, func(r *http.Request) (any, error) {
			id := r.PathValue("id")
			if id != "" {
				var ok bool
				s.store.Read(func(st *store.State) {
					ok = slices.ContainsFunc(st.Tiering.Rules, func(x store.TieringRule) bool { return x.ID == id })
				})
				if !ok {
					return nil, notFound("no such cloud tiering rule")
				}
			}
			if err := do(r.Context(), tieringClient(), id); err != nil {
				var busy *tiering.BusyError
				if errors.As(err, &busy) {
					return nil, &Error{Status: http.StatusConflict, Msg: "an operation is already running"}
				}
				if errors.Is(err, tiering.ErrNotRunning) {
					return nil, &Error{Status: http.StatusServiceUnavailable, Msg: "the cloud tiering service is not running"}
				}
				return nil, err
			}
			if what != "" {
				s.audit(r, "system", what)
			}
			return s.tieringView(r.Context()), nil
		})
	}
	action("POST /api/tiering/rules/{id}/run", func(ctx context.Context, c *tiering.Client, id string) error { return c.Pass(ctx, id) }, "")
	action("POST /api/tiering/rules/{id}/recall", func(ctx context.Context, c *tiering.Client, id string) error { return c.RecallAll(ctx, id) }, "Cloud tiering: bring the files back")
	action("POST /api/tiering/recall", func(ctx context.Context, c *tiering.Client, id string) error { return c.RecallAll(ctx, "") }, "Cloud tiering: bring the files back")
	action("POST /api/tiering/stop", func(ctx context.Context, c *tiering.Client, id string) error { return c.Stop(ctx) }, "")
	action("POST /api/tiering/check", func(ctx context.Context, c *tiering.Client, id string) error {
		if err := c.Check(ctx); err != nil && errors.Is(err, tiering.ErrNotRunning) {
			return err
		}
		return nil
	}, "")
}

// tieringUpdate changes the settings in the state.
func (s *Server) tieringUpdate(fn func(t *store.Tiering) error) error {
	return s.store.Update(func(st *store.State) error { return fn(&st.Tiering) })
}

// tieringTest checks the bucket: a listing, then a small object written,
// read back and deleted.
var tieringTest = func(ctx context.Context, t tiering.Target) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	b := tiering.NewBucket(t)
	if _, err := b.List(ctx, t.Prefix, 1); err != nil {
		return tieringPlainError(err)
	}
	key := strings.Trim(t.Prefix+"/.strata-test-"+newTieringID(), "/")
	if err := b.Put(ctx, key, []byte("StrataOS cloud tiering test")); err != nil {
		return tieringPlainError(err)
	}
	if _, err := b.Head(ctx, key); err != nil {
		return tieringPlainError(err)
	}
	if err := b.Delete(ctx, key); err != nil {
		return tieringPlainError(err)
	}
	return nil
}

// tieringPlainError turns a storage error into a sentence.
func tieringPlainError(err error) error {
	var u *tiering.UnreachableError
	var se *tiering.S3Error
	switch {
	case errors.As(err, &u):
		return errors.New("the cloud storage cannot be reached: check the address and the network")
	case errors.As(err, &se) && (se.Status == 401 || se.Status == 403):
		return errors.New("the cloud storage refused the keys: check the access key, the secret key and their rights on the bucket")
	case errors.As(err, &se) && se.Code == "NoSuchBucket":
		return errors.New("this bucket does not exist: create it in the cloud storage first")
	}
	return err
}

// tieringLoop tells the administrators about files that could not come
// back, programs refused and conflicts.
func (s *Server) tieringLoop() {
	var last int64 = -1
	told := false
	for {
		time.Sleep(2 * time.Minute)
		var configured, rules bool
		s.store.Read(func(st *store.State) { configured, rules = st.Tiering.Key != "", len(st.Tiering.Rules) > 0 })
		if !configured {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		ev, err := tieringClient().Events(ctx, max(last, 0))
		cancel()
		if err != nil {
			// While the service is stopped the placeholders read as zeros:
			// it is started again (systemd gave up, or someone stopped it)
			// and the administrators are told once.
			if rules && tieringRevive() && !told {
				told = true
				slog.Warn("tiering: the service was stopped, started again")
				s.notifyKey("warning", "Cloud tiering", "The cloud tiering service had stopped: it was started again. While it is stopped, the files kept in the cloud do not open correctly (they read as empty).")
			}
			continue
		}
		told = false
		if last < 0 {
			// Start: only what happens from now on.
			last = 0
			for _, e := range ev {
				last = max(last, e.Seq)
			}
			continue
		}
		var failed, conflicts []string
		for _, e := range ev {
			last = max(last, e.Seq)
			switch e.Kind {
			case "recall-failed":
				failed = append(failed, e.Path)
			case "conflict":
				conflicts = append(conflicts, e.Path)
			}
		}
		if len(failed) > 0 {
			s.notifyKey("warning", "Cloud tiering", "{0} file(s) could not come back from the cloud (first: {1}). Check the cloud storage in Cloud tiering.", fmt.Sprint(len(failed)), failed[0])
		}
		if len(conflicts) > 0 {
			s.notifyKey("warning", "Cloud tiering", "{0} file(s) were changed while the cloud tiering service was stopped: both versions were kept (first: {1}).", fmt.Sprint(len(conflicts)), conflicts[0])
		}
		if len(failed)+len(conflicts) > 0 {
			slog.Info("tiering events", "failed", len(failed), "conflicts", len(conflicts))
		}
	}
}

// tieringCovers tells whether a folder is inside (or holds) a cloud
// tiering rule: its files may be placeholders.
func (s *Server) tieringCovers(dir string) bool {
	covered := false
	s.store.Read(func(st *store.State) {
		for _, r := range st.Tiering.Rules {
			if dir == r.Folder || strings.HasPrefix(dir, r.Folder+"/") {
				covered = true
			}
		}
	})
	return covered
}
