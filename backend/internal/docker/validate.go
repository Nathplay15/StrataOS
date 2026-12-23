package docker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"strataos/internal/sys"
)

// ComposeIssue is what is wrong with a compose file or its .env, with the
// line to show in the editor (0 when compose does not say).
type ComposeIssue struct {
	File    string `json:"file"` // compose | env
	Line    int    `json:"line,omitempty"`
	Message string `json:"message"`
}

func (i *ComposeIssue) Error() string {
	if i.Line > 0 {
		return fmt.Sprintf("%s, line %d: %s", i.File, i.Line, i.Message)
	}
	return i.Message
}

var (
	yamlLineRe   = regexp.MustCompile(`(?:yaml: )?line (\d+):`)
	envLineKeyRe = regexp.MustCompile(`^(export\s+)?[A-Za-z_][A-Za-z0-9_.-]*$`)
	composePath  = regexp.MustCompile(`\b((?:services|networks|volumes|configs|secrets)(?:\.[A-Za-z0-9_.\-]+)+)`)
	serviceRef   = regexp.MustCompile(`service "([^"]+)"`)
	additionalRe = regexp.MustCompile(`(?i)additional propert(?:y|ies) '?"?([A-Za-z0-9_.\-]+)`)
)

// CheckSyntax checks the YAML of a compose file and the lines of a .env,
// before compose is asked (which says less about where the error is).
func CheckSyntax(yml, env string) *ComposeIssue {
	for i, l := range strings.Split(env, "\n") {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		k, _, ok := strings.Cut(t, "=")
		if !ok || !envLineKeyRe.MatchString(strings.TrimSpace(k)) {
			return &ComposeIssue{File: "env", Line: i + 1, Message: "expected NAME=value"}
		}
	}
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(yml), &root); err != nil {
		msg := strings.TrimPrefix(err.Error(), "yaml: ")
		line := 0
		if m := yamlLineRe.FindStringSubmatch(err.Error()); m != nil {
			line, _ = strconv.Atoi(m[1])
			msg = strings.TrimSpace(yamlLineRe.ReplaceAllString(msg, ""))
		}
		// For a badly indented key the YAML parser names the line where the
		// enclosing block starts: point at the misaligned line instead.
		if strings.Contains(msg, "did not find expected key") {
			if l := misindentedLine(yml); l > line {
				line = l
			}
		}
		return &ComposeIssue{File: "compose", Line: line, Message: msg}
	}
	if len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		return &ComposeIssue{File: "compose", Line: 1, Message: "a compose file is a list of settings starting with services:"}
	}
	return nil
}

// misindentedLine returns the first line (from 1) whose indentation lines
// up with none of the blocks it closes, 0 when there is none. Comments,
// blank lines and the inside of block scalars (| and >) are skipped.
func misindentedLine(yml string) int {
	stack := []int{0}
	scalar := -1 // indentation of the key of a block scalar being skipped
	for i, l := range strings.Split(yml, "\n") {
		t := strings.TrimLeft(l, " ")
		n := len(l) - len(t)
		if strings.TrimSpace(t) == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if scalar >= 0 {
			if n > scalar {
				continue
			}
			scalar = -1
		}
		if top := stack[len(stack)-1]; n > top {
			stack = append(stack, n)
		} else {
			for len(stack) > 1 && n < stack[len(stack)-1] {
				stack = stack[:len(stack)-1]
			}
			if n != stack[len(stack)-1] {
				return i + 1
			}
		}
		if v := strings.TrimSpace(t); strings.HasSuffix(v, "|") || strings.HasSuffix(v, ">") || strings.HasSuffix(v, "|-") || strings.HasSuffix(v, ">-") {
			scalar = n
		}
	}
	return 0
}

// IssueLine finds the line of yml a compose error message is about: a YAML
// line number, a path such as services.web.ports.0, or a service name.
func IssueLine(yml, msg string) int {
	if m := yamlLineRe.FindStringSubmatch(msg); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	var root yaml.Node
	if yaml.Unmarshal([]byte(yml), &root) != nil || len(root.Content) == 0 {
		return 0
	}
	doc := root.Content[0]
	if m := composePath.FindStringSubmatch(msg); m != nil {
		path := strings.Split(strings.TrimRight(m[1], "."), ".")
		node, line := walkPath(doc, path)
		if a := additionalRe.FindStringSubmatch(msg); a != nil && node != nil {
			if k, _ := mapKey(node, a[1]); k != nil {
				return k.Line
			}
		}
		if line > 0 {
			return line
		}
	}
	if m := serviceRef.FindStringSubmatch(msg); m != nil {
		if _, line := walkPath(doc, []string{"services", m[1]}); line > 0 {
			return line
		}
	}
	return 0
}

// mapKey returns the key and value nodes of k in a mapping node.
func mapKey(n *yaml.Node, k string) (*yaml.Node, *yaml.Node) {
	if n.Kind != yaml.MappingNode {
		return nil, nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == k {
			return n.Content[i], n.Content[i+1]
		}
	}
	return nil, nil
}

// walkPath follows a dotted path (names may hold dots: the longest match is
// tried first) and returns the deepest node reached and its line.
func walkPath(n *yaml.Node, path []string) (*yaml.Node, int) {
	line := 0
	for len(path) > 0 {
		moved := false
		switch n.Kind {
		case yaml.MappingNode:
			for j := len(path); j >= 1; j-- {
				if k, v := mapKey(n, strings.Join(path[:j], ".")); k != nil {
					line, n, path, moved = k.Line, v, path[j:], true
					break
				}
			}
		case yaml.SequenceNode:
			if i, err := strconv.Atoi(path[0]); err == nil && i >= 0 && i < len(n.Content) {
				n = n.Content[i]
				line, path, moved = n.Line, path[1:], true
			}
		}
		if !moved {
			break
		}
	}
	return n, line
}

// ValidateCompose checks a compose file and its .env with compose itself,
// without saving them. stack is the stack being edited ("" for a new one):
// relative paths are then read from its folder.
func ValidateCompose(ctx context.Context, stack, yml, env string) *ComposeIssue {
	if is := CheckSyntax(yml, env); is != nil {
		return is
	}
	cmd, pre, err := composeCmd()
	if err != nil {
		return nil // nothing more to check with
	}
	var dir string
	m := StackMeta{}
	if stack != "" && ValidStack(stack) == nil {
		dir = filepath.Join(StacksDir, stack)
		m = ReadMeta(stack)
		if _, err := os.Stat(dir); err != nil {
			dir = ""
		}
	}
	name := stack
	if dir == "" {
		_ = os.MkdirAll(StacksDir, 0o750)
		tmp, err := os.MkdirTemp(StacksDir, ".check-")
		if err != nil {
			return &ComposeIssue{File: "compose", Message: err.Error()}
		}
		defer os.RemoveAll(tmp)
		dir = tmp
		name = "check"
		m = StackMeta{}
	}
	f, err := os.CreateTemp(dir, ".compose-check-*.yaml")
	if err != nil {
		return &ComposeIssue{File: "compose", Message: err.Error()}
	}
	defer os.Remove(f.Name())
	_, _ = f.WriteString(yml)
	f.Close()
	e, err := os.CreateTemp(dir, ".env-check-*")
	if err != nil {
		return &ComposeIssue{File: "compose", Message: err.Error()}
	}
	defer os.Remove(e.Name())
	_, _ = e.WriteString(env)
	e.Close()
	_ = os.Chmod(e.Name(), 0o600)
	args := []string{"-p", name, "--project-directory", projectDir(name, m), "-f", f.Name(), "--env-file", e.Name()}
	if stack == "" || name == "check" {
		args = []string{"-p", name, "--project-directory", dir, "-f", f.Name(), "--env-file", e.Name()}
	}
	for _, p := range m.Profiles {
		args = append(args, "--profile", p)
	}
	_, err = sys.RunOpts(ctx, sys.Opts{Dir: dir, Env: composeEnv()}, cmd, append(append(pre, args...), "config", "-q")...)
	if err == nil {
		return nil
	}
	msg := err.Error()
	var ce *sys.CmdError
	if errors.As(err, &ce) && strings.TrimSpace(ce.Stderr) != "" {
		msg = strings.TrimSpace(ce.Stderr)
	}
	msg = cleanComposeError(msg, f.Name(), e.Name())
	return &ComposeIssue{File: "compose", Line: IssueLine(yml, msg), Message: msg}
}

// cleanComposeError removes the temporary file names from a compose message.
func cleanComposeError(msg string, files ...string) string {
	for _, f := range files {
		msg = strings.ReplaceAll(msg, "validating "+f+": ", "")
		msg = strings.ReplaceAll(msg, f+": ", "")
		msg = strings.ReplaceAll(msg, f, filepath.Base(f))
	}
	msg = strings.TrimSpace(msg)
	if len(msg) > 600 {
		msg = msg[:600] + "…"
	}
	return msg
}
