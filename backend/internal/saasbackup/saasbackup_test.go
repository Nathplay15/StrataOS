package saasbackup

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"strataos/internal/store"
)

func init() { sleep = func(context.Context, time.Duration) error { return nil } }

// mock is a fake of the providers' endpoints.
type mock struct {
	t   *testing.T
	srv *httptest.Server
	mu  sync.Mutex
	// routes: "METHOD /path" (query ignored) → handler
	routes map[string]http.HandlerFunc
	calls  map[string]int
	tokens int
}

func newMock(t *testing.T) *mock {
	m := &mock{t: t, routes: map[string]http.HandlerFunc{}, calls: map[string]int{}}
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Method + " " + r.URL.Path
		m.mu.Lock()
		m.calls[key]++
		h := m.routes[key]
		m.mu.Unlock()
		if h == nil {
			t.Logf("mock: no route for %s %s", r.Method, r.URL.String())
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"error":{"code":"itemNotFound","message":"no route"}}`))
			return
		}
		h(w, r)
	}))
	t.Cleanup(m.srv.Close)
	u := m.srv.URL
	MSLogin, MSGraph = u+"/ms", u+"/graph/v1.0"
	GoogleToken, GoogleAuth = u+"/g/token", u+"/g/auth"
	GmailAPI, GmailUpload = u+"/gmail/v1", u+"/upload/gmail/v1"
	PeopleAPI, CalendarAPI, DriveAPI, DriveUpload, DirectoryAPI = u+"/people/v1", u+"/calendar/v3", u+"/drive/v3", u+"/upload/drive/v3", u+"/admin/directory/v1"
	Dir = t.TempDir()
	return m
}

func (m *mock) on(key string, h http.HandlerFunc) { m.mu.Lock(); m.routes[key] = h; m.mu.Unlock() }
func (m *mock) json(key string, v any) {
	m.on(key, func(w http.ResponseWriter, r *http.Request) { writeJSON(w, v) })
}
func (m *mock) count(key string) int { m.mu.Lock(); defer m.mu.Unlock(); return m.calls[key] }

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (m *mock) tokenEndpoint(path string) {
	m.on("POST "+path, func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		m.mu.Lock()
		m.tokens++
		n := m.tokens
		m.mu.Unlock()
		writeJSON(w, map[string]any{"access_token": fmt.Sprintf("tok-%d", n), "refresh_token": "refresh-2", "expires_in": 3600})
	})
}

func file(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read %s: %v", p, err)
	}
	return string(b)
}

func TestSeal(t *testing.T) {
	Dir = t.TempDir()
	s, err := Seal("a1", Secrets{Refresh: "r", ClientSecret: "c"})
	if err != nil || strings.Contains(s, "r\"") {
		t.Fatalf("seal %q %v", s, err)
	}
	got, err := Open("a1", s)
	if err != nil || got.Refresh != "r" || got.ClientSecret != "c" {
		t.Fatalf("open %+v %v", got, err)
	}
	if _, err := Open("a2", s); err == nil {
		t.Fatal("secrets of another account opened")
	}
	if fi, _ := os.Stat(filepath.Join(Dir, "key")); fi.Mode().Perm() != 0o600 {
		t.Fatalf("key mode %v", fi.Mode())
	}
}

func TestScopes(t *testing.T) {
	ms := strings.Join(Scopes("microsoft", "user", []string{Mail, Files}, false), " ")
	if ms != "offline_access User.Read Mail.Read Files.Read" {
		t.Fatalf("ms %q", ms)
	}
	if s := strings.Join(Scopes("microsoft", "user", []string{Files}, true), " "); !strings.Contains(s, "Files.ReadWrite") {
		t.Fatalf("write back %q", s)
	}
	g := Scopes("google", "user", []string{Contacts}, false)
	if len(g) != 3 || g[2] != "https://www.googleapis.com/auth/contacts.readonly" {
		t.Fatalf("google %v", g)
	}
	for _, s := range Scopes("google", "user", AllData, false) {
		if strings.Contains(s, "insert") || strings.HasSuffix(s, "drive.file") || strings.Contains(s, "modify") {
			t.Fatalf("write scope without write back: %s", s)
		}
	}
	if o := OrgScopes("google", []string{Mail}, false); o[len(o)-1] != GoogleDirectoryScope {
		t.Fatalf("org %v", o)
	}
}

func TestParseGoogleReturn(t *testing.T) {
	c, s, err := ParseGoogleReturn("http://127.0.0.1:53682/?state=xyz&code=4/0Abc&scope=a%20b")
	if err != nil || c != "4/0Abc" || s != "xyz" {
		t.Fatalf("%q %q %v", c, s, err)
	}
	if c, _, err := ParseGoogleReturn(" 4/0Abc "); err != nil || c != "4/0Abc" {
		t.Fatalf("bare %q %v", c, err)
	}
	if _, _, err := ParseGoogleReturn("http://127.0.0.1:53682/?error=access_denied"); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("denied %v", err)
	}
	if _, _, err := ParseGoogleReturn("http://127.0.0.1:53682/"); err == nil {
		t.Fatal("no code accepted")
	}
	u, _ := url.Parse(GoogleAuthURL("id.apps.googleusercontent.com", []string{"a", "b"}, "st", "verifier"))
	if u.Query().Get("redirect_uri") != GoogleRedirect || u.Query().Get("code_challenge_method") != "S256" || u.Query().Get("access_type") != "offline" || u.Query().Get("scope") != "a b" {
		t.Fatalf("auth url %s", u)
	}
}

func testKey(t *testing.T) (*rsa.PrivateKey, string) {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(k)
	return k, string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

func TestServiceAccountJWT(t *testing.T) {
	k, p := testKey(t)
	raw, _ := json.Marshal(map[string]string{"type": "service_account", "client_email": "nas@p.iam.gserviceaccount.com", "private_key": p, "private_key_id": "kid1"})
	sa, err := ParseServiceAccount(string(raw))
	if err != nil || sa.ClientEmail != "nas@p.iam.gserviceaccount.com" {
		t.Fatalf("%+v %v", sa, err)
	}
	if _, err := ParseServiceAccount(`{"type":"authorized_user"}`); err == nil {
		t.Fatal("wrong key type accepted")
	}
	jwt, err := serviceJWT(sa.ClientEmail, "kid1", p, "bob@example.com", []string{"s1", "s2"}, time.Unix(1000, 0))
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(jwt, ".")
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(&k.PublicKey, crypto.SHA256, sum[:], sig); err != nil {
		t.Fatalf("signature: %v", err)
	}
	cb, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var c map[string]any
	_ = json.Unmarshal(cb, &c)
	if c["sub"] != "bob@example.com" || c["scope"] != "s1 s2" || c["aud"] != GoogleToken || c["exp"].(float64) != 4600 {
		t.Fatalf("claims %v", c)
	}
}

func TestConvert(t *testing.T) {
	v := string(vcards([]contact{{UID: "1", Given: "Léa", Family: "Martin", Emails: []typed{{"home", "lea@example.com"}}, Phones: []typed{{"CELL", "+33 6"}}, Note: "a;b,c\nd", Birthday: "1990-02-03"}}))
	for _, want := range []string{"BEGIN:VCARD\r\nVERSION:3.0\r\n", "FN:Léa Martin\r\n", "N:Martin;Léa;;;", "EMAIL;TYPE=HOME:lea@example.com", "TEL;TYPE=CELL:+33 6", `NOTE:a\;b\,c\nd`, "BDAY:1990-02-03"} {
		if !strings.Contains(v, want) {
			t.Fatalf("vcard lacks %q:\n%s", want, v)
		}
	}
	long := strings.Repeat("é", 100)
	ics := string(icalendar("Cal", []event{{UID: "u1", Summary: long, Start: time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC), End: time.Date(2026, 1, 2, 11, 0, 0, 0, time.UTC), RRule: []string{"RRULE:FREQ=WEEKLY", "X-BAD:1"}}, {UID: "u2", Summary: "Day", AllDay: true, Start: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC), End: time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)}}, time.Unix(0, 0)))
	for _, want := range []string{"DTSTART:20260102T100000Z", "DTSTART;VALUE=DATE:20260301", "RRULE:FREQ=WEEKLY\r\n", "X-WR-CALNAME:Cal"} {
		if !strings.Contains(ics, want) {
			t.Fatalf("ics lacks %q:\n%s", want, ics)
		}
	}
	if strings.Contains(ics, "X-BAD") {
		t.Fatal("unknown recurrence line copied")
	}
	for _, l := range strings.Split(ics, "\r\n") {
		if len(l) > 75 {
			t.Fatalf("line not folded: %d", len(l))
		}
	}
	var r msRecurrence
	_ = json.Unmarshal([]byte(`{"pattern":{"type":"relativeMonthly","interval":2,"daysOfWeek":["Thursday"],"index":"last"},"range":{"type":"numbered","numberOfOccurrences":5}}`), &r)
	if got := r.rrule(false); got != "RRULE:FREQ=MONTHLY;BYDAY=-1TH;INTERVAL=2;COUNT=5" {
		t.Fatalf("rrule %q", got)
	}
	_ = json.Unmarshal([]byte(`{"pattern":{"type":"weekly","interval":1,"daysOfWeek":["monday","friday"],"firstDayOfWeek":"sunday"},"range":{"type":"endDate","endDate":"2026-06-30"}}`), &r)
	if got := r.rrule(false); got != "RRULE:FREQ=WEEKLY;BYDAY=MO,FR;WKST=SU;UNTIL=20260630T235959Z" {
		t.Fatalf("rrule %q", got)
	}
}

func TestNames(t *testing.T) {
	if got := Clean(` a/b\c:..`); got != "a_b_c_" {
		t.Fatalf("clean %q", got)
	}
	for _, bad := range []string{"..", ".", "", "  "} {
		if Clean(bad) != "_" {
			t.Fatalf("clean %q = %q", bad, Clean(bad))
		}
	}
	n := mailName(time.Date(2026, 1, 2, 10, 30, 0, 0, time.UTC), "Re: Hello / world", "AAMk1")
	if !strings.HasPrefix(n, "2026-01-02 1030 Re_ Hello _ world [") || !strings.HasSuffix(n, "].eml") {
		t.Fatalf("mail name %q", n)
	}
	if withID("report.pdf", "x") != "report ["+shortID("x")+"].pdf" {
		t.Fatalf("withID %q", withID("report.pdf", "x"))
	}
}

func TestMbox(t *testing.T) {
	var b bytes.Buffer
	_ = WriteMbox(&b, strings.NewReader("Subject: x\r\n\r\nFrom here\r\n>From there\r\nok\r\n"), time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	want := "From MAILER-DAEMON Fri Jan  2 03:04:05 2026\nSubject: x\n\n>From here\n>>From there\nok\n\n"
	if b.String() != want {
		t.Fatalf("mbox %q", b.String())
	}
}

func TestRetryAndReconnect(t *testing.T) {
	m := newMock(t)
	m.tokenEndpoint("/ms/common/oauth2/v2.0/token")
	n := 0
	m.on("GET /graph/v1.0/me", func(w http.ResponseWriter, r *http.Request) {
		n++
		if n == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(429)
			return
		}
		writeJSON(w, map[string]string{"id": "1", "userPrincipalName": "a@b.c"})
	})
	a := store.SaaSAccount{ID: "x", Provider: "microsoft", Mode: "user", TenantID: "common", ClientID: "client-id-1", Data: []string{Mail}}
	var rotated string
	c := &Conn{A: a, S: Secrets{Refresh: "refresh-1"}, OnRotate: func(s Secrets) { rotated = s.Refresh }}
	var me struct{ ID string }
	if err := c.api("", nil).getJSON(context.Background(), MSGraph+"/me", &me); err != nil || me.ID != "1" || n != 2 {
		t.Fatalf("retry: %v %v %d", me, err, n)
	}
	if rotated != "refresh-2" {
		t.Fatalf("rotated %q", rotated)
	}
	m.on("POST /ms/common/oauth2/v2.0/token", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		writeJSON(w, map[string]string{"error": "invalid_grant", "error_description": "AADSTS70000"})
	})
	c2 := &Conn{A: a, S: Secrets{Refresh: "old"}}
	if err := c2.api("", nil).getJSON(context.Background(), MSGraph+"/me", &me); !errors.Is(err, ErrReconnect) {
		t.Fatalf("want reconnect, got %v", err)
	}
}

func TestDeviceFlow(t *testing.T) {
	m := newMock(t)
	m.json("POST /ms/consumers/oauth2/v2.0/devicecode", map[string]any{"device_code": "dc", "user_code": "ABCD-EFGH", "verification_uri": "https://microsoft.com/devicelogin", "expires_in": 900, "interval": 5})
	polls := 0
	m.on("POST /ms/consumers/oauth2/v2.0/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("device_code") != "dc" || r.Form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:device_code" {
			t.Errorf("form %v", r.Form)
		}
		polls++
		if polls == 1 {
			w.WriteHeader(400)
			writeJSON(w, map[string]string{"error": "authorization_pending"})
			return
		}
		writeJSON(w, map[string]any{"access_token": "a", "refresh_token": "r", "expires_in": 3600})
	})
	d, err := StartDevice(context.Background(), "consumers", "client-id-1", Scopes("microsoft", "user", AllData, false))
	if err != nil || d.UserCode != "ABCD-EFGH" {
		t.Fatalf("%+v %v", d, err)
	}
	if _, err := PollDevice(context.Background(), "consumers", "client-id-1", "dc"); !errors.Is(err, ErrPending) {
		t.Fatalf("want pending, got %v", err)
	}
	tok, err := PollDevice(context.Background(), "consumers", "client-id-1", "dc")
	if err != nil || tok.RefreshToken != "r" {
		t.Fatalf("%+v %v", tok, err)
	}
	m.on("POST /ms/consumers/oauth2/v2.0/devicecode", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		writeJSON(w, map[string]string{"error": "invalid_client", "error_description": "AADSTS7000218: The request body must contain client_assertion"})
	})
	if _, err := StartDevice(context.Background(), "consumers", "client-id-1", nil); err == nil || !strings.Contains(err.Error(), "public client") {
		t.Fatalf("explain: %v", err)
	}
}

func jsonDecode(r io.Reader, v any) error { return json.NewDecoder(r).Decode(v) }
