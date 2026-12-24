package tiering

// strata tierd: the daemon that holds the placeholders' protection, moves
// cold files to the cloud at night and brings files back. It is a service
// of its own (strata-tierd.service, started before Samba and NFS), so a
// restart or an update of the main daemon never leaves a placeholder
// unprotected; its own update re-executes the new binary while keeping the
// fanotify group (systemctl reload), so the protection never stops either.
// The main daemon writes its configuration (tierd.json, root-only) and
// talks to it over a root-only socket.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Paths of the daemon.
var (
	Dir        = "/var/lib/strata/tiering"
	ConfigFile = Dir + "/tierd.json"
	IndexFile  = Dir + "/index.db"
	Socket     = "/run/strata/tierd.sock"
	Unit       = "strata-tierd.service"
)

const fdEnv = "STRATA_TIERD_FD"

// NewBucket is the bucket of a target.
func NewBucket(t Target) *S3 {
	return &S3{Endpoint: t.Endpoint, Region: t.Region, Bucket: t.Bucket, AccessKey: t.AccessKey, SecretKey: t.SecretKey, PathStyle: t.PathStyle}
}

// LoadConfig reads the daemon's configuration (an empty one when there is
// none yet).
func LoadConfig(file string) (Config, error) {
	var c Config
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(data, &c)
}

// Job is the operation in progress.
type Job struct {
	Kind    string    `json:"kind"` // pass | recall
	Rule    string    `json:"rule,omitempty"`
	Started time.Time `json:"started"`
}

// Status is the daemon's report.
type Status struct {
	Running     bool              `json:"running"`
	Protected   int               `json:"protected"` // placeholders marked at start
	Totals      map[string]Totals `json:"totals"`
	Runs        map[string]Run    `json:"runs"`
	Job         *Job              `json:"job,omitempty"`
	LastJob     *JobResult        `json:"lastJob,omitempty"`
	Reachable   *bool             `json:"reachable,omitempty"`
	CheckedAt   time.Time         `json:"checkedAt"`
	CheckError  string            `json:"checkError,omitempty"`
	PendingDel  int64             `json:"pendingDeletes"`
	Events      []Event           `json:"events"`
	Configured  bool              `json:"configured"`
	ProtectFail string            `json:"protectError,omitempty"`
}

// JobResult is how the last operation ended.
type JobResult struct {
	Job
	Ended time.Time `json:"ended"`
	Count int64     `json:"count"`
	Bytes int64     `json:"bytes"`
	Err   string    `json:"error,omitempty"`
}

// Daemon is tierd.
type Daemon struct {
	eng    *Engine
	fan    *Fanotify
	mu     sync.Mutex
	job    *Job
	last   *JobResult
	cancel context.CancelFunc
	reach  *bool
	reachE string
	reachT time.Time
	nights map[string]string // rule → day of its last nightly pass
	prot   int
	// recalls is the context of the recalls: cancelled by a stop (their
	// opens are refused), not by a reload (they finish first).
	recalls context.Context
}

// Main runs the daemon until SIGTERM (SIGHUP re-executes it).
func Main() error {
	if os.Geteuid() != 0 {
		return errNotRoot
	}
	if err := os.MkdirAll(Dir, 0o700); err != nil {
		return err
	}
	cfg, err := LoadConfig(ConfigFile)
	if err != nil {
		return fmt.Errorf("configuration: %w", err)
	}
	idx, err := OpenIndex(IndexFile)
	if err != nil {
		return fmt.Errorf("index: %w", err)
	}
	inherited, fromStore := -1, false
	if v := os.Getenv(fdEnv); v != "" {
		inherited, _ = strconv.Atoi(v)
		os.Unsetenv(fdEnv)
	} else if fd := storedFD(); fd >= 0 {
		// Restarted by systemd (a crash, systemctl restart): the group was
		// kept in its file descriptor store with its marks, and the opens
		// made meanwhile waited in its queue instead of reading zeros.
		inherited, fromStore = fd, true
		slog.Info("tiering: protection taken back from systemd")
	}
	fan, err := OpenFanotify(inherited)
	if err != nil {
		return fmt.Errorf("fanotify: %w", err)
	}
	if !fromStore {
		// A new group, or one kept across a reload (an update from a
		// version that did not store it): systemd keeps this one.
		sdStoreFD(fan.FD())
	}
	if cfg.Key == "" {
		cfg.Key = strings.Repeat("00", 32) // not configured: nothing to move
	}
	eng, err := NewEngine(cfg, NewBucket(cfg.Target), idx, fan)
	if err != nil {
		return err
	}
	recalls, cancelRecalls := context.WithCancel(context.Background())
	defer cancelRecalls()
	d := &Daemon{eng: eng, fan: fan, nights: map[string]string{}, recalls: recalls}
	// Every placeholder is protected before Samba and NFS start.
	d.prot = eng.Protect()
	slog.Info("tiering: placeholders protected", "count", d.prot)

	ctx, stop := context.WithCancel(context.Background())
	go fan.Run(ctx, d.onOpen)
	go d.watchMounts(ctx)
	ln, err := listen()
	if err != nil {
		stop()
		return err
	}
	srv := &http.Server{Handler: d.routes(), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	sdNotify("READY=1")
	go d.loop(ctx)

	sig := make(chan os.Signal, 2)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	s := <-sig
	if s != syscall.SIGHUP {
		// Not on a reload: systemd would take the service for stopping
		// and stop it for good after the re-execution (the placeholders
		// then lose their protection until it starts again).
		sdNotify("STOPPING=1")
		cancelRecalls()
	}
	d.mu.Lock()
	if d.cancel != nil {
		d.cancel()
	}
	d.mu.Unlock()
	_ = srv.Close()
	stop()
	fan.Wait()
	if s == syscall.SIGHUP {
		// Reload: the new binary takes the group over; queued opens wait
		// for it.
		_ = idx.Close()
		if _, err := unix.FcntlInt(uintptr(fan.FD()), unix.F_SETFD, 0); err != nil {
			return err
		}
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		exe = strings.TrimSuffix(exe, " (deleted)")
		env := append(os.Environ(), fdEnv+"="+strconv.Itoa(fan.FD()))
		return syscall.Exec(exe, os.Args, env)
	}
	fan.Drain()
	_ = fan.Close()
	return idx.Close()
}

func listen() (net.Listener, error) {
	if err := os.MkdirAll("/run/strata", 0o755); err != nil {
		return nil, err
	}
	_ = os.Remove(Socket)
	old := unix.Umask(0o077)
	ln, err := net.Listen("unix", Socket)
	unix.Umask(old)
	if err != nil {
		return nil, err
	}
	_ = os.Chmod(Socket, 0o600)
	return ln, nil
}

func sdNotify(state string) {
	addr := os.Getenv("NOTIFY_SOCKET")
	if addr == "" {
		return
	}
	if strings.HasPrefix(addr, "@") {
		addr = "\x00" + addr[1:]
	}
	c, err := net.Dial("unixgram", addr)
	if err != nil {
		return
	}
	defer c.Close()
	_, _ = c.Write([]byte(state))
}

// storedFD is the fanotify group systemd kept for the service (its file
// descriptor store, FileDescriptorStoreMax= in the unit), -1 when none.
func storedFD() int {
	defer func() {
		os.Unsetenv("LISTEN_PID")
		os.Unsetenv("LISTEN_FDS")
		os.Unsetenv("LISTEN_FDNAMES")
	}()
	if os.Getenv("LISTEN_PID") != strconv.Itoa(os.Getpid()) {
		return -1
	}
	n, _ := strconv.Atoi(os.Getenv("LISTEN_FDS"))
	names := strings.Split(os.Getenv("LISTEN_FDNAMES"), ":")
	for i := 0; i < n; i++ {
		if i < len(names) && names[i] == "fanotify" {
			return 3 + i
		}
	}
	return -1
}

// sdStoreFD gives systemd a copy of the fanotify group: when the daemon
// dies or is restarted, the group and its marks stay, so an open of a
// placeholder waits for the next daemon instead of reading zeros.
func sdStoreFD(fd int) {
	addr := os.Getenv("NOTIFY_SOCKET")
	if addr == "" {
		return
	}
	if strings.HasPrefix(addr, "@") {
		addr = "\x00" + addr[1:]
	}
	s, err := unix.Socket(unix.AF_UNIX, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return
	}
	defer unix.Close(s)
	to := &unix.SockaddrUnix{Name: addr}
	_ = unix.Sendmsg(s, []byte("FDSTOREREMOVE=1\nFDNAME=fanotify"), nil, to, 0)
	if err := unix.Sendmsg(s, []byte("FDSTORE=1\nFDNAME=fanotify\nFDPOLL=0"), unix.UnixRights(fd), to, 0); err != nil {
		slog.Warn("tiering: protection not kept by systemd", "err", err)
	}
}

// onOpen answers an open of a marked file.
func (d *Daemon) onOpen(f *os.File, pid int) bool {
	ctx, cancel := context.WithTimeout(d.recalls, 12*time.Hour)
	defer cancel()
	var comm string
	err := d.eng.HandleOpen(ctx, f, func() bool {
		comm = commOf(pid)
		return BulkReaders[comm]
	})
	if err == nil {
		return true
	}
	path := fdTarget(f)
	if errors.Is(err, ErrRefused) {
		d.eng.Idx.AddEvent("refused", path, comm)
		return false
	}
	slog.Warn("tiering: a file could not come back from the cloud", "file", path, "err", err)
	var u *UnreachableError
	if errors.As(err, &u) {
		d.setReach(false, err.Error())
	}
	return false
}

// watchMounts protects the placeholders of the filesystems mounted after
// the start (volumes are mounted "nofail", without the boot waiting for
// them; an encrypted folder is unlocked later; a dataset is mounted again):
// a fanotify mark belongs to a mounted inode, so every change of the
// mounts marks the placeholders again, and so does a check every 15
// minutes.
func (d *Daemon) watchMounts(ctx context.Context) {
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		slog.Warn("tiering: mounts not watched", "err", err)
		return
	}
	defer f.Close()
	buf := make([]byte, 64<<10)
	drain := func() {
		_, _ = f.Seek(0, 0)
		for {
			if n, err := f.Read(buf); n == 0 || err != nil {
				return
			}
		}
	}
	drain()
	last := time.Now()
	for ctx.Err() == nil {
		fds := []unix.PollFd{{Fd: int32(f.Fd()), Events: unix.POLLPRI}}
		n, err := unix.Poll(fds, 5000)
		changed := err == nil && n > 0 && fds[0].Revents&(unix.POLLPRI|unix.POLLERR) != 0
		if changed {
			drain()
			// Mounts often come in groups (a pool and its datasets).
			time.Sleep(500 * time.Millisecond)
			drain()
		}
		if !changed && time.Since(last) < 15*time.Minute {
			continue
		}
		last = time.Now()
		p := d.eng.Protect()
		d.mu.Lock()
		before := d.prot
		d.prot = p
		d.mu.Unlock()
		if p != before {
			slog.Info("tiering: placeholders protected", "count", p)
		}
	}
}

func (d *Daemon) setReach(ok bool, msg string) {
	d.mu.Lock()
	d.reach, d.reachE, d.reachT = &ok, msg, time.Now()
	d.mu.Unlock()
}

// check tries the bucket (a listing).
func (d *Daemon) check(ctx context.Context) error {
	cfg, _, b := d.eng.state()
	if cfg.Target.Bucket == "" {
		return errors.New("no cloud storage set")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	_, err := b.List(ctx, strings.Trim(cfg.Target.Prefix, "/"), 1)
	if err != nil {
		d.setReach(false, err.Error())
	} else {
		d.setReach(true, "")
	}
	return err
}

// loop runs the nightly passes, the clean-up of the bucket and a check of
// the bucket every 30 minutes.
func (d *Daemon) loop(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	lastCheck := time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		cfg := d.eng.Config()
		if cfg.Target.Bucket == "" || len(cfg.Rules) == 0 {
			continue
		}
		if time.Since(lastCheck) > 30*time.Minute {
			lastCheck = time.Now()
			_ = d.check(ctx)
		}
		now := time.Now()
		if now.Hour() != cfg.RunHour {
			continue
		}
		day := now.Format("2006-01-02")
		var due []string
		d.mu.Lock()
		for _, r := range cfg.Rules {
			if r.Enabled && d.nights[r.ID] != day {
				due = append(due, r.ID)
			}
		}
		d.mu.Unlock()
		if len(due) == 0 {
			continue
		}
		if err := d.start("pass", "", func(jctx context.Context) (int64, int64, error) {
			d.mu.Lock()
			for _, id := range due {
				d.nights[id] = day
			}
			d.mu.Unlock()
			return d.passAll(jctx, !cfg.Paused)
		}); err != nil {
			continue // something else runs: next minute
		}
	}
}

func (d *Daemon) passAll(ctx context.Context, offload bool) (int64, int64, error) {
	var moved, bytes int64
	var firstErr error
	for _, r := range d.eng.Config().Rules {
		if !r.Enabled {
			continue
		}
		run := d.eng.Scan(ctx, r, offload)
		_ = d.eng.Idx.SetRun(r.ID, run)
		moved += run.Moved
		bytes += run.Bytes
		if run.Err != "" && firstErr == nil {
			firstErr = errors.New(run.Err)
		}
		if ctx.Err() != nil {
			break
		}
	}
	if err := d.eng.Purge(ctx); err != nil && firstErr == nil {
		firstErr = err
	}
	return moved, bytes, firstErr
}

// start runs an operation in the background (one at a time).
func (d *Daemon) start(kind, rule string, fn func(ctx context.Context) (int64, int64, error)) error {
	d.mu.Lock()
	if d.job != nil {
		d.mu.Unlock()
		return errBusy
	}
	ctx, cancel := context.WithCancel(context.Background())
	j := &Job{Kind: kind, Rule: rule, Started: time.Now()}
	d.job, d.cancel = j, cancel
	d.mu.Unlock()
	go func() {
		n, b, err := fn(ctx)
		res := &JobResult{Job: *j, Ended: time.Now(), Count: n, Bytes: b}
		if err != nil {
			res.Err = err.Error()
			var u *UnreachableError
			if errors.As(err, &u) {
				d.setReach(false, err.Error())
			}
		}
		d.mu.Lock()
		d.job, d.cancel, d.last = nil, nil, res
		d.mu.Unlock()
		cancel()
	}()
	return nil
}

var errBusy = errors.New("an operation is already running")

func (d *Daemon) status() Status {
	cfg := d.eng.Config()
	st := Status{Running: true, Configured: cfg.Target.Bucket != ""}
	st.Totals, _ = d.eng.Idx.Totals()
	st.Runs = d.eng.Idx.Runs()
	st.PendingDel = d.eng.Idx.PendingPurges()
	st.Events, _ = d.eng.Idx.Events(0, 50)
	if st.Events == nil {
		st.Events = []Event{}
	}
	d.mu.Lock()
	st.Protected = d.prot
	if d.job != nil {
		j := *d.job
		st.Job = &j
	}
	st.LastJob = d.last
	st.Reachable, st.CheckError, st.CheckedAt = d.reach, d.reachE, d.reachT
	d.mu.Unlock()
	return st
}

func (d *Daemon) routes() http.Handler {
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, v any, err error) {
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			code := http.StatusInternalServerError
			if errors.Is(err, errBusy) {
				code = http.StatusConflict
			}
			w.WriteHeader(code)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		reply(w, d.status(), nil)
	})
	mux.HandleFunc("GET /events", func(w http.ResponseWriter, r *http.Request) {
		after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
		ev, err := d.eng.Idx.Events(after, 200)
		if ev == nil {
			ev = []Event{}
		}
		reply(w, ev, err)
	})
	mux.HandleFunc("POST /reload", func(w http.ResponseWriter, r *http.Request) {
		cfg, err := LoadConfig(ConfigFile)
		if err == nil {
			err = d.eng.SetConfig(cfg, NewBucket(cfg.Target))
		}
		reply(w, map[string]bool{"ok": err == nil}, err)
	})
	mux.HandleFunc("POST /check", func(w http.ResponseWriter, r *http.Request) {
		err := d.check(r.Context())
		reply(w, d.status(), err)
	})
	mux.HandleFunc("POST /pass", func(w http.ResponseWriter, r *http.Request) {
		rule := r.URL.Query().Get("rule")
		cfg := d.eng.Config()
		err := d.start("pass", rule, func(ctx context.Context) (int64, int64, error) {
			if rule == "" {
				return d.passAll(ctx, !cfg.Paused)
			}
			for _, x := range cfg.Rules {
				if x.ID == rule {
					run := d.eng.Scan(ctx, x, !cfg.Paused)
					_ = d.eng.Idx.SetRun(x.ID, run)
					if run.Err != "" {
						return run.Moved, run.Bytes, errors.New(run.Err)
					}
					return run.Moved, run.Bytes, nil
				}
			}
			return 0, 0, errors.New("no such rule")
		})
		reply(w, d.status(), err)
	})
	mux.HandleFunc("POST /recall", func(w http.ResponseWriter, r *http.Request) {
		rule := r.URL.Query().Get("rule")
		err := d.start("recall", rule, func(ctx context.Context) (int64, int64, error) {
			n, err := d.eng.RecallAll(ctx, rule)
			return int64(n), 0, err
		})
		reply(w, d.status(), err)
	})
	mux.HandleFunc("POST /stop", func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		if d.cancel != nil {
			d.cancel()
		}
		d.mu.Unlock()
		reply(w, d.status(), nil)
	})
	return mux
}
