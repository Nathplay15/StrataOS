package store

import (
	"slices"
	"time"
)

// Agenda is the Agenda & Contacts app (api/h_agenda.go): whether it is on,
// and the calendars besides each account's own (the shared "Family" one,
// and those the accounts create). Their events are files under
// <dataDir>/agenda/calendars/<id>/, served over CalDAV too.
type Agenda struct {
	// Off: an administrator turned the app off (on by default: it costs
	// nothing at rest).
	Off       bool              `json:"off,omitempty"`
	Calendars []*AgendaCalendar `json:"calendars,omitempty"`
}

// AgendaCalendar is one calendar of the app.
type AgendaCalendar struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color,omitempty"`
	// Owner manages it; "" for the family calendar (administrators manage it).
	Owner string `json:"owner,omitempty"`
	// Who else sees it and writes in it: everyone, accounts, groups.
	Everyone bool     `json:"everyone,omitempty"`
	Users    []string `json:"users,omitempty"`
	Groups   []string `json:"groups,omitempty"`
	// AppOnly: kept by another app of its owner (School): the others see
	// it but do not write in it.
	AppOnly bool `json:"appOnly,omitempty"`
	// Muted: accounts that do not want its reminders.
	Muted   []string  `json:"muted,omitempty"`
	Created time.Time `json:"created"`
}

// AgendaFamilyID names the family calendar, made on first use.
const AgendaFamilyID = "family"

// Reaches tells whether user (in groups) sees the calendar.
func (c *AgendaCalendar) Reaches(user string, groups []string) bool {
	if c.Owner == user || c.Everyone || slices.Contains(c.Users, user) {
		return true
	}
	for _, g := range groups {
		if slices.Contains(c.Groups, g) {
			return true
		}
	}
	return false
}

// AgendaCalendar returns a calendar by id, or nil.
func (st *State) AgendaCalendar(id string) *AgendaCalendar {
	for _, c := range st.Agenda.Calendars {
		if c.ID == id {
			return c
		}
	}
	return nil
}
