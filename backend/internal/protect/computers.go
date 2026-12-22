package protect

import "time"

// Health of a computer's backup, as the Computers page shows it.
const (
	ComputerOK      = "ok"      // backed up recently
	ComputerLate    = "late"    // no backup for longer than the alert delay
	ComputerFailing = "failing" // the last run failed (but not late yet)
	ComputerOff     = "off"     // the backup is turned off or paused on the computer
	ComputerNever   = "never"   // never backed up
)

// ComputerHealth tells where a computer's backup stands. alertDays 0: no
// delay is "late" (the alert is off), the last success only says ok.
func ComputerHealth(lastOK time.Time, lastErr string, enabled, paused bool, alertDays int, now time.Time) string {
	switch {
	case !enabled || paused:
		if lastOK.IsZero() {
			return ComputerOff
		}
		if alertDays > 0 && now.Sub(lastOK) > time.Duration(alertDays)*24*time.Hour {
			return ComputerLate
		}
		return ComputerOff
	case lastOK.IsZero():
		if lastErr != "" {
			return ComputerFailing
		}
		return ComputerNever
	case alertDays > 0 && now.Sub(lastOK) > time.Duration(alertDays)*24*time.Hour:
		return ComputerLate
	case lastErr != "":
		return ComputerFailing
	}
	return ComputerOK
}

// TimeMachineHealth: a Mac's Time Machine backup, known only by the date of
// its last snapshot in the bundle.
func TimeMachineHealth(last time.Time, alertDays int, now time.Time) string {
	switch {
	case last.IsZero():
		return ComputerNever
	case alertDays > 0 && now.Sub(last) > time.Duration(alertDays)*24*time.Hour:
		return ComputerLate
	}
	return ComputerOK
}

// NeedsAlert tells whether a late computer should be alerted now: once per
// gap (alerted is reset by the next successful backup). A computer that
// never backed up is not alerted: it was only just set up, or it never
// will be, and the page says so.
func NeedsAlert(health string, alerted bool) bool {
	return health == ComputerLate && !alerted
}
