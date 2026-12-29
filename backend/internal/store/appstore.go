package store

import "slices"

// AppStore is the state of StrataOS's own apps in the App Center
// (api/h_appstore.go). An app is installed unless listed in Removed, so a
// NAS upgraded from a version without this record keeps every app it had;
// a new NAS gets its starter set at the setup wizard (the others are
// listed in Removed). An installed app may also be turned off (disabled):
// the apps with their own switch keep it in their settings (NotesApp.Off…),
// the others are listed in Disabled.
type AppStore struct {
	// Removed: the apps not installed (ids of the interface).
	Removed []string `json:"removed,omitempty"`
	// Disabled: installed apps turned off that have no switch of their own.
	Disabled []string `json:"disabled,omitempty"`
}

// Installed tells whether an app is installed.
func (a *AppStore) Installed(id string) bool { return !slices.Contains(a.Removed, id) }

// SetInstalled installs or removes an app (installing also turns it on).
func (a *AppStore) SetInstalled(id string, on bool) {
	a.Removed = setMember(a.Removed, id, !on)
	if on {
		a.Disabled = setMember(a.Disabled, id, false)
	}
}

// IsDisabled tells whether an app without a switch of its own is turned off.
func (a *AppStore) IsDisabled(id string) bool { return slices.Contains(a.Disabled, id) }

// SetDisabled turns an app without a switch of its own off or on.
func (a *AppStore) SetDisabled(id string, off bool) { a.Disabled = setMember(a.Disabled, id, off) }

// setMember adds or removes id from a sorted list (nil when empty).
func setMember(list []string, id string, in bool) []string {
	i := slices.Index(list, id)
	switch {
	case in && i < 0:
		list = append(list, id)
		slices.Sort(list)
	case !in && i >= 0:
		list = slices.Delete(list, i, i+1)
	}
	if len(list) == 0 {
		return nil
	}
	return list
}
