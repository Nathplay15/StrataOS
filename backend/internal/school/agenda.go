package school

import (
	"strings"
	"time"

	"strataos/internal/agenda"
)

// The school events go into the Agenda app: one calendar per child, one
// object per event named after it, so that a later change replaces it.

// AgendaPrefix starts the names of the objects the school app writes in a
// child's calendar (the others, added in the Agenda, are left alone).
const AgendaPrefix = "school-"

// AgendaObject is the object name of an event in the child's calendar.
func AgendaObject(eid string) string { return AgendaPrefix + eid + ".ics" }

// Labels are the words added to the copy in the Agenda, in the language of
// the NAS.
type Labels struct {
	Bring    string // "To bring"
	Slip     string // "Permission slip to sign"
	Signed   string // "Permission slip signed"
	Category map[string]string
}

// remindEvening is the reminder the evening before, at 18:00, in minutes
// before the start.
func remindEvening(start string) int {
	m := 6 * 60
	if ValidClock(start) {
		h, _ := time.Parse("15:04", start)
		m += h.Hour()*60 + h.Minute()
	}
	return m
}

// AgendaEvent is the event as the Agenda app keeps it.
func (e *Event) AgendaEvent(child string, l Labels, loc *time.Location) agenda.Event {
	title := e.Title
	if k := l.Category[e.Kind]; k != "" && e.Kind != "event" {
		title = k + " · " + title
	}
	if child != "" {
		title = child + ": " + title
	}
	var notes []string
	if e.Notes != "" {
		notes = append(notes, e.Notes)
	}
	if e.Bring != "" {
		notes = append(notes, l.Bring+": "+e.Bring)
	}
	if e.Slip {
		if e.Signed {
			notes = append(notes, l.Signed)
		} else {
			notes = append(notes, l.Slip)
		}
	}
	ev := agenda.Event{UID: AgendaPrefix + e.ID + "@strataos", Title: title, Location: e.Place, Notes: strings.Join(notes, "\n\n")}
	if e.Start == "" {
		ev.AllDay, ev.Start, ev.End = true, e.Day, e.LastDay()
	} else {
		start, _ := time.ParseInLocation("2006-01-02 15:04", e.Day+" "+e.Start, loc)
		var end time.Time
		if e.End != "" {
			end, _ = time.ParseInLocation("2006-01-02 15:04", e.LastDay()+" "+e.End, loc)
		} else {
			end, _ = time.ParseInLocation("2006-01-02 15:04", e.LastDay()+" "+e.Start, loc)
			end = end.Add(time.Hour)
		}
		if !end.After(start) {
			end = start.Add(time.Hour)
		}
		ev.Start, ev.End = start.Format(time.RFC3339), end.Format(time.RFC3339)
	}
	if e.Remind {
		ev.Reminders = []int{remindEvening(e.Start)}
	}
	return ev
}
