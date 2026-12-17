package api

import (
	"testing"
	"time"

	"strataos/internal/protect"
	"strataos/internal/store"
)

func TestHomeStatusParts(t *testing.T) {
	st := &store.State{
		Backups: []*store.BackupTask{
			{Name: "Photos → office NAS", Enabled: true, History: []store.ScheduleRun{{Status: "failed"}, {Status: "success"}}},
			{Name: "USB", Enabled: true, DestType: "local", Cron: "0 1 * * *", DestPath: "/srv/strata/usb-sandisk/NAS backup", History: []store.ScheduleRun{{Status: "success", Started: time.Unix(100, 0)}}},
			{Name: "off", Enabled: false, History: []store.ScheduleRun{{Status: "failed"}}},
			{Name: "ok", Enabled: true, History: []store.ScheduleRun{{Status: "success", Started: time.Unix(200, 0)}}},
		},
	}
	items := backupItems(st, func(p string) bool { return p != "/srv/strata/usb-sandisk" })
	if len(items) != 2 || items[0].Key != "The backup “{0}” failed" || items[0].Args[0] != "Photos → office NAS" || items[1].Key != "The disk of the backup “{0}” is not connected" {
		t.Fatalf("backup items: %+v", items)
	}
	if last := lastBackupSuccess(st); last == nil || !last.Equal(time.Unix(200, 0)) {
		t.Fatalf("last success: %v", last)
	}
	if s, it := updatesState(store.AutoUpdates{}, true); s != "restart" || it == nil {
		t.Fatalf("restart: %s %v", s, it)
	}
	if s, it := updatesState(store.AutoUpdates{Security: "install", Last: &store.AutoUpdateRun{Status: "success"}}, false); s != "auto" || it != nil {
		t.Fatalf("auto: %s %v", s, it)
	}
	if s, _ := updatesState(store.AutoUpdates{Last: &store.AutoUpdateRun{Status: "success", Available: 3}}, false); s != "available" {
		t.Fatalf("available: %s", s)
	}
	healthy := []volumeSummary{{Name: "data", Health: "healthy"}}
	healthy[0].Total, healthy[0].Free = 100, 50
	if l := statusLevel(nil, healthy); l != "ok" {
		t.Fatalf("ok: %s", l)
	}
	if l := statusLevel(items, healthy); l != "warning" {
		t.Fatalf("warning: %s", l)
	}
	if l := statusLevel([]statusItem{{Level: "error", Known: true}}, healthy); l != "ok" {
		t.Fatalf("known alert counted: %s", l)
	}
	full := []volumeSummary{{Name: "data", Health: "healthy"}}
	full[0].Total, full[0].Free = 100, 4
	if l := statusLevel(nil, full); l != "error" {
		t.Fatalf("almost full: %s", l)
	}
	usb := []volumeSummary{{Name: "usb", Health: "unmounted", USB: true}}
	if l := statusLevel(nil, usb); l != "ok" {
		t.Fatalf("USB disk unplugged counted red: %s", l)
	}
	if l := statusLevel(nil, []volumeSummary{{Name: "data", Health: "unmounted"}}); l != "error" {
		t.Fatalf("unmounted: %s", l)
	}
}

func TestProtectionOf(t *testing.T) {
	r := protect.Assess([]protect.Copy{
		{Name: "Documents → media", Media: protect.MediaNAS, Healthy: true},
		{Name: "Photos → office NAS", Media: protect.MediaRemote, Offsite: true, Why: "last run failed"},
		{Name: "USB", Media: protect.MediaUSB, Why: "disk not connected"},
		{Name: "Old", Media: protect.MediaCloud, Why: "disabled"},
	})
	copies, met, out := protectionOf(r)
	if copies != 2 || met {
		t.Errorf("copies %d, met %v: a failed backup and an unplugged disk are not copies", copies, met)
	}
	if len(out) != 2 || out[0].Name != "Photos → office NAS" || out[0].Why != "last run failed" || out[1].Why != "disk not connected" {
		t.Errorf("not counting: %+v", out)
	}
}

func TestLocalCopyPlace(t *testing.T) {
	mounted := func(m bool) func(string) bool { return func(string) bool { return m } }
	usb := func(u bool) func(string) bool { return func(string) bool { return u } }
	if u, p := localCopyPlace("/srv/strata/usb-sandisk/Backup", mounted(false), usb(false)); !u || p {
		t.Errorf("unplugged disk: usb %v present %v", u, p)
	}
	if u, p := localCopyPlace("/srv/strata/usb-sandisk/Backup", mounted(true), usb(true)); !u || !p {
		t.Errorf("plugged USB disk: usb %v present %v", u, p)
	}
	if u, p := localCopyPlace("/srv/strata/media/Backups", mounted(true), usb(false)); u || !p {
		t.Errorf("NAS volume: usb %v present %v", u, p)
	}
}
