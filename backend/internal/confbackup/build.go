package confbackup

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"strataos/internal/budget"
	"strataos/internal/chat"
	"strataos/internal/emergency"
	"strataos/internal/familytree"
	"strataos/internal/filelock"
	"strataos/internal/firewall"
	"strataos/internal/garden"
	"strataos/internal/guard"
	"strataos/internal/guests"
	"strataos/internal/healthbook"
	"strataos/internal/journal"
	"strataos/internal/kitty"
	"strataos/internal/library"
	"strataos/internal/loans"
	"strataos/internal/meals"
	"strataos/internal/music"
	"strataos/internal/network"
	"strataos/internal/news"
	"strataos/internal/notes"
	"strataos/internal/parcels"
	"strataos/internal/parental"
	"strataos/internal/recipes"
	"strataos/internal/saasbackup"
	"strataos/internal/school"
	"strataos/internal/store"
	"strataos/internal/subscriptions"
	"strataos/internal/upkeep"
	"strataos/internal/ups"
	"strataos/internal/warranty"
)

// Secrets is the content of the encrypted section.
type Secrets struct {
	Settings map[string]string            `json:"settings,omitempty"` // smtpPassword, telegramToken, ntfyToken, metricsToken
	Users    map[string]UserSecrets       `json:"users,omitempty"`
	Backups  map[string]BackupSecrets     `json:"backups,omitempty"` // by task ID
	Clouds   map[string]map[string]string `json:"clouds,omitempty"`
	Stacks   map[string]string            `json:"stacks,omitempty"` // complete .env
	VPN      *VPNSecrets                  `json:"vpn,omitempty"`
	DDNS     string                       `json:"ddns,omitempty"`
	UPS      map[string]string            `json:"ups,omitempty"` // remotePassword, sharePassword
	HA       map[string]string            `json:"ha,omitempty"`  // authPass, token
	LDAPBind string                       `json:"ldapBind,omitempty"`
	// Tiering: "key" (the encryption key of the files kept in the cloud)
	// and "secretKey" (of the bucket).
	Tiering  map[string]string            `json:"tiering,omitempty"`
	Vaults   map[string]map[string]string `json:"vaults,omitempty"` // vault ID → client ID → token hash
	Fleet    map[string]string            `json:"fleet,omitempty"`  // member ID → token
	AutoPass string                       `json:"autoPassphrase,omitempty"`
	// Since 0.12.
	OIDC       map[string]string        `json:"oidc,omitempty"`       // provider ID → client secret
	S3Keys     map[string]string        `json:"s3Keys,omitempty"`     // access key → secret key
	Datastores map[string]BackupSecrets `json:"datastores,omitempty"` // by repository ID
	SSO        map[string]string        `json:"sso,omitempty"`        // client ID → secret
	// Network: wireless passphrases of the exported network configuration
	// ("wifi:<iface>", "ap", "vnet:<id>:<peer>").
	Network map[string]string `json:"network,omitempty"`
	// Notes: the notes of the Notes app (text, folders, tags and sharing;
	// not their attachments or earlier versions). Private family data:
	// only ever in the encrypted part.
	Notes []notes.Note `json:"notes,omitempty"`
	// Recipes: the recipes of the Recipes app (text, tags and sharing; not
	// their photos). Private family data: only ever in the encrypted part.
	Recipes []recipes.Recipe `json:"recipes,omitempty"`
	// Budget: the household budgets of the Budget app (accounts,
	// categories, rules, transactions, sharing). Private family data: only
	// ever in the encrypted part.
	Budget []budget.Book `json:"budget,omitempty"`
	// Warranty: the home inventory of the Warranties and invoices app
	// (items and sharing; not their photos and files, which stay in the
	// data backups). Private family data: only ever in the encrypted part.
	Warranty []warranty.Item `json:"warranty,omitempty"`
	// Journal: the entries of the Journal app (text, day, place, the paths
	// of their photos and their sharing; not the photos). Private family
	// data: only ever in the encrypted part.
	Journal []journal.Entry `json:"journal,omitempty"`
	// Loans: the loans of the Loans app (what, with whom, dates, sharing;
	// not their photos). Private family data: only ever in the encrypted
	// part.
	Loans []loans.Loan `json:"loans,omitempty"`
	// Upkeep: the house and car logbook of the Upkeep app (assets, their
	// history, tasks and mileage; not the invoice files). Private family
	// data: only ever in the encrypted part.
	Upkeep []upkeep.Asset `json:"upkeep,omitempty"`
	// Kitty: the groups of the Kitty app (participants, expenses, rates
	// and sharing). Private family data: only ever in the encrypted part.
	Kitty []kitty.Group `json:"kitty,omitempty"`
	// Emergency: the emergency vaults (internal/emergency), decrypted from
	// the NAS key and sealed here with the export passphrase. Private family
	// data: only ever in the encrypted part.
	Emergency []emergency.Vault `json:"emergency,omitempty"`
	// Guests: the house books of the guest passes app (Wi-Fi passwords,
	// instructions, emergency contacts; not the passes). Private family
	// data: only ever in the encrypted part.
	Guests []guests.Home `json:"guests,omitempty"`
	// Health: the family health records of the Health record app (records,
	// entries and who sees them; not their scans, which stay in the data
	// backups). Private family data: only ever in the encrypted part.
	Health []healthbook.Record `json:"health,omitempty"`
	// Parcels: the parcels followed in the Parcels app (numbers, names,
	// statuses, sharing). Private family data: only ever in the encrypted part.
	Parcels []parcels.Parcel `json:"parcels,omitempty"`
	// Garden: the plants and the garden journal of the Plants and garden
	// app (texts, dates and sharing; not their photos). Private family
	// data: only ever in the encrypted part.
	Garden *garden.Backup `json:"garden,omitempty"`
	// Subscriptions: the subscriptions of the Subscriptions app, with their
	// sharing. Private family data: only ever in the encrypted part.
	Subscriptions []subscriptions.Sub `json:"subscriptions,omitempty"`
	// Chat: the conversations of the family chat with their messages (not
	// their photos and files). Private family data: only ever in the
	// encrypted part.
	Chat []chat.Backup `json:"chat,omitempty"`
	// News: the feeds followed in the News app (addresses, names, folders
	// and sharing; not the articles). Private: only in the encrypted part.
	News []news.Sub `json:"news,omitempty"`
	// Library: the items of the Home library app (titles, shelves,
	// sharing; not their covers). Family data: encrypted part only.
	Library []library.Item `json:"library,omitempty"`
	// Music: the playlists and favourite songs of the Music app (by file
	// path). Private family data: only ever in the encrypted part.
	Music *music.Backup `json:"music,omitempty"`
	// PhotoFavorites: the favourite photos and videos of each account
	// (account → file paths). Private: only ever in the encrypted part.
	PhotoFavorites map[string][]string `json:"photoFavorites,omitempty"`
	// Meals: the meal plans of the Meal planning app (plans, sharing and
	// meals). Private family data: only ever in the encrypted part.
	Meals []meals.Plan `json:"meals,omitempty"`
	// School: the children's profiles of the School app (timetable,
	// homework, school events, sharing). Private family data: only ever in
	// the encrypted part.
	School []school.Child `json:"school,omitempty"`
	// FamilyTree: the trees of the Family tree app (people, families, the
	// paths of their photos, the ids of their memories, sharing; not the
	// photos). Private family data: only ever in the encrypted part.
	FamilyTree []familytree.Tree `json:"familyTree,omitempty"`
	// Syncthing: the settings and device keys of the NAS's Syncthing
	// installed as a package (config.xml, cert.pem, key.pem…), the shared
	// folders it is given. Its private key: only ever in the encrypted part.
	Syncthing *SyncthingBackup `json:"syncthing,omitempty"`
	// SaaS: the Microsoft 365 and Google account backups with what lets
	// the NAS read the accounts (refresh tokens, app secrets, service
	// account keys), in clear inside this encrypted part only: the NAS
	// that imports them seals them again under its own key.
	SaaS []SaaSAccount `json:"saasAccounts,omitempty"`
	// FileLabels: the shared labels of the shared folders (by share path:
	// the labels and the paths that carry them; file names are private
	// data, so only in the encrypted part). Locks are not kept.
	FileLabels map[string]filelock.ShareLabels `json:"fileLabels,omitempty"`
	// Mail: the mail server's settings (domains with their DKIM private
	// keys, mailboxes, aliases, relay with its password). Only ever in the
	// encrypted part; the mail itself is in the data backups.
	Mail *store.Mail `json:"mail,omitempty"`
}

// SyncthingBackup is the NAS's Syncthing in the encrypted part.
type SyncthingBackup struct {
	DeviceID string            `json:"deviceID"`
	Files    map[string][]byte `json:"files"` // file of its home → content
	Binds    []store.MediaBind `json:"binds,omitempty"`
	Folders  map[string]string `json:"folders,omitempty"` // shared folder path → folder ID
}

// SaaSAccount is an account backup and its secrets.
type SaaSAccount struct {
	Account store.SaaSAccount  `json:"account"`
	Secrets saasbackup.Secrets `json:"secrets"`
}

// secretNameRe matches the Go field names that hold a secret in an exported
// structure (password, token, key, PSK, refresh token…).
var secretNameRe = regexp.MustCompile(`(?i)(pass|secret|token|key|psk|credential|refresh|dsn|cookie|seed|bearer|privatekey|authpass)`)
var authNameRe = regexp.MustCompile(`(?i)^(auth|authorization|oauth|basicauth)$`)
var urlCredRe = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*://[^/@\s:]+:[^/@\s]+@`)

func looksSecret(owner string) bool {
	return (secretNameRe.MatchString(owner) || authNameRe.MatchString(owner)) && !notSecrets[owner] && !strings.HasSuffix(owner, "PublicKey")
}
func plainSecretValue(owner, v string) bool {
	return v != "" && v != Masked && (looksSecret(owner) || urlCredRe.MatchString(v))
}

// notSecrets are the field names that match secretNameRe but hold no secret
// (identifiers or public material): they stay in the readable part.
var notSecrets = map[string]bool{
	"AccessKey":  true, // S3 access key: an identifier, the secret is SecretKey
	"PublicKey":  true,
	"KeyUV":      true, // two-factor policy: a key is required, not a key itself
	"OriginKey":  true, // "fleet:<id>" / "cluster:<id>": a link identifier
	"WebhookTLS": true,
	"NtfyTLS":    true,
	"TokenHash":  true, // already masked at export
	"SSOSubject": true,
	"WebAuthnID": true,
	"KeyFile":    true, // a path, not a key
}

// findPlainSecrets walks an exported structure and returns the paths of every
// string value whose owning field name looks like a secret and whose value is
// neither empty nor Masked. Used by Build (a loud warning) and by the tests
// (a failure: a new secret field must be masked explicitly, in Build and Merge).
func findPlainSecrets(v any) []string {
	var out []string
	var walk func(rv reflect.Value, path, owner string, depth int)
	walk = func(rv reflect.Value, path, owner string, depth int) {
		if depth > 14 {
			return
		}
		switch rv.Kind() {
		case reflect.Pointer, reflect.Interface:
			if !rv.IsNil() {
				walk(rv.Elem(), path, owner, depth+1)
			}
		case reflect.Struct:
			t := rv.Type()
			for i := 0; i < rv.NumField(); i++ {
				f := t.Field(i)
				if f.PkgPath != "" { // unexported
					continue
				}
				walk(rv.Field(i), path+"."+f.Name, f.Name, depth+1)
			}
		case reflect.Slice, reflect.Array:
			if rv.Type().Elem().Kind() == reflect.Uint8 {
				if rv.Len() > 0 && looksSecret(owner) && string(rv.Bytes()) != Masked {
					out = append(out, path)
				}
				return
			}
			for i := 0; i < rv.Len(); i++ {
				walk(rv.Index(i), fmt.Sprintf("%s[%d]", path, i), owner, depth+1)
			}
		case reflect.Map:
			for _, k := range rv.MapKeys() {
				o := owner
				if k.Kind() == reflect.String && looksSecret(k.String()) {
					o = k.String()
				}
				walk(rv.MapIndex(k), path+"["+fmt.Sprint(k.Interface())+"]", o, depth+1)
			}
		case reflect.String:
			if plainSecretValue(owner, rv.String()) {
				out = append(out, path)
			}
		}
	}
	walk(reflect.ValueOf(v), "Config", "", 0)
	return out
}

// UserSecrets lets an account sign in again without a new password.
type UserSecrets struct {
	PasswordHash  string   `json:"passwordHash,omitempty"` // bcrypt, web sign-in
	Shadow        string   `json:"shadow,omitempty"`       // crypt(3), /etc/shadow
	SMB           string   `json:"smb,omitempty"`          // pdbedit smbpasswd line (NT hash)
	TOTPSecret    string   `json:"totpSecret,omitempty"`
	RecoveryCodes []string `json:"recoveryCodes,omitempty"`
	// Passkeys hold no secret (public keys), but only make sense on an
	// account restored with its password.
	WebAuthnID []byte          `json:"webauthnId,omitempty"`
	Passkeys   []store.Passkey `json:"passkeys,omitempty"`
}

type BackupSecrets struct {
	Password       string `json:"password,omitempty"`
	SecretKey      string `json:"secretKey,omitempty"`
	VaultToken     string `json:"vaultToken,omitempty"`
	RemotePassword string `json:"remotePassword,omitempty"` // rsync daemon or SMB password
	SSHPassword    string `json:"sshPassword,omitempty"`    // sshpass fallback
}

type VPNSecrets struct {
	PrivateKey string               `json:"privateKey,omitempty"`
	Peers      map[string][2]string `json:"peers,omitempty"`  // peer ID → private key, preshared key
	Links      map[string][2]string `json:"links,omitempty"`  // site link ID → private key, preshared key
	Client     map[string]string    `json:"client,omitempty"` // outgoing tunnel: privateKey, presharedKey
}

// LinuxUser is what the system knows of an account.
type LinuxUser struct {
	UID, GID int
	Groups   []string
	Shadow   string
}

// Source gathers what an export reads: a copy of the state, and what the
// system holds outside of it.
type Source struct {
	State   store.State
	System  *System
	Groups  []Group
	Linux   map[string]LinuxUser
	SMB     map[string]string // smbpasswd line per user
	Quotas  []Quota
	Pools   []Volume // ZFS pools (the volumes come from the state)
	Stacks  []Stack  // with their complete .env
	Network *network.Config
	Now     time.Time
}

// mask replaces a set secret by Masked and returns its value.
func mask(p *string) string {
	v := *p
	if v != "" {
		*p = Masked
	}
	return v
}

func put(m map[string]string, k, v string) {
	if v != "" {
		m[k] = v
	}
}

// secretEnvRe matches .env keys holding passwords, tokens or keys.
var secretEnvRe = regexp.MustCompile(`(?i)(pass|secret|token|key|pwd)`)

// RedactEnv masks the password-like values of an .env file.
func RedactEnv(env string) string {
	lines := strings.Split(env, "\n")
	for i, l := range lines {
		k, v, ok := strings.Cut(l, "=")
		if ok && v != "" && !strings.HasPrefix(strings.TrimSpace(k), "#") && secretEnvRe.MatchString(k) {
			lines[i] = k + "=" + Masked
		}
	}
	return strings.Join(lines, "\n")
}

// MergeEnv takes the masked values of env from cur (same key), or empties
// them when cur does not have the key.
func MergeEnv(env, cur string) string {
	have := map[string]string{}
	for _, l := range strings.Split(cur, "\n") {
		if k, v, ok := strings.Cut(l, "="); ok {
			have[k] = v
		}
	}
	lines := strings.Split(env, "\n")
	for i, l := range lines {
		if k, v, ok := strings.Cut(l, "="); ok && v == Masked {
			lines[i] = k + "=" + have[k]
		}
	}
	return strings.Join(lines, "\n")
}

// cloneJSON deep-copies v through JSON. Build works on clones only: masking
// must never write through a slice or map shared with the live state.
func cloneJSON[T any](v T) T {
	b, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var out T
	if err := json.Unmarshal(b, &out); err != nil {
		return v
	}
	return out
}

// Build makes the readable configuration and its secrets. It never mutates
// src: the state (and the other slices it reads) are deep-cloned first, so
// masking a secret in the export cannot destroy the live value.
func Build(src Source) (Config, Secrets) {
	st := cloneJSON(src.State)
	st.Settings.AssistantProviderID = src.State.Settings.AssistantProviderID
	src.System = cloneJSON(src.System)
	src.Groups = cloneJSON(src.Groups)
	src.Quotas = cloneJSON(src.Quotas)
	src.Pools = cloneJSON(src.Pools)
	src.Stacks = cloneJSON(src.Stacks)
	sec := Secrets{Settings: map[string]string{}, Users: map[string]UserSecrets{}, Backups: map[string]BackupSecrets{}, Clouds: map[string]map[string]string{}, Stacks: map[string]string{}, UPS: map[string]string{}, HA: map[string]string{}, Vaults: map[string]map[string]string{}, Fleet: map[string]string{}}
	c := Config{System: src.System, Groups: src.Groups, Quotas: src.Quotas, Network: exportNetwork(src.Network, &sec)}

	set := st.Settings
	put(sec.Settings, "smtpPassword", mask(&set.SMTPPassword))
	put(sec.Settings, "telegramToken", mask(&set.TelegramToken))
	put(sec.Settings, "ntfyToken", mask(&set.NtfyToken))
	put(sec.Settings, "metricsToken", mask(&set.MetricsToken))
	// Every other secret of the settings goes to the encrypted section too
	// (the readable part only ever holds "********" for them).
	put(sec.Settings, "acmeToken", mask(&set.ACMEToken))
	put(sec.Settings, "assistantKey", mask(&set.AssistantKey))
	put(sec.Settings, "webhookUrl", mask(&set.WebhookURL)) // may embed a credential
	put(sec.Settings, "ntfyUrl", mask(&set.NtfyURL))
	put(sec.Settings, "osApiKey", mask(&set.OSApiKey))
	put(sec.Settings, "osPass", mask(&set.OSPass))
	put(sec.Settings, "chatgptAccess", mask(&set.ChatGPTAccess))
	put(sec.Settings, "chatgptRefresh", mask(&set.ChatGPTRefresh))
	provSeen := map[string]int{}
	for i := range set.AssistantProviders {
		p := &set.AssistantProviders[i]
		n := provSeen[p.ID]
		provSeen[p.ID]++
		base := fmt.Sprintf("provider:%s#%d", p.ID, n)
		put(sec.Settings, base+":key", mask(&p.Key))
		put(sec.Settings, base+":access", mask(&p.ChatGPTAccess))
		put(sec.Settings, base+":refresh", mask(&p.ChatGPTRefresh))
	}
	c.Settings = &set

	c.Users = []User{}
	for _, u := range st.Users {
		x := User{Username: u.Username, FullName: u.FullName, Email: u.Email, Role: u.Role, Disabled: u.Disabled, SSH: u.SSH, Source: u.Source, Groups: []string{}}
		us := UserSecrets{PasswordHash: u.PasswordHash, TOTPSecret: u.TOTPSecret, RecoveryCodes: u.RecoveryCodes, WebAuthnID: u.WebAuthnID, Passkeys: u.Passkeys}
		if l, ok := src.Linux[u.Username]; ok && u.Source == "" {
			x.UID, x.GID, us.Shadow, us.SMB = l.UID, l.GID, l.Shadow, src.SMB[u.Username]
			x.Groups = append(x.Groups, l.Groups...)
		}
		x.Password, x.TwoFactor = us.PasswordHash, us.TOTPSecret
		mask(&x.Password)
		mask(&x.TwoFactor)
		if us.PasswordHash != "" || us.Shadow != "" || us.TOTPSecret != "" {
			sec.Users[u.Username] = us
		}
		c.Users = append(c.Users, x)
	}

	c.Volumes = []Volume{}
	for _, v := range st.Volumes {
		c.Volumes = append(c.Volumes, Volume{ID: v.ID, Name: v.Name, Kind: "volume", FSType: v.FSType, MountPoint: v.MountPoint})
	}
	c.Volumes = append(c.Volumes, src.Pools...)

	c.Shares = []store.Share{}
	for _, sh := range st.Shares {
		x := *sh
		x.Used, x.UsedAt, x.QuotaFull, x.Frozen, x.Locked = 0, time.Time{}, false, false, false
		x.Permissions = cloneMap(sh.Permissions)
		c.Shares = append(c.Shares, x)
	}

	c.Schedules = []store.Schedule{}
	for _, s := range st.Schedules {
		x := *s
		x.History = nil
		c.Schedules = append(c.Schedules, x)
	}

	c.Backups = []store.BackupTask{}
	for _, b := range st.Backups {
		x := *b
		x.History = nil
		x.Sources, x.Excludes = slices.Clone(b.Sources), slices.Clone(b.Excludes)
		bs := BackupSecrets{
			Password:       mask(&x.Password),
			SecretKey:      mask(&x.SecretKey),
			VaultToken:     mask(&x.VaultToken),
			RemotePassword: mask(&x.RemotePassword),
			SSHPassword:    mask(&x.SSHPassword),
		}
		if bs != (BackupSecrets{}) {
			sec.Backups[x.ID] = bs
		}
		c.Backups = append(c.Backups, x)
	}

	c.CloudSyncs = []store.CloudSync{}
	for _, cs := range st.Clouds {
		x := *cs
		x.History, x.Synced = nil, false
		x.Params, x.Secrets, x.Excludes = cloneMap(cs.Params), map[string]string{}, slices.Clone(cs.Excludes)
		m := map[string]string{}
		for k, v := range cs.Secrets {
			if v != "" {
				m[k], x.Secrets[k] = v, Masked
			}
		}
		if len(m) > 0 {
			sec.Clouds[x.ID] = m
		}
		c.CloudSyncs = append(c.CloudSyncs, x)
	}

	c.Stacks = []Stack{}
	for _, s := range src.Stacks {
		if red := RedactEnv(s.Env); red != s.Env {
			sec.Stacks[s.Name] = s.Env
			s.Env = red
		}
		c.Stacks = append(c.Stacks, s)
	}
	sort.Slice(c.Stacks, func(i, j int) bool { return c.Stacks[i].Name < c.Stacks[j].Name })

	fs := st.Files
	c.FileServices = &fs
	rw := st.Ransom
	rw.Blocked, rw.NFSPaused = nil, false
	c.Ransomware = &rw

	vpn := st.VPN
	vs := VPNSecrets{PrivateKey: mask(&vpn.PrivateKey), Peers: map[string][2]string{}}
	vpn.Peers = slices.Clone(st.VPN.Peers)
	for i := range vpn.Peers {
		p := &vpn.Peers[i]
		priv, psk := mask(&p.PrivateKey), mask(&p.PresharedKey)
		if priv != "" || psk != "" {
			vs.Peers[p.ID] = [2]string{priv, psk}
		}
	}
	vs.Links, vs.Client = map[string][2]string{}, map[string]string{}
	vpn.Links = slices.Clone(st.VPN.Links)
	for i := range vpn.Links {
		l := &vpn.Links[i]
		priv, psk := mask(&l.PrivateKey), mask(&l.PresharedKey)
		if priv != "" || psk != "" {
			vs.Links[l.ID] = [2]string{priv, psk}
		}
	}
	vpn.Client.Apps = slices.Clone(st.VPN.Client.Apps)
	vpn.Client.Detached = nil // runtime: networks taken from containers here
	put(vs.Client, "privateKey", mask(&vpn.Client.PrivateKey))
	put(vs.Client, "presharedKey", mask(&vpn.Client.PresharedKey))
	if vs.PrivateKey != "" || len(vs.Peers) > 0 || len(vs.Links) > 0 || len(vs.Client) > 0 {
		sec.VPN = &vs
	}
	c.VPN = &vpn

	if st.Tiering.Key != "" {
		ti := Tiering{Target: st.Tiering.Target, Rules: slices.Clone(st.Tiering.Rules), RunHour: st.Tiering.RunHour, Paused: st.Tiering.Paused}
		sec.Tiering = map[string]string{"key": st.Tiering.Key}
		put(sec.Tiering, "secretKey", mask(&ti.Target.SecretKey))
		c.Tiering = &ti
	}

	dd := st.DDNS
	dd.LastIP, dd.LastUpdate, dd.LastResult = "", time.Time{}, ""
	sec.DDNS = mask(&dd.Token)
	c.DDNS = &dd

	en := st.Energy
	c.Energy = &en

	g := Guard{Config: st.Guard.Config}
	g.Config.Geo.Updated, g.Config.Geo.Error = time.Time{}, ""
	for _, b := range st.Guard.Blocks {
		if b.Manual && b.Until.After(src.Now) {
			g.Blocks = append(g.Blocks, guard.Block{IP: b.IP, Until: b.Until, At: b.At, Service: b.Service, Manual: true})
		}
	}
	c.Guard = &g

	for _, p := range st.Protection.ComputerPlans {
		x := *p
		x.Users, x.Groups, x.Folders, x.Exclude = slices.Clone(p.Users), slices.Clone(p.Groups), slices.Clone(p.Folders), slices.Clone(p.Exclude)
		c.ComputerPlans = append(c.ComputerPlans, x)
	}
	if len(st.Parental.Devices) > 0 || st.Parental.Enabled {
		pc := st.Parental.Clone()
		pc.KeepRuntime(parental.Config{})
		c.Parental = &pc
	}

	if st.UPS != nil {
		u := *st.UPS
		u.LocalPassword = ""
		put(sec.UPS, "remotePassword", mask(&u.RemotePassword))
		put(sec.UPS, "sharePassword", mask(&u.SharePassword))
		c.UPS = &u
	} else {
		c.UPS = &ups.Config{Mode: "off"}
	}

	c.Photos = slices.Clone(st.Photos.Folders)
	if c.Photos == nil {
		c.Photos = []string{}
	}

	c.Vaults = []store.Vault{}
	for _, v := range st.Vaults {
		x := *v
		x.Clients = nil
		m := map[string]string{}
		for _, cl := range v.Clients {
			cl.Size, cl.LastSeen = 0, time.Time{}
			put(m, cl.ID, mask(&cl.TokenHash))
			x.Clients = append(x.Clients, cl)
		}
		if len(m) > 0 {
			sec.Vaults[x.ID] = m
		}
		c.Vaults = append(c.Vaults, x)
	}

	c.Fleet = []store.FleetMember{}
	for _, m := range st.Fleet.Members {
		put(sec.Fleet, m.ID, mask(&m.Token))
		c.Fleet = append(c.Fleet, m)
	}

	cb := st.ConfigBackup
	cb.LastRun, cb.LastResult, cb.LastFile = time.Time{}, "", ""
	sec.AutoPass = mask(&cb.Passphrase)
	c.ConfigBackup = &cb

	if st.HA.Role != "" {
		ha := st.HA
		put(sec.HA, "authPass", mask(&ha.AuthPass))
		put(sec.HA, "token", mask(&ha.Token))
		ha.PrevToken, ha.PrevUntil = "", time.Time{} // transient rotation window, never exported
		ha.LastSync, ha.LastResult = time.Time{}, ""
		c.HA = &ha
	}
	if st.Directory.Type != "" {
		d := st.Directory
		sec.LDAPBind = mask(&d.BindPassword)
		c.Directory = &d
	}

	// 0.12 sections.
	sec.OIDC, sec.S3Keys, sec.Datastores = map[string]string{}, map[string]string{}, map[string]BackupSecrets{}
	if st.Firewall != nil {
		var fw firewall.Config
		b, _ := json.Marshal(st.Firewall)
		_ = json.Unmarshal(b, &fw)
		c.Firewall = &fw
	}
	for _, p := range st.OIDC {
		x := *p
		x.Scopes, x.AdminGroups, x.AllowedGroups, x.MFAValues, x.GroupMap = slices.Clone(p.Scopes), slices.Clone(p.AdminGroups), slices.Clone(p.AllowedGroups), slices.Clone(p.MFAValues), cloneMap(p.GroupMap)
		put(sec.OIDC, x.ID, mask(&x.ClientSecret))
		c.OIDC = append(c.OIDC, x)
	}
	if tf := st.TwoFactor; tf.Require || tf.RequireKey || tf.GraceDays != 0 || tf.KeyUV != "" {
		c.TwoFactor = &TwoFactor{Require: tf.Require, GraceDays: tf.GraceDays, RequireKey: tf.RequireKey, KeyUV: tf.KeyUV}
	}
	s3 := S3{Enabled: st.S3.Enabled, Port: st.S3.Port, Domain: st.S3.Domain, Buckets: slices.Clone(st.S3.Buckets)}
	for _, u := range st.Users {
		for _, k := range u.S3Keys {
			x := S3Key{User: u.Username, Access: k.Access, Name: k.Name, Created: k.Created, Secret: k.Secret}
			put(sec.S3Keys, k.Access, mask(&x.Secret))
			s3.Keys = append(s3.Keys, x)
		}
	}
	if s3.Enabled || len(s3.Buckets) > 0 || len(s3.Keys) > 0 {
		c.S3 = &s3
	}
	for _, d := range st.Datastores {
		x := *d
		x.Verifies, x.Stats, x.VerifyNext, x.LastPrune = nil, nil, 0, time.Time{}
		ds := BackupSecrets{Password: mask(&x.Password), SecretKey: mask(&x.SecretKey), VaultToken: mask(&x.VaultToken)}
		if ds != (BackupSecrets{}) {
			sec.Datastores[x.ID] = ds
		}
		c.Datastores = append(c.Datastores, x)
	}
	if ps := st.Photos.Smart; ps != (store.PhotoSmart{}) {
		c.PhotoSmart = &ps
	}
	if sp := st.Speech; sp.Language != "" || sp.Format != "" || sp.Auto || len(sp.VoiceFolders) > 0 || sp.Limits != (store.BackgroundLimits{}) {
		sp.VoiceFolders = slices.Clone(sp.VoiceFolders)
		c.Speech = &sp
	}
	if v := st.DockerData.Volume; v != "" {
		c.DockerData = &DockerData{Volume: v}
	}
	if x := st.SSO; x.Enabled || x.Issuer != "" || len(x.Clients) > 0 {
		sec.SSO = map[string]string{}
		o := SSO{Enabled: x.Enabled, Issuer: x.Issuer, Subjects: map[string]string{}}
		for _, cl := range x.Clients {
			if cl.Kind == "forward" {
				continue
			}
			c := *cl
			c.RedirectURIs, c.PostLogoutURIs, c.Users, c.Groups = slices.Clone(cl.RedirectURIs), slices.Clone(cl.PostLogoutURIs), slices.Clone(cl.Users), slices.Clone(cl.Groups)
			put(sec.SSO, c.ID, mask(&c.Secret))
			o.Clients = append(o.Clients, c)
		}
		for _, u := range st.Users {
			if u.SSOSubject != "" {
				o.Subjects[u.Username] = u.SSOSubject
			}
		}
		c.SSO = &o
	}
	for _, a := range st.Photos.Albums {
		// A deep copy: the document outlives the store lock.
		var x store.Album
		if b, err := json.Marshal(a); err == nil && json.Unmarshal(b, &x) == nil {
			c.Albums = append(c.Albums, x)
		}
	}
	for _, u := range st.Users {
		p := DesktopPrefs{User: u.Username, Accent: u.Accent, Lang: u.Lang, Wallpaper: u.Wallpaper}
		if p.Wallpaper == "custom" {
			p.Wallpaper = ""
		}
		if len(u.Desktop) > 0 {
			p.Icons = map[string][2]int{}
			for k, v := range u.Desktop {
				p.Icons[k] = v
			}
		}
		if u.DesktopWidgets != nil {
			w := slices.Clone(*u.DesktopWidgets)
			if w == nil {
				w = []string{}
			}
			p.Widgets = &w
		}
		if u.DesktopGroups != nil {
			g := make([]store.DesktopGroup, 0, len(*u.DesktopGroups))
			for _, x := range *u.DesktopGroups {
				x.Apps = slices.Clone(x.Apps)
				g = append(g, x)
			}
			p.Groups = &g
		}
		p.Hidden = slices.Clone(u.DesktopHidden)
		p.WidgetOpts = maps.Clone(u.WidgetOpts)
		p.TopBar = maps.Clone(u.TopBar)
		p.WallpaperFit = u.WallpaperFit
		if p.Icons != nil || p.Widgets != nil || p.Wallpaper != "" || p.Accent != "" || p.Lang != "" || p.Groups != nil || len(p.Hidden) > 0 || len(p.WidgetOpts) > 0 || len(p.TopBar) > 0 || p.WallpaperFit != "" {
			c.Desktop = append(c.Desktop, p)
		}
	}
	// Last line of defense: no secret may stay in the readable part. A new
	// secret field that slipped through is masked here AND reported loudly
	// (the test fails until it is wired into Build/Merge properly).
	if plain := findPlainSecrets(c); len(plain) > 0 {
		slog.Error("config export: secrets found in the readable part (masked, but wire them into Build/Merge)", "fields", plain)
		maskAllSecrets(&c)
	}
	return c, sec
}

// maskAllSecrets replaces by Masked every string value of v whose owning field
// name looks like a secret (see findPlainSecrets).
func maskAllSecrets(v any) {
	var walk func(rv reflect.Value, owner string, depth int)
	walk = func(rv reflect.Value, owner string, depth int) {
		if depth > 14 {
			return
		}
		switch rv.Kind() {
		case reflect.Pointer, reflect.Interface:
			if !rv.IsNil() {
				walk(rv.Elem(), owner, depth+1)
			}
		case reflect.Struct:
			t := rv.Type()
			for i := 0; i < rv.NumField(); i++ {
				f := t.Field(i)
				if f.PkgPath != "" { // unexported
					continue
				}
				walk(rv.Field(i), f.Name, depth+1)
			}
		case reflect.Slice, reflect.Array:
			if rv.Type().Elem().Kind() == reflect.Uint8 {
				if rv.CanSet() && rv.Len() > 0 && looksSecret(owner) && string(rv.Bytes()) != Masked {
					rv.Set(reflect.ValueOf([]byte(Masked)))
				}
				return
			}
			for i := 0; i < rv.Len(); i++ {
				walk(rv.Index(i), owner, depth+1)
			}
		case reflect.Map:
			if rv.IsNil() {
				return
			}
			for _, k := range rv.MapKeys() {
				o := owner
				if k.Kind() == reflect.String && looksSecret(k.String()) {
					o = k.String()
				}
				// Map values are not addressable: mask a copy and write it back.
				cp := reflect.New(rv.Type().Elem())
				cp.Elem().Set(rv.MapIndex(k))
				walk(cp.Elem(), o, depth+1)
				rv.SetMapIndex(k, cp.Elem())
			}
		case reflect.String:
			if rv.CanSet() && plainSecretValue(owner, rv.String()) {
				rv.SetString(Masked)
			}
		}
	}
	walk(reflect.ValueOf(v).Elem(), "", 0)
}

// exportNetwork copies the network configuration without what belongs to
// other NAS or is filled by StrataOS: virtual networks received from
// another NAS (that NAS manages them and sends them again once its link is
// back), and the tunnel side of shared VXLAN networks (peers, local address,
// WireGuard mesh: computed again by the share loop, with keys made here).
// Wireless passphrases (WiFi, access point, mesh peers) are secrets: they are
// masked here and recorded in sec.Network for the encrypted section.
func exportNetwork(n *network.Config, sec *Secrets) *network.Config {
	if n == nil {
		return nil
	}
	var out network.Config
	b, _ := json.Marshal(n)
	_ = json.Unmarshal(b, &out)
	if sec.Network == nil {
		sec.Network = map[string]string{}
	}
	wifiSeen := map[string]int{}
	for i := range out.WiFi {
		w := &out.WiFi[i]
		n := wifiSeen[w.Name]
		wifiSeen[w.Name]++
		put(sec.Network, fmt.Sprintf("wifi:%s#%d", w.Name, n), mask(&w.PSK))
	}
	if out.AP != nil {
		put(sec.Network, "ap", mask(&out.AP.PSK))
	}
	out.Virtual = slices.DeleteFunc(out.Virtual, func(v network.VNet) bool { return v.OriginKey != "" })
	for i := range out.Virtual {
		if v := &out.Virtual[i]; len(v.Members) > 0 {
			v.Peers, v.Local, v.WG = nil, "", nil
		}
	}
	return &out
}

func cloneMap(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	c := make(map[string]string, len(m))
	for k, v := range m {
		c[k] = v
	}
	return c
}

func unmask(p *string, v string) {
	if *p == Masked && v != "" {
		*p = v
	}
}

// Merge puts the secrets back into a configuration read from a file. Values
// left Masked afterwards were not exported.
func Merge(c *Config, sec *Secrets) {
	if sec == nil {
		return
	}
	if s := c.Settings; s != nil {
		unmask(&s.SMTPPassword, sec.Settings["smtpPassword"])
		unmask(&s.TelegramToken, sec.Settings["telegramToken"])
		unmask(&s.NtfyToken, sec.Settings["ntfyToken"])
		unmask(&s.MetricsToken, sec.Settings["metricsToken"])
		unmask(&s.ACMEToken, sec.Settings["acmeToken"])
		unmask(&s.AssistantKey, sec.Settings["assistantKey"])
		unmask(&s.WebhookURL, sec.Settings["webhookUrl"])
		unmask(&s.NtfyURL, sec.Settings["ntfyUrl"])
		unmask(&s.OSApiKey, sec.Settings["osApiKey"])
		unmask(&s.OSPass, sec.Settings["osPass"])
		unmask(&s.ChatGPTAccess, sec.Settings["chatgptAccess"])
		unmask(&s.ChatGPTRefresh, sec.Settings["chatgptRefresh"])
		provSeen := map[string]int{}
		for i := range s.AssistantProviders {
			p := &s.AssistantProviders[i]
			n := provSeen[p.ID]
			provSeen[p.ID]++
			base := fmt.Sprintf("provider:%s#%d", p.ID, n)
			legacy := "provider:" + p.ID
			get := func(suffix string) string {
				if v, ok := sec.Settings[base+suffix]; ok {
					return v
				}
				return sec.Settings[legacy+suffix]
			}
			unmask(&p.Key, get(":key"))
			unmask(&p.ChatGPTAccess, get(":access"))
			unmask(&p.ChatGPTRefresh, get(":refresh"))
		}
	}
	for i := range c.Backups {
		b := &c.Backups[i]
		bs := sec.Backups[b.ID]
		unmask(&b.Password, bs.Password)
		unmask(&b.SecretKey, bs.SecretKey)
		unmask(&b.VaultToken, bs.VaultToken)
		unmask(&b.RemotePassword, bs.RemotePassword)
		unmask(&b.SSHPassword, bs.SSHPassword)
	}
	if n := c.Network; n != nil {
		wifiSeen := map[string]int{}
		for i := range n.WiFi {
			name := n.WiFi[i].Name
			k := wifiSeen[name]
			wifiSeen[name]++
			v, ok := sec.Network[fmt.Sprintf("wifi:%s#%d", name, k)]
			if !ok {
				v = sec.Network["wifi:"+name]
			}
			unmask(&n.WiFi[i].PSK, v)
		}
		if n.AP != nil {
			unmask(&n.AP.PSK, sec.Network["ap"])
		}
	}
	for i := range c.CloudSyncs {
		cs := &c.CloudSyncs[i]
		for k, v := range cs.Secrets {
			if v == Masked {
				if real, ok := sec.Clouds[cs.ID][k]; ok {
					cs.Secrets[k] = real
				}
			}
		}
	}
	for i := range c.Stacks {
		if env, ok := sec.Stacks[c.Stacks[i].Name]; ok {
			c.Stacks[i].Env = env
		}
	}
	if v := c.VPN; v != nil && sec.VPN != nil {
		unmask(&v.PrivateKey, sec.VPN.PrivateKey)
		for i := range v.Peers {
			p := &v.Peers[i]
			k := sec.VPN.Peers[p.ID]
			unmask(&p.PrivateKey, k[0])
			unmask(&p.PresharedKey, k[1])
		}
		for i := range v.Links {
			l := &v.Links[i]
			k := sec.VPN.Links[l.ID]
			unmask(&l.PrivateKey, k[0])
			unmask(&l.PresharedKey, k[1])
		}
		unmask(&v.Client.PrivateKey, sec.VPN.Client["privateKey"])
		unmask(&v.Client.PresharedKey, sec.VPN.Client["presharedKey"])
	}
	if c.DDNS != nil {
		unmask(&c.DDNS.Token, sec.DDNS)
	}
	if c.Tiering != nil {
		unmask(&c.Tiering.Target.SecretKey, sec.Tiering["secretKey"])
	}
	if c.UPS != nil {
		unmask(&c.UPS.RemotePassword, sec.UPS["remotePassword"])
		unmask(&c.UPS.SharePassword, sec.UPS["sharePassword"])
	}
	for i := range c.Vaults {
		v := &c.Vaults[i]
		for j := range v.Clients {
			unmask(&v.Clients[j].TokenHash, sec.Vaults[v.ID][v.Clients[j].ID])
		}
	}
	for i := range c.Fleet {
		unmask(&c.Fleet[i].Token, sec.Fleet[c.Fleet[i].ID])
	}
	if c.ConfigBackup != nil {
		unmask(&c.ConfigBackup.Passphrase, sec.AutoPass)
	}
	if c.HA != nil {
		unmask(&c.HA.AuthPass, sec.HA["authPass"])
		unmask(&c.HA.Token, sec.HA["token"])
	}
	if c.Directory != nil {
		unmask(&c.Directory.BindPassword, sec.LDAPBind)
	}
	for i := range c.OIDC {
		unmask(&c.OIDC[i].ClientSecret, sec.OIDC[c.OIDC[i].ID])
	}
	if c.S3 != nil {
		for i := range c.S3.Keys {
			unmask(&c.S3.Keys[i].Secret, sec.S3Keys[c.S3.Keys[i].Access])
		}
	}
	for i := range c.Datastores {
		d := &c.Datastores[i]
		ds := sec.Datastores[d.ID]
		unmask(&d.Password, ds.Password)
		unmask(&d.SecretKey, ds.SecretKey)
		unmask(&d.VaultToken, ds.VaultToken)
	}
	if c.SSO != nil {
		for i := range c.SSO.Clients {
			unmask(&c.SSO.Clients[i].Secret, sec.SSO[c.SSO.Clients[i].ID])
		}
	}

}
