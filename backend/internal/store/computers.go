package store

import "time"

// ComputerProtection: the computers that back up to this NAS (what their
// desktop app reports), the restores asked from the NAS, and the alert
// when one has not backed up for a while.
type ComputerProtection struct {
	Computers        []*ComputerBackup  `json:"computers,omitempty"`
	ComputerRestores []*ComputerRestore `json:"computerRestores,omitempty"`
	// ComputerAlertDays: alert when a computer has not backed up for that
	// many days (0: 7; -1: never).
	ComputerAlertDays int `json:"computerAlertDays,omitempty"`
	// TMAlerted: the Time Machine backups (share path + bundle) already
	// alerted for their current gap.
	TMAlerted []string `json:"tmAlerted,omitempty"`
	// SystemBackup: the scheduled system backup for a bare-metal restore.
	SystemBackup SystemBackupPlan `json:"systemBackup,omitzero"`
}

// DefaultComputerAlertDays is the default delay of the "not backed up" alert.
const DefaultComputerAlertDays = 7

// AlertDays is the delay of the alert in days (0: off).
func (c ComputerProtection) AlertDays() int {
	switch {
	case c.ComputerAlertDays < 0:
		return 0
	case c.ComputerAlertDays == 0:
		return DefaultComputerAlertDays
	}
	return c.ComputerAlertDays
}

// ComputerBackup is the last report of the desktop app of a computer about
// its backup to this NAS.
type ComputerBackup struct {
	User     string    `json:"user"`
	Device   string    `json:"device"` // ID of the paired device
	Name     string    `json:"name"`   // the computer's name
	OS       string    `json:"os,omitempty"`
	App      string    `json:"app,omitempty"`
	Dest     string    `json:"dest"`              // its folder on the NAS
	Folders  []string  `json:"folders,omitempty"` // names of the backed-up folders
	Enabled  bool      `json:"enabled"`
	Paused   bool      `json:"paused,omitempty"`
	LastRun  time.Time `json:"lastRun,omitzero"`
	LastOK   time.Time `json:"lastOk,omitzero"`
	Error    string    `json:"error,omitempty"`
	Files    int       `json:"files"`
	Bytes    int64     `json:"bytes"`
	Restore  bool      `json:"restore,omitempty"` // the app restores files asked from the NAS
	Reported time.Time `json:"reported"`
	Alerted  bool      `json:"alerted,omitempty"` // the "not backed up" alert went for this gap
}

// ComputerRestore is a file the NAS asked a computer to restore.
type ComputerRestore struct {
	ID      string    `json:"id"`
	User    string    `json:"user"`
	Device  string    `json:"device"`
	Path    string    `json:"path"` // the copy on the NAS, inside the computer's folder
	By      string    `json:"by"`
	Created time.Time `json:"created"`
	// Status: pending (waiting for the computer), sent (the app has it),
	// done, failed.
	Status  string    `json:"status"`
	Message string    `json:"message,omitempty"`
	Done    time.Time `json:"done,omitzero"`
}

// SystemBackupPlan: the system backup made on a schedule, kept on a data
// volume (and, when Offsite names a backup task, copied with it).
type SystemBackupPlan struct {
	Enabled bool   `json:"enabled,omitempty"`
	Folder  string `json:"folder,omitempty"`
	Cron    string `json:"cron,omitempty"`
	Keep    int    `json:"keep,omitempty"`    // backups kept (0: 2)
	Offsite string `json:"offsite,omitempty"` // ID of the backup task that also copies it
}
