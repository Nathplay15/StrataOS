package spotlight

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fakeContent is an index: path -> words.
type fakeContent map[string][]string

func (f fakeContent) Has(path, term string, mode Mode) bool {
	for _, w := range f[path] {
		switch {
		case mode == Exact && w == term, mode == Prefix && strings.HasPrefix(w, term), mode == Substring && strings.Contains(w, term):
			return true
		}
	}
	return false
}

var day = time.Date(2024, 3, 15, 12, 0, 0, 0, time.UTC)

var items = []Item{
	{Path: "/srv/strata/docs/Invoice EDF 2024.pdf", Name: "Invoice EDF 2024.pdf", Size: 50000, Mtime: day},
	{Path: "/srv/strata/docs/notes/shopping.txt", Name: "shopping.txt", Size: 120, Mtime: day.AddDate(0, -6, 0)},
	{Path: "/srv/strata/docs/photos/beach.jpg", Name: "beach.jpg", Size: 3_000_000, Mtime: day.AddDate(-1, 0, 0)},
	{Path: "/srv/strata/docs/photos", Name: "photos", Dir: true, Mtime: day},
}

var content = fakeContent{
	"/srv/strata/docs/Invoice EDF 2024.pdf": {"electricity", "invoice", "march", "edf"},
	"/srv/strata/docs/notes/shopping.txt":   {"milk", "bread", "electricity"},
}

func matching(t *testing.T, q string) []string {
	t.Helper()
	n, err := Parse(q)
	if err != nil {
		t.Fatalf("parse %q: %v", q, err)
	}
	var out []string
	for _, it := range items {
		if Match(n, it, content) {
			out = append(out, it.Name)
		}
	}
	return out
}

// The queries are those Samba's own tests (test_mdsparser_es.c) expect it to
// generate, after the JSON decoding of the request body.
func TestSambaQueries(t *testing.T) {
	cases := map[string]string{
		`electricity`:                          "Invoice EDF 2024.pdf,shopping.txt",
		`invoice`:                              "Invoice EDF 2024.pdf",
		`content:milk`:                         "shopping.txt",
		`file.filename:beach*`:                 "beach.jpg",
		`file.filename:*hop*`:                  "shopping.txt",
		`file.filename:Invoice`:                "Invoice EDF 2024.pdf",
		`file.filename:Invoice\ EDF`:           "Invoice EDF 2024.pdf",
		`file.content_type:(application\/pdf)`: "Invoice EDF 2024.pdf",
		`file.content_type:(message\/rfc822 application\/pdf application\/vnd.oasis.opendocument.presentation image\/* text\/*)`: "Invoice EDF 2024.pdf,shopping.txt,beach.jpg",
		`file.filesize:{1000 TO *}`:                                           "Invoice EDF 2024.pdf,beach.jpg",
		`file.filesize:{* TO 1000}`:                                           "shopping.txt",
		`file.filesize:[120 TO 50000]`:                                        "Invoice EDF 2024.pdf,shopping.txt",
		`file.filesize:120`:                                                   "shopping.txt",
		`file.last_modified:{2024\-01\-01T00\:00\:00Z TO *}`:                  "Invoice EDF 2024.pdf,photos",
		`file.created:[2023\-01\-01T00\:00\:00Z TO 2023\-12\-31T00\:00\:00Z]`: "shopping.txt,beach.jpg",
		`(NOT milk)`:                                  "Invoice EDF 2024.pdf,beach.jpg,photos",
		`file.filename:beach OR content:milk`:         "shopping.txt,beach.jpg",
		`(file.filename:Invoice) AND (content:march)`: "Invoice EDF 2024.pdf",
		`(file.filename:Invoice) AND (content:milk)`:  "",
		`path.real:\/srv\/strata\/docs\/photos`:       "beach.jpg,photos",
		`meta.author:Chouka`:                          "",
		`elec*`:                                       "Invoice EDF 2024.pdf,shopping.txt",
		`*ectri*`:                                     "Invoice EDF 2024.pdf,shopping.txt",
		`photos`:                                      "photos",
		`(electricity) AND (NOT file.content_type:(application\/pdf))`: "shopping.txt",
		`*`:          "Invoice EDF 2024.pdf,shopping.txt,beach.jpg,photos",
		`"edf 2024"`: "Invoice EDF 2024.pdf",
	}
	for q, want := range cases {
		if got := strings.Join(matching(t, q), ","); got != want {
			t.Errorf("%s: got %q, want %q", q, got, want)
		}
	}
}

func TestParseErrors(t *testing.T) {
	for _, q := range []string{"", "(", "a AND", "file.size:[1 TO", `"open`, `trailing\`, "a)", strings.Repeat("(", 100) + "a" + strings.Repeat(")", 100)} {
		if _, err := Parse(q); err == nil {
			t.Errorf("%q: no error", q)
		}
	}
}

func TestNeedsContent(t *testing.T) {
	for q, want := range map[string]bool{
		"content:milk":                         true,
		"(content:milk) AND (file.filesize:1)": true,
		"milk":                                 false,
		"file.filename:a OR content:b":         false,
		"content:a OR content:b":               true,
	} {
		n, err := Parse(q)
		if err != nil {
			t.Fatal(err)
		}
		if NeedsContent(n) != want {
			t.Errorf("%s: %v", q, !want)
		}
	}
}

// sambaBody is the body Samba 4.22 sends (MDSSVC_ELASTIC_QUERY_TEMPLATE).
const sambaBody = `{
    "from": %FROM%,
    "size": 2,
    "_source": ["path.real"],
    "query": {
        "bool": {
            "filter": [ {
                "prefix": {
                    "path.real": "/srv/strata/docs/"
                }
            } ],
            "must": [ {
                "query_string": {
                    "query": "file.filename:*o* OR electricity",
                    "fields": ["file.filename", "content"]
                }
            } ]
        }
    }
}`

func TestEndpoint(t *testing.T) {
	calls := 0
	srv := &Server{
		Search: func(ctx context.Context, scope string, n Node, max int) ([]string, error) {
			calls++
			if scope != "/srv/strata/docs" {
				t.Errorf("scope %q", scope)
			}
			var out []string
			for _, it := range items {
				if strings.HasPrefix(it.Path, scope+"/") && Match(n, it, content) {
					out = append(out, it.Path)
				}
			}
			return out, nil
		},
		Allowed: func(remote string) bool { return remote != "10.0.0.1:1" },
	}
	get := func(from string) map[string]any {
		r := httptest.NewRequest("POST", "/strataos/_search", strings.NewReader(strings.Replace(sambaBody, "%FROM%", from, 1)))
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("status %d: %s", w.Code, w.Body)
		}
		if w.Header().Get("Content-Length") == "" {
			t.Fatal("no Content-Length")
		}
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	paths := func(m map[string]any) (int, []string) {
		h := m["hits"].(map[string]any)
		total := int(h["total"].(map[string]any)["value"].(float64))
		var ps []string
		for _, x := range h["hits"].([]any) {
			ps = append(ps, x.(map[string]any)["_source"].(map[string]any)["path"].(map[string]any)["real"].(string))
		}
		return total, ps
	}
	total, first := paths(get("0"))
	if total != 3 || len(first) != 2 {
		t.Fatalf("first page: %d %v", total, first)
	}
	total, second := paths(get("2"))
	if total != 3 || len(second) != 1 || second[0] == first[0] {
		t.Fatalf("second page: %d %v", total, second)
	}
	if calls != 1 {
		t.Fatalf("the pages of one query must come from one search: %d", calls)
	}
	if _, last := paths(get("4")); len(last) != 0 {
		t.Fatalf("past the end: %v", last)
	}

	// Refused clients, other indices, no scope, bad queries.
	for _, c := range []struct {
		remote, path, body string
		status             int
	}{
		{"10.0.0.1:1", "/strataos/_search", sambaBody, 403},
		{"127.0.0.1:5", "/other/_search", sambaBody, 404},
		{"127.0.0.1:5", "/strataos/_doc", sambaBody, 404},
		{"127.0.0.1:5", "/strataos/_search", `{"query":{"query_string":{"query":"a"}}}`, 400},
		{"127.0.0.1:5", "/strataos/_search", `{"query":{"bool":{"filter":[{"prefix":{"path.real":"/srv/"}}],"must":[{"query_string":{"query":"(("}}]}}}`, 400},
		{"127.0.0.1:5", "/strataos/_search", `not json`, 400},
	} {
		r := httptest.NewRequest("POST", c.path, strings.NewReader(strings.Replace(c.body, "%FROM%", "0", 1)))
		r.RemoteAddr = c.remote
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		if w.Code != c.status {
			t.Errorf("%s %s: %d, want %d (%s)", c.remote, c.path, w.Code, c.status, w.Body)
		}
	}
	srv.Enabled = func() bool { return false }
	r := httptest.NewRequest("POST", "/strataos/_search", strings.NewReader(strings.Replace(sambaBody, "%FROM%", "0", 1)))
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("turned off: %d", w.Code)
	}
}

const procNetTCP = `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:240E 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 1001 1 0 100 0 0 10 0
   1: 0100007F:D431 0100007F:240E 01 00000000:00000000 00:00000000 00000000     0        0 1002 1 0 20 4 30 10 -1
   2: 0100007F:D432 0100007F:240E 01 00000000:00000000 00:00000000 00000000  1000        0 1003 1 0 20 4 30 10 -1
   3: 0100007F:240E 0100007F:D431 01 00000000:00000000 00:00000000 00000000     0        0 1004 1 0 20 4 30 10 -1
`

func TestSocketOwner(t *testing.T) {
	for port, want := range map[uint16]int{0xD431: 0, 0xD432: 1000, 0xD433: -1} {
		uid, err := socketOwner(strings.NewReader(procNetTCP), netip.MustParseAddrPort("127.0.0.1:"+strconv.Itoa(int(port))))
		if want < 0 {
			if err == nil {
				t.Errorf("%d: found %d", port, uid)
			}
			continue
		}
		if err != nil || uid != want {
			t.Errorf("%d: %d %v, want %d", port, uid, err, want)
		}
	}
	if RootOnly("192.0.2.5:5555") || RootOnly("garbage") {
		t.Fatal("a remote address is never root")
	}
}

// Samba's Spotlight server queries with the effective uid of the connected
// account: its socket is accepted when the process is rpcd_mdssvc started
// by root, not when an account runs a copy of it, nor for another program.
func TestSambaSocket(t *testing.T) {
	dir := t.TempDir()
	oldProc, oldExe := ProcDir, MdssvcExe
	ProcDir, MdssvcExe = dir, "/usr/libexec/samba/rpcd_mdssvc"
	t.Cleanup(func() { ProcDir, MdssvcExe = oldProc, oldExe })
	proc := func(pid, exe, uids, sock string) {
		p := dir + "/" + pid
		if err := os.MkdirAll(p+"/fd", 0o755); err != nil {
			t.Fatal(err)
		}
		_ = os.Symlink(exe, p+"/exe")
		_ = os.WriteFile(p+"/status", []byte("Name:\trpcd_mdssvc\nUid:\t"+uids+"\nGid:\t0\t0\t0\t0\n"), 0o644)
		_ = os.Symlink("socket:["+sock+"]", p+"/fd/12")
	}
	proc("100", MdssvcExe, "0\t1000\t0\t1000", "555")       // root's worker, as alice now
	proc("200", MdssvcExe, "1000\t1000\t1000\t1000", "666") // alice's own copy
	proc("300", "/usr/bin/curl", "0\t0\t0\t0", "777")       // another program
	for inode, want := range map[string]bool{"555": true, "666": false, "777": false, "888": false, "0": false} {
		if got := sambaSocket(inode); got != want {
			t.Errorf("socket %s: %v, want %v", inode, got, want)
		}
	}
}
