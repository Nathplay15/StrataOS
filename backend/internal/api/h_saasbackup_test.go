package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"strataos/internal/confbackup"
	"strataos/internal/jobs"
	"strataos/internal/saasbackup"
	"strataos/internal/store"
)

// fakeMicrosoft answers the sign-in and Graph calls of one mailbox.
func fakeMicrosoft(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		js := func(v any) { w.Header().Set("Content-Type", "application/json"); _ = json.NewEncoder(w).Encode(v) }
		switch {
		case strings.HasSuffix(r.URL.Path, "/devicecode"):
			js(map[string]any{"device_code": "dc", "user_code": "ABC-123", "verification_uri": "https://microsoft.com/devicelogin", "expires_in": 900, "interval": 5})
		case strings.HasSuffix(r.URL.Path, "/token"):
			js(map[string]any{"access_token": "at", "refresh_token": "SECRET-REFRESH", "expires_in": 3600})
		case r.URL.Path == "/graph/me":
			js(map[string]any{"id": "1", "userPrincipalName": "lea@outlook.com", "displayName": "Léa"})
		case r.URL.Path == "/graph/me/mailFolders":
			js(map[string]any{"value": []any{map[string]any{"id": "inbox", "displayName": "Inbox"}}})
		case r.URL.Path == "/graph/me/mailFolders/inbox/messages/delta":
			js(map[string]any{"value": []any{map[string]any{"id": "m1", "subject": "From here", "receivedDateTime": "2026-01-02T10:00:00Z"}}, "@odata.deltaLink": "http://" + r.Host + "/graph/me/mailFolders/inbox/messages/delta?t=1"})
		case r.URL.Path == "/graph/me/messages/m1/$value":
			_, _ = io.WriteString(w, "Date: Fri, 02 Jan 2026 10:00:00 +0000\r\nSubject: From here\r\n\r\nFrom the start\r\n")
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	oldLogin, oldGraph, oldDir := saasbackup.MSLogin, saasbackup.MSGraph, saasbackup.Dir
	saasbackup.MSLogin, saasbackup.MSGraph, saasbackup.Dir = srv.URL+"/login", srv.URL+"/graph", t.TempDir()
	t.Cleanup(func() { saasbackup.MSLogin, saasbackup.MSGraph, saasbackup.Dir = oldLogin, oldGraph, oldDir })
}

func TestSaaSBackupRoutes(t *testing.T) {
	fakeMicrosoft(t)
	s := newTestServer(t)
	s.saasRoutes()
	addTestUsers(s)
	admin := albumClient(t, s, "admin", "admin")
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "root2", Role: "admin"})
		return nil
	})
	bob := albumClient(t, s, "bob", "user")

	if code, _ := bob.do("GET", "/api/saas", nil); code != http.StatusForbidden {
		t.Fatalf("a user sees the account backups: %d", code)
	}
	if w := admin.req("GET", "/api/saas", nil); w.Code != 200 || strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("empty list: %d %s", w.Code, w.Body.String())
	}
	code, out := admin.do("POST", "/api/saas/connect", map[string]any{"provider": "microsoft", "clientId": "00000000-0000-0000-0000-000000000001", "data": []string{"mail"}})
	if code != 200 || out["status"] != "device" || out["userCode"] != "ABC-123" {
		t.Fatalf("connect: %d %v", code, out)
	}
	flow := out["flow"].(string)
	// Another administrator's session cannot use the flow.
	if code, _ := albumClient(t, s, "root2", "admin").do("POST", "/api/saas/connect/"+flow+"/poll", nil); code != http.StatusBadRequest {
		t.Fatalf("flow of another session: %d", code)
	}
	code, out = admin.do("POST", "/api/saas/connect/"+flow+"/poll", nil)
	if code != 200 || out["status"] != "done" || out["email"] != "lea@outlook.com" {
		t.Fatalf("poll: %d %v", code, out)
	}
	// The copy must live on a volume.
	if code, out := admin.do("POST", "/api/saas", map[string]any{"flow": flow, "name": "Léa", "folder": "/etc", "cron": "0 2 * * *", "enabled": true}); code != http.StatusBadRequest {
		t.Fatalf("folder outside the volumes: %d %v", code, out)
	}
	if code, _ := admin.do("POST", "/api/saas/connect", map[string]any{"provider": "microsoft", "clientId": "x", "data": []string{"mail"}}); code != http.StatusBadRequest {
		t.Fatal("short client id accepted")
	}
	if code, _ := admin.do("POST", "/api/saas/connect", map[string]any{"provider": "google", "clientId": "1234567890-abc.apps.googleusercontent.com", "data": []string{}}); code != http.StatusBadRequest {
		t.Fatal("nothing to back up accepted")
	}
	code, out = admin.do("POST", "/api/saas/connect", map[string]any{"provider": "google", "clientId": "1234567890-abc.apps.googleusercontent.com", "clientSecret": "GOCSPX-x", "data": []string{"files"}})
	if code != 200 || out["status"] != "browser" || !strings.Contains(out["authUrl"].(string), "code_challenge=") {
		t.Fatalf("google connect: %d %v", code, out)
	}
	gflow := out["flow"].(string)
	if code, out := admin.do("POST", "/api/saas/connect/"+gflow+"/code", map[string]any{"url": "http://127.0.0.1:53682/?state=other&code=x"}); code != http.StatusBadRequest {
		t.Fatalf("state of another sign-in accepted: %d %v", code, out)
	}

	// An account saved (the folder check needs /srv/strata: stored directly).
	folder := t.TempDir()
	sealed, err := saasbackup.Seal("acc1", saasbackup.Secrets{Refresh: "SECRET-REFRESH"})
	if err != nil {
		t.Fatal(err)
	}
	_ = s.store.Update(func(st *store.State) error {
		st.SaaSAccounts = append(st.SaaSAccounts, &store.SaaSAccount{ID: "acc1", Name: "Léa", Provider: "microsoft", Mode: "user", ClientID: "00000000-0000-0000-0000-000000000001", TenantID: "common",
			Email: "lea@outlook.com", Data: []string{"mail"}, Folder: folder, Sealed: sealed, Enabled: true, Cron: "0 2 * * *"})
		return nil
	})
	w := admin.req("GET", "/api/saas", nil)
	if strings.Contains(w.Body.String(), "SECRET") || strings.Contains(w.Body.String(), sealed) || !strings.Contains(w.Body.String(), `"nextRun":"`) {
		t.Fatalf("list leaks secrets or lacks the next run: %s", w.Body.String())
	}
	code, out = admin.do("POST", "/api/saas/acc1/run", nil)
	if code != 200 {
		t.Fatalf("run: %d %v", code, out)
	}
	if j := waitJobDone(t, s, out); j.Status != jobs.Success {
		t.Fatalf("job %s: %v", j.Status, j.Error)
	}
	var acc store.SaaSAccount
	s.store.Read(func(st *store.State) { acc = *st.SaaSAccount("acc1") })
	if len(acc.History) != 1 || acc.History[0].Status != "success" || acc.LastOK.IsZero() {
		t.Fatalf("history %+v", acc.History)
	}
	inbox := filepath.Join(folder, "lea@outlook.com", "Mail", "Inbox")
	if l, _ := filepath.Glob(inbox + "/*.eml"); len(l) != 1 {
		t.Fatalf("message not copied: %v", l)
	}
	// The restore wizard sees the copy.
	src, err := s.restoreSource("saas:acc1")
	if err != nil {
		t.Fatal(err)
	}
	pts, err := src.Points(t.Context())
	if err != nil || len(pts) != 1 || pts[0].ID != "latest" {
		t.Fatalf("points %v %v", pts, err)
	}
	ents, _, err := src.List(t.Context(), "latest", folder, false)
	if err != nil || len(ents) != 1 || ents[0].Name != "lea@outlook.com" {
		t.Fatalf("listing hides the working files? %v %v", ents, err)
	}
	// The inbox as an mbox.
	w = admin.req("GET", "/api/saas/acc1/mbox?point=latest&path="+url.QueryEscape(inbox), nil)
	if w.Code != 200 || !strings.HasPrefix(w.Body.String(), "From MAILER-DAEMON Fri Jan  2 10:00:00 2026\n") || !strings.Contains(w.Body.String(), "\n>From the start\n") {
		t.Fatalf("mbox: %d %q", w.Code, w.Body.String())
	}
	if w := admin.req("GET", "/api/saas/acc1/mbox?point=latest&path="+url.QueryEscape("/etc"), nil); w.Code != http.StatusBadRequest {
		t.Fatalf("mbox outside the copy: %d", w.Code)
	}
	// Read-only account: nothing goes back.
	if code, out := admin.do("POST", "/api/saas/acc1/putback", map[string]any{"point": "latest", "paths": []string{inbox}}); code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "read-only") {
		t.Fatalf("put back into a read-only account: %d %v", code, out)
	}
	// Edit and delete (the copy stays).
	if code, out := admin.do("PUT", "/api/saas/acc1", map[string]any{"name": "Léa M", "folder": "/tmp/x", "cron": ""}); code != http.StatusBadRequest {
		t.Fatalf("edit to a folder outside the volumes: %d %v", code, out)
	}
	if code, _ := admin.do("DELETE", "/api/saas/acc1", nil); code != 200 {
		t.Fatal("delete")
	}
	if _, err := os.Stat(inbox); err != nil {
		t.Fatal("the copy was deleted with the account")
	}
}

// The configuration backup carries the account and its secrets; another
// NAS seals them again under its own key.
func TestSaaSConfigBackup(t *testing.T) {
	saasbackup.Dir = t.TempDir()
	t.Cleanup(func() { saasbackup.Dir = "/var/lib/strata/saas" })
	s := newTestServer(t)
	sealed, _ := saasbackup.Seal("g1", saasbackup.Secrets{Refresh: "R1", ClientSecret: "CS"})
	_ = s.store.Update(func(st *store.State) error {
		st.SaaSAccounts = append(st.SaaSAccounts, &store.SaaSAccount{ID: "g1", Name: "Family Gmail", Provider: "google", Mode: "user", Email: "me@gmail.com", Data: []string{"mail"}, Folder: "/srv/strata/v/g", Sealed: sealed})
		return nil
	})
	list := s.saasBackup()
	if len(list) != 1 || list[0].Secrets.Refresh != "R1" || list[0].Account.Sealed != "" {
		t.Fatalf("export %+v", list)
	}
	if p := s.saasPlan(list); len(p.Items) != 1 || p.Items[0].Action != confbackup.Same {
		t.Fatalf("plan here %+v", p)
	}
	// Another NAS (another key).
	saasbackup.Dir = t.TempDir()
	s2 := newTestServer(t)
	plan := s2.saasPlan(list)
	if len(plan.Items) != 1 || plan.Items[0].Action != confbackup.Create {
		t.Fatalf("plan there %+v", plan)
	}
	snap := s2.jobs.Start("t", "t", "admin", func(ctx context.Context, j *jobs.Job) error {
		im := &importer{s: s2, ctx: ctx, j: j, p: &importPlan{secrets: &confbackup.Secrets{SaaS: list}, sections: []confbackup.Section{plan}}}
		im.saas()
		return nil
	})
	waitJobDone(t, s2, map[string]any{"id": snap.ID})
	var a store.SaaSAccount
	s2.store.Read(func(st *store.State) { a = *st.SaaSAccount("g1") })
	sec, err := saasbackup.Open("g1", a.Sealed)
	if err != nil || sec.Refresh != "R1" || sec.ClientSecret != "CS" || a.Email != "me@gmail.com" {
		t.Fatalf("imported %+v %+v %v", a, sec, err)
	}
}
