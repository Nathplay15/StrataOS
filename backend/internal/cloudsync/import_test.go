package cloudsync

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"strataos/internal/store"
)

// An import from Dropbox (migration assistant) runs "rclone copy" from the
// cloud with --ignore-existing: download only, nothing deleted or replaced,
// whatever the task asked for; running it again resumes.
func TestDropboxImportFakeRclone(t *testing.T) {
	bin := t.TempDir()
	log := filepath.Join(t.TempDir(), "calls")
	script := "#!/bin/sh\necho \"$@\" >> " + log + "\n" +
		`case "$1" in copy) echo "Transferred:   1.000 MiB / 2.000 MiB, 50%, 1 MiB/s, ETA 1s"; mkdir -p "$3"; echo photo > "$3/a.jpg";; esac` + "\n"
	if err := os.WriteFile(filepath.Join(bin, "rclone"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	old := Dir
	Dir = t.TempDir()
	t.Cleanup(func() { Dir = old })
	dest := filepath.Join(t.TempDir(), "Dropbox")
	task := store.CloudSync{ID: "imp1", Name: "Dropbox", Provider: "dropbox", Import: true, Direction: "upload", Mirror: true,
		Params:  map[string]string{"client_id": "abcd1234efgh567"},
		Secrets: map[string]string{"token": `{"access_token":"x","refresh_token":"r","token_type":"bearer"}`}, LocalPath: "/srv/strata/main/Dropbox", RemotePath: "Photos"}
	bad := task
	bad.Params = map[string]string{"client_id": "abc 123 = x"}
	if err := Validate(&bad); err == nil {
		t.Fatal("bad app key accepted")
	}
	if err := Validate(&task); err != nil {
		t.Fatal(err)
	}
	if task.Direction != "download" || task.Mirror {
		t.Fatalf("import not forced to a one-way copy: %+v", task)
	}
	task.LocalPath = dest
	var pct []float64
	for range 2 {
		if _, err := Run(context.Background(), task, Progress{Set: func(p float64) { pct = append(pct, p) }, Log: func(string, ...any) {}}); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(log)
	calls := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(calls) != 2 {
		t.Fatalf("calls: %q", calls)
	}
	for _, c := range calls {
		if !strings.HasPrefix(c, "copy strata:Photos "+dest) || !strings.Contains(c, "--ignore-existing") || strings.Contains(c, " sync ") {
			t.Fatalf("rclone call: %s", c)
		}
	}
	if len(pct) == 0 || pct[0] != 50 {
		t.Fatalf("progress: %v", pct)
	}
	conf, _ := os.ReadFile(filepath.Join(Dir, "imp1.conf"))
	// The app key of a sign-in of the migration assistant (PKCE): rclone
	// renews the token with it.
	if !strings.Contains(string(conf), "type = dropbox") || !strings.Contains(string(conf), "client_id = abcd1234efgh567\n") {
		t.Fatalf("config: %s", conf)
	}
}
