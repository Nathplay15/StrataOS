// Package sys wraps the execution of host commands used by StrataOS.
package sys

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// CmdError is returned when a command exits with a non-zero status.
type CmdError struct {
	Cmd    string
	Code   int
	Stderr string
	Stdout string
}

func (e *CmdError) Error() string {
	msg := strings.TrimSpace(e.Stderr)
	if msg == "" {
		msg = strings.TrimSpace(e.Stdout)
	}
	if msg == "" {
		msg = fmt.Sprintf("exit status %d", e.Code)
	}
	return fmt.Sprintf("%s: %s", e.Cmd, msg)
}

// DefaultTimeout bounds every command that is not run with an explicit context deadline.
const DefaultTimeout = 2 * time.Minute

// Opts customises a command execution.
type Opts struct {
	Stdin   string
	Env     []string
	Dir     string
	Timeout time.Duration
	// AllowCodes lists exit codes that must not be treated as errors (e.g. smartctl bitmasks).
	AllowCodes []int
	// Output, when set, receives combined stdout/stderr as it is produced.
	Output io.Writer
	// Input, when set (and Stdin empty), is streamed to the command's stdin.
	// An *os.File is handed over as the descriptor itself (ffmpeg fd:).
	Input io.Reader
	// Sandbox runs the command as SandboxUser with a minimal environment
	// (Env replaces it entirely when set): for the converters and decoders
	// of user files, which must never run as root on untrusted content.
	Sandbox bool
}

// Run executes name with args and returns its stdout.
func Run(name string, args ...string) (string, error) {
	return RunOpts(context.Background(), Opts{}, name, args...)
}

// RunCtx executes a command bound to ctx.
func RunCtx(ctx context.Context, name string, args ...string) (string, error) {
	return RunOpts(ctx, Opts{}, name, args...)
}

// RunInput executes a command feeding stdin.
func RunInput(stdin string, name string, args ...string) (string, error) {
	return RunOpts(context.Background(), Opts{Stdin: stdin}, name, args...)
}

// RunOpts is the general form of Run.
func RunOpts(ctx context.Context, o Opts, name string, args ...string) (string, error) {
	if err := guard(name, args); err != nil {
		return "", err
	}
	timeout := o.Timeout
	if timeout == 0 {
		timeout = DefaultTimeout
	}
	if _, has := ctx.Deadline(); !has && timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, name, args...)
	if o.Sandbox {
		cmd.SysProcAttr = Sandboxed()
	}
	GroupKill(cmd)
	if o.Sandbox && o.Env == nil {
		cmd.Env = SandboxEnv(o.Dir)
		if o.Dir == "" {
			cmd.Env = SandboxEnv("/nonexistent")
		}
	} else if o.Sandbox {
		cmd.Env = o.Env
	} else {
		cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
		cmd.Env = append(cmd.Env, o.Env...)
	}
	cmd.Dir = o.Dir
	if o.Stdin != "" {
		cmd.Stdin = strings.NewReader(o.Stdin)
	} else if o.Input != nil {
		cmd.Stdin = o.Input
	}
	var stdout, stderr bytes.Buffer
	if o.Output != nil {
		cmd.Stdout = io.MultiWriter(&stdout, o.Output)
		cmd.Stderr = io.MultiWriter(&stderr, o.Output)
	} else {
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
	}
	start := time.Now()
	err := cmd.Run()
	slog.Debug("exec", "cmd", name, "args", args, "dur", time.Since(start), "err", err)
	if err != nil {
		code := -1
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
			for _, c := range o.AllowCodes {
				if c == code || c == -2 { // -2 = allow any code
					return stdout.String(), nil
				}
			}
		}
		if ctx.Err() == context.DeadlineExceeded {
			return stdout.String(), fmt.Errorf("%s: timed out after %s", name, timeout)
		}
		if ctx.Err() == context.Canceled {
			return stdout.String(), fmt.Errorf("%s: %w", name, context.Canceled)
		}
		return stdout.String(), &CmdError{Cmd: name, Code: code, Stderr: stderr.String(), Stdout: stdout.String()}
	}
	return stdout.String(), nil
}

// OneLine makes a value typed by someone else safe to put in a log line:
// line breaks and other control characters become spaces, so it cannot
// start a forged entry.
func OneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '\u2028' || r == '\u2029' || (r >= 0x80 && r < 0xa0) {
			return ' '
		}
		return r
	}, s)
}

// Has reports whether a binary is present in PATH.
func Has(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// WriteFileAtomic writes data to path through a temp file and rename.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	tmp := path + ".strata-tmp"
	// os.WriteFile keeps the mode of an existing file: start from a fresh one so
	// secrets (state.json, sessions.json) always get perm.
	// The data and the rename are forced to disk: a power cut just after a
	// settings change must not leave an empty or older state.json.
	_ = os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	// OpenFile's perm is masked by the umask: set the exact mode before
	// the rename, so a 0644 file written under umask 077 does not land
	// as 0600 (and a secret never lands wider than perm).
	if err = f.Chmod(perm); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	if d, err := os.Open(filepath.Dir(path)); err == nil {
		_ = d.Sync()
		d.Close()
	}
	return nil
}

// Stream runs a command whose standard output goes to w as it comes (large
// outputs: file contents, archives); stderr is kept for the error.
func Stream(ctx context.Context, o Opts, w io.Writer, name string, args ...string) error {
	if err := guard(name, args); err != nil {
		return err
	}
	if o.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, o.Timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, name, args...)
	if o.Sandbox {
		cmd.SysProcAttr = Sandboxed()
	}
	GroupKill(cmd)
	if o.Sandbox && o.Env == nil {
		cmd.Env = SandboxEnv("/nonexistent")
	} else if o.Sandbox {
		cmd.Env = o.Env
	} else {
		cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
		cmd.Env = append(cmd.Env, o.Env...)
	}
	if o.Stdin != "" {
		cmd.Stdin = strings.NewReader(o.Stdin)
	} else if o.Input != nil {
		cmd.Stdin = o.Input
	}
	var stderr bytes.Buffer
	cmd.Stdout = w
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		code := -1
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		}
		if ctx.Err() == context.Canceled {
			return fmt.Errorf("%s: %w", name, context.Canceled)
		}
		return &CmdError{Cmd: name, Code: code, Stderr: stderr.String()}
	}
	return nil
}

// KillGrace is how long a cancelled command (and its children) may take to
// exit after SIGTERM before they are killed.
var KillGrace = 10 * time.Second

// GroupKill runs cmd in its own process group and, when its context ends,
// terminates the whole group: rclone, restic, rsync or a shell pipe die
// with their children (ssh, zfs send…) instead of being left behind.
// SIGTERM first so they can release locks, SIGKILL after KillGrace.
func GroupKill(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
	cmd.Cancel = func() error {
		pgid := cmd.Process.Pid
		err := syscall.Kill(-pgid, syscall.SIGTERM)
		go func() {
			time.Sleep(KillGrace)
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
		}()
		return err
	}
	// After the grace period Wait stops waiting for output pipes still held
	// by children that ignored the signal (and SIGKILLs the leader).
	cmd.WaitDelay = KillGrace + 2*time.Second
}

// NoOption rejects values that a command-line tool could mistake for an
// option. Use it on user-controlled positional operands for tools that do not
// accept "--" (smbpasswd, pdbedit, zfs, zpool, lv*, vgcreate...).
func NoOption(v string) error {
	if strings.HasPrefix(v, "-") {
		return fmt.Errorf("invalid value %q: must not start with '-'", v)
	}
	return nil
}

// NoOptions applies NoOption to every value.
func NoOptions(vs ...string) error {
	for _, v := range vs {
		if err := NoOption(v); err != nil {
			return err
		}
	}
	return nil
}
