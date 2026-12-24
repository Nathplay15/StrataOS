package saasbackup

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"strataos/internal/store"
)

func TestMicrosoftRun(t *testing.T) {
	m := newMock(t)
	m.tokenEndpoint("/ms/common/oauth2/v2.0/token")
	base := m.srv.URL + "/graph/v1.0"
	m.json("GET /graph/v1.0/me/mailFolders", map[string]any{"value": []any{
		map[string]any{"id": "inbox", "displayName": "Inbox", "childFolderCount": 1},
	}})
	m.json("GET /graph/v1.0/me/mailFolders/inbox/childFolders", map[string]any{"value": []any{
		map[string]any{"id": "sub", "displayName": "Family/Kids", "childFolderCount": 0},
	}})
	run := 1
	m.on("GET /graph/v1.0/me/mailFolders/inbox/messages/delta", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("token") == "" {
			if r.URL.Query().Get("page") == "" {
				writeJSON(w, map[string]any{"value": []any{map[string]any{"id": "m1", "subject": "Hello", "receivedDateTime": "2026-01-02T10:30:00Z"}},
					"@odata.nextLink": base + "/me/mailFolders/inbox/messages/delta?page=2"})
				return
			}
			writeJSON(w, map[string]any{"value": []any{map[string]any{"id": "m2", "subject": "Bills", "receivedDateTime": "2026-01-03T08:00:00Z"}},
				"@odata.deltaLink": base + "/me/mailFolders/inbox/messages/delta?token=t1"})
			return
		}
		writeJSON(w, map[string]any{"value": []any{map[string]any{"id": "m1", "@removed": map[string]string{"reason": "deleted"}},
			map[string]any{"id": "m3", "subject": "New", "receivedDateTime": "2026-02-01T09:00:00Z"}},
			"@odata.deltaLink": base + "/me/mailFolders/inbox/messages/delta?token=t2"})
	})
	m.json("GET /graph/v1.0/me/mailFolders/sub/messages/delta", map[string]any{"value": []any{map[string]any{"id": "m4", "subject": "Kid", "receivedDateTime": "2026-01-04T08:00:00Z"}}, "@odata.deltaLink": base + "/me/mailFolders/sub/messages/delta?token=s"})
	for _, id := range []string{"m1", "m2", "m3", "m4"} {
		id := id
		m.on("GET /graph/v1.0/me/messages/"+id+"/$value", func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, "Subject: "+id+"\r\n\r\nbody "+id+"\r\n")
		})
	}
	m.json("GET /graph/v1.0/me/contactFolders", map[string]any{"value": []any{}})
	m.json("GET /graph/v1.0/me/contacts", map[string]any{"value": []any{map[string]any{"id": "c1", "displayName": "Léa Martin", "givenName": "Léa", "surname": "Martin",
		"emailAddresses": []any{map[string]string{"address": "lea@example.com"}}, "mobilePhone": "+33600", "homeAddress": map[string]string{"city": "Lyon"}}}})
	m.json("GET /graph/v1.0/me/calendars", map[string]any{"value": []any{map[string]any{"id": "cal1", "name": "Calendar"}}})
	m.on("GET /graph/v1.0/me/calendars/cal1/events", func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(strings.Join(r.Header.Values("Prefer"), ","), "outlook.timezone") {
			t.Errorf("Prefer header missing: %v", r.Header)
		}
		writeJSON(w, map[string]any{"value": []any{map[string]any{"id": "e1", "iCalUId": "uid-e1", "subject": "Dentist", "type": "seriesMaster",
			"start": map[string]string{"dateTime": "2026-01-05T08:00:00.0000000", "timeZone": "UTC"}, "end": map[string]string{"dateTime": "2026-01-05T09:00:00.0000000", "timeZone": "UTC"},
			"body":       map[string]string{"contentType": "text", "content": "Bring card"},
			"recurrence": map[string]any{"pattern": map[string]any{"type": "daily", "interval": 1}, "range": map[string]any{"type": "noEnd"}}}}})
	})
	m.on("GET /graph/v1.0/me/drive/root/delta", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("token") == "" {
			writeJSON(w, map[string]any{"value": []any{
				map[string]any{"id": "root", "name": "root", "root": map[string]any{}, "folder": map[string]any{}},
				map[string]any{"id": "d1", "name": "Docs", "folder": map[string]any{}, "parentReference": map[string]string{"id": "root"}},
				map[string]any{"id": "f1", "name": "a.txt", "size": 3, "file": map[string]any{"hashes": map[string]string{"quickXorHash": "h1"}}, "parentReference": map[string]string{"id": "d1"}},
				map[string]any{"id": "f2", "name": "b.txt", "size": 3, "file": map[string]any{"hashes": map[string]string{"quickXorHash": "h2"}}, "parentReference": map[string]string{"id": "root"}},
				map[string]any{"id": "nb", "name": "Notebook", "package": map[string]any{"type": "oneNote"}, "parentReference": map[string]string{"id": "root"}},
			}, "@odata.deltaLink": base + "/me/drive/root/delta?token=d1"})
			return
		}
		// Second run: Docs renamed, b.txt deleted, a.txt changed.
		writeJSON(w, map[string]any{"value": []any{
			map[string]any{"id": "d1", "name": "Papers", "folder": map[string]any{}, "parentReference": map[string]string{"id": "root"}},
			map[string]any{"id": "f2", "deleted": map[string]string{"state": "deleted"}},
			map[string]any{"id": "f1", "name": "a.txt", "size": 4, "file": map[string]any{"hashes": map[string]string{"quickXorHash": "h1b"}}, "parentReference": map[string]string{"id": "d1"}},
		}, "@odata.deltaLink": base + "/me/drive/root/delta?token=d2"})
	})
	m.on("GET /graph/v1.0/me/drive/items/f1/content", func(w http.ResponseWriter, r *http.Request) {
		if run == 1 {
			io.WriteString(w, "aaa")
		} else {
			io.WriteString(w, "aaa2")
		}
	})
	m.on("GET /graph/v1.0/me/drive/items/f2/content", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "bbb") })

	folder := t.TempDir()
	a := store.SaaSAccount{ID: "acc1", Provider: "microsoft", Mode: "user", TenantID: "common", ClientID: "client-id-1", Email: "Me@Outlook.com", Data: AllData, Folder: folder}
	c := &Conn{A: a, S: Secrets{Refresh: "r"}}
	st, err := Run(context.Background(), c, true, Progress{})
	if err != nil {
		t.Fatalf("run: %v (%+v)", err, st)
	}
	u := filepath.Join(folder, "me@outlook.com")
	inbox, _ := filepath.Glob(filepath.Join(u, "Mail", "Inbox", "*.eml"))
	if len(inbox) != 2 || !strings.Contains(inbox[0], "2026-01-02 1030 Hello [") {
		t.Fatalf("inbox %v", inbox)
	}
	if _, err := os.Stat(filepath.Join(u, "Mail", "Inbox", "Family_Kids")); err != nil {
		t.Fatalf("sub folder: %v", err)
	}
	if v := file(t, filepath.Join(u, "Contacts", "Contacts.vcf")); !strings.Contains(v, "FN:Léa Martin") || !strings.Contains(v, "ADR;TYPE=HOME:;;;Lyon;;;") {
		t.Fatalf("vcf %s", v)
	}
	if v := file(t, filepath.Join(u, "Calendars", "Calendar.ics")); !strings.Contains(v, "UID:uid-e1") || !strings.Contains(v, "RRULE:FREQ=DAILY") || !strings.Contains(v, "DTSTART:20260105T080000Z") {
		t.Fatalf("ics %s", v)
	}
	if file(t, filepath.Join(u, "Files", "Docs", "a.txt")) != "aaa" || file(t, filepath.Join(u, "Files", "b.txt")) != "bbb" {
		t.Fatal("files")
	}
	if st.New != 3+2+1+1 || st.Users != 1 {
		t.Fatalf("stats %+v", st)
	}

	// Second run: incremental.
	run = 2
	vcfCalls := m.count("GET /graph/v1.0/me/messages/m2/$value")
	st, err = Run(context.Background(), c, true, Progress{})
	if err != nil {
		t.Fatalf("run 2: %v", err)
	}
	if m.count("GET /graph/v1.0/me/messages/m2/$value") != vcfCalls {
		t.Fatal("unchanged message downloaded again")
	}
	inbox, _ = filepath.Glob(filepath.Join(u, "Mail", "Inbox", "*.eml"))
	if len(inbox) != 2 || strings.Contains(strings.Join(inbox, ","), "Hello") {
		t.Fatalf("inbox after delta %v", inbox)
	}
	if file(t, filepath.Join(u, "Files", "Papers", "a.txt")) != "aaa2" {
		t.Fatal("renamed folder / changed file")
	}
	if _, err := os.Stat(filepath.Join(u, "Files", "b.txt")); err == nil {
		t.Fatal("deleted file kept in the copy")
	}
	vs := Versions(folder)
	if len(vs) != 1 {
		t.Fatalf("versions %v", vs)
	}
	vd := filepath.Join(VersionDir(folder, vs[0]), "me@outlook.com")
	if file(t, filepath.Join(vd, "Files", "b.txt")) != "bbb" {
		t.Fatal("deleted file not kept as a version")
	}
	old, _ := filepath.Glob(filepath.Join(vd, "Mail", "Inbox", "*Hello*.eml"))
	if len(old) != 1 {
		t.Fatalf("deleted message not kept: %v", old)
	}
	if st.Deleted != 2 || st.New != 1 {
		t.Fatalf("stats 2 %+v", st)
	}
	if PruneVersions(folder, 1, vs[0].AddDate(0, 0, 2)) != 1 || len(Versions(folder)) != 0 {
		t.Fatal("prune")
	}
}

func TestMicrosoftPermissionError(t *testing.T) {
	m := newMock(t)
	m.tokenEndpoint("/ms/common/oauth2/v2.0/token")
	m.on("GET /graph/v1.0/me/contactFolders", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(403)
		writeJSON(w, map[string]any{"error": map[string]string{"code": "ErrorAccessDenied", "message": "Access is denied."}})
	})
	c := &Conn{A: store.SaaSAccount{ID: "a", Provider: "microsoft", Mode: "user", TenantID: "common", ClientID: "client-id-1", Email: "x@y.z", Data: []string{Contacts}, Folder: t.TempDir()}, S: Secrets{Refresh: "r"}}
	_, err := Run(context.Background(), c, false, Progress{})
	if err == nil || !strings.Contains(err.Error(), "Contacts.Read") {
		t.Fatalf("want a plain permission error, got %v", err)
	}
}

func TestMicrosoftOrgUsers(t *testing.T) {
	m := newMock(t)
	m.on("POST /ms/tenant-1.onmicrosoft.com/oauth2/v2.0/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("grant_type") != "client_credentials" || r.Form.Get("client_secret") != "sec" {
			t.Errorf("form %v", r.Form)
		}
		writeJSON(w, map[string]any{"access_token": "app", "expires_in": 3600})
	})
	m.json("GET /graph/v1.0/users", map[string]any{"value": []any{
		map[string]any{"id": "u2", "userPrincipalName": "zoe@contoso.com", "displayName": "Zoé", "accountEnabled": true},
		map[string]any{"id": "u1", "mail": "adam@contoso.com", "accountEnabled": true},
		map[string]any{"id": "u3", "mail": "gone@contoso.com", "accountEnabled": false},
	}})
	m.json("GET /graph/v1.0/users/u1/calendars", map[string]any{"value": []any{}})
	c := &Conn{A: store.SaaSAccount{ID: "a", Provider: "microsoft", Mode: "org", TenantID: "tenant-1.onmicrosoft.com", ClientID: "client-id-1", AllUsers: false,
		Users: []store.SaaSUser{{ID: "u1", Email: "adam@contoso.com"}}, Data: []string{Calendars}, Folder: t.TempDir()}, S: Secrets{ClientSecret: "sec"}}
	users, err := c.Users(context.Background())
	if err != nil || len(users) != 2 || users[0].Email != "adam@contoso.com" {
		t.Fatalf("users %v %v", users, err)
	}
	if _, err := Run(context.Background(), c, false, Progress{}); err != nil {
		t.Fatalf("run: %v", err)
	}
	if _, err := os.Stat(filepath.Join(c.A.Folder, "adam@contoso.com", "Calendars")); err == nil {
		t.Log("calendars folder present")
	}
}

func gRaw(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }

func TestGoogleRun(t *testing.T) {
	m := newMock(t)
	m.tokenEndpoint("/g/token")
	m.json("GET /gmail/v1/users/me/labels", map[string]any{"labels": []any{map[string]string{"id": "Label_1", "name": "Taxes/2026", "type": "user"}, map[string]string{"id": "INBOX", "name": "INBOX", "type": "system"}}})
	hist := "100"
	m.on("GET /gmail/v1/users/me/profile", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]string{"emailAddress": "me@gmail.com", "historyId": hist})
	})
	m.json("GET /gmail/v1/users/me/messages", map[string]any{"messages": []any{map[string]string{"id": "g1"}, map[string]string{"id": "g2"}}})
	msgs := map[string]map[string]any{
		"g1": {"id": "g1", "labelIds": []string{"INBOX"}, "internalDate": "1767349800000", "raw": gRaw("Subject: =?UTF-8?Q?Caf=C3=A9?=\r\n\r\nhi\r\n")},
		"g2": {"id": "g2", "labelIds": []string{"Label_1"}, "internalDate": "1767349800000", "raw": gRaw("Subject: Tax\r\n\r\nx\r\n")},
		"g3": {"id": "g3", "labelIds": []string{"SENT"}, "internalDate": "1767349800000", "raw": gRaw("Subject: Sent one\r\n\r\ny\r\n")},
	}
	for id, v := range msgs {
		v := v
		m.on("GET /gmail/v1/users/me/messages/"+id, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("format") != "raw" {
				t.Errorf("format %s", r.URL.RawQuery)
			}
			writeJSON(w, v)
		})
	}
	m.on("GET /gmail/v1/users/me/history", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("startHistoryId") != "100" || len(r.URL.Query()["historyTypes"]) != 2 {
			t.Errorf("history query %s", r.URL.RawQuery)
		}
		writeJSON(w, map[string]any{"historyId": "150", "history": []any{
			map[string]any{"messagesAdded": []any{map[string]any{"message": map[string]any{"id": "g3"}}}},
			map[string]any{"messagesDeleted": []any{map[string]any{"message": map[string]any{"id": "g2"}}}},
		}})
	})
	m.json("GET /people/v1/people/me/connections", map[string]any{"connections": []any{map[string]any{"resourceName": "people/c1",
		"names": []any{map[string]string{"displayName": "Tom", "givenName": "Tom"}}, "birthdays": []any{map[string]any{"date": map[string]int{"month": 4, "day": 9}}}}}})
	m.json("GET /calendar/v3/users/me/calendarList", map[string]any{"items": []any{
		map[string]string{"id": "me@gmail.com", "summary": "me@gmail.com", "summaryOverride": "Personal", "accessRole": "owner"},
		map[string]string{"id": "fr#holiday@group.v.calendar.google.com", "summary": "Holidays", "accessRole": "reader"},
	}})
	m.json("GET /calendar/v3/calendars/me@gmail.com/events", map[string]any{"items": []any{
		map[string]any{"id": "ev1", "iCalUID": "ev1@google.com", "status": "confirmed", "summary": "Birthday", "start": map[string]string{"date": "2026-04-09"}, "end": map[string]string{"date": "2026-04-10"}, "recurrence": []string{"RRULE:FREQ=YEARLY"}},
		map[string]any{"id": "ev2", "status": "cancelled", "summary": "Gone"},
	}})
	m.json("GET /drive/v3/files/root", map[string]string{"id": "R"})
	m.on("GET /drive/v3/files", func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Query().Get("q"), "'me' in owners") {
			t.Errorf("q %s", r.URL.RawQuery)
		}
		writeJSON(w, map[string]any{"files": []any{
			map[string]any{"id": "F", "name": "Work", "mimeType": "application/vnd.google-apps.folder", "parents": []string{"R"}},
			map[string]any{"id": "D", "name": "Plan", "mimeType": "application/vnd.google-apps.document", "parents": []string{"F"}, "modifiedTime": "2026-01-01T00:00:00Z"},
			map[string]any{"id": "P", "name": "photo.jpg", "mimeType": "image/jpeg", "parents": []string{"R"}, "md5Checksum": "abc", "size": "5"},
			map[string]any{"id": "P2", "name": "photo.jpg", "mimeType": "image/jpeg", "parents": []string{"R"}, "md5Checksum": "def", "size": "5"},
			map[string]any{"id": "X", "name": "Form", "mimeType": "application/vnd.google-apps.form", "parents": []string{"R"}},
		}})
	})
	m.on("GET /drive/v3/files/D/export", func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Query().Get("mimeType"), "wordprocessingml") {
			t.Errorf("export %s", r.URL.RawQuery)
		}
		io.WriteString(w, "DOCX")
	})
	m.on("GET /drive/v3/files/P", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "JPEG1") })
	m.on("GET /drive/v3/files/P2", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "JPEG2") })

	folder := t.TempDir()
	c := &Conn{A: store.SaaSAccount{ID: "g", Provider: "google", Mode: "user", ClientID: "x.apps.googleusercontent.com", Email: "me@gmail.com", Data: AllData, Folder: folder}, S: Secrets{Refresh: "r", ClientSecret: "s"}}
	if _, err := Run(context.Background(), c, false, Progress{}); err != nil {
		t.Fatalf("run: %v", err)
	}
	u := filepath.Join(folder, "me@gmail.com")
	in, _ := filepath.Glob(filepath.Join(u, "Mail", "Inbox", "*Café*.eml"))
	tax, _ := filepath.Glob(filepath.Join(u, "Mail", "Taxes - 2026", "*.eml"))
	if len(in) != 1 || len(tax) != 1 {
		t.Fatalf("gmail %v %v", in, tax)
	}
	if file(t, filepath.Join(u, "Files", "Work", "Plan.docx")) != "DOCX" {
		t.Fatal("export")
	}
	photos, _ := filepath.Glob(filepath.Join(u, "Files", "photo*.jpg"))
	if len(photos) != 2 {
		t.Fatalf("same-name files %v", photos)
	}
	if _, err := os.Stat(filepath.Join(u, "Files", "Form")); err == nil {
		t.Fatal("form downloaded")
	}
	if v := file(t, filepath.Join(u, "Calendars", "Personal.ics")); !strings.Contains(v, "DTSTART;VALUE=DATE:20260409") || strings.Contains(v, "Gone") {
		t.Fatalf("ics %s", v)
	}
	if _, err := os.Stat(filepath.Join(u, "Calendars", "Holidays.ics")); err == nil {
		t.Fatal("subscribed calendar copied")
	}
	if v := file(t, filepath.Join(u, "Contacts", "Contacts.vcf")); !strings.Contains(v, "BDAY:--0409") {
		t.Fatalf("vcf %s", v)
	}
	// Second run through the history: g3 added, g2 deleted (no versions: removed).
	hist = "150"
	if _, err := Run(context.Background(), c, false, Progress{}); err != nil {
		t.Fatalf("run 2: %v", err)
	}
	sent, _ := filepath.Glob(filepath.Join(u, "Mail", "Sent", "*.eml"))
	tax, _ = filepath.Glob(filepath.Join(u, "Mail", "Taxes - 2026", "*.eml"))
	if len(sent) != 1 || len(tax) != 0 || m.count("GET /gmail/v1/users/me/messages") != 1 {
		t.Fatalf("history: sent %v tax %v lists %d", sent, tax, m.count("GET /gmail/v1/users/me/messages"))
	}
	if m.count("GET /drive/v3/files/P") != 1 {
		t.Fatal("unchanged file downloaded again")
	}
}

func TestGoogleWorkspaceAndPutBack(t *testing.T) {
	m := newMock(t)
	_, key := testKey(t)
	m.on("POST /g/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" || strings.Count(r.Form.Get("assertion"), ".") != 2 {
			t.Errorf("form %v", r.Form)
		}
		writeJSON(w, map[string]any{"access_token": "sa", "expires_in": 3600})
	})
	m.on("GET /admin/directory/v1/users", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("customer") != "my_customer" {
			t.Errorf("q %s", r.URL.RawQuery)
		}
		writeJSON(w, map[string]any{"users": []any{map[string]any{"id": "1", "primaryEmail": "ann@corp.example", "name": map[string]string{"fullName": "Ann"}}, map[string]any{"id": "2", "primaryEmail": "old@corp.example", "suspended": true}}})
	})
	c := &Conn{A: store.SaaSAccount{ID: "w", Provider: "google", Mode: "org", Admin: "admin@corp.example", ServiceEmail: "nas@p.iam.gserviceaccount.com", Data: []string{Mail, Files}, WriteBack: true, Folder: t.TempDir()},
		S: Secrets{ServiceKey: key, ServiceKeyID: "k"}}
	users, err := c.Users(context.Background())
	if err != nil || len(users) != 1 || users[0].Email != "ann@corp.example" {
		t.Fatalf("users %v %v", users, err)
	}
	c.A.Users = users

	// Put back a file and a message.
	local := t.TempDir()
	_ = os.MkdirAll(filepath.Join(local, "Files", "Work"), 0o755)
	_ = os.WriteFile(filepath.Join(local, "Files", "Work", "a.txt"), []byte("hello"), 0o644)
	_ = os.MkdirAll(filepath.Join(local, "Mail", "Inbox"), 0o755)
	_ = os.WriteFile(filepath.Join(local, "Mail", "Inbox", "m.eml"), []byte("Subject: x\r\n\r\nbody"), 0o644)
	var folders []string
	m.on("POST /drive/v3/files", func(w http.ResponseWriter, r *http.Request) {
		var meta map[string]any
		_ = jsonDecode(r.Body, &meta)
		folders = append(folders, meta["name"].(string))
		writeJSON(w, map[string]string{"id": "fold" + string(rune('0'+len(folders)))})
	})
	m.on("POST /upload/drive/v3/files", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("uploadType") != "resumable" || r.Header.Get("X-Upload-Content-Length") != "5" {
			t.Errorf("upload init %s %v", r.URL.RawQuery, r.Header)
		}
		w.Header().Set("Location", m.srv.URL+"/upload/session/1")
		w.WriteHeader(200)
	})
	var uploaded string
	m.on("PUT /upload/session/1", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		uploaded = string(b)
		writeJSON(w, map[string]string{"id": "new"})
	})
	var imported string
	m.on("POST /upload/gmail/v1/users/me/messages/import", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		imported = string(b)
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/related") || r.URL.Query().Get("internalDateSource") != "dateHeader" {
			t.Errorf("import %v %s", r.Header, r.URL.RawQuery)
		}
		writeJSON(w, map[string]string{"id": "imp"})
	})
	res, err := PutBack(context.Background(), c, users[0], local, []string{"Files", "Mail/Inbox/m.eml"}, Progress{})
	if err != nil || res.Files != 1 || res.Messages != 1 || res.Errors != 0 {
		t.Fatalf("put back %+v %v", res, err)
	}
	if uploaded != "hello" || len(folders) != 2 || !strings.HasPrefix(folders[0], "Restored by StrataOS") || folders[1] != "Work" {
		t.Fatalf("uploaded %q folders %v", uploaded, folders)
	}
	if !strings.Contains(imported, `{"labelIds":["INBOX"]}`) || !strings.Contains(imported, "Subject: x") {
		t.Fatalf("imported %q", imported)
	}
	c.A.WriteBack = false
	if _, err := PutBack(context.Background(), c, users[0], local, []string{"Files"}, Progress{}); err != ErrNoWriteBack {
		t.Fatalf("read-only account: %v", err)
	}
}

func TestMicrosoftPutBack(t *testing.T) {
	m := newMock(t)
	m.tokenEndpoint("/ms/common/oauth2/v2.0/token")
	var got string
	m.on("PUT /graph/v1.0/me/drive/root:/Restored by StrataOS", func(w http.ResponseWriter, r *http.Request) {})
	m.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/token"):
			writeJSON(w, map[string]any{"access_token": "a", "expires_in": 3600})
		case r.Method == "PUT" && strings.HasPrefix(r.URL.Path, "/graph/v1.0/me/drive/root:/Restored by StrataOS "):
			b, _ := io.ReadAll(r.Body)
			got = r.URL.Path + "=" + string(b)
			writeJSON(w, map[string]string{"id": "x"})
		default:
			w.WriteHeader(404)
		}
	})
	local := t.TempDir()
	_ = os.MkdirAll(filepath.Join(local, "Files", "D"), 0o755)
	_ = os.WriteFile(filepath.Join(local, "Files", "D", "x y.txt"), []byte("abc"), 0o644)
	_ = os.MkdirAll(filepath.Join(local, "Mail", "Inbox"), 0o755)
	_ = os.WriteFile(filepath.Join(local, "Mail", "Inbox", "m.eml"), []byte("x"), 0o644)
	c := &Conn{A: store.SaaSAccount{ID: "a", Provider: "microsoft", Mode: "user", TenantID: "common", ClientID: "client-id-1", Email: "me@outlook.com", Data: AllData, WriteBack: true}, S: Secrets{Refresh: "r"}}
	res, err := PutBack(context.Background(), c, store.SaaSUser{ID: "me", Email: "me@outlook.com"}, local, []string{"Files", "Mail"}, Progress{})
	if err != nil || res.Files != 1 || res.Skipped != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if !strings.HasSuffix(got, "/D/x y.txt:/content=abc") {
		t.Fatalf("upload %q", got)
	}
}
