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
}

// Advanced reports whether every feature is shown.
func (u UIState) Advanced() bool { return u.Level != UILevelSimple }
