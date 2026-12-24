package filelock

import (
	"encoding/json"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
)

// OpenFile is a file a computer has open over SMB (from smbstatus).
type OpenFile struct {
	Path    string    `json:"path"`              // absolute path on the NAS
	User    string    `json:"user"`              // account ("" when unknown)
	UID     int       `json:"-"`                 // when the session does not name it
	Machine string    `json:"machine,omitempty"` // computer name or address
	Since   time.Time `json:"since,omitzero"`
	Write   bool      `json:"write"` // opened for writing
}

// smbStatus is the part of `smbstatus --locks --json` (Samba ≥ 4.16) read here.
type smbStatus struct {
	Sessions  map[string]smbSession `json:"sessions"`
	OpenFiles map[string]struct {
		ServicePath string             `json:"service_path"`
		Filename    string             `json:"filename"`
		Opens       map[string]smbOpen `json:"opens"`
	} `json:"open_files"`
}

type smbServerID struct {
	PID json.RawMessage `json:"pid"`
}

type smbSession struct {
	ServerID      smbServerID `json:"server_id"`
	Username      string      `json:"username"`
	RemoteMachine string      `json:"remote_machine"`
	Hostname      string      `json:"hostname"`
	UID           json.Number `json:"uid"`
}

type smbOpen struct {
	ServerID   smbServerID     `json:"server_id"`
	UID        json.Number     `json:"uid"`
	OpenedAt   string          `json:"opened_at"`
	AccessMask json.RawMessage `json:"access_mask"`
}

func rawString(r json.RawMessage) string {
	var s string
	if json.Unmarshal(r, &s) == nil {
		return s
	}
	var n json.Number
	if json.Unmarshal(r, &n) == nil {
		return n.String()
	}
	return ""
}

// writeAccess reads the access mask of an open: an object with flags
// ("WRITE_DATA": true…) and/or "text" ("RW"), or a hex string.
func writeAccess(r json.RawMessage) bool {
	var obj map[string]any
	if json.Unmarshal(r, &obj) == nil {
		for _, k := range []string{"WRITE_DATA", "APPEND_DATA", "WRITE"} {
			if b, ok := obj[k].(bool); ok && b {
				return true
			}
		}
		if t, ok := obj["text"].(string); ok && strings.Contains(t, "W") {
			return true
		}
		if h, ok := obj["hex"].(string); ok {
			return hexWrite(h)
		}
		return false
	}
	var s string
	if json.Unmarshal(r, &s) == nil {
		return hexWrite(s)
	}
	return false
}

// hexWrite: FILE_WRITE_DATA (0x2) or FILE_APPEND_DATA (0x4), GENERIC_WRITE.
func hexWrite(h string) bool {
	v, err := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(h), "0x"), 16, 64)
	return err == nil && v&(0x2|0x4|0x40000000) != 0
}

// ParseSMBStatus reads the output of `smbstatus --locks --json`. Users are
// named from their session; lookupUID names the others (may be nil).
func ParseSMBStatus(b []byte, lookupUID func(int) string) []OpenFile {
	var st smbStatus
	if err := json.Unmarshal(b, &st); err != nil {
		return nil
	}
	byPID := map[string]smbSession{}
	for _, s := range st.Sessions {
		if pid := rawString(s.ServerID.PID); pid != "" {
			byPID[pid] = s
		}
	}
	var out []OpenFile
	seen := map[string]bool{}
	for key, f := range st.OpenFiles {
		p := key
		if f.ServicePath != "" && f.Filename != "" {
			p = path.Join(f.ServicePath, f.Filename)
		}
		if !strings.HasPrefix(p, "/") {
			continue
		}
		p = path.Clean(p)
		for _, o := range f.Opens {
			of := OpenFile{Path: p, Write: writeAccess(o.AccessMask), UID: -1}
			if uid, err := o.UID.Int64(); err == nil {
				of.UID = int(uid)
			}
			if s, ok := byPID[rawString(o.ServerID.PID)]; ok {
				of.User = s.Username
				of.Machine = s.RemoteMachine
				if of.Machine == "" {
					of.Machine = s.Hostname
				}
			}
			if of.User == "" && of.UID >= 0 && lookupUID != nil {
				of.User = lookupUID(of.UID)
			}
			// "DOMAIN\user" from a directory: keep the account name.
			if i := strings.LastIndexAny(of.User, `\/`); i >= 0 && !strings.Contains(of.User, "@") {
				of.User = of.User[i+1:]
			}
			if t, err := time.Parse(time.RFC3339Nano, o.OpenedAt); err == nil {
				of.Since = t
			} else if t, err := time.Parse("2006-01-02T15:04:05.999999-0700", o.OpenedAt); err == nil {
				of.Since = t
			}
			k := of.Path + "\x00" + of.User + "\x00" + of.Machine
			if seen[k] {
				// One entry per person and computer: the earliest, writing if any open writes.
				for i := range out {
					if out[i].Path == of.Path && out[i].User == of.User && out[i].Machine == of.Machine {
						out[i].Write = out[i].Write || of.Write
						if !of.Since.IsZero() && (out[i].Since.IsZero() || of.Since.Before(out[i].Since)) {
							out[i].Since = of.Since
						}
					}
				}
				continue
			}
			seen[k] = true
			out = append(out, of)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].User < out[j].User
	})
	return out
}
