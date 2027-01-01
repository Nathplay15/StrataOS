package api

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/smtp"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strataos/internal/accounts"
	"strataos/internal/events"
	"strataos/internal/i18n"
	"strataos/internal/netguard"
	"strconv"
	"strings"
	"time"

	"strataos/internal/docker"
	"strataos/internal/storage"
	"strataos/internal/store"
	"strataos/internal/sysdisk"
	"strataos/internal/system"
	"strataos/internal/tlstrust"
)

type alert struct {
	Level   string `json:"level"`
	Message string `json:"message"`
	// Key identifies the problem for notifications when the message holds
	// changing numbers (percentages, counts); "" = the message itself.
	// "progress:" keys are operations notified by the progress tracker.
	Key string `json:"-"`
	// Subject of the notification ("" = Alert).
	Subject string `json:"-"`
	// Replace opens the disk replacement wizard on this problem.
	Replace *storage.ReplaceSel `json:"replace,omitempty"`
	// ID (its dedupKey) and Known ("stop reminding me", alert_memory.go)
	// for the interface.
	ID    string `json:"id,omitempty"`
	Known bool   `json:"known,omitempty"`
}

func (a alert) dedupKey() string {
	if a.Key != "" {
		return a.Key
	}
	return a.Message
}

type volumeSummary struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	MountPoint string `json:"mountPoint"`
	storage.Usage
	Health string `json:"health"`
	// USB: a USB disk mounted as a volume (kept for backups, not counted
	// in the space of the NAS).
	USB bool `json:"usb,omitempty"`
	// FullPct: the volume's own low-space limit (0: the one of the NAS).
	FullPct int `json:"fullPct,omitempty"`
}

// overview is the dashboard summary; admin adds what only administrators
// deal with to its status (backups, updates, remote access).
func (s *Server) overview(admin bool) map[string]any {
	disks, _ := storage.ListDisks()
	raids, _ := storage.ListRaid()
	pools, _ := storage.ListZPools(false)
	vols := s.volumeSummaries(raids, pools)
	alerts := s.markKnown(s.alerts(raids, pools, vols))
	var users, shares int
	s.store.Read(func(st *store.State) { users, shares = len(st.Users), len(st.Shares) })
	ctr := map[string]int{"running": 0, "total": 0}
	if docker.Available() {
		var list []struct {
			State string `json:"State"`
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if s.docker.Call(ctx, "GET", "/containers/json", map[string][]string{"all": {"1"}}, nil, &list) == nil {
			ctr["total"] = len(list)
			for _, c := range list {
				if c.State == "running" {
					ctr["running"]++
				}
			}
		}
	}
	return map[string]any{
		"disks": len(disks), "raids": len(raids), "pools": len(pools), "volumes": vols,
		"users": users, "shares": shares, "containers": ctr, "alerts": alerts,
		"status": withNotes(s.homeStatus(alerts, vols, admin), raids),
	}
}

// withNotes adds the progress lines (raidNotes) to a status.
func withNotes(h homeStatus, raids []storage.RaidArray) homeStatus {
	h.Notes = raidNotes(raids)
	return h
}

func (s *Server) volumeSummaries(raids []storage.RaidArray, pools []storage.ZPool) []volumeSummary {
	out := []volumeSummary{}
	var vols []store.Volume
	s.store.Read(func(st *store.State) {
		for _, v := range st.Volumes {
			vols = append(vols, *v)
		}
	})
	usb := usbBlockDevices()
	var seenUSB []string
	defer func() { s.rememberUSB(seenUSB) }()
	for _, v := range vols {
		vs := volumeSummary{Name: v.Name, Kind: v.FSType, MountPoint: v.MountPoint, Health: "healthy", USB: usb.isUSB(v), FullPct: v.FullPct}
		if vs.USB && !v.USB {
			seenUSB = append(seenUSB, v.ID)
		}
		if storage.IsMountpoint(v.MountPoint) {
			vs.Usage, _ = storage.StatFS(v.MountPoint)
		} else {
			vs.Health = "unmounted"
		}
		devices := storage.DevicesByUUID(v.UUID)
		if len(devices) == 0 {
			devices = v.Devices
		}
		if v.FSType == "btrfs" && btrfsMissingOf(v, btrfsList()) != nil {
			vs.Health = "degraded"
		}
		for _, r := range raids {
			for _, d := range devices {
				if d == r.Device || strings.HasSuffix(d, "/"+r.Label) || strings.HasSuffix(d, "/"+r.Name) {
					if r.Health != "healthy" {
						vs.Health = r.Health
					}
				}
			}
		}
		out = append(out, vs)
	}
	for _, p := range pools {
		h := "healthy"
		if p.Health != "ONLINE" {
			h = strings.ToLower(p.Health)
		}
		out = append(out, volumeSummary{Name: p.Name, Kind: "zfs", MountPoint: storage.MountRoot + "/" + p.Name,
			Usage: storage.Usage{Total: p.Size, Used: p.Alloc, Free: p.Free}, Health: h})
	}
	return out
}

func (s *Server) alerts(raids []storage.RaidArray, pools []storage.ZPool, vols []volumeSummary) []alert {
	out := []alert{}
	// Disk health, refreshed by the health watcher (SMART is too slow to read per request).
	if d := s.diskAlerts.Load(); d != nil {
		out = append(out, (*d)...)
	}
	st := storageAlerts(raids, pools, vols, storage.ZFSBroken(), s.volumeFullPct())
	// The arrays of the system mirror are replaced together, from the system disk.
	if sa := systemArrays(); len(sa) > 0 {
		for i, a := range st {
			if a.Replace == nil {
				continue
			}
			for _, r := range raids {
				if a.Replace.Group == "raid:"+r.Name && sa[r.Device] {
					st[i].Message = fmt.Sprintf("The system mirror is degraded (%s): the system runs from one disk only, replace the missing disk", r.Name)
					st[i].Replace = &storage.ReplaceSel{Group: sysdisk.MirrorGroupID}
				}
			}
		}
	}
	out = append(out, st...)
	out = append(out, s.btrfsAlerts()...)
	out = append(out, s.spaceAlerts()...)
	return append(out, s.resourceAlerts()...)
}

// systemArrays lists the md arrays holding the system or its swap (cheap:
// no lsblk).
func systemArrays() map[string]bool {
	out := map[string]bool{}
	add := func(dev string) {
		if r, err := filepath.EvalSymlinks(dev); err == nil && strings.HasPrefix(filepath.Base(r), "md") {
			out[r] = true
		}
	}
	if b, err := os.ReadFile("/proc/self/mountinfo"); err == nil {
		for _, m := range sysdisk.ParseMountinfo(string(b)) {
			if m.Target == "/" || m.Target == "/boot" {
				add(m.Source)
			}
		}
	}
	if b, err := os.ReadFile("/proc/swaps"); err == nil {
		for _, s := range sysdisk.ParseSwaps(string(b)) {
			add(s)
		}
	}
	return out
}

// volumeFullPct is the fill percentage above which a volume is alerted as
// full (Settings.VolumeFullPct, default 90).
func (s *Server) volumeFullPct() int {
	var set store.Settings
	s.store.Read(func(st *store.State) { set = st.Settings })
	if set.VolumeFullPct >= 50 && set.VolumeFullPct <= 99 {
		return set.VolumeFullPct
	}
	return 90
}

// resourceAlerts warns when the average CPU or memory usage of the last
// minute exceeds the configured thresholds (Settings.CpuAlertPct /
// MemAlertPct, 0 disables a check).
func (s *Server) resourceAlerts() []alert {
	var set store.Settings
	s.store.Read(func(st *store.State) { set = st.Settings })
	if set.CpuAlertPct == 0 && set.MemAlertPct == 0 {
		return nil
	}
	h, _ := s.monitor.History()
	if len(h) > 30 { // last minute at the 2 s sampling rate
		h = h[len(h)-30:]
	}
	cpuAvg, memAvg := resourceAverages(h)
	return resourceAlertList(cpuAvg, memAvg, set.CpuAlertPct, set.MemAlertPct)
}

// resourceAverages returns the mean CPU and memory percentages of the samples.
func resourceAverages(h []system.Sample) (cpu, mem float64) {
	if len(h) == 0 {
		return 0, 0
	}
	var cpuSum float64
	var used, total int64
	for _, s := range h {
		cpuSum += s.CPU
		used += s.MemUsed
		total += s.MemTotal
	}
	cpu = cpuSum / float64(len(h))
	if total > 0 {
		mem = 100 * float64(used) / float64(total)
	}
	return cpu, mem
}

// resourceAlertList builds the CPU and memory alerts for average usages
// above the thresholds (0 disables a check).
func resourceAlertList(cpuAvg, memAvg float64, cpuPct, memPct int) []alert {
	var out []alert
	if cpuPct > 0 && cpuAvg >= float64(cpuPct) {
		out = append(out, alert{Level: "warning", Message: fmt.Sprintf("CPU usage is high: %.0f%% on average over the last minute (threshold %d%%)", cpuAvg, cpuPct), Key: "resource:cpu"})
	}
	if memPct > 0 && memAvg >= float64(memPct) {
		out = append(out, alert{Level: "warning", Message: fmt.Sprintf("Memory usage is high: %.0f%% on average over the last minute (threshold %d%%)", memAvg, memPct), Key: "resource:mem"})
	}
	return out
}

func storageAlerts(raids []storage.RaidArray, pools []storage.ZPool, vols []volumeSummary, zfsBroken bool, fullPct int) []alert {
	var out []alert
	for _, r := range raids {
		switch r.Health {
		case "degraded", "failed":
			out = append(out, alert{Level: "error", Message: fmt.Sprintf("RAID array %s (%s) %s", r.Label, r.Name, map[string]string{"degraded": "is degraded", "failed": "has failed"}[r.Health]),
				Replace: &storage.ReplaceSel{Group: "raid:" + r.Name}})
		case "rebuilding":
			// The dashboard shows the progress; notifications come from the progress tracker.
			out = append(out, alert{Level: "warning", Message: fmt.Sprintf("RAID array %s is rebuilding (%.1f%%)", r.Label, r.SyncProgress), Key: "progress:" + raidOpKey(r)})
		}
	}
	if zfsBroken {
		out = append(out, alert{Level: "error", Message: "The ZFS module does not load (kernel updated?): ZFS pools are unavailable. Reinstall ZFS from Storage → ZFS"})
	}
	for _, p := range pools {
		if p.Health != "ONLINE" {
			out = append(out, alert{Level: "error", Message: fmt.Sprintf("ZFS pool %s is %s", p.Name, p.Health), Replace: &storage.ReplaceSel{Group: "zfs:" + p.Name}})
		}
	}
	for _, v := range vols {
		if v.Health == "unmounted" && !v.USB { // a backup disk unplugged: see backupItems
			out = append(out, alert{Level: "warning", Message: fmt.Sprintf("Volume %s is not mounted", v.Name)})
		}
		limit := fullPct
		if v.FullPct > 0 {
			limit = v.FullPct
		}
		if v.Total > 0 && float64(v.Used)/float64(v.Total)*100 > float64(limit) {
			// Nearly no space left (98 %): an error, so the alert told
			// once as a warning is told again (alert_memory.go).
			level := "warning"
			if float64(v.Used)/float64(v.Total)*100 >= 98 {
				level = "error"
			}
			out = append(out, alert{Level: level, Message: fmt.Sprintf("Volume %s is %.0f%% full", v.Name, 100*float64(v.Used)/float64(v.Total)), Key: "volume-full:" + v.Name})
		}
	}
	return out
}

var digitsRe = regexp.MustCompile(`[0-9]+`)

// diskAlertName names a disk in an alert by its model (what is printed on
// it); its serial number follows as "(S/N …)", which the interface shows
// under Details. The /dev path only when the disk has no model.
func diskAlertName(model, path string) string {
	return firstNonEmpty(strings.TrimSpace(model), path)
}

// weakDiskKey identifies the warnings of a disk by their kind, not their
// counts: a growing sector count or a temperature that moves is not new.
// The disk is named by its serial number when it has one: its /dev path may
// change at the next start (0.17.1: a known warning came back after updates).
func weakDiskKey(path, serial string, warnings []string) string {
	kinds := make([]string, len(warnings))
	for i, w := range warnings {
		kinds[i] = storage.WarningKind(digitsRe.ReplaceAllString(w, "#"))
	}
	if serial != "" {
		path = ""
	}
	return "disk-weak:" + path + ":" + serial + ":" + strings.Join(kinds, ",")
}

// failingDiskKey identifies a disk failing its SMART check.
func failingDiskKey(path, serial string) string {
	if serial != "" {
		return "disk-failing:" + serial
	}
	return "disk-failing:" + path
}

// healthWatcher periodically checks storage health and notifies on new problems.
func (s *Server) healthWatcher() {
	lastDisks := ""
	// The last alerts of each disk, kept while it sleeps or cannot be read
	// (the alert stays, and is not taken for a new one when it wakes up).
	lastWeak := map[string][]alert{}
	var progress progressTracker
	check := func() {
		s.recoverStorage()
		raids, _ := storage.ListRaid()
		pools, _ := storage.ListZPools(false)
		vols := s.volumeSummaries(raids, pools)
		disks, _ := storage.ListDisks()
		if set := diskSet(disks); set != lastDisks {
			if lastDisks != "" {
				events.Publish(events.Disks, "") // a disk added, removed or replaced
			}
			lastDisks = set
		}
		var weak []alert
		var asleep []string // disks in standby: the storage trends leave them alone
		present := map[string]bool{}
		for _, d := range disks {
			id := firstNonEmpty(d.Serial, d.Path)
			present[id] = true
			info, err := storage.SmartIfAwake(d.Path)
			if err != nil || info.Standby {
				if err == nil {
					asleep = append(asleep, d.Path)
				}
				weak = append(weak, lastWeak[id]...)
				continue
			}
			smartCache.Store(d.Path, smartEntry{info: *info, model: d.Model, serial: d.Serial})
			s.recordSmart(d, info)                                // h_health.go: history and trend alerts
			mine := diskAlertsOf(d, info, s.diskVerdict(d, info)) // disk_health.go
			lastWeak[id] = mine
			weak = append(weak, mine...)
		}
		for id := range lastWeak {
			if !present[id] {
				delete(lastWeak, id) // removed from the NAS
			}
		}
		s.diskAlerts.Store(&weak)
		forgetBtrfsList()
		s.rememberBtrfsMembers(btrfsList())
		s.btrfsResync(btrfsList())
		s.recordHealthHistory(vols)
		s.recordShareUsage(asleep)
		if w := s.powerNow(); w > 0 { // consumption history, when the hardware or the UPS reports it
			s.hist.RecordPower(w, time.Now())
		}
		all := s.alerts(raids, pools, vols)
		setConsoleHealth(all, vols) // the NAS screen shows them without computing them again
		s.tellAlerts(all)           // alert_memory.go: new, worse or reminder only
		// Long operations: once when they start, once when they end.
		scans := map[string]storage.ZScan{}
		scanned := true
		for _, p := range pools {
			z, err := storage.ZPoolScan(p.Name)
			if err != nil {
				scanned = false // unknown this time: don't take it for an end
				break
			}
			scans[p.Name] = z
		}
		if scanned {
			ops := append(raidOps(raids), zfsOps(scans)...)
			for _, e := range progress.update(ops, time.Now(), storageEnd(raids, scans)) {
				s.store.Log(e.level, "health", "", e.msg)
				s.notify(e.level, "Storage", e.msg)
			}
		}
	}
	time.Sleep(30 * time.Second)
	// First pass after boot: recover storage (a Btrfs volume missing a disk is
	// mounted degraded only here, right after the machine started), then
	// regenerate Samba/NFS config so an upgraded StrataOS applies its current templates.
	s.recoverStorageAt(true)
	s.checkMissingAccounts()
	s.reapplySharePermissions()
	_ = s.applyShares()
	_ = s.applyFileServices()
	for {
		check()
		time.Sleep(5 * time.Minute)
	}
}

// notify sends a notification of level info, warning or error to the
// channels that accept it (switch, minimum level, quiet hours).
func (s *Server) notify(level, subject, msg string) {
	s.bg.Go(func() {
		if _, err := s.sendNotification(level, subject, msg); err != nil && !errors.Is(err, errNoChannel) {
			slog.Warn("notification failed", "err", err)
		}
	})
}

// notifMedia is attached to a notification for the channels that can show it:
// the push carries the picture and the clip, and opening the notification
// plays the clip (surveillance events). It also carries the texts before
// their translation, for the feed (mobileEvent.SubjectEn…).
type notifMedia struct {
	Image string
	Clip  string
	// MessageKey and Args: the message as a server text key and its
	// arguments (notifyKey); SubjectEn and MessageEn are filled by
	// sendNotificationEx.
	SubjectEn, MessageEn, MessageKey string
	Args                             []string
	// Asked: the administrator asked for this very notification (a routine,
	// an alert rule, "Send now"): it goes out even when its kind is off.
	Asked bool
}

// notifyKey is notify with the message given as a key of the server text
// tables (English, {0}, {1}…) and its arguments: each reader sees it in
// their own language, arguments that are server texts included (a job
// title, a plain error), never a sentence mixing two languages.
func (s *Server) notifyKey(level, subject, key string, args ...string) {
	s.bg.Go(func() {
		if _, err := s.sendNotificationEx(level, subject, fillKey(key, args), &notifMedia{MessageKey: key, Args: args}); err != nil && !errors.Is(err, errNoChannel) {
			slog.Warn("notification failed", "err", err)
		}
	})
}

// fillKey writes a key with its arguments (the English text).
func fillKey(key string, args []string) string {
	return keyArgRe.ReplaceAllStringFunc(key, func(x string) string {
		i, _ := strconv.Atoi(x[1 : len(x)-1])
		if i < len(args) {
			return args[i]
		}
		return ""
	})
}

// notifyAsked is notify for something the administrator asked to be told
// (a routine, an alert rule): the kinds turned off do not hold it back.
func (s *Server) notifyAsked(level, subject, msg string) {
	s.bg.Go(func() {
		if _, err := s.sendNotificationEx(level, subject, msg, &notifMedia{Asked: true}); err != nil && !errors.Is(err, errNoChannel) {
			slog.Warn("notification failed", "err", err)
		}
	})
}

var keyArgRe = regexp.MustCompile(`\{\d+\}`)

// notifyMedia is notify with a picture and a clip attached.
func (s *Server) notifyMedia(level, subject, msg, image, clip string) {
	s.bg.Go(func() {
		if _, err := s.sendNotificationEx(level, subject, msg, &notifMedia{Image: image, Clip: clip}); err != nil && !errors.Is(err, errNoChannel) {
			slog.Warn("notification failed", "err", err)
		}
	})
}

var errNoChannel = badRequest("no notification channel configured")

// sendNotification delivers a notification and returns the channels used.
// Level "" is an explicit send (test, monthly report): it ignores the
// minimum levels and quiet hours, but not a disabled channel.
func (s *Server) sendNotification(level, subject, msg string) ([]string, error) {
	return s.sendNotificationEx(level, subject, msg, nil)
}

// sendNotificationEx is sendNotification with an optional picture/clip.
func (s *Server) sendNotificationEx(level, subject, msg string, media *notifMedia) ([]string, error) {
	var set store.Settings
	var lang string
	s.store.Read(func(st *store.State) { set, lang = st.Settings, st.MessageLang() })
	kind := notifKindOf(subject, msg) // from the English texts, before translation
	if media == nil {
		media = &notifMedia{}
	} else {
		c := *media
		media = &c
	}
	if !media.Asked && kindHeldBack(set.NotifyKindsOff, kind.Kind, level) {
		return nil, nil
	}
	media.SubjectEn, media.MessageEn = subject, msg
	subject = i18n.Lines(lang, subject)
	if media.MessageKey != "" {
		msg = i18n.Key(lang, media.MessageKey, media.Args...)
	} else {
		msg = i18n.Lines(lang, msg)
	}
	host, _ := hostname()
	quiet := !quietAllows(set.QuietHours, level, time.Now())
	ch := set.NotifyChannels
	configured, enabled := false, false
	// use tells whether a configured channel sends this notification.
	use := func(c store.NotifyChannel) bool {
		configured = true
		enabled = enabled || !c.Disabled
		return !quiet && channelAccepts(c, level)
	}
	var errs, sent []string
	// The feed of the notification center (and the phones) first: a slow
	// or unreachable webhook or mail server must not delay it.
	if ok, err := s.mobileNotify(level, subject, msg, kind, use, ch.Mobile, media); ok { // mobile_push.go
		sent = append(sent, "mobile")
		if err != nil {
			errs = append(errs, "mobile: "+err.Error())
		}
	}
	if set.WebhookURL != "" && use(ch.Webhook) {
		sent = append(sent, "webhook")
		body, _ := json.Marshal(map[string]string{"title": subject, "message": msg, "host": host, "text": subject + ": " + msg, "content": subject + ": " + msg})
		cl := notifyClient(set.WebhookTLS, 10*time.Second)
		resp, err := cl.Post(set.WebhookURL, "application/json", bytes.NewReader(body))
		if err != nil {
			errs = append(errs, "webhook: "+tlsHint(set.WebhookURL, set.WebhookTLS, err).Error())
		} else {
			resp.Body.Close()
			if resp.StatusCode >= 300 {
				errs = append(errs, fmt.Sprintf("webhook: HTTP %d", resp.StatusCode))
			}
		}
	}
	if set.TelegramToken != "" && set.TelegramChatID != "" && use(ch.Telegram) {
		sent = append(sent, "telegram")
		if err := sendTelegram(set.TelegramToken, set.TelegramChatID, "🖥 "+host+"\n<b>"+html.EscapeString(subject)+"</b>\n"+html.EscapeString(msg)); err != nil {
			errs = append(errs, "telegram: "+err.Error())
		}
	}
	if set.NtfyURL != "" && use(ch.Ntfy) {
		sent = append(sent, "ntfy")
		if err := sendNtfy(set.NtfyURL, set.NtfyToken, set.NtfyTLS, "["+host+"] "+subject, msg); err != nil {
			errs = append(errs, "ntfy: "+tlsHint(set.NtfyURL, set.NtfyTLS, err).Error())
		}
	}
	if set.SMTPHost != "" && set.NotifyEmail != "" && use(ch.Email) {
		sent = append(sent, "email")
		from := set.SMTPFrom
		if from == "" {
			from = set.SMTPUser
		}
		port := set.SMTPPort
		if port == 0 {
			port = 587
		}
		var auth smtp.Auth
		if set.SMTPUser != "" {
			auth = smtp.PlainAuth("", set.SMTPUser, set.SMTPPassword, set.SMTPHost)
		}
		hdr := func(v string) string { return strings.NewReplacer("\r", "", "\n", " ").Replace(v) }
		body := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%s@%s>\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n%s\r\n",
			hdr(from), hdr(set.NotifyEmail), mime.QEncoding.Encode("utf-8", hdr("["+host+"] "+subject)), time.Now().Format(time.RFC1123Z), token()[:24], hdr(host), msg)
		if err := sendMail(set.SMTPHost, port, set.SMTPSecurity, set.SMTPTLS, auth, hdr(from), hdr(set.NotifyEmail), []byte(body)); err != nil {
			errs = append(errs, "email: "+tlsHint(smtpAddress(set.SMTPHost, port, set.SMTPSecurity), set.SMTPTLS, err).Error())
		}
	}
	switch {
	case !configured:
		return nil, errNoChannel
	case !enabled:
		return nil, badRequest("all notification channels are disabled")
	case len(errs) > 0:
		return sent, fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return sent, nil
}

// freshRoots reads the system CA bundle again on each call: Go keeps the pool
// it loaded first for the life of the process, so a CA added afterwards (a
// company or home mail server's) would only work after a restart. nil (the
// cached system pool) when the bundle cannot be read.
func freshRoots() *x509.CertPool {
	pem, err := os.ReadFile("/etc/ssl/certs/ca-certificates.crt")
	if err != nil {
		return nil
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil
	}
	return pool
}

// smtpAddress is the mail server as an address for tlstrust (smtps:// for
// implicit TLS, smtp:// for STARTTLS).
func smtpAddress(host string, port int, security string) string {
	scheme := "smtp"
	if security == "tls" || ((security == "" || security == "auto") && port == 465) {
		scheme = "smtps"
	}
	if port == 0 {
		port = 587
	}
	return scheme + "://" + net.JoinHostPort(host, strconv.Itoa(port))
}

// sendMail sends one message. security: "tls" (implicit TLS, usually port 465),
// "starttls" (required), "none", or "auto" (TLS on 465, otherwise STARTTLS when offered).
func sendMail(host string, port int, security string, trust store.TLSTrust, auth smtp.Auth, from, to string, msg []byte) error {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	if security == "" || security == "auto" {
		security = "opportunistic"
		if port == 465 {
			security = "tls"
		}
	}
	tlsCfg := tlstrust.ClientConfig(trust, host, freshRoots())
	dialer := &net.Dialer{Timeout: 15 * time.Second}
	var conn net.Conn
	var err error
	if security == "tls" {
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, tlsCfg)
	} else {
		conn, err = dialer.Dial("tcp", addr)
	}
	if err != nil {
		return err
	}
	_ = conn.SetDeadline(time.Now().Add(60 * time.Second))
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()
	if security == "starttls" || security == "opportunistic" {
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(tlsCfg); err != nil {
				return err
			}
		} else if security == "starttls" {
			return fmt.Errorf("the SMTP server does not offer STARTTLS")
		}
	}
	if auth != nil {
		if err := c.Auth(auth); err != nil {
			return err
		}
	}
	if err := c.Mail(from); err != nil {
		return err
	}
	if err := c.Rcpt(to); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

// telegramBase is replaced in tests.
var telegramBase = "https://api.telegram.org"

var telegramTokenRe = regexp.MustCompile(`^[0-9]{5,15}:[A-Za-z0-9_-]{20,64}$`)

func telegramAPI(token, method string) (string, error) {
	if !telegramTokenRe.MatchString(token) {
		return "", fmt.Errorf("invalid bot token (format 123456:ABC…)")
	}
	return telegramBase + "/bot" + token + "/" + method, nil
}

func sendTelegram(token, chat, text string) error {
	u, err := telegramAPI(token, "sendMessage")
	if err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]any{"chat_id": chat, "text": text, "parse_mode": "HTML", "disable_web_page_preview": true})
	cl := &http.Client{Timeout: 15 * time.Second}
	resp, err := cl.Post(u, "application/json", bytes.NewReader(body))
	if err != nil {
		// The URL holds the token: never let it reach logs or the UI.
		return fmt.Errorf("Telegram unreachable")
	}
	defer resp.Body.Close()
	var r struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&r)
	if !r.OK {
		return fmt.Errorf("%s", r.Description)
	}
	return nil
}

// telegramChats lists the chats that recently wrote to the bot, to find the chat ID.
func telegramChats(token string) ([]map[string]any, error) {
	u, err := telegramAPI(token, "getUpdates")
	if err != nil {
		return nil, err
	}
	cl := &http.Client{Timeout: 15 * time.Second}
	resp, err := cl.Get(u)
	if err != nil {
		return nil, fmt.Errorf("Telegram unreachable")
	}
	defer resp.Body.Close()
	var r struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
		Result      []struct {
			Message *struct {
				Chat struct {
					ID        int64  `json:"id"`
					Type      string `json:"type"`
					Title     string `json:"title"`
					Username  string `json:"username"`
					FirstName string `json:"first_name"`
				} `json:"chat"`
			} `json:"message"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil || !r.OK {
		return nil, fmt.Errorf("Telegram refused the token: %s", r.Description)
	}
	seen := map[int64]bool{}
	out := []map[string]any{}
	for _, u := range r.Result {
		if u.Message == nil || seen[u.Message.Chat.ID] {
			continue
		}
		c := u.Message.Chat
		seen[c.ID] = true
		name := c.Title
		if name == "" {
			name = strings.TrimSpace(c.FirstName + " @" + c.Username)
		}
		out = append(out, map[string]any{"id": strconv.FormatInt(c.ID, 10), "name": name, "type": c.Type})
	}
	return out, nil
}

// notifyHTTPClient is the client for the webhook and ntfy channels: the TLS
// trust the administrator chose, and a guard against reaching the NAS
// itself, loopback or cloud metadata (SSRF) — checked when connecting, so
// DNS rebinding and redirects go through it too. A private LAN address
// stays reachable: a self-hosted webhook or ntfy on the LAN is legitimate.
func notifyHTTPClient(trust store.TLSTrust, timeout time.Duration) *http.Client {
	// Only administrators set these addresses: an app of the NAS itself
	// (loopback, its own address) is a legitimate target, as before 0.15;
	// link-local (cloud metadata) stays refused.
	return netguard.ClientTLS(netguard.Options{Timeout: timeout, AllowSelf: true}, tlstrust.ClientConfig(trust, "", nil))
}

// notifyClient builds it; a variable so tests can bypass the SSRF guard
// (their httptest servers are on loopback).
var notifyClient = notifyHTTPClient

func sendNtfy(topicURL, token string, trust store.TLSTrust, title, msg string) error {
	u, err := url.Parse(topicURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || len(strings.Trim(u.Path, "/")) == 0 {
		return fmt.Errorf("the ntfy address must be like https://ntfy.sh/my-topic")
	}
	// The SSRF guard runs in the client, when connecting (so DNS rebinding
	// and redirects are covered too), not here.
	req, _ := http.NewRequest("POST", topicURL, strings.NewReader(msg))
	req.Header.Set("Title", mime.QEncoding.Encode("utf-8", title))
	req.Header.Set("Priority", "high")
	req.Header.Set("Tags", "floppy_disk")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := notifyClient(trust, 15*time.Second).Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

// checkMissingAccounts reports StrataOS users without a system account (after
// going back to a system restore point): their password must be set again.
func (s *Server) checkMissingAccounts() {
	var missing []string
	s.store.Read(func(st *store.State) {
		for _, u := range st.Users {
			if u.Source == "" && !accounts.LinuxUserExists(u.Username) {
				missing = append(missing, u.Username)
			}
		}
	})
	if len(missing) == 0 {
		return
	}
	msg := "Accounts missing from the system (back to a restore point?): " + strings.Join(missing, ", ") + ". Set their password again in Users to recreate them."
	s.store.Log("warning", "users", "", msg)
	s.notify("warning", "Accounts to recreate", msg)
}

// diskSet names the disks present (path and serial), to see a change.
func diskSet(disks []storage.BlockDevice) string {
	var b strings.Builder
	for _, d := range disks {
		b.WriteString(d.Path + "=" + d.Serial + ";")
	}
	return b.String()
}
