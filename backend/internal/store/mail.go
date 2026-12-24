package store

// Mail is the built-in mail server (internal/mail): Postfix, Dovecot and
// rspamd from Debian, the NAS accounts as mailboxes.
type Mail struct {
	Enabled bool `json:"enabled"`
	// Hostname: the name of the server in the DNS (MX target, TLS name),
	// e.g. mail.example.com.
	Hostname string       `json:"hostname"`
	Domains  []MailDomain `json:"domains"`
	// Accounts: the NAS accounts that have a mailbox (name@each domain).
	Accounts []MailAccount `json:"accounts"`
	Aliases  []MailAlias   `json:"aliases"`
	// Postmaster: the account receiving postmaster@ and abuse@ of every
	// domain ("" = the first administrator with a mailbox).
	Postmaster string `json:"postmaster,omitempty"`
	// Volume: mount point of the volume holding the mail (in its
	// .strata-mail folder); "" = the first data volume.
	Volume string `json:"volume,omitempty"`
	// QuotaMB: default size of a mailbox (0 = no limit).
	QuotaMB int `json:"quotaMB,omitempty"`
	// MaxMessageMB: largest message accepted or sent (0 = 25 MB).
	MaxMessageMB int      `json:"maxMessageMB,omitempty"`
	Spam         MailSpam `json:"spam"`
	// Relay: send through the provider's server (smarthost); empty Host =
	// deliver directly on port 25.
	Relay MailRelay `json:"relay"`
	// POP3 (995) and IMAP with STARTTLS (143), off by default (IMAPS 993
	// is always on).
	POP3    bool   `json:"pop3,omitempty"`
	IMAP143 bool   `json:"imap143,omitempty"`
	Webmail string `json:"webmail,omitempty"` // App Center stack of the webmail
	// Vacations: the out-of-office reply of each account, set by the
	// account itself (never sent to the administrators' page).
	Vacations map[string]MailVacation `json:"vacations,omitempty"`
	// OldCopy: the mail folder left on the previous volume by a move, kept
	// until it is deleted from the page.
	OldCopy string `json:"oldCopy,omitempty"`
}

// MailVacation is an out-of-office reply (Sieve vacation). Start and End
// are dates (YYYY-MM-DD, both days included); "" means no limit.
type MailVacation struct {
	Enabled bool   `json:"enabled"`
	Start   string `json:"start,omitempty"`
	End     string `json:"end,omitempty"`
	Subject string `json:"subject,omitempty"`
	Message string `json:"message"`
}

// MailDomain is a domain the NAS receives mail for. DKIMKey is the private
// key (PEM) rspamd signs with; it is a secret.
type MailDomain struct {
	Name         string `json:"name"`
	DKIMSelector string `json:"dkimSelector,omitempty"`
	DKIMKey      string `json:"dkimKey,omitempty"`
	// CatchAll: account receiving mail for unknown addresses ("" = refused).
	CatchAll string `json:"catchAll,omitempty"`
}

// MailAccount is a NAS account with a mailbox.
type MailAccount struct {
	User string `json:"user"`
	// QuotaMB: 0 = the default, -1 = no limit.
	QuotaMB int `json:"quotaMB,omitempty"`
}

// MailAlias delivers an address to accounts of the NAS or outside addresses.
type MailAlias struct {
	Address string   `json:"address"` // local@domain
	To      []string `json:"to"`      // account names or addresses
}

// MailSpam is the spam filter (rspamd).
type MailSpam struct {
	Off bool `json:"off,omitempty"`
	// Level: relaxed | normal | strict ("" = normal).
	Level string `json:"level,omitempty"`
	// NoReject: file even the worst messages in Junk instead of refusing them.
	NoReject bool `json:"noReject,omitempty"`
	// Greylist: delay unknown senders a few minutes (strict by default).
	Greylist bool `json:"greylist,omitempty"`
}

// MailRelay is the provider's outgoing server (smarthost).
type MailRelay struct {
	Host     string `json:"host,omitempty"`
	Port     int    `json:"port,omitempty"` // 587 (STARTTLS) or 465 (TLS)
	User     string `json:"user,omitempty"`
	Password string `json:"password,omitempty"` // secret
}
