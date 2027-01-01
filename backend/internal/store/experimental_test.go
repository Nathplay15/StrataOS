package store

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// An install upgraded to 0.27 that already used an experimental feature
// keeps it: the setting is turned on once, and only then. One that used
// none, and a NAS not set up yet, stay off.
func TestMigrateExperimental(t *testing.T) {
	const admin = `"users":[{"username":"admin","role":"admin"}]`
	for _, tc := range []struct {
		name  string
		state string // state.json as 0.26 wrote it
		macOS bool
		want  []string
		on    bool
	}{
		{"nothing experimental", `{` + admin + `}`, false, nil, false},
		{"not set up yet", `{"hdmi":{"apps":{"android":true}}}`, false, nil, false},
		{"android apps on the TV", `{` + admin + `,"hdmi":{"apps":{"android":true}}}`, false, []string{ExpAndroid}, true},
		{"chatgpt provider", `{` + admin + `,"settings":{"assistantProviders":[{"id":"p1","name":"ChatGPT","kind":"chatgpt","chatgptRefresh":"r"}]}}`, false, []string{ExpChatGPT}, true},
		{"chatgpt of 0.15.5", `{` + admin + `,"settings":{"assistantProvider":"chatgpt","assistantModel":"m","chatgptRefresh":"r"}}`, false, []string{ExpChatGPT}, true},
		{"btrfs raid 6", `{` + admin + `,"volumes":[{"id":"v","name":"v","fsType":"btrfs","profile":"raid6"}]}`, false, []string{ExpRAID56}, true},
		{"btrfs raid 1", `{` + admin + `,"volumes":[{"id":"v","name":"v","fsType":"btrfs","profile":"raid1"}]}`, false, nil, false},
		{"macOS images", `{` + admin + `}`, true, []string{ExpMacOS}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(tc.state), 0o600); err != nil {
				t.Fatal(err)
			}
			s, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			found, err := s.MigrateExperimental(tc.macOS)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(found, tc.want) {
				t.Errorf("found %v, want %v", found, tc.want)
			}
			s.Read(func(st *State) {
				if st.UI.Experimental != tc.on {
					t.Errorf("experimental %v, want %v", st.UI.Experimental, tc.on)
				}
			})
			// Saved, and never looked at again: an administrator who turns
			// it off afterwards keeps it off across restarts.
			_ = s.Update(func(st *State) error { st.UI.Experimental = false; return nil })
			s2, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			again, _ := s2.MigrateExperimental(true)
			s2.Read(func(st *State) {
				setUp := len(st.Users) > 0
				if st.UI.ExperimentalChecked != setUp {
					t.Errorf("checked %v on a NAS set up %v", st.UI.ExperimentalChecked, setUp)
				}
				if setUp && (st.UI.Experimental || again != nil) {
					t.Errorf("looked again after the first start: %v %v", st.UI.Experimental, again)
				}
			})
		})
	}
}
