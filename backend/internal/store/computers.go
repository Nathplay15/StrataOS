package store

import "time"

// ComputerProtection: the computers that back up to this NAS (what their
// desktop app reports), the restores asked from the NAS, and the alert
// when one has not backed up for a while.
type ComputerProtection struct {
	Computers        []*ComputerBackup  `json:"computers,omitempty"`
	ComputerRestores []*ComputerRestore `json:"computerRestores,omitempty"`
	// ComputerPlans: the backup plans the desktop apps follow (0.21), the
	// first one that names a user (or names nobody: everyone) applies.
	ComputerPlans []*ComputerPlan `json:"computerPlans,omitempty"`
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
	// Since 0.21 (apps of desktop 0.17).
	Plans    bool      `json:"plans,omitempty"`    // the app follows backup plans
	Restores bool      `json:"restores,omitempty"` // whole computer, dates, another computer's backup
	Plan     string    `json:"plan,omitempty"`     // ID of the plan the app follows
	PlanRev  string    `json:"planRev,omitempty"`  // its revision there
	Running  bool      `json:"running,omitempty"`
	Waiting  string    `json:"waiting,omitempty"` // paused, battery, window, nodest, signedout
	NextRun  time.Time `json:"nextRun,omitzero"`
	Failed   int       `json:"failed,omitempty"` // files not backed up in the last run
	Cloud    int       `json:"cloud,omitempty"`  // files in the cloud only, left out
	InUse    int       `json:"inUse,omitempty"`  // files kept open by another program
	EveryMin int       `json:"everyMin,omitempty"`
	KeepDays int       `json:"keepDays,omitempty"`
	// RunNow: "Back up now" asked on the NAS, given at the next report.
	RunNow bool `json:"runNow,omitempty"`
}

// ComputerPlan is a backup plan for the computers of some accounts: what
// to back up, when, how long to keep earlier versions, what to leave out.
type ComputerPlan struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Users and Groups it applies to (both empty: every account).
	Users  []string `json:"users,omitempty"`
	Groups []string `json:"groups,omitempty"`
	// Folders: documents, desktop, pictures, music, videos, downloads, or
	// "~/rel" (a folder of the home, on every system).
	Folders      []string `json:"folders"`
	Exclude      []string `json:"exclude,omitempty"`
	EveryMin     int      `json:"everyMin"`           // 15 … 1440
	FromHour     int      `json:"fromHour,omitempty"` // window (equal: any time)
	ToHour       int      `json:"toHour,omitempty"`
	KeepDays     int      `json:"keepDays"`               // earlier versions and deleted files
	KeepVersions int      `json:"keepVersions,omitempty"` // per file at most (0: no limit)
	OnBattery    bool     `json:"onBattery,omitempty"`
	// Locked: the computer's user cannot turn the backup off, pause it,
	// change these settings or remove these folders.
	Locked bool `json:"locked,omitempty"`
	// CreateFolder: an account without a private shared folder gets one
	// for its computers' backups.
	CreateFolder bool `json:"createFolder,omitempty"`
	// Rev changes with every change (the computers report the one they follow).
	Rev string `json:"rev,omitempty"`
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
	// Since 0.21: Source is the folder of another computer's backup Path
	// is in (its files go to this computer); At: as it was then.
	Source string    `json:"source,omitempty"`
	From   string    `json:"from,omitempty"` // name of that computer
	At     time.Time `json:"at,omitzero"`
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
