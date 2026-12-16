package api

import (
	"testing"
	"time"

	"strataos/internal/store"
)

func TestHomeStatusParts(t *testing.T) {
	st := &store.State{
		Backups: []*store.BackupTask{
			{Name: "Photos → office NAS", Enabled: true, History: []store.ScheduleRun{{Status: "success"}, {Status: "failed"}}},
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
