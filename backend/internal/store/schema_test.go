package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeState(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Every layout version has its step: a NAS skipping versions runs them all.
func TestMigrationsMatchSchema(t *testing.T) {
	if len(migrations) != schema {
		t.Fatalf("%d migration steps for layout %d: add the step of the new layout", len(migrations), schema)
	}
}

func TestMigrateStateRunsStepsInOrder(t *testing.T) {
	var order []int
	steps := make([]func(*State), 4)
	for i := range steps {
		steps[i] = func(*State) { order = append(order, i) }
	}
	for _, c := range []struct {
		from int
		want string
	}{{0, "[0 1 2 3]"}, {2, "[2 3]"}, {4, "[]"}, {-1, "[0 1 2 3]"}} {
		order = nil
		st := &State{Schema: c.from}
		migrateState(st, c.from, steps)
		if got := fmt.Sprint(order); got != c.want && !(c.want == "[]" && order == nil) {
			t.Errorf("from %d: steps %s, want %s", c.from, got, c.want)
		}
		if st.Schema != 4 {
			t.Errorf("from %d: schema %d after migration, want 4", c.from, st.Schema)
		}
	}
}

// An older state is migrated, saved with the current layout, and a copy of
// it as it was is kept for going back.
func TestOpenMigratesOlderState(t *testing.T) {
	dir := t.TempDir()
	old := `{"users":[{"username":"admin"}],"settings":{}}`
	writeState(t, dir, "state.json", old)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.st.Schema != schema {
		t.Errorf("schema %d after Open, want %d", s.st.Schema, schema)
	}
	if got := readFile(t, filepath.Join(dir, "state.json.schema0")); got != old {
		t.Errorf("copy before migration = %q, want the file as it was", got)
	}
	if err := s.Update(func(*State) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if v, _ := stateSchema([]byte(readFile(t, filepath.Join(dir, "state.json")))); v != schema {
		t.Errorf("saved with layout %d, want %d", v, schema)
	}
	// A current state is not copied again.
	if err := os.Remove(filepath.Join(dir, "state.json.schema0")); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir); err != nil {
		t.Fatal(err)
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "state.json.schema*")); len(m) != 0 {
		t.Errorf("copies made for a current state: %v", m)
	}
}

// A state of a newer layout is refused with a clear error and left as it is.
func TestOpenRefusesNewerState(t *testing.T) {
	dir := t.TempDir()
	newer := fmt.Sprintf(`{"schema":%d,"users":[{"username":"admin"}],"futureThing":{"x":1}}`, schema+1)
	writeState(t, dir, "state.json", newer)
	_, err := Open(dir)
	var ne *NewerStateError
	if !errors.As(err, &ne) || ne.Found != schema+1 || ne.Support != schema {
		t.Fatalf("Open = %v, want a NewerStateError", err)
	}
	if !strings.Contains(err.Error(), "newer version of StrataOS") {
		t.Errorf("message %q does not say why", err)
	}
	if got := readFile(t, filepath.Join(dir, "state.json")); got != newer {
		t.Errorf("state.json changed: %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "state.json.prev")); err == nil {
		t.Error("state.json.prev written from a newer state")
	}
}

// Back on an older version after an upgrade (rollback, restore point): the
// copy of its layout kept by the upgrade is used, the newer state kept aside.
func TestOpenNewerStateFallsBackToLayoutCopy(t *testing.T) {
	dir := t.TempDir()
	mine := fmt.Sprintf(`{"schema":%d,"users":[{"username":"before"}]}`, schema)
	newer := fmt.Sprintf(`{"schema":%d,"users":[{"username":"after"}]}`, schema+1)
	writeState(t, dir, "state.json", newer)
	writeState(t, dir, fmt.Sprintf("state.json.schema%d", schema), mine)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.st.User("before") == nil || s.st.User("after") != nil {
		t.Errorf("users %v: want the copy of this layout", s.st.Users)
	}
	if got := readFile(t, filepath.Join(dir, fmt.Sprintf("state.json.schema%d", schema+1))); got != newer {
		t.Errorf("newer state not kept aside: %q", got)
	}
	var warned bool
	for _, e := range s.st.Events {
		warned = warned || (e.Level == "warning" && strings.Contains(e.Message, "newer version"))
	}
	if !warned {
		t.Error("no event tells the administrator")
	}
	// A copy of another layout is not used.
	dir2 := t.TempDir()
	writeState(t, dir2, "state.json", newer)
	writeState(t, dir2, fmt.Sprintf("state.json.schema%d", schema), newer)
	if _, err := Open(dir2); !errors.As(err, new(*NewerStateError)) {
		t.Errorf("Open with a mislabelled copy = %v, want a NewerStateError", err)
	}
}

// A damaged state.json whose last good copy is newer is refused too.
func TestOpenDamagedStateNewerPrev(t *testing.T) {
	dir := t.TempDir()
	writeState(t, dir, "state.json", `{"users":[`)
	b, _ := json.Marshal(map[string]any{"schema": schema + 1})
	writeState(t, dir, "state.json.prev", string(b))
	if _, err := Open(dir); !errors.As(err, new(*NewerStateError)) {
		t.Errorf("Open = %v, want a NewerStateError", err)
	}
}
