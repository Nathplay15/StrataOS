package docker

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	pathpkg "path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"strataos/internal/netguard"
	"strataos/internal/sys"
)

// Importing a stack from an address or a Git repository. Both are untrusted
// input: the address is fetched with the guarded client (no loopback, no
// link-local, no NAS itself), the file is size-limited and goes through the
// same validation as a pasted compose file; a repository is cloned shallow,
// without hooks, submodules or symlinks, and only over http(s).

// MaxComposeSize bounds an imported compose file.
const MaxComposeSize = 1 << 20

var urlClient = netguard.Client(netguard.Options{Timeout: 30 * time.Second, MaxRedirects: 5, AllowPrivate: true})

// FetchCompose downloads a compose file from an http(s) address.
func FetchCompose(ctx context.Context, raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", fmt.Errorf("invalid address")
	}
	if err := netguard.CheckURLLAN(u, false, true); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "StrataOS-Stacks")
	resp, err := urlClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("the address answered %s", resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, MaxComposeSize+1))
	if err != nil {
		return "", err
	}
	if len(b) > MaxComposeSize {
		return "", fmt.Errorf("the file is too large (1 MiB at most)")
	}
	if looksBinary(b) {
		return "", fmt.Errorf("this address does not give a text file")
	}
	return string(b), nil
}

func looksBinary(b []byte) bool {
	for _, c := range b[:min(len(b), 4096)] {
		if c == 0 {
			return true
		}
	}
	return strings.HasPrefix(strings.TrimSpace(strings.ToLower(string(b[:min(len(b), 64)]))), "<!doctype html") ||
		strings.HasPrefix(strings.TrimSpace(strings.ToLower(string(b[:min(len(b), 64)]))), "<html")
}

var (
	branchRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,99}$`)
)

// GitSource checks the address, branch and path of a Git source, and fills
// in the defaults.
func GitSource(s *StackSource) error {
	s.URL = strings.TrimSpace(s.URL)
	s.Branch = strings.TrimSpace(s.Branch)
	s.Path = strings.TrimSpace(s.Path)
	u, err := url.Parse(s.URL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return fmt.Errorf("give the http(s) address of the repository")
	}
	if u.User != nil {
		return fmt.Errorf("the address must not contain a user name or password")
	}
	if strings.ContainsAny(s.URL, " \n\t") {
		return fmt.Errorf("invalid address")
	}
	if s.Branch != "" && (!branchRe.MatchString(s.Branch) || strings.Contains(s.Branch, "..")) {
		return fmt.Errorf("invalid branch name")
	}
	if s.Path != "" {
		p := pathpkg.Clean("/" + s.Path)[1:]
		if p == "" || strings.HasPrefix(p, "..") || strings.Contains(s.Path, "..") || strings.HasPrefix(s.Path, "/") || strings.ContainsAny(s.Path, "\\\n") {
			return fmt.Errorf("the compose file path must be relative to the repository")
		}
		s.Path = p
	}
	return nil
}

func gitEnv(home string) []string {
	return []string{"GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "HOME=" + home,
		"GIT_ALLOW_PROTOCOL=https:http", "GIT_LFS_SKIP_SMUDGE=1", "GIT_ASKPASS=/bin/false", "SSH_ASKPASS=/bin/false"}
}

var gitSafe = []string{"-c", "core.symlinks=false", "-c", "core.hooksPath=/dev/null", "-c", "protocol.file.allow=never", "-c", "protocol.ext.allow=never"}

func gitErr(err error) error {
	var ce *sys.CmdError
	if errors.As(err, &ce) {
		lines := strings.Split(strings.TrimSpace(ce.Stderr), "\n")
		return fmt.Errorf("git: %s", strings.TrimSpace(lines[len(lines)-1]))
	}
	return fmt.Errorf("git: %v", err)
}

// composeNames are the compose files looked for when no path is given.
var composeNames = []string{"compose.yaml", "compose.yml", "docker-compose.yml", "docker-compose.yaml"}

// GitCheckout clones (or updates) the repository of s in dest and returns
// the compose file, its folder inside dest and the commit.
func GitCheckout(ctx context.Context, s *StackSource, dest string) (yml, dir, commit string, err error) {
	if !sys.Has("git") {
		return "", "", "", fmt.Errorf("git is not installed on the NAS (apt install git)")
	}
	if err := GitSource(s); err != nil {
		return "", "", "", err
	}
	home, err := os.MkdirTemp("", "strata-git-")
	if err != nil {
		return "", "", "", err
	}
	defer os.RemoveAll(home)
	env := gitEnv(home)
	run := func(dir string, args ...string) (string, error) {
		return sys.RunOpts(ctx, sys.Opts{Env: env, Dir: dir, Timeout: 5 * time.Minute}, "git", append(append([]string{}, gitSafe...), args...)...)
	}
	if _, err := os.Stat(filepath.Join(dest, ".git")); err == nil {
		ref := s.Branch
		if ref == "" {
			ref = "HEAD"
		}
		if _, err := run(dest, "fetch", "--quiet", "--depth", "1", "--no-tags", "--no-recurse-submodules", "origin", ref); err != nil {
			return "", "", "", gitErr(err)
		}
		if _, err := run(dest, "reset", "--quiet", "--hard", "FETCH_HEAD"); err != nil {
			return "", "", "", gitErr(err)
		}
	} else {
		_ = os.RemoveAll(dest)
		if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
			return "", "", "", err
		}
		args := []string{"clone", "--quiet", "--depth", "1", "--no-tags", "--single-branch", "--no-recurse-submodules"}
		if s.Branch != "" {
			args = append(args, "--branch", s.Branch)
		}
		args = append(args, "--", s.URL, dest)
		if _, err := run(filepath.Dir(dest), args...); err != nil {
			_ = os.RemoveAll(dest)
			return "", "", "", gitErr(err)
		}
	}
	if out, err := run(dest, "rev-parse", "HEAD"); err == nil {
		commit = strings.TrimSpace(out)
	}
	names := composeNames
	if s.Path != "" {
		names = []string{s.Path}
		if !strings.HasSuffix(s.Path, ".yml") && !strings.HasSuffix(s.Path, ".yaml") {
			names = nil // a folder
			for _, n := range composeNames {
				names = append(names, pathpkg.Join(s.Path, n))
			}
		}
	}
	for _, n := range names {
		p := filepath.Join(dest, filepath.FromSlash(n))
		st, err := os.Lstat(p)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		if st.Size() > MaxComposeSize {
			return "", "", "", fmt.Errorf("%s is too large (1 MiB at most)", n)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return "", "", "", err
		}
		s.Path = n
		return string(b), pathpkg.Dir(n), commit, nil
	}
	if s.Path != "" {
		return "", "", "", fmt.Errorf("%s was not found in the repository", s.Path)
	}
	return "", "", "", fmt.Errorf("no compose.yaml or docker-compose.yml at the root of the repository: give its path")
}

// GitDir is the clone of a Git stack, inside its folder.
const GitDir = "git"

// PullGit fetches the repository of a Git stack again; changed reports a new
// commit, whose compose file is then saved (the .env is kept).
func PullGit(ctx context.Context, stack string) (changed bool, err error) {
	m := ReadMeta(stack)
	if m.Source == nil || m.Source.Type != "git" {
		return false, fmt.Errorf("this stack does not come from a Git repository")
	}
	src := *m.Source
	dir := filepath.Join(StacksDir, stack)
	yml, sub, commit, err := GitCheckout(ctx, &src, filepath.Join(dir, GitDir))
	if err != nil {
		_ = UpdateMeta(stack, func(m *StackMeta) error {
			if m.Source != nil {
				m.Source.Error = err.Error()
			}
			return nil
		})
		return false, err
	}
	cur, _ := os.ReadFile(filepath.Join(dir, "compose.yaml"))
	env, _ := os.ReadFile(filepath.Join(dir, ".env"))
	changed = commit != m.Source.Commit || string(cur) != yml
	if changed {
		if err := SaveStack(ctx, stack, yml, string(env), ""); err != nil {
			return false, err
		}
	}
	return changed, UpdateMeta(stack, func(m *StackMeta) error {
		if m.Source != nil {
			m.Source.Commit, m.Source.Pulled, m.Source.Error = commit, time.Now(), ""
			m.ProjectDir = pathpkg.Join(GitDir, sub)
		}
		return nil
	})
}

// NewSecret makes a random webhook secret.
func NewSecret() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// WebhookAllowed checks the secret of a webhook call: the token itself (query
// or X-Strata-Token header), or a GitHub/Gitea HMAC signature of the body
// (X-Hub-Signature-256: sha256=…).
func WebhookAllowed(secret, token, signature string, body []byte) bool {
	if secret == "" {
		return false
	}
	if token != "" && hmac.Equal([]byte(token), []byte(secret)) {
		return true
	}
	if sig, ok := strings.CutPrefix(signature, "sha256="); ok {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(body)
		want := hex.EncodeToString(mac.Sum(nil))
		return hmac.Equal([]byte(strings.ToLower(sig)), []byte(want))
	}
	return false
}
