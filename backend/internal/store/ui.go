package store

// Interface levels (State.UI.Level).
const (
	UILevelSimple   = "simple"
	UILevelAdvanced = "advanced"
)

// UIState holds the choices of the web interface that are the same for
// everyone on this NAS. A NAS set up before 0.16 has none: it keeps every
// feature in sight (advanced level) and no getting-started list.
type UIState struct {
	// Level: "simple" hides the expert features nobody uses yet (Docker,
	// virtual machines, RAID, ZFS…); "advanced" shows everything. "" (set up
	// before the levels existed) is advanced.
	Level string `json:"level,omitempty"`
	// Start: the getting-started list of the Overview, "show" from the
	// first-run wizard until an administrator hides it ("hidden"); "": never
	// shown (a NAS set up before it existed).
	Start string `json:"start,omitempty"`
	// StartSkipped: the optional steps of that list an administrator said
	// are not for this home ("phoneApp", "usbCopy", "remoteAccess"…).
	StartSkipped []string `json:"startSkipped,omitempty"`
	// Experimental: the features that are not finished yet are offered
	// (experimental.go: Android apps on the TV, macOS virtual machines, the
	// ChatGPT account sign-in of the assistant, Btrfs RAID 5 and 6). Off by
	// default (0.27): they are out of the menus and their API refuses.
	Experimental bool `json:"experimental,omitempty"`
	// ExperimentalChecked: the setup of a new NAS, or the first start of
	// 0.27 on an older one, already looked whether one of them was in use
	// (MigrateExperimental). Never looked at again, so the choice of an
	// administrator stays.
	ExperimentalChecked bool `json:"experimentalChecked,omitempty"`
}

// Advanced reports whether every feature is shown.
func (u UIState) Advanced() bool { return u.Level != UILevelSimple }
