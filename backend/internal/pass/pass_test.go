package pass

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"encoding/base64"
	"golang.org/x/crypto/argon2"
)

func TestComposeImage(t *testing.T) {
	c := Compose(Image)
	if got := ComposeImage(c); got != Image {
		t.Fatalf("image %q", got)
	}
	for _, want := range []string{"127.0.0.1:${WEB_PORT}:80", "SIGNUPS_ALLOWED=false", "ADMIN_TOKEN=${ADMIN_TOKEN_HASH}", "DOMAIN=${DOMAIN}"} {
		if !strings.Contains(c, want) {
			t.Errorf("compose lacks %q", want)
		}
	}
	newer := Repo + ":9.9.9@sha256:" + strings.Repeat("a", 64)
	out, ok := WithImage(c, newer)
	if !ok || ComposeImage(out) != newer || strings.Count(out, "image:") != 1 {
		t.Fatalf("WithImage: %v\n%s", ok, out)
	}
	if _, ok := WithImage("services:\n  x:\n    image: nginx\n", newer); ok {
		t.Error("another image replaced")
	}
	// The older catalog entry (vaultwarden/server:latest) is recognized.
	if ComposeImage("services:\n  vaultwarden:\n    image: vaultwarden/server:latest\n") != "vaultwarden/server:latest" {
		t.Error("catalog image not read")
	}
}

func TestEnvRoundTrip(t *testing.T) {
	tok := NewToken()
	e := Env{WebPort: 8222, DataDir: "/srv/strata/main/apps/vaultwarden", Domain: "https://nas.local:7446", Token: tok, TokenHash: HashToken(tok)}
	s, err := e.Render()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s, "ADMIN_TOKEN_HASH='$argon2id$") {
		t.Errorf("hash not single-quoted: %s", s)
	}
	if got := ParseEnv(s); got != e {
		t.Errorf("round trip: %+v", got)
	}
	bad := []Env{
		{WebPort: 80, DataDir: e.DataDir, Domain: e.Domain, Token: tok, TokenHash: e.TokenHash},
		{WebPort: 8222, DataDir: "rel/dir", Domain: e.Domain, Token: tok, TokenHash: e.TokenHash},
		{WebPort: 8222, DataDir: "/srv/../etc", Domain: e.Domain, Token: tok, TokenHash: e.TokenHash},
		{WebPort: 8222, DataDir: "/srv/a\"b", Domain: e.Domain, Token: tok, TokenHash: e.TokenHash},
		{WebPort: 8222, DataDir: e.DataDir, Domain: "http://nas.local", Token: tok, TokenHash: e.TokenHash},
		{WebPort: 8222, DataDir: e.DataDir, Domain: "https://nas.local/$x", Token: tok, TokenHash: e.TokenHash},
		{WebPort: 8222, DataDir: e.DataDir, Domain: e.Domain, Token: "short", TokenHash: e.TokenHash},
		{WebPort: 8222, DataDir: e.DataDir, Domain: e.Domain, Token: tok, TokenHash: "$argon2id$x'"},
	}
	for i, b := range bad {
		if _, err := b.Render(); err == nil {
			t.Errorf("bad env %d accepted", i)
		}
	}
}

func TestHashToken(t *testing.T) {
	tok := NewToken()
	h := HashToken(tok)
	if !hashRe.MatchString(h) {
		t.Fatalf("hash %q", h)
	}
	parts := strings.Split(h, "$")
	salt, _ := base64.RawStdEncoding.DecodeString(parts[4])
	sum, _ := base64.RawStdEncoding.DecodeString(parts[5])
	if string(argon2.IDKey([]byte(tok), salt, 2, 19456, 1, 32)) != string(sum) {
		t.Error("hash does not verify")
	}
	if HashToken(tok) == h {
		t.Error("salt not random")
	}
}

func TestAddress(t *testing.T) {
	cases := []struct{ req, hostname, cert, want string }{
		{"nas.local:7443", "nas", "", "nas.local"},
		{"192.168.0.10:7443", "nas", "", "nas.local"},
		{"[fe80::1]:7443", "NAS", "", "nas.local"},
		{"localhost:7443", "box.lan", "", "box.lan"},
		{"10.0.0.2", "", "", "strataos.local"},
		{"10.0.0.2", "bad name!", "", "strataos.local"},
		{"nas.local", "nas", "nas.example.com", "nas.example.com"},
	}
	for _, c := range cases {
		if got := NASHost(c.req, c.hostname, c.cert); got != c.want {
			t.Errorf("NASHost(%q,%q,%q) = %q, want %q", c.req, c.hostname, c.cert, got, c.want)
		}
	}
	if a := Address("", "nas.local"); a != "https://nas.local:7446" {
		t.Error(a)
	}
	if a := Address("vault.example.com", "nas.local"); a != "https://vault.example.com" {
		t.Error(a)
	}
	for _, ok := range []string{"https://nas.local:7446", "https://vault.example.com/", "https://[fe80::1]:7446"} {
		if _, err := CheckDomain(ok); err != nil {
			t.Errorf("%s refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "nas.local", "http://nas.local", "https://u:p@nas.local", "https://nas.local/vault", "https://nas.local:99999", "https://nas.local?x=1"} {
		if _, err := CheckDomain(bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

func TestCheckEmail(t *testing.T) {
	if e, err := CheckEmail("  Alice@Example.COM "); err != nil || e != "alice@example.com" {
		t.Errorf("%q %v", e, err)
	}
	for _, bad := range []string{"", "alice", "alice@local", "Alice <a@b.c>", "a@b.c\nx", strings.Repeat("a", 250) + "@b.cc"} {
		if _, err := CheckEmail(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestPruneAndCovers(t *testing.T) {
	names := []string{"db.sqlite3", "db_20261201_031500.sqlite3", "db_20261203_031500.sqlite3", "db_20261202_031500.sqlite3", "db_x.sqlite3", "rsa_key.pem"}
	if got := Prune(names, 2); len(got) != 1 || got[0] != "db_20261201_031500.sqlite3" {
		t.Errorf("prune %v", got)
	}
	if Prune(names, 3) != nil {
		t.Error("pruned below the limit")
	}
	if !Covers("/srv/strata/main", "/srv/strata/main/apps/vaultwarden") || !Covers("/srv/strata/main/apps/vaultwarden/", "/srv/strata/main/apps/vaultwarden") {
		t.Error("parent not covering")
	}
	if Covers("/srv/strata/main/app", "/srv/strata/main/apps/vaultwarden") || Covers("/srv/strata/main/apps/vaultwarden/x", "/srv/strata/main/apps/vaultwarden") {
		t.Error("sibling or child covering")
	}
}

func TestStripCookies(t *testing.T) {
	h := http.Header{}
	h.Add("Cookie", "strata_session=abc; VW_ADMIN=jwt")
	h.Add("Cookie", "other=1")
	StripNASCookies(h)
	if got := h.Get("Cookie"); got != "VW_ADMIN=jwt" {
		t.Errorf("cookies %q", got)
	}
	h = http.Header{"Cookie": {"strata_session=abc"}}
	StripNASCookies(h)
	if _, ok := h["Cookie"]; ok {
		t.Error("NAS cookie kept")
	}
}

func TestProxy(t *testing.T) {
	var seen *http.Request
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r
		http.SetCookie(w, &http.Cookie{Name: "strata_session", Value: "evil"})
		http.SetCookie(w, &http.Cookie{Name: "VW_ADMIN", Value: "ok"})
		_, _ = w.Write([]byte("vault"))
	}))
	defer backend.Close()
	port := 0
	_, p, _ := strings.Cut(strings.TrimPrefix(backend.URL, "http://"), ":")
	for _, c := range p {
		port = port*10 + int(c-'0')
	}
	on := true
	h := Proxy(func() int {
		if on {
			return port
		}
		return 0
	}, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) }))
	req := httptest.NewRequest("GET", "https://nas.local:7446/api/config", nil)
	req.RemoteAddr = "192.0.2.7:5555"
	req.Header.Set("X-Real-IP", "1.2.3.4")
	req.Header.Set("Cookie", "strata_session=secret")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Body.String() != "vault" || seen == nil {
		t.Fatalf("not proxied: %d %s", rec.Code, rec.Body)
	}
	if seen.Header.Get("X-Real-IP") != "192.0.2.7" || seen.Header.Get("Cookie") != "" || seen.Host != "nas.local:7446" || seen.Header.Get("X-Forwarded-Proto") != "https" {
		t.Errorf("headers: %v host %s", seen.Header, seen.Host)
	}
	if sc := rec.Header().Values("Set-Cookie"); len(sc) != 1 || !strings.HasPrefix(sc[0], "VW_ADMIN=") {
		t.Errorf("set-cookie %v", sc)
	}
	on = false
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != 503 {
		t.Errorf("off: %d", rec.Code)
	}
}

func TestAdminClient(t *testing.T) {
	const tok = "tok-0123456789abcdef0123456789abcdef"
	invited := map[string]bool{}
	logins := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/admin" && r.Method == "POST" {
			logins++
			_ = r.ParseForm()
			if r.Form.Get("token") == tok {
				http.SetCookie(w, &http.Cookie{Name: "VW_ADMIN", Value: "jwt", Path: "/admin"})
			}
			return
		}
		if c, err := r.Cookie("VW_ADMIN"); err != nil || c.Value != "jwt" {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/admin/users":
			list := []map[string]any{{"id": "1", "email": "admin@example.com", "_status": 0, "userEnabled": true}}
			for e := range invited {
				list = append(list, map[string]any{"id": "2", "email": e, "_status": 1, "userEnabled": true})
			}
			_ = json.NewEncoder(w).Encode(list)
		case "/admin/invite":
			var b struct{ Email string }
			_ = json.NewDecoder(r.Body).Decode(&b)
			if invited[b.Email] {
				w.WriteHeader(409)
				return
			}
			invited[b.Email] = true
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "2", "email": b.Email, "_status": 1, "userEnabled": true})
		case "/admin/users/2/delete":
			invited = map[string]bool{}
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	a := &Admin{Base: srv.URL, Token: tok}
	if acc, err := a.Invite(ctx, "alice@example.com"); err != nil || acc.State() != StateInvited {
		t.Fatalf("invite %+v %v", acc, err)
	}
	if _, err := a.Invite(ctx, "alice@example.com"); err != ErrExists {
		t.Errorf("second invite: %v", err)
	}
	list, err := a.Accounts(ctx)
	if err != nil || len(list) != 2 || list[0].State() != StateActive {
		t.Fatalf("accounts %+v %v", list, err)
	}
	if err := a.Cancel(ctx, "2"); err != nil || len(invited) != 0 {
		t.Errorf("cancel %v", err)
	}
	if logins != 1 {
		t.Errorf("signed in %d times, the session is not kept", logins)
	}
	if err := a.Cancel(ctx, "../x"); err == nil {
		t.Error("bad id accepted")
	}
	bad := &Admin{Base: srv.URL, Token: "wrong-token-0123456789abcdef0123456"}
	if _, err := bad.Accounts(ctx); err == nil || !strings.Contains(err.Error(), "admin token") {
		t.Errorf("wrong token: %v", err)
	}
	if (Account{Status: 0, Enabled: false}).State() != StateDisabled || (Account{Status: 2}).State() != StateDisabled {
		t.Error("disabled state")
	}
}
