// Package plainerr turns the raw output of failed commands and network
// calls ("ssh: connect to host … Connection timed out", "mount: … target is
// busy") into one plain sentence for people, keeping the raw text as a
// detail shown on demand ("Technical details" in the interface).
//
// The sentences are English and translated whole by the server text tables
// (frontend/src/i18n/server.ts), like every other error of the API.
package plainerr

import (
	"errors"
	"strings"
)

// Error is a failure explained in plain words.
type Error struct {
	// Code names the kind of failure for programs: timeout, unreachable,
	// unknown-host, refused, auth, host-key, no-space, read-only, busy,
	// missing.
	Code string `json:"code"`
	// Msg is the plain sentence (English, translated by the API).
	Msg string `json:"error"`
	// Detail is the raw technical text, for the curious and for support.
	Detail string `json:"detail,omitempty"`
}

func (e *Error) Error() string { return e.Msg }

// New returns a plain error with its technical detail.
func New(code, msg, detail string) *Error {
	return &Error{Code: code, Msg: msg, Detail: strings.TrimSpace(detail)}
}

type rule struct {
	code, msg string
	any       []string // lower-case substrings, one is enough
}

// The rules are tried in order: the first match wins. Host keys and
// sign-in come before the network failures (an SSH error may mention both),
// names before routes.
var rules = []rule{
	{"host-key", "The identity of the other machine has changed since the last connection. If it was reinstalled, forget its old key; otherwise someone may be intercepting the connection.",
		[]string{"host key verification failed", "remote host identification has changed", "knownhosts: key mismatch", "host key mismatch"}},
	{"auth", "The other machine refused the sign-in: check the user name and the password or key.",
		[]string{"permission denied (publickey", "permission denied, please try again", "authentication failed", "unable to authenticate", "nt_status_logon_failure", "login incorrect", "auth failed", "too many authentication failures"}},
	{"unknown-host", "The name of the other machine is unknown: check the address.",
		[]string{"could not resolve hostname", "name or service not known", "temporary failure in name resolution", "no such host", "nodename nor servname"}},
	{"timeout", "The other machine does not answer: check its address and port, that it is switched on, and that no firewall blocks the connection.",
		[]string{"connection timed out", "i/o timeout", "operation timed out", "timed out during banner exchange", "connect timeout"}},
	{"refused", "The other machine refused the connection: nothing answers on that port. Check the port and that the service runs there.",
		[]string{"connection refused"}},
	{"unreachable", "The other machine cannot be reached: check its address and the network.",
		[]string{"no route to host", "network is unreachable", "host is unreachable"}},
	{"no-space", "The disk is full: free some space or choose another volume.",
		[]string{"no space left on device", "enospc"}},
	{"read-only", "The volume is read-only: it may have been switched to read-only after a disk error. Look at the disks in Storage Manager.",
		[]string{"read-only file system", "erofs"}},
	{"busy", "The disk or volume is in use (by a shared folder, an app or an open file). Stop what uses it and try again.",
		[]string{"device or resource busy", "target is busy", "ebusy"}},
	{"missing", "A disk or file needed for this operation was not found: it may have been unplugged, renamed or deleted.",
		[]string{"no such device", "no such file or directory", "special device", "no medium found", "can't find uuid", "can't find label"}},
	{"timeout", "The operation took too long and was stopped.",
		[]string{"context deadline exceeded", "timed out"}},
}

// Explain returns the plain error for a raw technical text, or nil when
// the text is not a known kind of failure.
func Explain(raw string) *Error {
	l := strings.ToLower(raw)
	for _, r := range rules {
		for _, s := range r.any {
			if strings.Contains(l, s) {
				return New(r.code, r.msg, raw)
			}
		}
	}
	return nil
}

// Of returns err as a plain error: the one it wraps, else the explanation
// of its text, else nil.
func Of(err error) *Error {
	if err == nil {
		return nil
	}
	var e *Error
	if errors.As(err, &e) {
		if e.Detail == "" && err.Error() != e.Msg {
			c := *e
			c.Detail = err.Error()
			return &c
		}
		return e
	}
	pe := Explain(err.Error())
	if pe == nil {
		return nil
	}
	// Keep what StrataOS itself says before the raw failure ("update
	// failed, previous version restored: …"): only the raw part becomes
	// the plain sentence. The raw core is the deepest wrapped error that
	// is still explained; its wrappers' own words are the context.
	core := err
	for {
		in := errors.Unwrap(core)
		if in == nil || Explain(in.Error()) == nil || !strings.HasSuffix(core.Error(), in.Error()) {
			break
		}
		core = in
	}
	if core != err {
		ctx := strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(err.Error(), core.Error()), ": "))
		if ctx != "" && Explain(ctx) == nil {
			pe.Msg = ctx + ": " + pe.Msg
		}
	}
	return pe
}

// Messages lists the plain sentences (tests check they are translated).
func Messages() []string {
	var out []string
	seen := map[string]bool{}
	for _, r := range rules {
		if !seen[r.msg] {
			seen[r.msg] = true
			out = append(out, r.msg)
		}
	}
	return out
}
