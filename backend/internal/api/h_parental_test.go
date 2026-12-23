package api

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"strataos/internal/confbackup"
	"strataos/internal/parental"
	"strataos/internal/store"
)

// fakeParentalNft is nftables for the API tests: it keeps the table loaded
// and can refuse loads.
type fakeParentalNft struct {
	loaded string
	fail   bool
	loads  int
}

const (
	kidMAC    = "da:a1:19:00:00:01"
	kid2MAC   = "a8:5e:45:00:00:02"
	adminMAC  = "a8:5e:45:00:00:0a" // the device the administrator uses (192.0.2.1)
	routerMAC = "a8:5e:45:00:00:99"
	nasMAC    = "52:54:00:12:34:56"
)

func parentalServer(t *testing.T) (*Server, *fakeParentalNft, map[string]*jarClient) {
	t.Helper()
	s := newTestServer(t)
	s.parentalRoutes()
	f := &fakeParentalNft{}
	restore := parental.SetCommands(
		func(name string, args ...string) (string, error) {
			cmd := name + " " + strings.Join(args, " ")
			switch {
			case strings.HasPrefix(cmd, "nft list table inet "+parental.Table):
				if f.loaded == "" {
					return "", errors.New("no such table")
				}
				return "table inet " + parental.Table + " {\n}", nil
			case strings.HasPrefix(cmd, "nft delete table inet "+parental.Table):
				f.loaded = ""
			}
			return "", nil
		},
		func(stdin, name string, args ...string) (string, error) {
			if strings.Join(args, " ") == "-c -f -" {
				return "", nil
			}
			if f.fail {
				return "Error: Could not process rule", errors.New("exit status 1")
			}
			f.loaded = stdin
			f.loads++
			return "", nil
		},
		func(string) bool { return true })
	oldC, oldP := parentalClients, parentalProtected
	parentalClients = func([]string) []parental.Client {
		return []parental.Client{
			{MAC: kidMAC, IPs: []string{"10.99.0.23"}, Hostname: "tablette-lea", Online: true, ViaNAS: true, Random: true},
			{MAC: adminMAC, IPs: []string{"192.0.2.1"}, Online: true},
			{MAC: routerMAC, IPs: []string{"192.0.2.254"}, Online: true, Gateway: true},
		}
	}
	parentalProtected = func(cl []parental.Client) parental.Protected {
		p := parental.Protected{nasMAC: "the NAS itself"}
		for _, c := range cl {
			if c.Gateway {
				p[c.MAC] = "the router"
			}
		}
		return p
	}
	parentalApplier = parental.Applier{}
	t.Cleanup(func() {
		restore()
		parentalClients, parentalProtected = oldC, oldP
		parentalApplier = parental.Applier{}
		setParentalErr(nil)
	})
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin"}, &store.User{Username: "alice", Role: "user"})
		return nil
	})
	return s, f, map[string]*jarClient{"admin": albumClient(t, s, "admin", "admin"), "alice": albumClient(t, s, "alice", "user")}
}

func parentalCfg(devs ...map[string]any) map[string]any {
	return map[string]any{"enabled": true, "devices": devs}
}

func TestParentalAdminOnly(t *testing.T) {
	s, _, c := parentalServer(t)
	anon := &jarClient{t: t, s: s, host: testHost, jar: map[string]string{}}
	for _, rt := range []struct{ m, p string }{
		{"GET", "/api/parental"}, {"PUT", "/api/parental"}, {"POST", "/api/parental/pause"}, {"POST", "/api/parental/resume"},
		{"POST", "/api/parental/bonus"}, {"GET", "/api/parental/settings"}, {"PUT", "/api/parental/settings"},
	} {
		body := map[string]any{"mac": kidMAC, "enabled": true, "devices": []any{}, "off": true}
		if code, _ := c["alice"].do(rt.m, rt.p, body); code != http.StatusForbidden {
			t.Errorf("user %s %s: %d", rt.m, rt.p, code)
		}
		if code, _ := anon.do(rt.m, rt.p, body); code != http.StatusUnauthorized {
			t.Errorf("anonymous %s %s: %d", rt.m, rt.p, code)
		}
	}
	if st := s.parentalConfig(); st.Enabled || len(st.Devices) != 0 {
		t.Fatalf("changed by a user: %+v", st)
	}
}

func TestParentalRulesApplied(t *testing.T) {
	s, f, c := parentalServer(t)
	admin := c["admin"]
	code, out := admin.do("GET", "/api/parental", nil)
	if code != 200 || out["myMac"] != adminMAC || out["applied"] != true {
		t.Fatalf("get: %d %v", code, out)
	}
	// The router is not offered as a device to control.
	for _, x := range out["clients"].([]any) {
		if x.(map[string]any)["mac"] == routerMAC {
			t.Fatal("router listed")
		}
	}
	// The router and the NAS itself are refused.
	for _, mac := range []string{routerMAC, strings.ToUpper(nasMAC)} {
		if code, out := admin.do("PUT", "/api/parental", parentalCfg(map[string]any{"mac": mac, "name": "x"})); code != 400 {
			t.Fatalf("%s accepted: %d %v", mac, code, out)
		}
	}
	if code, out := admin.do("PUT", "/api/parental", parentalCfg(map[string]any{"mac": kidMAC, "name": "<b>Léa</b>", "filter": "rm -rf"})); code != 400 {
		t.Fatalf("bad filter accepted: %d %v", code, out)
	}
	if f.loads != 0 {
		t.Fatal("invalid settings reached nftables")
	}
	cfg := parentalCfg(
		map[string]any{"mac": strings.ToUpper(kidMAC), "name": "Tablette", "child": "Léa", "filter": "family", "rules": []any{allDay("00:00", "12:00"), allDay("12:00", "00:00")}},
		map[string]any{"mac": kid2MAC, "name": "Console", "child": "Léa"},
		map[string]any{"mac": adminMAC, "name": "Phone of the parent"},
	)
	code, out = admin.do("PUT", "/api/parental", cfg)
	if code != 200 {
		t.Fatalf("put: %d %v", code, out)
	}
	if !strings.Contains(f.loaded, "set paused {\n\t\ttype ether_addr\n\t\telements = { "+kidMAC+" }") || !strings.Contains(f.loaded, "dnat ip to 1.1.1.3") || strings.Contains(f.loaded, "hook input") {
		t.Fatalf("table:\n%s", f.loaded)
	}
	st := s.parentalConfig()
	if st.Devices[0].MAC != kidMAC || st.Devices[0].Name != "Tablette" {
		t.Fatalf("saved: %+v", st.Devices[0])
	}

	// Extra time lifts the time slot.
	if code, out := admin.do("POST", "/api/parental/bonus", map[string]any{"mac": kidMAC, "minutes": 30}); code != 200 {
		t.Fatalf("bonus: %d %v", code, out)
	}
	if !strings.Contains(f.loaded, "set paused {\n\t\ttype ether_addr\n\t}") {
		t.Fatalf("bonus not applied:\n%s", f.loaded)
	}
	if code, _ := admin.do("POST", "/api/parental/bonus", map[string]any{"mac": kidMAC, "minutes": 100000}); code != 400 {
		t.Fatal("huge bonus accepted")
	}

	// Pause every device of Léa for an hour.
	if code, out := admin.do("POST", "/api/parental/pause", map[string]any{"child": "léa", "minutes": 60}); code != 200 {
		t.Fatalf("pause: %d %v", code, out)
	}
	if !strings.Contains(f.loaded, "elements = { "+kid2MAC+", "+kidMAC+" }") {
		t.Fatalf("pause not applied:\n%s", f.loaded)
	}
	// Never the device the administrator is using.
	if code, out := admin.do("POST", "/api/parental/pause", map[string]any{"mac": adminMAC}); code != 400 || !strings.Contains(out["error"].(string), "device you are using") {
		t.Fatalf("own device paused: %d %v", code, out)
	}
	if code, _ := admin.do("POST", "/api/parental/pause", map[string]any{"mac": "a8:5e:45:00:00:77"}); code != 404 {
		t.Fatal("unknown device paused")
	}
	// Saving the settings keeps the pause.
	if code, out := admin.do("PUT", "/api/parental", cfg); code != 200 {
		t.Fatalf("put again: %d %v", code, out)
	}
	if st := s.parentalConfig(); !st.Devices[1].Paused {
		t.Fatal("a save resumed the device")
	}

	// nftables refuses the next change: the previous configuration and
	// table stay.
	before, beforeTable := s.parentalConfig(), f.loaded
	f.fail = true
	code, out = admin.do("POST", "/api/parental/resume", map[string]any{"child": "Léa"})
	if code != 400 || !strings.Contains(out["error"].(string), "previous ones are kept") {
		t.Fatalf("failed apply: %d %v", code, out)
	}
	if after := s.parentalConfig(); !after.Devices[1].Paused || len(after.Devices) != len(before.Devices) || f.loaded != beforeTable {
		t.Fatalf("not rolled back: %+v", after)
	}
	_, out = admin.do("GET", "/api/parental", nil)
	if out["error"] == "" || out["error"] == nil {
		// The rollback succeeded: no error is left on the page.
		t.Log("no error kept after a successful rollback")
	}
	f.fail = false
	if code, _ := admin.do("POST", "/api/parental/resume", map[string]any{"child": "Léa"}); code != 200 {
		t.Fatal("resume")
	}

	// Off: no table at all, nothing lost.
	if code, out := admin.do("PUT", "/api/parental/settings", map[string]any{"off": true}); code != 200 || out["off"] != true {
		t.Fatalf("off: %d %v", code, out)
	}
	if f.loaded != "" || len(s.parentalConfig().Devices) != 3 {
		t.Fatalf("off kept a table:\n%s", f.loaded)
	}
	if code, out := admin.do("POST", "/api/parental/pause", map[string]any{"mac": kidMAC}); code != 400 {
		t.Fatalf("pause while off: %d %v", code, out)
	}
}

func TestParentalConfigBackup(t *testing.T) {
	s, _, c := parentalServer(t)
	if code, out := c["admin"].do("PUT", "/api/parental", parentalCfg(map[string]any{"mac": kidMAC, "name": "Tablette", "rules": []any{map[string]any{"days": []int{1}, "from": "21:00", "to": "07:00"}}})); code != 200 {
		t.Fatalf("put: %d %v", code, out)
	}
	if code, _ := c["admin"].do("POST", "/api/parental/pause", map[string]any{"mac": kidMAC}); code != 200 {
		t.Fatal("pause")
	}
	cur, _ := s.currentConfig(false)
	if cur.Parental == nil || len(cur.Parental.Devices) != 1 || cur.Parental.Devices[0].Paused {
		t.Fatalf("exported: %+v", cur.Parental)
	}
	empty := confbackup.Config{}
	var found bool
	for _, sec := range confbackup.Plan(&cur, &empty, confbackup.Env{}) {
		if sec.ID == "parental" && len(sec.Items) == 1 && sec.Items[0].Action == confbackup.Create {
			found = true
		}
	}
	if !found {
		t.Fatal("no parental section in the import plan")
	}
}

// allDay is a time slot on every day of the week.
func allDay(from, to string) map[string]any {
	return map[string]any{"days": []int{0, 1, 2, 3, 4, 5, 6}, "from": from, "to": to}
}
