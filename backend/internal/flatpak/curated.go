package flatpak

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Curated is one app of the list StrataOS proposes for the TV: usable
// from a sofa (with the remote, a gamepad, or at least a keyboard), on
// Flathub, chosen by hand. Simple mode installs nothing else.
type Curated struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Shelf: video, music, games or web (the settings group them so).
	Shelf string `json:"shelf"`
	// License: its SPDX expression on Flathub (LicenseRef-proprietary for
	// closed-source apps); AppStream's, when present, is shown instead.
	License string `json:"license"`
	// Remote: the TV remote is enough; otherwise a keyboard and a mouse
	// help (the interface says so).
	Remote bool `json:"remote,omitempty"`
	// Gamepad: played with a gamepad.
	Gamepad bool `json:"gamepad,omitempty"`
	// Kids: suitable for a kids profile (an administrator may then put it
	// in a child's apps; the others never reach a kids profile).
	Kids bool `json:"kids,omitempty"`
	// Keys: the keyboard map the remote's keys use inside it ("kodi",
	// "retroarch"; "" the usual arrows, Enter and Escape).
	Keys string `json:"keys,omitempty"`
	// Color and Text: the tile drawn for it on the TV (no logo is shipped).
	Color string `json:"color"`
	Text  string `json:"text"`
}

// Shelves are the groups of the curated list, in order.
var Shelves = []string{"video", "music", "games", "web"}

// KeyMaps are the keyboard maps a curated app may name.
var KeyMaps = []string{"", "kodi", "retroarch"}

//go:embed curated.json
var curatedJSON []byte

var colorRe = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

var curated []Curated

// List is the curated list (validated by the tests).
func List() []Curated {
	if curated == nil {
		c, err := parseCurated(curatedJSON)
		if err != nil {
			panic(err)
		}
		curated = c
	}
	return curated
}

func parseCurated(b []byte) ([]Curated, error) {
	var f struct {
		Apps []Curated `json:"apps"`
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("Flathub list: %w", err)
	}
	if len(f.Apps) == 0 {
		return nil, errors.New("Flathub list: empty")
	}
	seen := map[string]bool{}
	for _, a := range f.Apps {
		switch {
		case !ValidID(a.ID) || seen[a.ID]:
			return nil, fmt.Errorf("Flathub list: invalid or duplicate id %q", a.ID)
		case strings.TrimSpace(a.Name) == "" || len(a.Name) > 40:
			return nil, fmt.Errorf("Flathub list: %s: invalid name", a.ID)
		case !slices.Contains(Shelves, a.Shelf):
			return nil, fmt.Errorf("Flathub list: %s: unknown shelf %q", a.ID, a.Shelf)
		case a.License == "":
			return nil, fmt.Errorf("Flathub list: %s: no license", a.ID)
		case !slices.Contains(KeyMaps, a.Keys):
			return nil, fmt.Errorf("Flathub list: %s: unknown keys %q", a.ID, a.Keys)
		case !colorRe.MatchString(a.Color) || !colorRe.MatchString(a.Text):
			return nil, fmt.Errorf("Flathub list: %s: invalid colours", a.ID)
		}
		seen[a.ID] = true
	}
	return f.Apps, nil
}

// Find returns the curated app with this id (nil if it is not curated).
func Find(id string) *Curated {
	for i, a := range List() {
		if a.ID == id {
			return &List()[i]
		}
	}
	return nil
}

// Proprietary reports whether an SPDX license expression is closed
// source (Flathub writes LicenseRef-proprietary, sometimes with the
// address of the terms after "=").
func Proprietary(license string) bool {
	l := strings.ToLower(license)
	return strings.Contains(l, "licenseref-proprietary") || l == "proprietary"
}

// KidsOK: the app may be in a kids profile's apps.
func KidsOK(id string) bool {
	c := Find(id)
	return c != nil && c.Kids
}
