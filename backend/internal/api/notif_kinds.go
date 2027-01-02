package api

import (
	"fmt"
	"slices"
)

// notifKinds are the kinds of NAS notifications (notifKindOf), in the order
// of the switches of Control Panel › Notifications.
var notifKinds = []string{"storage", "backup", "security", "update", "docker", "vm", "surveillance", "network", "power", "report", "system"}

// validNotifKinds checks the kinds turned off (Settings.NotifyKindsOff).
func validNotifKinds(off []string) error {
	if len(off) > len(notifKinds) {
		return badRequest("invalid request")
	}
	for _, k := range off {
		if !slices.Contains(notifKinds, k) {
			return badRequest(fmt.Sprintf("unknown notification kind %q", k))
		}
	}
	return nil
}

// kindHeldBack tells whether a notification is dropped because its kind is
// off: neither the bell nor any channel gets it. The problem itself stays on
// the Overview and in Logs. Level "" is an explicit send (the test button)
// and always goes, except the scheduled reports, which are the kind "report".
func kindHeldBack(off []string, kind, level string) bool {
	return (level != "" || kind == "report") && slices.Contains(off, kind)
}
