package api

import (
	"strings"
	"testing"

	"strataos/internal/i18n"
)

// Every line healthReport can write must be a known server text, or the
// report goes out half in English (keep this sample in step with report.go).
func TestReportLinesTranslated(t *testing.T) {
	body := `Weekly report of nas
Monthly report of nas
💾 Storage
• data: 1.0 GB used of 2.0 GB (50%), +1.0 GB in 7 days
• data: 1.0 GB used of 2.0 GB (50%)
• no volume
• no snapshot schedule: your data has no point-in-time copies, schedule snapshots in Scheduled Tasks
• snapshots of data: last one 45 days ago, check the schedule
• snapshots of data: last one 1 day ago, check the schedule
🩺 Health
• everything is healthy: disks, RAID arrays, ZFS pools and volumes
• 3 disks monitored
• 1 disk monitored
• sda WD: reallocated sectors went from 0 to 2
• sda WD: 3 reallocated sectors: watch this disk and plan its replacement
• sda WD: 1 reallocated sector: watch this disk and plan its replacement
• sda X: SSD wear 12%, about 5 months left
• sda X: SSD wear 12%
📦 Backups (7 days)
• no backup ran: consider scheduling one
• 3 succeeded, 1 failed (a, b)
• 3 succeeded, 1 failed
• cloud sync: 1 succeeded, 0 failed
• antivirus: 2 scans, 0 with infected files
• antivirus: 1 scan, 0 with infected files
Shared folder quotas
• s: 1 GB of 2 GB
🔄 Updates
• 4 packages installed
• 1 package installed
• StrataOS 0.10 is available
• 3 updates available
• 1 update available
• the system is up to date
• not updated in over 6 months: plex — check for image updates
🔒 Security
• security score: 41/100
• No backup task
📋 Events
• nothing notable
• 2 failed sign-ins
• 1 failed sign-in
• 2 addresses blocked
• 1 address blocked
• 2 ransomware alerts
• 1 ransomware alert
• 2 power events (UPS)
• 1 power event (UPS)
• 3 new photos and videos
• 1 new photo or video
• new photos and videos: 3, new albums: 1
• containers: 3, running: 2
• apps updated: plex, immich
• StrataOS 0.19.0, running for 3 days
• StrataOS 0.19.0, running for 1 day`
	fr := strings.Split(i18n.Lines("fr", body), "\n")
	for i, l := range strings.Split(body, "\n") {
		if fr[i] == l {
			t.Errorf("not translated: %q", l)
		}
	}
}
