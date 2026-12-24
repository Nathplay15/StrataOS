// Package tiering moves the files of chosen folders that nobody opened for
// a while to an S3-compatible bucket, encrypted on the NAS, and leaves in
// their place a placeholder: the same file (same name, size, dates,
// owner, permissions, ACLs), with its blocks freed and an extended
// attribute saying where its content is. When a program opens a
// placeholder (Samba, NFS, the file manager, WebDAV, an app…), the open
// waits while the content comes back from the cloud, then goes on: the
// recall is transparent.
//
// The interception is fanotify permission events (FAN_OPEN_PERM) marked on
// each placeholder only, held by a small daemon of its own (strata tierd):
// ordinary files are never slowed down, and nothing sits between the
// programs and the volume (no FUSE layer). See docs/DEVELOPMENT.md.
package tiering

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// XattrName is the extended attribute of a placeholder (trusted.*: only
// root reads or writes it; tests use a user.* name).
var XattrName = "trusted.strata.tier"

// Meta is what a placeholder's attribute holds.
type Meta struct {
	V      int    `json:"v"`
	State  string `json:"s"` // pending (being made) | stub | recalling
	Key    string `json:"k"` // object in the bucket
	Size   int64  `json:"n"`
	MTime  int64  `json:"m"` // ns
	ATime  int64  `json:"a"` // ns
	SHA    string `json:"h"` // SHA-256 of the content
	Rule   string `json:"r"`
	Blocks int64  `json:"b"` // st_blocks of the placeholder once made
}

// Placeholder states.
const (
	statePending   = "pending"
	stateStub      = "stub"
	stateRecalling = "recalling"
)

// Rule is one folder whose cold files move to the cloud.
type Rule struct {
	ID      string `json:"id"`
	Folder  string `json:"folder"`
	Days    int    `json:"days"`    // not used for this many days
	MinSize int64  `json:"minSize"` // bytes; smaller files stay
	// Basis: "opened" (access times are recorded on the volume) or
	// "changed" (they are not: last change).
	Basis string `json:"basis"`
	// Since is when the recording of access times was switched on for the
	// rule (zero when the volume already recorded them): no file counts as
	// unused for longer than that.
	Since   time.Time `json:"since"`
	Enabled bool      `json:"enabled"`
}

// Target is the bucket, credentials resolved.
type Target struct {
	Endpoint  string `json:"endpoint"`
	Region    string `json:"region,omitempty"`
	Bucket    string `json:"bucket"`
	Prefix    string `json:"prefix,omitempty"`
	AccessKey string `json:"accessKey"`
	SecretKey string `json:"secretKey"`
	PathStyle bool   `json:"pathStyle"`
}

// Config is what the daemon reads (written by the main daemon, root-only).
type Config struct {
	Target    Target `json:"target"`
	Key       string `json:"key"` // hex master key, 32 bytes
	Rules     []Rule `json:"rules"`
	RunHour   int    `json:"runHour"`   // hour of the nightly pass
	GraceDays int    `json:"graceDays"` // a recalled file's cloud copy is deleted after
	Paused    bool   `json:"paused"`    // no new move to the cloud
}

// Bucket is the cloud side (an *S3; a fake in tests).
type Bucket interface {
	Upload(ctx context.Context, key string, r io.Reader) error
	Get(ctx context.Context, key string) (io.ReadCloser, int64, error)
	Head(ctx context.Context, key string) (int64, error)
	Delete(ctx context.Context, key string) error
	List(ctx context.Context, prefix string, max int) ([]string, error)
}

// Guard is the protection of a placeholder: the lease that proves nobody
// else has the file open, and the fanotify mark that sends every later
// open to the recall. The real one is in fanotify_linux.go.
type Guard interface {
	Lease(f *os.File) error
	LeaseIntact(f *os.File) bool
	Unlease(f *os.File)
	Watch(path string) error
	Unwatch(path string)
}

// Engine moves files to the cloud and brings them back.
type Engine struct {
	mu     sync.Mutex
	cfg    Config
	master []byte
	bucket Bucket
	Idx    *Index
	Guard  Guard
	Now    func() time.Time

	inodes   sync.Mutex
	inodeMus map[[2]uint64]*inodeLock
}

type inodeLock struct {
	sync.Mutex
	users int
}

// Errors of a move that are not failures: the file is left as it is.
var (
	ErrInUse   = errors.New("file in use")
	ErrChanged = errors.New("file changed while it was copied")
)

// NewEngine makes an engine.
func NewEngine(cfg Config, b Bucket, idx *Index, g Guard) (*Engine, error) {
	e := &Engine{bucket: b, Idx: idx, Guard: g, Now: time.Now, inodeMus: map[[2]uint64]*inodeLock{}}
	if err := e.SetConfig(cfg, b); err != nil {
		return nil, err
	}
	return e, nil
}

// SetConfig changes the configuration (rules, bucket).
func (e *Engine) SetConfig(cfg Config, b Bucket) error {
	key, err := hex.DecodeString(cfg.Key)
	if err != nil || len(key) != 32 {
		return errors.New("invalid tiering key")
	}
	if cfg.GraceDays <= 0 {
		cfg.GraceDays = 30
	}
	e.mu.Lock()
	e.cfg, e.master, e.bucket = cfg, key, b
	e.mu.Unlock()
	return nil
}

// Config answers the current configuration.
func (e *Engine) Config() Config {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cfg
}

func (e *Engine) state() (Config, []byte, Bucket) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cfg, e.master, e.bucket
}

func (e *Engine) lockInode(dev, ino uint64) func() {
	k := [2]uint64{dev, ino}
	e.inodes.Lock()
	l := e.inodeMus[k]
	if l == nil {
		l = &inodeLock{}
		e.inodeMus[k] = l
	}
	l.users++
	e.inodes.Unlock()
	l.Lock()
	return func() {
		l.Unlock()
		e.inodes.Lock()
		l.users--
		if l.users == 0 {
			delete(e.inodeMus, k)
		}
		e.inodes.Unlock()
	}
}

// ReadMeta reads the placeholder attribute of a path (nil when the file is
// not a placeholder).
func ReadMeta(path string) (*Meta, error) {
	buf := make([]byte, 1024)
	n, err := unix.Lgetxattr(path, XattrName, buf)
	if err != nil {
		if errors.Is(err, unix.ENODATA) || errors.Is(err, unix.ENOTSUP) {
			return nil, nil
		}
		return nil, err
	}
	return parseMeta(buf[:n])
}

func fmeta(f *os.File) (*Meta, error) {
	buf := make([]byte, 1024)
	n, err := unix.Fgetxattr(int(f.Fd()), XattrName, buf)
	if err != nil {
		if errors.Is(err, unix.ENODATA) || errors.Is(err, unix.ENOTSUP) {
			return nil, nil
		}
		return nil, err
	}
	return parseMeta(buf[:n])
}

func parseMeta(b []byte) (*Meta, error) {
	var m Meta
	if err := json.Unmarshal(b, &m); err != nil || m.Key == "" {
		return nil, fmt.Errorf("unreadable placeholder attribute")
	}
	return &m, nil
}

func setMeta(f *os.File, m *Meta) error {
	b, _ := json.Marshal(m)
	return unix.Fsetxattr(int(f.Fd()), XattrName, b, 0)
}

// IsPlaceholder tells whether path is a placeholder (a file whose content is
// in the cloud). Cheap: one extended attribute read.
func IsPlaceholder(path string) bool {
	m, err := ReadMeta(path)
	return err == nil && m != nil
}

func fdPath(f *os.File) string { return "/proc/self/fd/" + strconv.Itoa(int(f.Fd())) }

func nsOf(t unix.Timespec) int64 { return t.Sec*1e9 + t.Nsec }

func setTimes(f *os.File, atime, mtime int64) error {
	ts := []unix.Timespec{unix.NsecToTimespec(atime), unix.NsecToTimespec(mtime)}
	return unix.UtimesNanoAt(unix.AT_FDCWD, fdPath(f), ts, 0)
}

func randomName() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (e *Engine) objectName(cfg Config, rule string) string {
	p := strings.Trim(cfg.Target.Prefix, "/")
	if p != "" {
		p += "/"
	}
	return p + rule + "/" + randomName()
}

// Offload moves one file to the cloud and leaves its placeholder. It
// answers the bytes freed on the NAS. ErrInUse and ErrChanged leave the
// file untouched (and the object, if any, is deleted).
func (e *Engine) Offload(ctx context.Context, r Rule, path string) (int64, error) {
	cfg, master, bucket := e.state()
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOATIME|unix.O_NOFOLLOW, 0)
	if err != nil {
		f, err = os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW, 0)
		if err != nil {
			return 0, err
		}
	}
	defer f.Close()
	var s1 unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &s1); err != nil {
		return 0, err
	}
	if s1.Mode&unix.S_IFMT != unix.S_IFREG || s1.Nlink != 1 {
		return 0, ErrInUse
	}
	if m, _ := fmeta(f); m != nil {
		return 0, nil // already a placeholder
	}
	rel, _ := filepath.Rel(r.Folder, path)
	key := e.objectName(cfg, r.ID)
	enc, err := NewEncrypter(master, Header{Path: rel, Folder: r.Folder, Size: s1.Size, MTime: nsOf(s1.Mtim), Mode: s1.Mode, UID: s1.Uid, GID: s1.Gid}, f)
	if err != nil {
		return 0, err
	}
	if err := bucket.Upload(ctx, key, enc); err != nil {
		return 0, err
	}
	drop := func() {
		dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		_ = bucket.Delete(dctx, key)
	}
	sum := hex.EncodeToString(enc.Sum())
	if enc.Plain != s1.Size {
		drop()
		return 0, ErrChanged
	}
	// The cloud copy is complete (each part was checked by the service);
	// its size is checked once more.
	if n, err := bucket.Head(ctx, key); err != nil || n != EncryptedSize(s1.Size, enc.metaLen) {
		drop()
		if err == nil {
			err = errors.New("the cloud copy does not have the expected size")
		}
		return 0, err
	}
	// Now the placeholder: the same inode, opened for writing.
	w, err := os.OpenFile(fdPath(f), os.O_RDWR|unix.O_NOATIME, 0)
	if err != nil {
		drop()
		return 0, err
	}
	defer w.Close()
	// The reading descriptor is closed before the lease: a lease is only
	// granted when the file has no other open descriptor.
	f.Close()
	var s2 unix.Stat_t
	if err := unix.Fstat(int(w.Fd()), &s2); err != nil || s2.Dev != s1.Dev || s2.Ino != s1.Ino {
		drop()
		return 0, ErrChanged
	}
	// The lease proves that no other program has the file open (a writer
	// could otherwise keep writing into the placeholder).
	if err := e.Guard.Lease(w); err != nil {
		drop()
		return 0, ErrInUse
	}
	defer e.Guard.Unlease(w)
	if s2.Size != s1.Size || s2.Mtim != s1.Mtim || s2.Ctim != s1.Ctim {
		drop()
		return 0, ErrChanged
	}
	unlock := e.lockInode(uint64(s1.Dev), uint64(s1.Ino))
	defer unlock()
	// From here every open of the file waits for the recall.
	if err := e.Guard.Watch(fdPath(w)); err != nil {
		drop()
		return 0, fmt.Errorf("cannot protect the placeholder: %w", err)
	}
	// An open that started before the mark is waiting on the lease: the
	// file stays as it is.
	if !e.Guard.LeaseIntact(w) {
		e.Guard.Unwatch(fdPath(w))
		drop()
		return 0, ErrInUse
	}
	m := &Meta{V: 1, State: statePending, Key: key, Size: s1.Size, MTime: nsOf(s1.Mtim), ATime: nsOf(s1.Atim), SHA: sum, Rule: r.ID}
	if err := setMeta(w, m); err != nil {
		e.Guard.Unwatch(fdPath(w))
		drop()
		return 0, fmt.Errorf("extended attributes: %w", err)
	}
	// Free the blocks, keep the size (a sparse file), put the dates back.
	if err := w.Truncate(0); err != nil {
		return 0, e.restoreAfterFailedStub(ctx, w, m, err)
	}
	if err := w.Truncate(s1.Size); err != nil {
		return 0, e.restoreAfterFailedStub(ctx, w, m, err)
	}
	_ = setTimes(w, m.ATime, m.MTime)
	var s3 unix.Stat_t
	_ = unix.Fstat(int(w.Fd()), &s3)
	m.State, m.Blocks = stateStub, s3.Blocks
	if err := setMeta(w, m); err != nil {
		return 0, e.restoreAfterFailedStub(ctx, w, m, err)
	}
	_ = w.Sync()
	freed := (s1.Blocks - s3.Blocks) * 512
	if freed < 0 {
		freed = 0
	}
	st := Stub{Key: key, Rule: r.ID, Path: path, Size: s1.Size, Freed: freed, At: e.Now(), FSID: fsidOf(fdPath(w))}
	if h, mnt, err := unix.NameToHandleAt(unix.AT_FDCWD, fdPath(w), 0); err == nil {
		_ = mnt
		st.Handle, st.HType = h.Bytes(), h.Type()
	}
	if err := e.Idx.Put(st); err != nil {
		slog.Warn("tiering index", "err", err)
	}
	return freed, nil
}

// restoreAfterFailedStub brings the content back when the placeholder could
// not be finished (the cloud copy is complete).
func (e *Engine) restoreAfterFailedStub(ctx context.Context, w *os.File, m *Meta, cause error) error {
	if err := e.download(ctx, w, m); err != nil {
		e.Idx.AddEvent("offload-failed", fdTarget(w), "placeholder not finished and the content could not come back: "+err.Error())
		return fmt.Errorf("%v; %w", cause, err)
	}
	_ = unix.Fremovexattr(int(w.Fd()), XattrName)
	e.Guard.Unwatch(fdPath(w))
	_, _, b := e.state()
	_ = b.Delete(context.WithoutCancel(ctx), m.Key)
	return cause
}

// fsidOf is the identity of the filesystem holding path ("" when unknown).
func fsidOf(path string) string {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return ""
	}
	return fmt.Sprintf("%x.%x.%x", uint32(st.Fsid.Val[0]), uint32(st.Fsid.Val[1]), st.Type)
}

// homePresent tells whether the filesystem that held a placeholder is
// mounted where it was: only then can a placeholder that is not found be
// taken as deleted. A volume not mounted (yet), a locked encrypted folder
// or a dataset not mounted leave its placeholders in the index, so their
// cloud copies are never deleted for that.
func homePresent(s Stub) bool {
	if s.FSID == "" {
		return true // indexed before the filesystem was recorded
	}
	for d := filepath.Dir(s.Path); ; d = filepath.Dir(d) {
		if _, err := os.Lstat(d); err == nil {
			return fsidOf(d) == s.FSID
		}
		if d == "/" || d == "." {
			return false
		}
	}
}

func fdTarget(f *os.File) string {
	p, err := os.Readlink(fdPath(f))
	if err != nil {
		return f.Name()
	}
	return p
}

// download writes the content of the object into f (from offset 0) and
// checks it. On failure f is a placeholder again.
func (e *Engine) download(ctx context.Context, f *os.File, m *Meta) error {
	_, master, bucket := e.state()
	rc, _, err := bucket.Get(ctx, m.Key)
	if err != nil {
		return err
	}
	defer rc.Close()
	dec, err := NewDecrypter(master, rc)
	if err != nil {
		return err
	}
	if dec.Header.Size != m.Size {
		return ErrCorrupt
	}
	h := newHasher()
	n, err := io.Copy(io.NewOffsetWriter(f, 0), io.TeeReader(dec, h))
	if err == nil && (n != m.Size || hex.EncodeToString(h.Sum(nil)) != m.SHA) {
		err = ErrCorrupt
	}
	if err == nil {
		err = f.Sync()
	}
	if err != nil {
		// Back to a placeholder: no half-written file is ever seen.
		_ = f.Truncate(0)
		_ = f.Truncate(m.Size)
		_ = setTimes(f, m.ATime, m.MTime)
		return err
	}
	return nil
}

// Recall brings the content of the placeholder open in f back (f must be
// open for reading and writing). It answers nil when the file is not, or
// no longer, a placeholder. A placeholder changed while it was not
// protected (a conflict) keeps its local content and its cloud copy comes
// back next to it.
func (e *Engine) Recall(ctx context.Context, f *os.File) error {
	return e.HandleOpen(ctx, f, nil)
}

// ErrRefused is answered when a program may not bring files back.
var ErrRefused = errors.New("this program may not bring files back from the cloud")

// HandleOpen is the answer to an open of a marked file: nothing when it is
// not (or no longer) a placeholder, otherwise the recall, unless refuse
// says the program that opens it must not cause one.
func (e *Engine) HandleOpen(ctx context.Context, f *os.File, refuse func() bool) error {
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return err
	}
	unlock := e.lockInode(uint64(st.Dev), uint64(st.Ino))
	defer unlock()
	m, err := fmeta(f)
	if err != nil {
		return err
	}
	if m == nil {
		// Not a placeholder (any more): the mark is not needed.
		e.Guard.Unwatch(fdPath(f))
		return nil
	}
	if refuse != nil && refuse() {
		return ErrRefused
	}
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return err
	}
	path := fdTarget(f)
	if m.State == stateStub && conflicted(&st, m) {
		return e.conflict(ctx, f, path, m)
	}
	m.State = stateRecalling
	if err := setMeta(f, m); err != nil {
		return err
	}
	if err := e.download(ctx, f, m); err != nil {
		var s2 unix.Stat_t
		_ = unix.Fstat(int(f.Fd()), &s2)
		m.State, m.Blocks = stateStub, s2.Blocks
		_ = setMeta(f, m)
		e.Idx.AddEvent("recall-failed", path, err.Error())
		return err
	}
	// Opened now: the access time says so (volumes without access times
	// count it too), so the file does not go back to the cloud next night.
	_ = setTimes(f, e.Now().UnixNano(), m.MTime)
	if err := unix.Fremovexattr(int(f.Fd()), XattrName); err != nil && !errors.Is(err, unix.ENODATA) {
		return err
	}
	_ = f.Sync()
	e.Guard.Unwatch(fdPath(f))
	cfg := e.Config()
	// The cloud copy stays a while (a snapshot may still hold the
	// placeholder), then it is deleted.
	_ = e.Idx.Remove(m.Key, e.Now().Add(time.Duration(cfg.GraceDays)*24*time.Hour))
	return nil
}

// conflicted tells whether a placeholder was written to while it was not
// protected (the daemon was stopped): its size changed, or it was
// modified and holds data.
func conflicted(st *unix.Stat_t, m *Meta) bool {
	if st.Size != m.Size {
		return true
	}
	return nsOf(st.Mtim) != m.MTime && st.Blocks > m.Blocks
}

// conflict keeps the local content and brings the cloud copy next to it,
// as "name (cloud copy).ext".
func (e *Engine) conflict(ctx context.Context, f *os.File, path string, m *Meta) error {
	dir, base := filepath.Split(path)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	var out *os.File
	var err error
	var name string
	for i := 1; i < 100; i++ {
		name = filepath.Join(dir, stem+" (cloud copy)"+ext)
		if i > 1 {
			name = filepath.Join(dir, fmt.Sprintf("%s (cloud copy %d)%s", stem, i, ext))
		}
		out, err = os.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL|unix.O_NOFOLLOW, 0o600)
		if !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	if err != nil {
		return err
	}
	if err := e.download(ctx, out, m); err != nil {
		out.Close()
		os.Remove(name)
		e.Idx.AddEvent("recall-failed", path, "changed while the protection was stopped; its cloud copy could not come back: "+err.Error())
		return nil // the local content stays readable
	}
	var st unix.Stat_t
	if unix.Fstat(int(f.Fd()), &st) == nil {
		_ = out.Chown(int(st.Uid), int(st.Gid))
		_ = out.Chmod(os.FileMode(st.Mode & 0o7777))
	}
	_ = setTimes(out, m.ATime, m.MTime)
	out.Close()
	_ = unix.Fremovexattr(int(f.Fd()), XattrName)
	e.Guard.Unwatch(fdPath(f))
	_ = e.Idx.Remove(m.Key, e.Now().Add(time.Duration(e.Config().GraceDays)*24*time.Hour))
	e.Idx.AddEvent("conflict", path, "changed while the protection was stopped: the local version was kept, the cloud version is in "+filepath.Base(name))
	return nil
}

// RecallPath brings a placeholder back by its path.
func (e *Engine) RecallPath(ctx context.Context, path string) error {
	// With the daemon running, this open itself is intercepted and the
	// recall is done before it returns; Recall then finds nothing to do.
	f, err := os.OpenFile(path, os.O_RDWR|unix.O_NOATIME|unix.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	return e.Recall(ctx, f)
}
