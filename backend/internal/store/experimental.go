package store

// Experimental features (0.27): what is not finished yet is hidden until an
// administrator turns on Settings → Experimental features (UIState.Experimental).
// The ids are the ones of the interface and of the API answers.
const (
	// ExpAndroid: Android apps (Waydroid) on the TV plugged into the NAS.
	ExpAndroid = "android"
	// ExpMacOS: macOS virtual machines (OpenCore).
	ExpMacOS = "macos"
	// ExpChatGPT: a ChatGPT account as the assistant's provider (it uses the
	// client of OpenAI's Codex tool, which OpenAI may block).
	ExpChatGPT = "chatgpt"
	// ExpRAID56: Btrfs volumes on RAID 5 or RAID 6 (not safe yet upstream).
	ExpRAID56 = "raid56"
)

// ExperimentalActive lists the experimental features that are turned on and
// keep running: the setting cannot be turned off before they are.
func (st *State) ExperimentalActive() []string {
	var out []string
	if st.HDMI.Apps.Android {
		out = append(out, ExpAndroid)
	}
	chatgpt := st.Settings.AssistantProvider == "chatgpt" && st.Settings.ChatGPTRefresh != ""
	for _, p := range st.Settings.AssistantProviders {
		if p.Kind == "chatgpt" {
			chatgpt = true
		}
	}
	if chatgpt {
		out = append(out, ExpChatGPT)
	}
	return out
}

// ExperimentalInUse lists every experimental feature this configuration
// uses: the active ones, and Btrfs volumes made on RAID 5 or 6 (they keep
// working whatever the setting; only making new ones is refused).
func (st *State) ExperimentalInUse() []string {
	out := st.ExperimentalActive()
	for _, v := range st.Volumes {
		if v != nil && (v.Profile == "raid5" || v.Profile == "raid6") {
			out = append(out, ExpRAID56)
			break
		}
	}
	return out
}

// MigrateExperimental runs once on a NAS set up before 0.27: if it already
// uses an experimental feature, the setting is turned on so that nothing it
// uses disappears. macOS: the NAS holds macOS images (its virtual machines
// are outside the state). Returns the features found.
func (s *Store) MigrateExperimental(macOS bool) ([]string, error) {
	need := false
	s.Read(func(st *State) { need = !st.UI.ExperimentalChecked && len(st.Users) > 0 })
	if !need {
		return nil, nil
	}
	var found []string
	err := s.Update(func(st *State) error {
		found = st.migrateExperimental(macOS)
		return nil
	})
	return found, err
}

func (st *State) migrateExperimental(macOS bool) []string {
	// Not set up yet: the setup marks it checked (h_auth.go).
	if st.UI.ExperimentalChecked || len(st.Users) == 0 {
		return nil
	}
	st.UI.ExperimentalChecked = true
	found := st.ExperimentalInUse()
	if macOS {
		found = append(found, ExpMacOS)
	}
	if len(found) > 0 {
		st.UI.Experimental = true
	}
	return found
}
