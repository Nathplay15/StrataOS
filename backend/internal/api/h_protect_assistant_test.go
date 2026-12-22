package api

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"strataos/internal/store"
)

func TestProtectionAssistant(t *testing.T) {
	s, _ := mobileTestServer(t)
	adminTok, _, err := s.addDevice("root1", "Pixel", "Google Pixel 8", "0.7.0", "192.0.2.10")
	if err != nil {
		t.Fatal(err)
	}
	s.protectAssistantRoutes()
	call := func(body string) (int, map[string]any) {
		req := httptest.NewRequest("POST", "/api/protection/assistant", strings.NewReader(body))
		req.RemoteAddr = "192.0.2.10:5555"
		req.Header.Set("Authorization", "Bearer "+adminTok)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.mux.ServeHTTP(w, req)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	if code, out := call(`{"target":"cloud","s3Endpoint":"https://s3.eu-central-003.backblazeb2.com","bucket":"b","accessKey":"k","secretKey":"s"}`); code != 400 || !strings.Contains(out["error"].(string), "no shared folder") {
		t.Errorf("without shares: %d %v", code, out)
	}
	_ = s.store.Update(func(st *store.State) error {
		st.Shares = append(st.Shares, &store.Share{Name: "Photos", Path: "/srv/strata/main/Photos"}, &store.Share{Name: "Docs", Path: "/srv/strata/main/Docs"})
		return nil
	})
	for _, bad := range []string{
		`{"target":"usb","usbPath":"/srv/strata/main"}`,
		`{"target":"usb","usbPath":"/etc"}`,
		`{"target":"vault"}`,
		`{"target":"cloud","s3Endpoint":"http://s3.example","bucket":"b","accessKey":"k","secretKey":"s"}`,
		`{"target":"cloud","s3Endpoint":"https://s3.example","bucket":"","accessKey":"k","secretKey":"s"}`,
		`{"target":"ftp"}`,
	} {
		if code, _ := call(bad); code != 400 {
			t.Errorf("%s: %d, want 400", bad, code)
		}
	}
	code, out := call(`{"target":"cloud","name":"Copie hors site","s3Endpoint":"https://s3.eu-central-003.backblazeb2.com/","bucket":"my-nas","accessKey":"k","secretKey":"s"}`)
	if code != 200 {
		t.Fatalf("cloud: %d %v", code, out)
	}
	pw, _ := out["password"].(string)
	task := out["task"].(map[string]any)
	if len(pw) != 35 || task["password"] == pw || task["secretKey"] == "s" || task["name"] != "Copie hors site" {
		t.Errorf("the password is given once, masked in the task: %v", out)
	}
	var b store.BackupTask
	s.store.Read(func(st *store.State) { b = *st.Backups[0] })
	if b.Kind != "restic" || b.DestType != "s3" || b.Password != pw || !b.Offsite || len(b.Sources) != 2 || b.S3Endpoint != "https://s3.eu-central-003.backblazeb2.com" || b.Cron == "" || !b.Enabled {
		t.Errorf("task: %+v", b)
	}
	code, out = call(`{"target":"vault","vaultUrl":"https://192.0.2.30:7443/api/vault/v1/c1/","vaultToken":"tok","vaultCert":"` + strings.Repeat("a", 64) + `"}`)
	if code != 200 {
		t.Fatalf("vault: %d %v", code, out)
	}
	s.store.Read(func(st *store.State) { b = *st.Backups[1] })
	if b.DestType != "strataos" || b.VaultToken != "tok" || !b.Offsite || b.Name != "Off-site copy to another NAS" {
		t.Errorf("vault task: %+v", b)
	}
}
