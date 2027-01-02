// Package store persists StrataOS state (users, shares, volumes, settings, events) as JSON.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strataos/internal/energy"
	"strataos/internal/firewall"
	"strataos/internal/guard"
	"strataos/internal/invites"
	"strataos/internal/passpolicy"
	"sync"
	"time"

	"strataos/internal/network"
	"strataos/internal/parental"
	"strataos/internal/sys"
	"strataos/internal/ups"
)

// DesktopGroup is a group of desktop icons (a folder of apps).
type DesktopGroup struct {
	ID   string   `json:"id"`
	Name string   `json:"name"`
	Apps []string `json:"apps"`
}

// WidgetOpt is the size ("", "m" or "l") and pin of a desktop widget.
type WidgetOpt struct {
	Size   string `json:"size,omitempty"`
	Pinned bool   `json:"pinned,omitempty"`
}

type User struct {
	Username     string `json:"username"`
	FullName     string `json:"fullName"`
	Email        string `json:"email"`
	Role         string `json:"role"` // admin | user
	PasswordHash string `json:"passwordHash"`
	Disabled     bool   `json:"disabled"`
	SSH          bool   `json:"ssh"`
	// Source is "" for local accounts, "ad" or "ldap" for directory accounts
	// (created at their first sign-in, password checked by the directory).
	Source    string    `json:"source,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	// Two-factor authentication (TOTP). Secrets never leave the server.
	TOTPSecret    string   `json:"totpSecret,omitempty"`
	TOTPPending   string   `json:"totpPending,omitempty"`   // being enrolled, not active yet
	TOTPLast      int64    `json:"totpLast,omitempty"`      // last accepted time step (anti-replay)
	RecoveryCodes []string `json:"recoveryCodes,omitempty"` // bcrypt hashes, consumed on use
	// WebAuthn: random user handle (given at the first passkey) and passkeys.
	WebAuthnID []byte    `json:"webauthnId,omitempty"`
	Passkeys   []Passkey `json:"passkeys,omitempty"`
	// Phones paired with the StrataOS app (store/mobile.go).
	MobileDevices []MobileDevice `json:"mobileDevices,omitempty"`
	// Scoped API tokens for scripts, automations and MCP assistants
	// (store/tokens.go, api/h_tokens.go).
	APITokens []APIToken `json:"apiTokens,omitempty"`
	// Desktop: where the user placed the icons of the desktop mode, icon id
	// → [column, row] of the grid. Absent icons go to the first free cell.
	Desktop map[string][2]int `json:"desktop,omitempty"`
	// DesktopWidgets: ids of the widgets of the desktop mode's side panel, in
	// order; nil = the default set (an empty list hides the panel).
	DesktopWidgets *[]string `json:"desktopWidgets,omitempty"`
	// Wallpaper of the desktop mode: a built-in id, or "custom" for the image
	// uploaded by the user (DataDir/wallpapers); "" = the default one.
	Wallpaper string `json:"wallpaper,omitempty"`
	// Accent colour of the interface, "#rrggbb"; "" = the default blue.
	Accent string `json:"accent,omitempty"`
	// UIMode: the style chosen at setup or in Appearance, "desktop" (windows,
	// like DSM or QTS) or "classic" (simple pages, like an app); "" = by
	// screen size. Kept per account so it follows the user between browsers.
	UIMode string `json:"uiMode,omitempty"`
	// DesktopGroups: icon groups of the desktop (nil = the default
	// "Family" group, an empty list = no group).
	DesktopGroups *[]DesktopGroup `json:"desktopGroups,omitempty"`
	// DesktopHidden: icons removed from the desktop (still in the launcher).
	DesktopHidden []string `json:"desktopHidden,omitempty"`
	// WidgetOpts: size and pin of the desktop widgets, by widget id.
	WidgetOpts map[string]WidgetOpt `json:"widgetOpts,omitempty"`
	// TopBar: optional items of the desktop's top bar shown (true) or
	// hidden (false); absent items keep their default.
	TopBar map[string]bool `json:"topBar,omitempty"`
	// WallpaperFit: how an uploaded wallpaper fills the screen: "" (fill),
	// "fit" or "center".
	WallpaperFit string `json:"wallpaperFit,omitempty"`
	// Lang: language of the interface last used by the user (reported by the
	// browser); the first administrator's sets the language of the messages
	// sent by the NAS while Settings.NotifyLang is "" (lang.go).
	Lang string `json:"lang,omitempty"`
	// BadgeOff: no problem count on the icon of the installed web app.
	BadgeOff bool `json:"badgeOff,omitempty"`
	// Notification centre of the web interface: the last notification read
	// and the last one cleared (ids of the notification feed).
	NotifRead    int64 `json:"notifRead,omitempty"`
	NotifCleared int64 `json:"notifCleared,omitempty"`
	// Two-factor setup step of administrators (api/h_access.go): when it
	// was first shown, and until when "Remind me later" hides it.
	TwoFactorPrompted  time.Time `json:"twoFactorPrompted,omitzero"`
	TwoFactorPostponed time.Time `json:"twoFactorPostponed,omitzero"`
	// SecurityKeys: WebAuthn credentials used as a second factor after the
	// password (non-discoverable allowed, store/auth.go), unlike passkeys.
	SecurityKeys []Passkey `json:"securityKeys,omitempty"`
	// OIDC: identity provider accounts linked to this one (store/auth.go).
	OIDC []OIDCLink `json:"oidc,omitempty"`
	// S3Keys: access keys for the built-in S3 service.
	S3Keys []S3Key `json:"s3Keys,omitempty"`
	// SSOSubject: the "sub" apps know this account by (store/sso.go),
	// random and never reused.
	SSOSubject string `json:"ssoSubject,omitempty"`
	// PhotoFavorites: the photos and videos this account marked as
	// favourites (absolute paths, store/photofav.go), shown in Photos and
	// Videos only while the account may still open them.
	PhotoFavorites []string `json:"photoFavorites,omitempty"`
	// PasswordChanged: when the password was last set (zero: before
	// StrataOS 0.24 kept it; the expiry then counts from when it was
	// turned on, passpolicy.Expiry).
	PasswordChanged time.Time `json:"passwordChanged,omitzero"`
	// MustChangePassword: the person must choose a new password at the next
	// sign-in (asked when the account was made or its password reset).
	MustChangePassword bool `json:"mustChangePassword,omitempty"`
}

type Share struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	Description string `json:"description"`
	SMB         bool   `json:"smb"`
	NFS         bool   `json:"nfs"`
	Guest       bool   `json:"guest"`
	Browseable  bool   `json:"browseable"`
	RecycleBin  bool   `json:"recycleBin"`
	TimeMachine bool   `json:"timeMachine"`
	// TimeMachineMaxGB caps the space Macs may use on a Time Machine share (0 = no limit).
	TimeMachineMaxGB float64 `json:"timeMachineMaxGb,omitempty"`
	// Permissions maps a username or "@group" to "rw", "ro" or "none".
	Permissions map[string]string `json:"permissions"`
	NFSClients  string            `json:"nfsClients"` // e.g. "192.168.1.0/24"
	NFSOptions  string            `json:"nfsOptions"` // e.g. "rw,sync,no_subtree_check"
	// Quota: size limit in GB (0 = none); with QuotaBlock the share becomes
	// read-only while full. Used/QuotaFull are measured by StrataOS.
	QuotaGB    float64   `json:"quotaGb,omitempty"`
	QuotaBlock bool      `json:"quotaBlock,omitempty"`
	QuotaFull  bool      `json:"quotaFull,omitempty"`
	Used       int64     `json:"used,omitempty"`
	UsedAt     time.Time `json:"usedAt,omitempty"`
	CreatedAt  time.Time `json:"createdAt"`
	// Encrypted: the files live encrypted in CipherDir (gocryptfs) and appear
	// at Path only while unlocked; Locked is filled in when listed.
	// Frozen: read-only on every protocol after a trap file was touched
	// (ransomware protection), until an administrator releases it.
	Frozen    bool   `json:"frozen,omitempty"`
	Encrypted bool   `json:"encrypted,omitempty"`
	CipherDir string `json:"cipherDir,omitempty"`
	Locked    bool   `json:"locked,omitempty"`
}

// DataPath is the folder holding the share's data on disk: the encrypted
// store for an encrypted share (what replication and backups must copy).
func (s *Share) DataPath() string {
	if s.Encrypted && s.CipherDir != "" {
		return s.CipherDir
	}
	return s.Path
}

// ReadOnly: over its quota, or frozen by the ransomware protection.
func (s *Share) ReadOnly() bool { return s.QuotaFull || s.Frozen }

// Writable reports whether a permission allows writing, a full or frozen share being read-only.
func (s *Share) Writable(perm string) bool { return perm == "rw" && !s.ReadOnly() }

type Volume struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Devices    []string `json:"devices"`
	FSType     string   `json:"fsType"`
	UUID       string   `json:"uuid"`
	MountPoint string   `json:"mountPoint"`
	Profile    string   `json:"profile,omitempty"` // btrfs data profile
	// Members: the disks of a Btrfs volume on several devices, recorded
	// while all are present, to name a missing one by its serial number.
	Members []VolumeMember `json:"members,omitempty"`
	// ManagedVG: the volume sits on an LVM group StrataOS made for it (SSD cache).
	ManagedVG string `json:"managedVg,omitempty"`
	// DegradedSince: a Btrfs volume was in use with a disk missing since
	// then (data written meanwhile has one copy); cleared once the second
	// copy is restored (api/btrfs_resync.go).
	DegradedSince time.Time `json:"degradedSince,omitzero"`
	// USB: seen on a USB disk (a backup disk). Remembered, so that once the
	// disk is unplugged its volume stays a backup disk that is away, not a
	// data volume gone (api/usb_volumes.go).
	USB bool `json:"usb,omitempty"`
	// FullPct: the fill level above which this volume is alerted as full
	// (50 to 99); 0 follows Settings.VolumeFullPct.
	FullPct   int       `json:"fullPct,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// VolumeMember is a device of a Btrfs volume as last seen.
type VolumeMember struct {
	Devid  int    `json:"devid"`
	Serial string `json:"serial,omitempty"`
	Model  string `json:"model,omitempty"`
	Size   int64  `json:"size,omitempty"`
}

type Event struct {
	Time     time.Time `json:"time"`
	Level    string    `json:"level"` // info | warning | error
	Category string    `json:"category"`
	Message  string    `json:"message"`
	User     string    `json:"user,omitempty"`
}

// LogAlert is the rule of Logs › Alerts. Empty filters match every event.
type LogAlert struct {
	Enabled bool `json:"enabled"`
	// MinLevel: info, warning or error.
	MinLevel   string   `json:"minLevel"`
	Categories []string `json:"categories,omitempty"`
	User       string   `json:"user,omitempty"`
	Keyword    string   `json:"keyword,omitempty"`
	// Recent: the last events told, the newest last.
	Recent []Event `json:"recent,omitempty"`
}

type Settings struct {
	Workgroup    string `json:"workgroup"`
	ServerString string `json:"serverString"`
	SessionHours int    `json:"sessionHours"`
	// WebHTTP is the plain-HTTP access to the interface (port 7070):
	// "" or "local" (default: local network only), "any" (also from the
	// Internet, at the administrator's explicit choice) or "https"
	// (HTTPS only: plain HTTP is redirected to port 7443).
	WebHTTP      string `json:"webHttp,omitempty"`
	WebhookURL   string `json:"webhookUrl"`
	SMTPHost     string `json:"smtpHost"`
	SMTPPort     int    `json:"smtpPort"`
	SMTPSecurity string `json:"smtpSecurity"` // auto | tls | starttls | none
	SMTPUser     string `json:"smtpUser"`
	SMTPPassword string `json:"smtpPassword,omitempty"`
	SMTPFrom     string `json:"smtpFrom"`
	NotifyEmail  string `json:"notifyEmail"`
	// Telegram bot (token from @BotFather) and the chat that receives alerts.
	TelegramToken  string `json:"telegramToken,omitempty"`
	TelegramChatID string `json:"telegramChatId,omitempty"`
	// Push notifications through ntfy: topic URL (https://ntfy.sh/<topic> or a
	// self-hosted server) and an optional access token.
	NtfyURL   string `json:"ntfyUrl,omitempty"`
	NtfyToken string `json:"ntfyToken,omitempty"`
	// Certificates of a self-hosted webhook, ntfy or mail server (TLSTrust).
	WebhookTLS TLSTrust `json:"webhookTls,omitzero"`
	NtfyTLS    TLSTrust `json:"ntfyTls,omitzero"`
	SMTPTLS    TLSTrust `json:"smtpTls,omitzero"`
	// Per-channel switch and minimum level, and quiet hours (store/notify.go).
	NotifyChannels NotifyChannels `json:"notifyChannels"`
	QuietHours     QuietHours     `json:"quietHours"`
	// NotifyKindsOff: the kinds of notifications turned off (api/notif_kinds.go);
	// empty, as before 0.27: every kind is sent.
	NotifyKindsOff []string `json:"notifyKindsOff,omitempty"`
	// MetricsToken enables /metrics (Prometheus) for clients sending it.
	MetricsToken string `json:"metricsToken,omitempty"`
	// PasswordPolicy: the password rules (Users and groups › Advanced,
	// internal/passpolicy); the zero value is the old 8-character rule.
	PasswordPolicy passpolicy.Policy `json:"passwordPolicy,omitzero"`
	// NotifyLang is the language of notifications and reports ("" = the
	// language of the first administrator, State.MessageLang).
	NotifyLang string `json:"notifyLang,omitempty"`
	// MonthlyReport sends a health report on the 1st of each month (before
	// 0.9.1; Report replaces it once set).
	MonthlyReport bool `json:"monthlyReport,omitempty"`
	// Report: health report sent by the notification channels: "weekly"
	// (Monday 8 AM), "monthly" (1st of the month, 8 AM) or "off"; ""
	// follows MonthlyReport.
	Report      string `json:"report,omitempty"`
	SMBMinProto string `json:"smbMinProtocol"`
	TrashDays   int    `json:"trashDays"`
	ACMEDomain  string `json:"acmeDomain"`
	ACMEEmail   string `json:"acmeEmail"`
	// ACMEMode selects the Let's Encrypt challenge: "" or "http" (HTTP-01 on
	// port 80) or "dns" (DNS-01 with a Cloudflare token).
	ACMEMode   string `json:"acmeMode,omitempty"`
	ACMEToken  string `json:"acmeToken,omitempty"`  // dedicated Cloudflare token (Zone DNS: edit); "" uses the dynamic DNS one
	ACMEZoneID string `json:"acmeZoneId,omitempty"` // zone ID matching ACMEToken
	// Assistant of the web interface: an OpenAI-compatible chat endpoint
	// (base URL such as https://api.mistral.ai/v1), its API key and model.
	// The URL and model must be set for the assistant to be enabled — or a
	// ChatGPT account must be connected (AssistantProvider="chatgpt"), which
	// needs no key. ChatGPTAccess and ChatGPTRefresh are secrets: the access
	// token is renewed by the NAS itself from the refresh token, and neither
	// ever leaves the server in a settings answer.
	AssistantURL      string `json:"assistantUrl,omitempty"`
	AssistantKey      string `json:"assistantKey,omitempty"`
	AssistantModel    string `json:"assistantModel,omitempty"`
	AssistantProvider string `json:"assistantProvider,omitempty"` // "" (endpoint) | "chatgpt"
	// AssistantThink lets a thinking model (qwen3…) reason before answering.
	// Off by default: on a small CPU the reasoning alone can take minutes.
	AssistantThink bool `json:"assistantThink"`
	// AssistantLight: a short prompt and the essential tools, for small local
	// models whose CPU spends most of the time reading the prompt.
	// "" = automatic (small models of a local Ollama), "on", "off".
	AssistantLight string `json:"assistantLight,omitempty"`
	// AssistantProviders (0.15.6) replace the single setting above, which
	// stays only as the projection of one provider (ProjectAssistant) and
	// for the settings answers read by older apps.
	AssistantProviders []AssistantProvider `json:"assistantProviders,omitempty"`
	AssistantDefault   string              `json:"assistantDefault,omitempty"`
	// AssistantProviderID: the provider a projection came from (not saved).
	AssistantProviderID string    `json:"-"`
	ChatGPTAccess       string    `json:"chatgptAccess,omitempty"`
	ChatGPTRefresh      string    `json:"chatgptRefresh,omitempty"`
	ChatGPTAccount      string    `json:"chatgptAccount,omitempty"` // chatgpt_account_id, sent as its header
	ChatGPTEmail        string    `json:"chatgptEmail,omitempty"`
	ChatGPTExpires      time.Time `json:"chatgptExpires,omitempty"`
	// OAuth account sign-in (device flow, RFC 8628) for providers with an
	// OpenAI-compatible API: AssistantProvider is "oauth:<id>" and the
	// short-lived access token is renewed by the NAS from the refresh token.
	// No long-lived key is stored.
	OAuthProvider string `json:"oauthProvider,omitempty"` // e.g. "mistral"
	// Assistant quotas, in tokens per month: the default for the accounts
	// without their own, and the per-account overrides (0 or absent =
	// unlimited). Enforced on every chat turn; the usage is counted per
	// account and per month (State.AssistantUsage).
	AssistantQuotaDefault int64            `json:"assistantQuotaDefault,omitempty"`
	AssistantQuotas       map[string]int64 `json:"assistantQuotas,omitempty"`
	OAuthClientID         string           `json:"oauthClientId,omitempty"` // the app's client id (registered at the provider)
	OAuthAccess           string           `json:"oauthAccess,omitempty"`
	OAuthRefresh          string           `json:"oauthRefresh,omitempty"`
	OAuthExpires          time.Time        `json:"oauthExpires,omitempty"`
	OAuthEmail            string           `json:"oauthEmail,omitempty"` // when the provider returns one
	// OpenSubtitles credentials for fetching subtitle files automatically
	// (masked in answers, only set by hand). SubLangs lists the preferred
	// subtitle languages, comma separated (e.g. "fr,en").
	OSApiKey string `json:"osApiKey,omitempty"`
	OSUser   string `json:"osUser,omitempty"`
	OSPass   string `json:"osPass,omitempty"`
	SubLangs string `json:"subLangs,omitempty"`
	// VolumeFullPct is the fill percentage above which a volume is alerted
	// as full (dashboard and notifications); 0 keeps the default of 90.
	VolumeFullPct int `json:"volumeFullPct,omitempty"`
	// CpuAlertPct and MemAlertPct are the average CPU and memory percentages
	// above which an alert is raised (dashboard and notifications); 0
	// disables each check.
	CpuAlertPct int `json:"cpuAlertPct,omitempty"`
	MemAlertPct int `json:"memAlertPct,omitempty"`
	// AlertRemindDays: an alert that stays (a weakening disk) is notified
	// again after this many days; 0 keeps the default (7), -1 never.
	AlertRemindDays int `json:"alertRemindDays,omitempty"`
	// ResourceProfile: "" automatic (low on 2 GB of RAM or less, or a
	// Raspberry Pi), "low" or "normal" (api/profile.go).
	ResourceProfile string `json:"resourceProfile,omitempty"`
	// BackgroundIndex: automatic indexing of the full-text search and the
	// photos: "" automatic (off in the low-resource profile), "on" or "off".
	// Indexing by hand stays possible.
	BackgroundIndex string `json:"backgroundIndex,omitempty"`
	// NoNetBIOS turns the NetBIOS name service (nmbd) off: Windows 10 and
	// later find the NAS by WS-Discovery and mDNS, older clients need it.
	NoNetBIOS bool `json:"noNetbios,omitempty"`
	// SpotlightOff turns off the Spotlight search of macOS on the SMB
	// shares (on by default: Samba asks internal/spotlight).
	SpotlightOff bool `json:"spotlightOff,omitempty"`
	// Downloads: the optional download manager (aria2, component "dl").
	Downloads DLSettings `json:"downloads,omitempty"`
}

// DLSettings is the configuration of the download manager (internal/dl).
type DLSettings struct {
	Enabled bool   `json:"enabled,omitempty"`
	Dir     string `json:"dir,omitempty"` // absolute path inside a share, e.g. /srv/strata/Documents/downloads
	// MaxConcurrent downloads at once (aria2 max-concurrent-downloads).
	MaxConcurrent int `json:"maxConcurrent,omitempty"`
	// DownloadLimit and UploadLimit are global speed limits in KiB/s (0 = unlimited).
	DownloadLimit int `json:"downloadLimit,omitempty"`
	UploadLimit   int `json:"uploadLimit,omitempty"`
	// NightLimit is the download limit during the night window
	// (NightStart–NightEnd, "HH:MM" local; 0 = no separate night limit).
	NightLimit int    `json:"nightLimit,omitempty"`
	NightStart string `json:"nightStart,omitempty"`
	NightEnd   string `json:"nightEnd,omitempty"`
	// UseYTDLP resolves video pages (YouTube…) to direct media addresses
	// with yt-dlp (component "ytdlp") before handing them to aria2.
	UseYTDLP bool `json:"useYtdlp,omitempty"`
	// Feeds are RSS/Atom feeds watched for new downloads.
	Feeds []DLFeed `json:"feeds,omitempty"`
}

// DLStage is the staging folder of one download (aria2 writes there as
// strata-dl; the daemon copies the files into Dest as Owner once complete).
type DLStage struct {
	Dest    string    `json:"dest"`            // absolute destination folder
	Owner   string    `json:"owner,omitempty"` // account ("" = a feed: administrators)
	Dev     uint64    `json:"dev"`             // the folder created (never one swapped in)
	Ino     uint64    `json:"ino"`
	Created time.Time `json:"created"`
	// Done: delivered (or dropped) and the folder removed; the record is
	// kept a while so the queue still shows the destination.
	Done      bool     `json:"done,omitempty"`
	Delivered []string `json:"delivered,omitempty"`
	Error     string   `json:"error,omitempty"`
}

// DLFeed is one watched RSS/Atom feed: new items whose title matches Filter
// (a regular expression; empty = all) are downloaded into Dir ("" = the
// default download folder).
type DLFeed struct {
	URL     string `json:"url"`
	Dir     string `json:"dir,omitempty"`
	Filter  string `json:"filter,omitempty"`
	Enabled bool   `json:"enabled,omitempty"`
}

// Schedule is a periodic maintenance task (snapshot, scrub or SMART test).
type Schedule struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Type    string `json:"type"` // snapshot | scrub | smart | appupdate | antivirus | action | report
	Cron    string `json:"cron"`
	Enabled bool   `json:"enabled"`
	// TargetKind is zfs | btrfs | lvm | mdadm | disks; Target is a dataset, pool, volume ID,
	// thin logical volume (vg/lv), array name, or "all" / a disk path for SMART tests.
	TargetKind string `json:"targetKind"`
	Target     string `json:"target"`
	Subvolume  string `json:"subvolume,omitempty"` // btrfs: snapshot only this subvolume
	Recursive  bool   `json:"recursive,omitempty"` // zfs: include child datasets
	KeepCount  int    `json:"keepCount,omitempty"` // retention: newest N snapshots
	KeepDays   int    `json:"keepDays,omitempty"`  // retention: snapshots younger than N days
	// Calendar retention (0.10): the newest snapshot of each of the last N
	// hours, days, ISO weeks and months is kept too (protect.Policy).
	KeepHourly  int    `json:"keepHourly,omitempty"`
	KeepDaily   int    `json:"keepDaily,omitempty"`
	KeepWeekly  int    `json:"keepWeekly,omitempty"`
	KeepMonthly int    `json:"keepMonthly,omitempty"`
	LockDays    int    `json:"lockDays,omitempty"`  // snapshots cannot be deleted for N days (immutable)
	SmartTest   string `json:"smartTest,omitempty"` // short | long
	// Antivirus: what to do with infected files (report | quarantine).
	AVAction string `json:"avAction,omitempty"`
	// Action (type "action", roadmap 0.15): start | stop | restart on a VM,
	// an LXC container or a Docker container (TargetKind vm | lxc | docker).
	Action string `json:"action,omitempty"`
	// Prompt (type "report", roadmap 0.15): what the assistant writes in its
	// scheduled report (empty = the default summary of the NAS).
	Prompt string `json:"prompt,omitempty"`
	// Recommended: created by the recommended maintenance plan (wizard),
	// not by hand (an expert's task keeps Scheduled tasks in simple mode).
	Recommended bool          `json:"recommended,omitempty"`
	CreatedAt   time.Time     `json:"createdAt"`
	History     []ScheduleRun `json:"history"`
}

type ScheduleRun struct {
	Started  time.Time `json:"started"`
	Duration float64   `json:"duration"` // seconds
	Status   string    `json:"status"`   // success | failed
	Message  string    `json:"message"`
	// Detail: the raw technical text behind a plain failure message.
	Detail string `json:"detail,omitempty"`
	Manual bool   `json:"manual,omitempty"`
	// Files: what a successful backup saved, for a sentence in the
	// reader's language (the message is translated as a whole).
	Files *RunFiles `json:"files,omitempty"`
}

// RunFiles counts what a backup run saved.
type RunFiles struct {
	New     int   `json:"new"`
	Changed int   `json:"changed"`
	Added   int64 `json:"added"`             // bytes
	Folders int   `json:"folders,omitempty"` // copies (rsync): folders copied
}

const MaxScheduleHistory = 30

// Routine is an automation rule: when its trigger condition is met, its
// actions run. The routines are evaluated every minute by the API server
// (h_routines.go); Cooldown limits how often a rule may run.
type Routine struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	// Trigger is the "if": cpu | mem | volume-full | disk-failed | disk-weak |
	// backup-failed. Value is the threshold in percent for cpu, mem and
	// volume-full; Target the volume name watched (volume-full, "" = any) or
	// the backup task (backup-failed, "" = any).
	Trigger string `json:"trigger"`
	Value   int    `json:"value,omitempty"`
	Target  string `json:"target,omitempty"`
	// Actions are the "then", run in order: notify (notification) or webhook.
	Actions []RoutineAction `json:"actions"`
	// Cooldown: at most one run per N minutes (0 = 60). LastFired is the
	// instant of the last run.
	Cooldown  int       `json:"cooldown,omitempty"`
	LastFired time.Time `json:"lastFired,omitzero"`
}

// RoutineAction is one "then" of a routine. Message is the notification text
// ({detail} = trigger detail, {name} = routine), URL the webhook endpoint.
// The actions that change the NAS (0.13) name their Target: snapshot (a
// scheduled snapshot task, run now), backup (a backup task, run now), vm
// and lxc (a virtual machine or LXC container, Op start or stop), docker (a
// Docker container, Op start or stop), app-update (an App Center stack,
// updated). They run as jobs, like the same buttons of the interface.
type RoutineAction struct {
	Kind    string `json:"kind"` // notify | webhook | snapshot | backup | vm | lxc | docker | app-update
	Message string `json:"message,omitempty"`
	URL     string `json:"url,omitempty"`
	Target  string `json:"target,omitempty"`
	Op      string `json:"op,omitempty"` // start | stop (vm, lxc, docker)
}

// BackupTask copies data elsewhere: rsync mirror, restic versioned backup, ZFS
// replication or two-way sync. With a SourceType, the task pulls from another
// NAS (Host, User, Port, RemotePassword describe it) into a local destination.
type BackupTask struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`    // rsync | restic | zfs | sync
	Sources []string `json:"sources"` // folders under /srv/strata, or one ZFS dataset (remote ones when pulling)
	// SourceType: "" (this NAS) | ssh | rsyncd | smb (rsync) | ssh (zfs).
	SourceType     string `json:"sourceType,omitempty"`
	RemotePassword string `json:"remotePassword,omitempty"` // rsync daemon or SMB password
	Domain         string `json:"domain,omitempty"`         // SMB domain or workgroup
	BWLimit        string `json:"bwLimit,omitempty"`        // e.g. 10M (rsync, rclone)
	// Versions: snapshot the destination after each pull (Btrfs/ZFS), keeping
	// KeepLast snapshots and/or KeepDays days. Two-way syncs always snapshot.
	Versions bool `json:"versions,omitempty"`
	KeepDays int  `json:"keepDays,omitempty"`
	// Synced is set once a two-way sync has been initialised (rclone bisync --resync).
	Synced bool `json:"synced,omitempty"`
	// Destination. DestType: local | ssh (rsync, zfs) ; local | sftp | s3 | rest | strataos | datastore (restic) ; sftp (sync).
	DestType   string `json:"destType"`
	DestPath   string `json:"destPath"` // folder, remote path, ZFS dataset, bucket path or REST URL
	Host       string `json:"host,omitempty"`
	User       string `json:"user,omitempty"`
	Port       int    `json:"port,omitempty"`
	S3Endpoint string `json:"s3Endpoint,omitempty"`
	AccessKey  string `json:"accessKey,omitempty"`
	SecretKey  string `json:"secretKey,omitempty"`
	Password   string `json:"password,omitempty"` // restic repository password
	// SSHPassword: password authentication to the SSH server (sshpass), for
	// servers that cannot be given the NAS's key. Empty: key authentication.
	SSHPassword string `json:"sshPassword,omitempty"`
	Delete      bool   `json:"delete,omitempty"` // rsync: remove files deleted at the source
	// Vault on another StrataOS (DestType "strataos"): REST URL, access token
	// and pinned certificate (SHA-256), append-only when the vault forbids deletions.
	VaultURL    string        `json:"vaultUrl,omitempty"`
	VaultToken  string        `json:"vaultToken,omitempty"`
	VaultCert   string        `json:"vaultCert,omitempty"`
	AppendOnly  bool          `json:"appendOnly,omitempty"`
	Excludes    []string      `json:"excludes,omitempty"`
	Recursive   bool          `json:"recursive,omitempty"` // zfs: include child datasets
	KeepLast    int           `json:"keepLast,omitempty"`
	KeepDaily   int           `json:"keepDaily,omitempty"`
	KeepWeekly  int           `json:"keepWeekly,omitempty"`
	KeepMonthly int           `json:"keepMonthly,omitempty"`
	Cron        string        `json:"cron"`
	Enabled     bool          `json:"enabled"`
	CreatedAt   time.Time     `json:"createdAt"`
	History     []ScheduleRun `json:"history"`

	// VMs: virtual machines backed up with the folders (definition and disks,
	// see backup/vm.go); VMMode keeps running ones consistent: snapshot | suspend | shutdown.
	VMs    []string `json:"vms,omitempty"`
	VMMode string   `json:"vmMode,omitempty"`
	// Containers: LXC containers backed up with the folders (tar.zst archives
	// in a "lxc" folder at the destination, see backup/lxc.go).
	Containers []string `json:"containers,omitempty"`
	// Stacks: Docker compose stacks backed up with the folders (compose file,
	// .env, volumes and app folders, in a "stacks" folder at the
	// destination, see backup/stacks.go). StackMode: "" stops a running
	// stack while its data is copied, "live" copies it running.
	Stacks    []string `json:"stacks,omitempty"`
	StackMode string   `json:"stackMode,omitempty"`
	// MediaServers: media servers installed as packages (Jellyfin, Plex)
	// backed up with the folders: their settings, accounts and libraries,
	// in a "mediaservers" folder at the destination (backup/mediaservers.go);
	// stopped during the copy unless StackMode is "live".
	MediaServers []string `json:"mediaServers,omitempty"`

	// Offsite: the destination is kept away from the NAS (a USB disk taken
	// home, say); remote and cloud destinations are off-site anyway.
	Offsite bool `json:"offsite,omitempty"`
	// RestoreTest is the outcome of the last automatic restore test.
	RestoreTest *RestoreTest `json:"restoreTest,omitempty"`

	// Datastore: the backup repository of a restic task whose DestType is
	// "datastore" (store/datastore.go); its VMs and containers are then
	// stored as deduplicated disk images. KeepHourly and KeepYearly add to
	// the restic retention.
	Datastore  string `json:"datastore,omitempty"`
	KeepHourly int    `json:"keepHourly,omitempty"`
	KeepYearly int    `json:"keepYearly,omitempty"`

	// TLS: certificate of an S3 endpoint or REST server (restic).
	TLSTrust
}

// Directory is the domain the NAS belongs to: Active Directory (Samba/winbind
// member server) or an LDAP server (sssd).
type Directory struct {
	Type      string `json:"type"`      // "" | ad | ldap
	Realm     string `json:"realm"`     // AD: DNS domain, e.g. CORP.EXAMPLE.COM
	Workgroup string `json:"workgroup"` // AD: NetBIOS domain name, e.g. CORP
	Server    string `json:"server"`    // AD: domain controller (optional, DNS otherwise)
	// LDAP
	URI          string `json:"uri,omitempty"`
	BaseDN       string `json:"baseDn,omitempty"`
	BindDN       string `json:"bindDn,omitempty"`
	BindPassword string `json:"bindPassword,omitempty"`
	StartTLS     bool   `json:"startTls,omitempty"`
	// TLSVerify checks the certificate of the LDAP server (ldaps:// or
	// StartTLS) against the system CAs, or CACert (PEM) when set.
	TLSVerify bool   `json:"tlsVerify,omitempty"`
	CACert    string `json:"caCert,omitempty"`
	// AdminGroup: members of this directory group are StrataOS administrators.
	AdminGroup string    `json:"adminGroup,omitempty"`
	JoinedAt   time.Time `json:"joinedAt"`
}

// HA pairs two StrataOS NAS: the primary replicates to the secondary, which
// takes over a shared virtual IP address (keepalived/VRRP) when it fails.
type HA struct {
	Role       string    `json:"role"`                // "" | primary | secondary
	PeerHost   string    `json:"peerHost"`            // address of the other NAS
	PeerName   string    `json:"peerName"`            // its host name
	PeerCert   string    `json:"peerCert"`            // SHA-256 of its HTTPS certificate (pinned at pairing)
	VIP        string    `json:"vip"`                 // shared address with prefix, e.g. 192.168.1.50/24
	Interface  string    `json:"interface"`           // network interface carrying the VIP
	VRID       int       `json:"vrid"`                // VRRP router ID
	AuthPass   string    `json:"authPass,omitempty"`  // VRRP password
	Token      string    `json:"token,omitempty"`     // shared secret for calls between the two NAS
	PrevToken  string    `json:"prevToken,omitempty"` // replaced token, repair window only (see Cluster)
	PrevUntil  time.Time `json:"prevUntil,omitzero"`
	Interval   int       `json:"interval"` // replication period, minutes
	LastSync   time.Time `json:"lastSync"`
	LastResult string    `json:"lastResult"`
	PairedAt   time.Time `json:"pairedAt"`
	// Maintenance: the primary handed the address over on purpose (planned
	// reboot); AutoReturn: the secondary gives it back as soon as the primary
	// is back, after copying the changes.
	Maintenance bool `json:"maintenance,omitempty"`
	AutoReturn  bool `json:"autoReturn,omitempty"`
	// Continuous: changed folders are copied a few seconds after the change
	// (the periodic replication still runs, as a safety net).
	Continuous bool `json:"continuous,omitempty"`
	// More than two NAS: the VRRP priority of this secondary (100, 90…), the
	// addresses of every other member, and (on a secondary, and on the
	// primary for its first secondary) the volume mapping: primary volume
	// mount point → mount point on the secondary.
	Priority int               `json:"priority,omitempty"`
	Peers    []string          `json:"peers,omitempty"`
	PathMap  map[string]string `json:"pathMap,omitempty"`
	// Extra secondaries of the primary (the first one is PeerHost…).
	Extra []HASecondary `json:"extra,omitempty"`
}

// HASecondary is a secondary NAS beyond the first one.
type HASecondary struct {
	Host       string            `json:"host"`
	Name       string            `json:"name"`
	Cert       string            `json:"cert"`
	Priority   int               `json:"priority"`
	PathMap    map[string]string `json:"pathMap,omitempty"`
	LastSync   time.Time         `json:"lastSync"`
	LastResult string            `json:"lastResult"`
}

// Fleet: the NAS this one watches (Members in the cluster, Watched outside
// it, read-only) and those allowed to watch it (Managers, by token).
type Fleet struct {
	Members  []FleetMember  `json:"members,omitempty"`
	Managers []FleetManager `json:"managers,omitempty"`
	// Watched: NAS outside the cluster, watched read-only (summary only, no
	// management), with a console token given by their "Authorized access".
	Watched []FleetWatched `json:"watched,omitempty"`
	// Updates: the grouped updates this console ran (newest last).
	Updates []FleetUpdateRun `json:"updates,omitempty"`
	// Transfers: VMs and containers copied or moved between NAS through
	// this console (newest last).
	Transfers []FleetTransfer `json:"transfers,omitempty"`
	// VNetSent: the shared VXLAN networks this NAS sent to other NAS
	// ("fleet:<id>" | "cluster:<id>"), so that a removal reaches them.
	VNetSent []VNetSent `json:"vnetSent,omitempty"`
}

// VNetSent is a virtual network applied on another NAS.
type VNetSent struct {
	VNet   string `json:"vnet"`
	Member string `json:"member"`
}

type FleetMember struct {
	ID    string    `json:"id"`
	Name  string    `json:"name"`
	Host  string    `json:"host"`
	Cert  string    `json:"cert"` // SHA-256 of its certificate, pinned at pairing
	Token string    `json:"token,omitempty"`
	Added time.Time `json:"added"`
	// MACs: its network cards with Wake-on-LAN on, as it last reported
	// them (the console wakes it up with them).
	MACs []string `json:"macs,omitempty"`
}

type FleetManager struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	TokenHash string    `json:"tokenHash,omitempty"`
	Created   time.Time `json:"created"`
	LastSeen  time.Time `json:"lastSeen,omitzero"`
	// Opt-in remote management: the console may install updates, and
	// restart this NAS when an update needs it (both off by default).
	AllowUpdates bool `json:"allowUpdates,omitempty"`
	AllowReboot  bool `json:"allowReboot,omitempty"`
	// AllowVMs: the console may copy VMs and containers to and from this
	// NAS (off by default).
	AllowVMs bool `json:"allowVms,omitempty"`
	// AllowNetworks: the console may create, change and remove the shared
	// VXLAN networks it declared on this NAS (off by default).
	AllowNetworks bool `json:"allowNetworks,omitempty"`
	// AllowActions: the console may run the routines and backup tasks of
	// this NAS (off by default).
	AllowActions bool `json:"allowActions,omitempty"`
}

// Vault receives the backups of other StrataOS NAS (restic REST protocol);
// each paired NAS gets its own repository folder and token.
type Vault struct {
	ID         string        `json:"id"`
	Name       string        `json:"name"`
	Path       string        `json:"path"`
	AppendOnly bool          `json:"appendOnly"` // clients can add, never delete
	Created    time.Time     `json:"created"`
	Clients    []VaultClient `json:"clients"`
	// Shared: every paired NAS writes to one repository (Path/shared), so
	// identical data of several NAS is stored once (backup datastores).
	Shared bool `json:"shared,omitempty"`
}

// VaultClient is a NAS allowed to write to a vault.
type VaultClient struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	TokenHash string    `json:"tokenHash,omitempty"`
	Created   time.Time `json:"created"`
	LastSeen  time.Time `json:"lastSeen,omitzero"`
	Size      int64     `json:"size"`
}

// Guard is the automatic blocking of addresses (and countries).
type Guard struct {
	Config guard.Config  `json:"config"`
	Blocks []guard.Block `json:"blocks,omitempty"`
}

// Energy holds the power saving settings.
type Energy struct {
	SpindownMin int             `json:"spindownMin"` // 0 = disks never sleep
	Governor    string          `json:"governor,omitempty"`
	Schedule    energy.Schedule `json:"schedule"`
	// Night: the night energy plan (0.15) — during the window, data disks
	// spin down after Night.SpindownMin minutes.
	Night   *energy.NightPlan `json:"night,omitempty"`
	WoL     []string          `json:"wol,omitempty"` // interfaces with Wake-on-LAN on
	Devices []WakeDevice      `json:"devices,omitempty"`
	// Rules: scheduled shutdowns, restarts and power-ons (0.12; Schedule
	// is the 0.11 form, turned into rules when read).
	Rules []energy.PowerRule `json:"rules,omitempty"`
	Guard energy.PowerGuard  `json:"guard,omitzero"`
	// Volumes: spin-down delay per volume (vol:<id>) or ZFS pool
	// (zfs:<pool>), in minutes, 0 = never; the others follow SpindownMin
	// (0.19.1).
	Volumes map[string]int `json:"volumes,omitempty"`
	// Energy report (0.19.1): price of a kWh and its currency symbol, the
	// typical power of the NAS measured by the user with a plug meter (used
	// when the hardware does not report it), the monthly notification.
	Price        float64 `json:"price,omitempty"`
	Currency     string  `json:"currency,omitempty"`
	TypicalWatts float64 `json:"typicalWatts,omitempty"`
	ReportOff    bool    `json:"reportOff,omitempty"`
	// ReportSent is the last month (YYYY-MM) whose report was sent.
	ReportSent string `json:"reportSent,omitempty"`
}

// WakeDevice is a machine the NAS can wake up (Wake-on-LAN).
type WakeDevice struct {
	Name string `json:"name"`
	MAC  string `json:"mac"`
}

// Photos lists the folders indexed by the Photos app and the albums.
type Photos struct {
	Folders []string `json:"folders"`
	Albums  []*Album `json:"albums,omitempty"`
	// Smart: people, things, search and places computed on the NAS (photoml).
	Smart PhotoSmart `json:"smart,omitzero"`
	// Family albums (0.19.1): what happened in shared albums, and how far
	// each account has read it.
	FamilyOff bool             `json:"familyOff,omitempty"` // an administrator turned the family albums off
	Activity  []AlbumEvent     `json:"activity,omitempty"`
	Seen      map[string]int64 `json:"activitySeen,omitempty"` // account → last event ID read
	NextEvent int64            `json:"nextEvent,omitempty"`
}

// PhotoSmart are the settings of the smart photos analysis.
type PhotoSmart struct {
	Enabled   bool `json:"enabled,omitempty"`
	NoFaces   bool `json:"noFaces,omitempty"`   // no face recognition
	NoObjects bool `json:"noObjects,omitempty"` // no things nor search by description
	// Background work limits, shared with the document search.
	Limits BackgroundLimits `json:"limits,omitzero"`
}

// BackgroundLimits keep long background analyses out of the way.
type BackgroundLimits struct {
	Threads int    `json:"threads,omitempty"` // CPU threads (0: a quarter of the cores, 1 at least)
	Hours   string `json:"hours,omitempty"`   // "HH:MM-HH:MM" when it may run ("" any time)
	AnyLoad bool   `json:"anyLoad,omitempty"` // also when the NAS is busy
}

// Album is a named selection of photos of one user.
type Album struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Owner   string    `json:"owner"`
	Items   []string  `json:"items"` // file paths
	Created time.Time `json:"created"`
	// With are the other accounts the album is shared with (view only);
	// sharing by link is a ShareLink with an album. Since 0.19.1 the
	// sharing is kept in Members (With is read as view-only members).
	With []string `json:"with,omitempty"`
	// Family albums (0.19.1, store/albums.go): people and groups with a
	// role, who added each photo, comments and likes.
	Members  []AlbumMember       `json:"members,omitempty"`
	AddedBy  map[string]string   `json:"addedBy,omitempty"` // photo path → account (absent: the owner)
	Comments []AlbumComment      `json:"comments,omitempty"`
	Likes    map[string][]string `json:"likes,omitempty"` // photo path → accounts
}

// ShareLink gives access to a file, a folder or an album without an account.
// It acts with the rights of its owner, checked again on every request.
type ShareLink struct {
	ID           string    `json:"id"` // random, part of the URL
	Owner        string    `json:"owner"`
	Path         string    `json:"path,omitempty"`
	Album        string    `json:"album,omitempty"` // album ID instead of a path
	Dir          bool      `json:"dir"`
	Download     bool      `json:"download"` // files can be seen and downloaded
	Upload       bool      `json:"upload"`   // folders only: visitors can drop files
	PasswordHash string    `json:"passwordHash,omitempty"`
	Expires      time.Time `json:"expires,omitzero"`
	MaxDownloads int       `json:"maxDownloads,omitempty"`
	Downloads    int       `json:"downloads"`
	Uploads      int       `json:"uploads"`
	Created      time.Time `json:"created"`
	LastUsed     time.Time `json:"lastUsed,omitzero"`
	// File requests and statistics (api/h_links.go, store/access.go).
	Title        string       `json:"title,omitempty"`        // shown to visitors
	Message      string       `json:"message,omitempty"`      // instructions to visitors
	AskGuest     string       `json:"askGuest,omitempty"`     // "" | "optional" | "required": name and email of uploaders
	GuestFolders bool         `json:"guestFolders,omitempty"` // each named guest's files in their own sub-folder
	MaxFileBytes int64        `json:"maxFileBytes,omitempty"`
	MaxTotal     int64        `json:"maxTotalBytes,omitempty"` // all uploads together
	Received     int64        `json:"receivedBytes,omitempty"`
	Notify       bool         `json:"notify,omitempty"` // tell the owner about uploads
	Views        int          `json:"views,omitempty"`
	LastView     time.Time    `json:"lastView,omitzero"`
	LastDownload time.Time    `json:"lastDownload,omitzero"`
	LastUpload   time.Time    `json:"lastUpload,omitzero"`
	UploadLog    []LinkUpload `json:"uploadLog,omitempty"`
}

// VPN is the WireGuard server of the NAS.
type VPN struct {
	Enabled    bool      `json:"enabled"`
	Port       int       `json:"port"`
	Subnet     string    `json:"subnet"`   // e.g. 10.8.0.0/24
	Endpoint   string    `json:"endpoint"` // public name or address devices connect to
	LAN        string    `json:"lan"`      // local network reachable in "lan" mode, e.g. 192.168.1.0/24
	PrivateKey string    `json:"privateKey,omitempty"`
	PublicKey  string    `json:"publicKey"`
	Peers      []VPNPeer `json:"peers"`
	// DefaultMode is the access given to new devices ("" = lan).
	DefaultMode string `json:"defaultMode,omitempty"`
	// UserDevices lets users add and revoke their own devices.
	UserDevices bool `json:"userDevices,omitempty"`
	// ExpiryWarnDays: how many days before a device expires the
	// administrator is warned (0 = 7, -1 = never).
	ExpiryWarnDays int `json:"expiryWarnDays,omitempty"`
	// Links are site-to-site tunnels imported from another StrataOS (this
	// NAS connects out), Client the outgoing tunnel (store/vpn.go).
	Links  []VPNLink `json:"links"` // always an array: the UI reads it unconditionally
	Client VPNClient `json:"client,omitzero"`
}

// VPNPeer is a device allowed to connect.
type VPNPeer struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Mode         string    `json:"mode"` // nas | lan | all
	IP           string    `json:"ip"`
	PublicKey    string    `json:"publicKey"`
	PrivateKey   string    `json:"privateKey,omitempty"`
	PresharedKey string    `json:"presharedKey,omitempty"`
	Disabled     bool      `json:"disabled"`
	CreatedAt    time.Time `json:"createdAt"`
	VPNPeerPolicy
}

// DDNS keeps a host name pointing at the public address.
type DDNS struct {
	Provider   string    `json:"provider"` // "" | duckdns | cloudflare | dynv6 | custom
	Hostname   string    `json:"hostname"`
	Token      string    `json:"token,omitempty"`
	ZoneID     string    `json:"zoneId,omitempty"`
	URL        string    `json:"url,omitempty"` // custom: update URL with {ip}
	LastIP     string    `json:"lastIp"`
	LastUpdate time.Time `json:"lastUpdate"`
	LastResult string    `json:"lastResult"`
}

// Ransomware: detection of mass renames/deletions over SMB (Samba audit log).
type Ransomware struct {
	Enabled   bool     `json:"enabled"`
	Threshold int      `json:"threshold"` // renames + deletions per user per minute
	Block     bool     `json:"block"`     // block the account and close its sessions
	Blocked   []string `json:"blocked"`   // accounts blocked by the protection
	// Traps puts decoy files in the shares: touching one freezes the share.
	Traps bool `json:"traps,omitempty"`
	// NFSPaused: NFS exports suspended after mass changes through NFS.
	NFSPaused bool `json:"nfsPaused,omitempty"`
}

// FileServices are the optional file access protocols.
type FileServices struct {
	WebDAV bool `json:"webdav"`
	// CalDAV serves the accounts' calendars at /caldav/<user>/ and their
	// address books at /carddav/<user>/ (CardDAV), for iPhone, Android and
	// Thunderbird (roadmap 0.15).
	CalDAV        bool `json:"calDAV,omitempty"`
	FTP           bool `json:"ftp"`
	FTPRequireTLS bool `json:"ftpRequireTls"`
	FTPPassiveMin int  `json:"ftpPassiveMin"`
	FTPPassiveMax int  `json:"ftpPassiveMax"`
	SFTP          bool `json:"sftp"`
}

// CloudSync keeps a folder of the NAS in sync with a cloud storage (rclone).
type CloudSync struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Provider string `json:"provider"` // s3 | b2 | drive | onedrive | dropbox | webdav | sftp
	// Params holds the provider settings, Secrets the credentials (never sent back to the UI).
	Params     map[string]string `json:"params"`
	Secrets    map[string]string `json:"secrets,omitempty"`
	LocalPath  string            `json:"localPath"`  // folder under /srv/strata
	RemotePath string            `json:"remotePath"` // bucket/folder or folder in the cloud
	Direction  string            `json:"direction"`  // upload | download | bisync
	// Encrypted turns on client-side encryption (rclone crypt): nothing leaves
	// the NAS readable, the cloud never sees file names or contents.
	Encrypted bool `json:"encrypted,omitempty"`
	Mirror    bool `json:"mirror"` // one-way: also delete what was deleted at the source
	// Import: a copy from the cloud made by the migration assistant (0.16,
	// Dropbox): download only, files already on the NAS are never replaced,
	// nothing is deleted, and running it again resumes where it stopped.
	Import   bool     `json:"import,omitempty"`
	Excludes []string `json:"excludes,omitempty"`
	BWLimit  string   `json:"bwLimit,omitempty"` // e.g. 10M
	Cron     string   `json:"cron"`
	Enabled  bool     `json:"enabled"`
	// Synced is set once a two-way sync has been initialised (rclone bisync --resync).
	Synced    bool          `json:"synced,omitempty"`
	CreatedAt time.Time     `json:"createdAt"`
	History   []ScheduleRun `json:"history"`
	// RestoreTest is the outcome of the last automatic restore test.
	RestoreTest *RestoreTest `json:"restoreTest,omitempty"`
	// TLS: certificate of a WebDAV server or S3 endpoint.
	TLSTrust
}

// RestoreTest is the outcome of a restore test: a sample of files restored
// from the newest version of a backup to a temporary folder and checked.
type RestoreTest struct {
	Time     time.Time `json:"time"`
	Status   string    `json:"status"`   // success | failed
	Files    int       `json:"files"`    // files restored
	Verified int       `json:"verified"` // of which compared with an unchanged original
	Bytes    int64     `json:"bytes"`
	Message  string    `json:"message"`
}

// Protection holds the data protection settings (0.10).
type Protection struct {
	// RestoreTestOff stops the monthly restore tests (on by default).
	RestoreTestOff bool `json:"restoreTestOff,omitempty"`
	// LastRestoreTest is when the restore tests last ran (all tasks).
	LastRestoreTest time.Time `json:"lastRestoreTest,omitzero"`
	// Computers backing up to this NAS, rescue system backups (store/computers.go).
	ComputerProtection
}

type State struct {
	// Schema is the layout version of the state file (0 before StrataOS 0.5).
	Schema int `json:"schema,omitempty"`
	// Setup: where the first-run wizard stands (nil: done, or set up
	// before the wizard kept its place).
	Setup *SetupState `json:"setup,omitempty"`
	// SetupClaim reserves the first-run setup (POST /api/setup) atomically:
	// while it stands and is younger than SetupClaimTTL, no other setup
	// request may create a system account, so two concurrent first setups
	// cannot leave an account behind without rollback. Cleared when the
	// setup completes or rolls back.
	SetupClaim *SetupClaim   `json:"setupClaim,omitempty"`
	Users      []*User       `json:"users"`
	Shares     []*Share      `json:"shares"`
	Volumes    []*Volume     `json:"volumes"`
	Schedules  []*Schedule   `json:"schedules"`
	Backups    []*BackupTask `json:"backups"`
	// Migrations: imports from another NAS into a share (store/migration.go).
	Migrations []*Migration `json:"migrations,omitempty"`
	Clouds     []*CloudSync `json:"cloudSyncs"`
	// CloudMounts: cloud folders mounted as local folders (always a list,
	// never omitted, so the interface always gets an array).
	CloudMounts []CloudMount    `json:"cloudMounts"`
	Tiering     Tiering         `json:"tiering"`
	Files       FileServices    `json:"fileServices"`
	Directory   Directory       `json:"directory"`
	HA          HA              `json:"ha"`
	Ransom      Ransomware      `json:"ransomware"`
	VPN         VPN             `json:"vpn"`
	Photos      Photos          `json:"photos"`
	DDNS        DDNS            `json:"ddns"`
	Links       []*ShareLink    `json:"links,omitempty"`
	Energy      Energy          `json:"energy"`
	Guard       Guard           `json:"guard"`
	Vaults      []*Vault        `json:"vaults,omitempty"`
	Fleet       Fleet           `json:"fleet"`
	Remote      Remote          `json:"remote,omitzero"`
	ISCSI       ISCSI           `json:"iscsi"`
	BurnIns     []*BurnInReport `json:"burnIns,omitempty"`
	Hardware    Hardware        `json:"hardware"`
	VMs         VMSettings      `json:"vmSettings"`
	Office      Office          `json:"office"`
	Media       Media           `json:"media,omitzero"`
	NVR         NVR             `json:"nvr,omitzero"`
	Console     Console         `json:"console,omitzero"` // appliance screen on the local display
	HDMI        HDMIConsole     `json:"hdmi,omitzero"`    // cinema menu on a TV plugged to the HDMI output
	// TVProfiles: the family members on the TV menu (store/tvprofiles.go).
	TVProfiles TVProfiles `json:"tvProfiles,omitzero"`
	// Agenda: the Agenda & Contacts app (store/agenda.go).
	Agenda Agenda `json:"agenda,omitzero"`
	// TwoFactor: two-factor authentication required for administrators (store/access.go).
	TwoFactor TwoFactorPolicy `json:"twoFactor,omitzero"`
	Mobile    Mobile          `json:"mobile,omitzero"`
	// OIDC: identity providers of the sign-in page; S3: the built-in S3
	// service (store/auth.go).
	OIDC []*OIDCProvider `json:"oidc,omitempty"`
	S3   S3Service       `json:"s3,omitzero"`
	// SSO: the NAS as the sign-in of its apps (store/sso.go).
	SSO SSO `json:"sso,omitzero"`
	// Transcoding: store/mediapower.go.
	Transcoding Transcoding `json:"transcoding,omitzero"`
	// NotesApp: settings of the Notes app (store/notesapp.go).
	NotesApp NotesApp `json:"notesApp,omitzero"`
	// RecipesApp: settings of the Recipes app (store/recipesapp.go).
	RecipesApp RecipesApp `json:"recipesApp,omitzero"`
	// BudgetApp: settings of the Budget app (store/budgetapp.go).
	BudgetApp BudgetApp `json:"budgetApp,omitzero"`
	// WarrantyApp: settings of the Warranties and invoices app (store/warrantyapp.go).
	WarrantyApp WarrantyApp `json:"warrantyApp,omitzero"`
	// JournalApp: settings of the Journal app (store/journalapp.go).
	JournalApp JournalApp `json:"journalApp,omitzero"`
	// PapersApp: settings of the "My papers" app (store/papersapp.go).
	PapersApp PapersApp `json:"papersApp,omitzero"`
	// LoansApp: settings of the Loans app (store/loansapp.go).
	LoansApp LoansApp `json:"loansApp,omitzero"`
	// UpkeepApp: settings of the Upkeep app (store/upkeepapp.go).
	UpkeepApp UpkeepApp `json:"upkeepApp,omitzero"`
	// KittyApp: settings of the Kitty app (store/kittyapp.go).
	KittyApp KittyApp `json:"kittyApp,omitzero"`
	// EmergencyApp: settings of the emergency vault app (store/emergencyapp.go).
	EmergencyApp EmergencyApp `json:"emergencyApp,omitzero"`
	// GuestsApp: the "Babysitter and guests" app (store/guestsapp.go).
	GuestsApp GuestsApp `json:"guestsApp,omitzero"`
	// Invites: invitation links of Users and groups, and the accounts
	// waiting for approval (internal/invites, api/h_invites.go).
	Invites      []*invites.Invite      `json:"invites,omitempty"`
	Applications []*invites.Application `json:"applications,omitempty"`
	// HealthApp: settings of the Health record app (store/healthapp.go).
	HealthApp HealthApp `json:"healthApp,omitzero"`
	// ParcelsApp: settings of the Parcels app (store/parcelsapp.go).
	ParcelsApp ParcelsApp `json:"parcelsApp,omitzero"`
	// GardenApp: settings of the Plants and garden app (store/gardenapp.go).
	GardenApp GardenApp `json:"gardenApp,omitzero"`
	// SubscriptionsApp: settings of the Subscriptions app (store/subscriptionsapp.go).
	SubscriptionsApp SubscriptionsApp `json:"subscriptionsApp,omitzero"`
	// ChatApp: settings of the family chat (store/chatapp.go).
	ChatApp ChatApp `json:"chatApp,omitzero"`
	// NewsApp: settings of the News app (store/newsapp.go).
	NewsApp NewsApp `json:"newsApp,omitzero"`
	// LibraryApp: settings of the Home library app (store/libraryapp.go).
	LibraryApp LibraryApp `json:"libraryApp,omitzero"`
	// Parental: the network parental control (internal/parental).
	Parental parental.Config `json:"parental,omitzero"`
	// MusicApp: settings of the Music app (store/musicapp.go).
	MusicApp MusicApp `json:"musicApp,omitzero"`
	// MealsApp: settings of the Meal planning app (store/mealsapp.go).
	MealsApp MealsApp `json:"mealsApp,omitzero"`
	// DashboardApp: the family dashboard and its wall tablets (store/dashboardapp.go).
	DashboardApp DashboardApp `json:"dashboardApp,omitzero"`
	// SchoolApp: settings of the School app (store/schoolapp.go).
	SchoolApp SchoolApp `json:"schoolApp,omitzero"`
	// FamilyTreeApp: settings of the Family tree app (store/familytreeapp.go).
	FamilyTreeApp FamilyTreeApp `json:"familyTreeApp,omitzero"`
	// AppStore: which of StrataOS's own apps are installed or turned off
	// (store/appstore.go).
	AppStore AppStore `json:"appStore,omitzero"`
	// Speech: speech-to-text settings and background work (store/speech.go).
	Speech Speech `json:"speech,omitzero"`
	// MediaServers: Jellyfin and Plex as integrated by StrataOS, by id
	// (store/mediaservers.go).
	MediaServers map[string]*MediaServer `json:"mediaServers,omitempty"`
	// Syncthing: the NAS's Syncthing installed as a package (store/syncthing.go).
	Syncthing *Syncthing `json:"syncthing,omitempty"`
	// SaaSAccounts: Microsoft 365 and Google accounts backed up by the NAS
	// (store/saasbackup.go).
	SaaSAccounts []*SaaSAccount `json:"saasAccounts,omitempty"`
	// Mail: the built-in mail server (store/mail.go, internal/mail).
	Mail Mail `json:"mail,omitzero"`

	// DiskReplacements: guided disk replacements, newest last (store/diskreplace.go).
	DiskReplacements []*DiskReplacement `json:"diskReplacements,omitempty"`
	// SysDiskOps: mirroring of the system disk and moves of the system to
	// another disk, newest last; SysBackups: system backups (store/sysdisk.go).
	SysDiskOps []*SysDiskOp `json:"sysDiskOps,omitempty"`
	SysBackups []*SysBackup `json:"sysBackups,omitempty"`

	// Cluster of NAS and Ceph storage (store/cluster.go).
	Cluster Cluster `json:"cluster,omitzero"`
	Ceph    Ceph    `json:"ceph,omitzero"`
	// Network is the configuration StrataOS applied (links it manages).
	Network *network.Config `json:"network,omitempty"`
	UPS     *ups.Config     `json:"ups,omitempty"`

	// Firewall: guests' firewalls, security groups, address sets and the
	// NAS firewall (internal/firewall).
	Firewall *firewall.Config `json:"firewall,omitempty"`

	// ConfigBackup: automatic exports of this configuration.
	ConfigBackup ConfigBackup `json:"configBackup,omitzero"`
	Events       []Event      `json:"events"`
	// LogAlert: the events the administrator asked to be told about, and the
	// last ones told (api/log_alerts.go).
	LogAlert LogAlert `json:"logAlert,omitzero"`
	// Logins: the last sign-in attempts, successful or not (store/logins.go).
	Logins []Login `json:"logins,omitempty"`
	// Devices: the browser/app signatures already seen per account (sign-ins),
	// to recognize a new device (store/logins.go).
	Devices  map[string][]string `json:"devices,omitempty"`
	Settings Settings            `json:"settings"`

	// Updates: update channel and automatic updates.
	Updates AutoUpdates `json:"updates,omitzero"`
	// RPiKernel: switch of a Raspberry Pi to the Raspberry Pi kernels.
	RPiKernel RPiKernel `json:"rpiKernel,omitzero"`
	// Advisor: security advisor (ignored items, last run).
	Advisor Advisor `json:"advisor,omitzero"`
	// DistUpgrade: the Debian release upgrade (store/distupgrade.go).
	DistUpgrade DistUpgrade `json:"distUpgrade,omitzero"`
	// Space: cleanup of the system disk after updates (store/space.go).
	Space SystemSpace `json:"space,omitzero"`
	// CatalogSources: community app catalogs of the App Center (store/catalog.go).
	CatalogSources []*CatalogSource `json:"catalogSources,omitempty"`
	// DockerRegistries: private container registry logins (store/docker.go).
	DockerRegistries []DockerRegistry `json:"dockerRegistries,omitempty"`
	// DockerData: the volume holding Docker's data and the apps' (store/docker.go).
	DockerData DockerData `json:"dockerData,omitzero"`
	// Protection: 3-2-1 assistant and restore tests.
	Protection Protection `json:"protection,omitzero"`

	// Datastores: backup repositories shared by tasks (store/datastore.go).
	Datastores []*Datastore `json:"datastores,omitempty"`

	// AssistantChats: saved conversations of the web assistant, per user
	// (store/assistant.go).
	AssistantChats []*AssistantChat `json:"assistantChats,omitempty"`

	// AssistantUsage: tokens used by each account, per month ("2006-01").
	AssistantUsage map[string]map[string]int64 `json:"assistantUsage,omitempty"`
	// AssistantMemory: what the assistant remembers for each account
	// (markdown), visible and erasable by its owner.
	AssistantMemory map[string]string `json:"assistantMemory,omitempty"`
	// DLSeen: the RSS/Atom items already downloaded (feed URL + item id),
	// so a watched feed is only fetched for new items.
	DLSeen map[string]bool `json:"dlSeen,omitempty"`
	// DLOwners maps a download (aria2 gid) to the account that added it:
	// only its owner (or an administrator) may pause, resume or remove it, and
	// only they see it in the queue. "" marks a feed download (admin-managed).
	DLOwners map[string]string `json:"dlOwners,omitempty"`
	// DLStages: the staging folders of the downloads (absolute path → where
	// the files go and for whom), delivered when complete (h_dl.go).
	DLStages map[string]*DLStage `json:"dlStages,omitempty"`

	// Routines: automation rules "if → then" (h_routines.go).
	Routines []*Routine `json:"routines,omitempty"`

	// UI: interface level and getting-started list (store/ui.go).
	UI UIState `json:"ui,omitzero"`

	// SmartResults: the SMART self-tests run by the disk test plans and by
	// "Test now" (0.24), newest first, a few per disk (smarttest.go).
	SmartResults []SmartResult `json:"smartResults,omitempty"`
}

const maxEvents = 2000

// Store guards State behind a mutex and persists it on every mutation.
type Store struct {
	mu    sync.RWMutex
	path  string
	st    State
	saved []byte // the state as last written (or read): restored when a write fails
	// olderNote: set when a newer state was put aside (olderLayout).
	olderNote string

	chMu    sync.Mutex
	changed chan struct{} // closed by the next saved Update

	// OnEvent is called with every event recorded, the lock held: it must not
	// block nor use the store. Set before the store is shared.
	OnEvent func(Event)
}

// Changed returns a channel closed when the state is next changed (a saved
// Update): loops of features that are off wait on it instead of polling
// their setting.
func (s *Store) Changed() <-chan struct{} {
	s.chMu.Lock()
	defer s.chMu.Unlock()
	if s.changed == nil {
		s.changed = make(chan struct{})
	}
	return s.changed
}

func (s *Store) signalChanged() {
	s.chMu.Lock()
	if s.changed != nil {
		close(s.changed)
		s.changed = nil
	}
	s.chMu.Unlock()
}

// schema is the layout version of state.json that this version reads and
// writes. Bump it, with one more step in migrations, whenever a change of
// the state is not readable as it is by the code before it: a field
// renamed, moved, split or given another meaning. A new field whose zero
// value means "as before" needs no bump. See docs/UPGRADING.md.
const schema = 1

// migrations[n] turns a state of layout n into layout n+1. Open runs the
// steps a state needs, in order, once: the state is then saved with the
// current layout. Steps are never removed or reordered (a NAS may skip
// many versions in one upgrade).
var migrations = []func(st *State){
	// 0 → 1 (0.5): notifications were in French by default before.
	func(st *State) {
		if st.Settings.NotifyLang == "" && len(st.Users) > 0 {
			st.Settings.NotifyLang = "fr"
		}
	},
}

// migrateState brings st from layout from to the layout len(steps).
func migrateState(st *State, from int, steps []func(*State)) {
	for v := max(from, 0); v < len(steps); v++ {
		steps[v](st)
	}
	st.Schema = len(steps)
}

// NewerStateError: state.json was written by a newer StrataOS, with a
// layout this version does not know. It is left untouched (reading it and
// saving it again would drop or misread what the newer version wrote).
type NewerStateError struct {
	Path           string
	Found, Support int
}

func (e *NewerStateError) Error() string {
	return fmt.Sprintf("%s was written by a newer version of StrataOS (settings format %d, this version reads up to %d). "+
		"Nothing was changed: install that newer version (or a later one) again to start StrataOS with these settings", e.Path, e.Found, e.Support)
}

// stateSchema reads only the layout version of a state file.
func stateSchema(data []byte) (int, error) {
	var h struct {
		Schema int `json:"schema"`
	}
	err := json.Unmarshal(data, &h)
	return h.Schema, err
}

// layoutCopy is the copy of the state kept in layout n before it is
// migrated further: an older version that finds a newer state (after going
// back to it) starts from it instead of refusing to start.
func (s *Store) layoutCopy(n int) string { return fmt.Sprintf("%s.schema%d", s.path, n) }

// olderLayout handles a state written in a newer layout: back to the copy
// of this layout kept before the upgrade (the newer state is kept aside, as
// state.json.schema<N>), or a NewerStateError when there is none.
func (s *Store) olderLayout(data []byte, found int) ([]byte, error) {
	prev, err := os.ReadFile(s.layoutCopy(schema))
	if err != nil {
		return nil, &NewerStateError{Path: s.path, Found: found, Support: schema}
	}
	if v, err := stateSchema(prev); err != nil || v != schema {
		return nil, &NewerStateError{Path: s.path, Found: found, Support: schema}
	}
	if err := sys.WriteFileAtomic(s.layoutCopy(found), data, 0o600); err != nil {
		return nil, err
	}
	if err := sys.WriteFileAtomic(s.path, prev, 0o600); err != nil {
		return nil, err
	}
	slog.Warn("state.json was written by a newer version: the settings as they were before that upgrade are used",
		"newer", s.layoutCopy(found), "format", found)
	s.olderNote = fmt.Sprintf("Settings written by a newer version of StrataOS (format %d) found: the settings as they were before that upgrade are used. Changes made since are kept aside in %s.", found, s.layoutCopy(found))
	return prev, nil
}

func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	// Holds password hashes, sessions, the TLS key and the SMTP password.
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	s := &Store{path: filepath.Join(dir, "state.json")}
	s.st.Settings = Settings{Workgroup: "WORKGROUP", ServerString: "StrataOS", SessionHours: 12, SMBMinProto: "SMB2_10", SMTPPort: 587, TrashDays: 30}
	s.st.Schema = schema
	defaults := s.st.Settings
	data, err := os.ReadFile(s.path)
	if err == nil {
		// A state from a newer version is never read, let alone saved again.
		if v, err := stateSchema(data); err == nil && v > schema {
			if data, err = s.olderLayout(data, v); err != nil {
				return nil, err
			}
		}
		s.st.Schema = 0
		if err := json.Unmarshal(data, &s.st); err != nil {
			// Damaged: kept aside, and the copy of the last good start used.
			bad := err
			_ = sys.LoadJSON(s.path, &State{})
			prev, perr := os.ReadFile(s.path + ".prev")
			if perr != nil {
				return nil, bad
			}
			if v, err := stateSchema(prev); err == nil && v > schema {
				return nil, &NewerStateError{Path: s.path + ".prev", Found: v, Support: schema}
			}
			s.st = State{Settings: defaults}
			if err := json.Unmarshal(prev, &s.st); err != nil {
				return nil, bad
			}
			slog.Error("state.json damaged: the copy of the last start is used", "err", bad)
			data = prev
		}
		s.saved = data
		// The copy of a good state, for a damaged state.json.
		_ = sys.WriteFileAtomic(s.path+".prev", data, 0o600)
		if from := s.st.Schema; from < schema {
			// The state as it was, for going back to the version before.
			if err := sys.WriteFileAtomic(s.layoutCopy(from), data, 0o600); err != nil {
				return nil, fmt.Errorf("copy of the settings before their migration: %w", err)
			}
			migrateState(&s.st, from, migrations)
			slog.Info("settings migrated", "from", from, "to", schema)
		}
		// 0.15.6: the single assistant setting becomes the first provider
		// (every start: a downgrade writes the single setting again).
		s.st.Settings.MigrateAssistant()
		s.st.Schema = schema
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if s.olderNote != "" {
		s.st.Events = append(s.st.Events, Event{Time: time.Now(), Level: "warning", Category: "system", Message: s.olderNote})
	}
	return s, nil
}

func (s *Store) saveLocked() error {
	// On disk, the default assistant provider is also written in the
	// single-provider fields of 0.15.5, so a downgrade keeps the assistant
	// (Open clears them again: the providers are the reference).
	st := s.st
	st.Settings = st.Settings.WithLegacyAssistant()
	data, err := json.MarshalIndent(&st, "", "  ")
	if err != nil {
		return err
	}
	if err := sys.WriteFileAtomic(s.path, data, 0o600); err != nil {
		return err
	}
	// .prev follows every good save (Open seeds it at startup): a damaged
	// state.json then falls back to the last good state, not to the state of
	// the last start, so deleted users and revoked tokens cannot resurrect.
	_ = sys.WriteFileAtomic(s.path+".prev", data, 0o600)
	s.saved = data
	return nil
}

// ErrNotSaved wraps a failure to write the state (disk full, read-only).
var ErrNotSaved = errors.New("the change could not be saved on the system disk (full or read-only?)")

// Read runs fn with a read lock.
func (s *Store) Read(fn func(st *State)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fn(&s.st)
}

// restoreLocked resets the in-memory state to the last persisted one.
func (s *Store) restoreLocked() {
	if s.saved == nil {
		return
	}
	fresh := State{}
	if json.Unmarshal(s.saved, &fresh) == nil {
		fresh.Schema = schema
		s.st = fresh
	}
}

// Update runs fn with a write lock and persists the state if fn succeeds.
func (s *Store) Update(fn func(st *State) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := fn(&s.st); err != nil {
		// A callback that mutated the state and then failed must not leave
		// ghost changes in memory (the next successful Update would persist
		// them): back to the last persisted state.
		s.restoreLocked()
		return err
	}
	if err := s.saveLocked(); err != nil {
		// What is in memory must stay what is on disk: a setting that
		// seems applied but is lost at the next restart is worse than an
		// error now.
		s.restoreLocked()
		slog.Error("state not saved", "err", err)
		return fmt.Errorf("%w: %v", ErrNotSaved, err)
	}
	s.signalChanged()
	return nil
}

// LogLocked records an event from inside an Update callback (the lock is held).
func (s *Store) LogLocked(st *State, level, category, user, msg string) {
	ev := Event{Time: time.Now(), Level: level, Category: category, User: user, Message: msg}
	st.Events = append(st.Events, ev)
	if len(st.Events) > maxEvents {
		st.Events = st.Events[len(st.Events)-maxEvents:]
	}
	if s.OnEvent != nil {
		s.OnEvent(ev)
	}
}

// Log records an audit/system event.
func (s *Store) Log(level, category, user, msg string) {
	_ = s.Update(func(st *State) error {
		s.LogLocked(st, level, category, user, msg)
		return nil
	})
}

func (st *State) User(name string) *User {
	for _, u := range st.Users {
		if u.Username == name {
			return u
		}
	}
	return nil
}

func (st *State) Share(name string) *Share {
	for _, sh := range st.Shares {
		if sh.Name == name {
			return sh
		}
	}
	return nil
}

func (st *State) Backup(id string) *BackupTask {
	for _, b := range st.Backups {
		if b.ID == id {
			return b
		}
	}
	return nil
}

func (st *State) Cloud(id string) *CloudSync {
	for _, c := range st.Clouds {
		if c.ID == id {
			return c
		}
	}
	return nil
}

func (st *State) Schedule(id string) *Schedule {
	for _, s := range st.Schedules {
		if s.ID == id {
			return s
		}
	}
	return nil
}

func (st *State) Volume(id string) *Volume {
	for _, v := range st.Volumes {
		if v.ID == id {
			return v
		}
	}
	return nil
}
