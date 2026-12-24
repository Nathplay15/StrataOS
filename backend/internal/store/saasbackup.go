package store

import "time"

// SaaSAccount is a Microsoft 365 or Google account (or a whole business
// tenant) whose mail, contacts, calendars and files the NAS backs up
// (internal/saasbackup). Its secrets (refresh token, app secret, service
// account key) are never kept in clear here: Sealed holds them encrypted
// with a key of this NAS (saasbackup.Seal).
type SaaSAccount struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Provider: microsoft | google. Mode: "user" (one account that signs in)
	// or "org" (every chosen user of a business tenant: Microsoft app with
	// its own secret, Google Workspace service account).
	Provider string `json:"provider"`
	Mode     string `json:"mode"`
	// ClientID: the app the owner registered at Microsoft or Google
	// (StrataOS ships no client of its own). TenantID: the Microsoft
	// directory ("consumers", "organizations", "common" or the tenant id).
	ClientID string `json:"clientId,omitempty"`
	TenantID string `json:"tenantId,omitempty"`
	// Admin: the Google Workspace administrator the service account acts
	// as to list the users. ServiceEmail: the service account (display).
	Admin        string `json:"admin,omitempty"`
	ServiceEmail string `json:"serviceEmail,omitempty"`
	// Sealed: the encrypted secrets (base64).
	Sealed string `json:"sealed,omitempty"`
	// Email: the signed-in account (mode user).
	Email string `json:"email,omitempty"`
	// Users: the users backed up (mode org); AllUsers adds new ones by itself.
	Users    []SaaSUser `json:"users,omitempty"`
	AllUsers bool       `json:"allUsers,omitempty"`
	// Data: what is backed up: mail, contacts, calendars, files.
	Data []string `json:"data"`
	// Folder: where the current copy lives (a folder of a volume).
	// Datastore: when set, each run ends with a versioned, deduplicated
	// snapshot of Folder in this datastore; otherwise the previous versions
	// of changed and deleted items are kept KeepDays days in Folder/.versions.
	Folder    string `json:"folder"`
	Datastore string `json:"datastore,omitempty"`
	KeepDays  int    `json:"keepDays,omitempty"`
	// WriteBack: the account was connected with the extra permission to put
	// files (and Gmail messages) back into it.
	WriteBack bool          `json:"writeBack,omitempty"`
	Cron      string        `json:"cron"`
	Enabled   bool          `json:"enabled"`
	CreatedAt time.Time     `json:"createdAt"`
	History   []ScheduleRun `json:"history"`
	// LastOK: end of the last successful run (the "current copy" point).
	LastOK time.Time `json:"lastOk,omitzero"`
	// Reconnect: the provider refused the sign-in (revoked, expired): the
	// account must be connected again.
	Reconnect bool `json:"reconnect,omitempty"`
}

// SaaSUser is one user of a business tenant.
type SaaSUser struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name,omitempty"`
}

func (st *State) SaaSAccount(id string) *SaaSAccount {
	for _, a := range st.SaaSAccounts {
		if a.ID == id {
			return a
		}
	}
	return nil
}
