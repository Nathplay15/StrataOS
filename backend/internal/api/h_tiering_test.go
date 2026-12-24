package api

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"strataos/internal/store"
	"strataos/internal/tiering"
)

// fakeTierd answers on a unix socket like strata tierd.
type fakeTierd struct {
	mu      sync.Mutex
	files   map[string]int64 // rule → files in the cloud
	reloads int
	calls   []string
}

func stubTiering(t *testing.T) (*fakeTierd, string) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "srv")
	_ = os.MkdirAll(filepath.Join(root, "Media", "Films"), 0o755)
	f := &fakeTierd{files: map[string]int64{}}
	sock := filepath.Join(dir, "tierd.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls = append(f.calls, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		switch r.URL.Path {
		case "/reload":
			f.reloads++
		case "/events":
			_, _ = w.Write([]byte("[]"))
			return
		}
		st := tiering.Status{Running: true, Totals: map[string]tiering.Totals{}}
		for k, n := range f.files {
			st.Totals[k] = tiering.Totals{Files: n, Bytes: n * 1000}
		}
		_ = json.NewEncoder(w).Encode(st)
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { srv.Close() })

	oldClient, oldSvc, oldProbe, oldAtime, oldTest, oldRoot := tieringClient, tieringService, tieringProbe, tieringEnableAtime, tieringTest, tieringRoot
	oldDir, oldConf := tiering.Dir, tiering.ConfigFile
	tieringClient = func() *tiering.Client { return tiering.NewClient(sock) }
	tieringService = func() error { return nil }
	tieringProbe = func(string) (bool, error) { return false, nil } // noatime volume
	tieringEnableAtime = func(string) bool { return true }          // ZFS: switched on
	tieringTest = func(ctx context.Context, tg tiering.Target) error {
		if tg.Bucket == "missing" {
			return tieringPlainError(&tiering.S3Error{Status: 404, Code: "NoSuchBucket"})
		}
		return nil
	}
	tieringRoot = root
	tiering.Dir = filepath.Join(dir, "state")
	tiering.ConfigFile = filepath.Join(tiering.Dir, "tierd.json")
	t.Cleanup(func() {
		tieringClient, tieringService, tieringProbe, tieringEnableAtime, tieringTest, tieringRoot = oldClient, oldSvc, oldProbe, oldAtime, oldTest, oldRoot
		tiering.Dir, tiering.ConfigFile = oldDir, oldConf
	})
	return f, root
}

func TestTieringRoutes(t *testing.T) {
	s := newTestServer(t)
	s.systemRoutes()
	addTestUsers(s)
	fake, root := stubTiering(t)
	admin := albumClient(t, s, "admin", "admin")
	alice := albumClient(t, s, "bob", "user")

	if w := alice.req("GET", "/api/tiering", nil); w.Code != 403 {
		t.Fatalf("user reached tiering: %d", w.Code)
	}
	w := admin.req("GET", "/api/tiering", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"configured":false`) || !strings.Contains(w.Body.String(), `"rules":[]`) {
		t.Fatalf("empty view: %d %s", w.Code, w.Body.String())
	}
	// A rule needs the storage first.
	folder := filepath.Join(root, "Media", "Films")
	if w := admin.req("POST", "/api/tiering/rules", map[string]any{"folder": folder, "days": 90}); w.Code != 409 {
		t.Fatalf("rule without storage: %d %s", w.Code, w.Body.String())
	}
	// Storage: checked, then saved; the secret never comes back.
	bad := []map[string]any{
		{"endpoint": "http://s3.example.com", "bucket": "nas", "accessKey": "AK", "secretKey": "SK"},   // public http
		{"endpoint": "https://169.254.169.254", "bucket": "nas", "accessKey": "AK", "secretKey": "SK"}, // metadata
		{"endpoint": "https://s3.example.com", "bucket": "Bad_Bucket", "accessKey": "AK", "secretKey": "SK"},
		{"endpoint": "https://s3.example.com", "bucket": "nas", "prefix": "../x", "accessKey": "AK", "secretKey": "SK"},
		{"endpoint": "https://s3.example.com", "bucket": "nas", "accessKey": "AK"},
		{"endpoint": "https://s3.example.com", "bucket": "missing", "accessKey": "AK", "secretKey": "SK"},
		{"source": "cloudsync:nope", "bucket": "nas"},
	}
	for _, b := range bad {
		if w := admin.req("PUT", "/api/tiering/target", b); w.Code != 400 {
			t.Errorf("accepted %v: %d %s", b, w.Code, w.Body.String())
		}
	}
	w = admin.req("PUT", "/api/tiering/target", map[string]any{"endpoint": "https://s3.example.com", "bucket": "nas", "prefix": "/home/", "accessKey": "AK", "secretKey": "TOPSECRET"})
	if w.Code != 200 {
		t.Fatalf("target: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "TOPSECRET") || !strings.Contains(w.Body.String(), `"secretKey":"********"`) {
		t.Fatalf("secret not masked: %s", w.Body.String())
	}
	var key string
	s.store.Read(func(st *store.State) { key = st.Tiering.Key })
	if len(key) != 64 || strings.Contains(w.Body.String(), key) {
		t.Fatalf("key %q (or leaked)", key)
	}
	// The service's configuration: credentials resolved, root-only.
	fi, err := os.Stat(tiering.ConfigFile)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("config file: %v %v", err, fi)
	}
	cfg, _ := tiering.LoadConfig(tiering.ConfigFile)
	if cfg.Target.SecretKey != "TOPSECRET" || cfg.Key != key || cfg.Target.Prefix != "home" || !cfg.Target.PathStyle {
		t.Fatalf("config %+v", cfg)
	}
	// Rules: inside the volumes, existing, not nested.
	for _, b := range []map[string]any{
		{"folder": "/etc", "days": 30},
		{"folder": filepath.Join(root, "nope"), "days": 30},
		{"folder": folder, "days": 0},
	} {
		if w := admin.req("POST", "/api/tiering/rules", b); w.Code != 400 {
			t.Errorf("rule accepted %v: %d %s", b, w.Code, w.Body.String())
		}
	}
	w = admin.req("POST", "/api/tiering/rules", map[string]any{"folder": folder, "days": 90, "minSize": 1 << 20})
	if w.Code != 200 {
		t.Fatalf("rule: %d %s", w.Code, w.Body.String())
	}
	if w := admin.req("POST", "/api/tiering/rules", map[string]any{"folder": filepath.Join(root, "Media"), "days": 30}); w.Code != 400 {
		t.Fatalf("nested rule accepted: %d", w.Code)
	}
	var rule store.TieringRule
	s.store.Read(func(st *store.State) { rule = st.Tiering.Rules[0] })
	if rule.Basis != "opened" || !rule.Enabled || rule.Days != 90 {
		t.Fatalf("rule %+v", rule)
	}
	// Actions reach the service.
	if w := admin.req("POST", "/api/tiering/rules/"+rule.ID+"/run", nil); w.Code != 200 {
		t.Fatalf("run: %d %s", w.Code, w.Body.String())
	}
	if w := admin.req("POST", "/api/tiering/rules/zzzzzzzzzzzz/run", nil); w.Code != 404 {
		t.Fatalf("unknown rule: %d", w.Code)
	}
	// Files in the cloud: the rule and the bucket stay.
	fake.mu.Lock()
	fake.files[rule.ID] = 3
	fake.mu.Unlock()
	if w := admin.req("DELETE", "/api/tiering/rules/"+rule.ID, nil); w.Code != 409 {
		t.Fatalf("rule with files deleted: %d", w.Code)
	}
	if w := admin.req("PUT", "/api/tiering/target", map[string]any{"endpoint": "https://s3.example.com", "bucket": "other", "accessKey": "AK", "secretKey": "********"}); w.Code != 409 {
		t.Fatalf("bucket changed with files in it: %d %s", w.Code, w.Body.String())
	}
	// New credentials for the same bucket are fine (masked secret kept).
	if w := admin.req("PUT", "/api/tiering/target", map[string]any{"endpoint": "https://s3.example.com", "bucket": "nas", "prefix": "home", "accessKey": "AK2", "secretKey": "********"}); w.Code != 200 {
		t.Fatalf("new credentials: %d %s", w.Code, w.Body.String())
	}
	cfg, _ = tiering.LoadConfig(tiering.ConfigFile)
	if cfg.Target.SecretKey != "TOPSECRET" || cfg.Target.AccessKey != "AK2" {
		t.Fatalf("masked secret lost: %+v", cfg.Target)
	}
	if w := admin.req("POST", "/api/tiering/rules/"+rule.ID+"/recall", nil); w.Code != 200 {
		t.Fatalf("recall: %d", w.Code)
	}
	fake.mu.Lock()
	fake.files[rule.ID] = 0
	fake.mu.Unlock()
	if w := admin.req("DELETE", "/api/tiering/rules/"+rule.ID, nil); w.Code != 200 {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.reloads < 3 {
		t.Errorf("service not told: %v", fake.calls)
	}
}

func TestTieringTargetSources(t *testing.T) {
	st := &store.State{
		Clouds: []*store.CloudSync{
			{ID: "c1", Name: "B2", Provider: "b2", Params: map[string]string{"account": "KEYID"}, Secrets: map[string]string{"key": "APPKEY"}},
			{ID: "c2", Name: "AWS", Provider: "s3", Params: map[string]string{"access_key_id": "AKIA", "region": "eu-west-3"}, Secrets: map[string]string{"secret_access_key": "S"}},
		},
		CloudMounts: []store.CloudMount{{Name: "minio", Type: "s3", Endpoint: "http://10.0.0.10:9000", AccessKey: "MA", SecretKey: "MS"}},
	}
	if _, err := tieringTarget(st, store.TieringTarget{Source: "cloudsync:c1", Bucket: "nas"}); err == nil {
		t.Error("B2 without its S3 address accepted")
	}
	tg, err := tieringTarget(st, store.TieringTarget{Source: "cloudsync:c1", Bucket: "nas", Endpoint: "s3.eu-central-003.backblazeb2.com"})
	if err != nil || tg.AccessKey != "KEYID" || tg.SecretKey != "APPKEY" || tg.Endpoint != "https://s3.eu-central-003.backblazeb2.com" || !tg.PathStyle {
		t.Errorf("b2: %+v %v", tg, err)
	}
	tg, err = tieringTarget(st, store.TieringTarget{Source: "cloudsync:c2", Bucket: "nas"})
	if err != nil || tg.Endpoint != "https://s3.eu-west-3.amazonaws.com" || tg.PathStyle || tg.Region != "eu-west-3" {
		t.Errorf("aws: %+v %v", tg, err)
	}
	tg, err = tieringTarget(st, store.TieringTarget{Source: "cloudmount:minio", Bucket: "nas"})
	if err != nil || tg.Endpoint != "http://10.0.0.10:9000" || tg.SecretKey != "MS" {
		t.Errorf("cloud folder: %+v %v", tg, err)
	}
	if src := tieringSources(st); len(src) != 3 {
		t.Errorf("sources %v", src)
	}
}
