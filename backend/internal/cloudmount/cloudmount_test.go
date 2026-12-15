package cloudmount

import (
	"strings"
	"testing"

	"strataos/internal/store"
)

func stubSys(t *testing.T) {
	t.Helper()
	oldOb, oldCtl := Obscure, Systemctl
	Obscure = func(s string) (string, error) { return "obsc(" + s + ")", nil }
	Systemctl = func(args ...string) (string, error) { return "", nil }
	t.Cleanup(func() { Obscure, Systemctl = oldOb, oldCtl })
}

func TestValidate(t *testing.T) {
	taken := map[string]bool{"main": true}
	goodS3 := store.CloudMount{Name: "backup", Type: "s3", Endpoint: "https://s3.example.com", Path: "bucket/prefix", AccessKey: "AKIAEXAMPLE", SecretKey: "secretsecret"}
	if err := Validate(&goodS3, taken); err != nil {
		t.Fatalf("good s3: %v", err)
	}
	cases := []struct {
		name string
		m    store.CloudMount
	}{
		{"bad name", store.CloudMount{Name: "-Bad-", Type: "s3", Endpoint: "https://s3.example.com", Path: "b", AccessKey: "a", SecretKey: "s"}},
		{"taken", store.CloudMount{Name: "main", Type: "s3", Endpoint: "https://s3.example.com", Path: "b", AccessKey: "a", SecretKey: "s"}},
		{"http endpoint", store.CloudMount{Name: "x1", Type: "s3", Endpoint: "http://s3.example.com", Path: "b", AccessKey: "a", SecretKey: "s"}},
		{"no endpoint", store.CloudMount{Name: "x1", Type: "s3", Path: "b", AccessKey: "a", SecretKey: "s"}},
		{"path traversal", store.CloudMount{Name: "x1", Type: "s3", Endpoint: "https://s3.example.com", Path: "../etc", AccessKey: "a", SecretKey: "s"}},
		{"bad webdav scheme", store.CloudMount{Name: "x2", Type: "webdav", URL: "ftp://x", User: "u", Pass: "p"}},
		{"webdav ok private http", store.CloudMount{Name: "x2", Type: "webdav", URL: "http://192.168.1.10/dav", User: "u", Pass: "p"}}, // private LAN allowed
		{"custom missing section", store.CloudMount{Name: "x3", Type: "custom", Path: "myremote:dir", Config: "[other]\ntype = s3\n"}},
		{"custom bad ini", store.CloudMount{Name: "x3", Type: "custom", Path: "myremote:dir", Config: "not ini at all"}},
		{"unknown type", store.CloudMount{Name: "x4", Type: "ftp"}},
	}
	for _, c := range cases {
		err := Validate(&c.m, taken)
		if c.name == "webdav ok private http" {
			if err != nil {
				t.Errorf("%s: refused: %v", c.name, err)
			}
			continue
		}
		if err == nil {
			t.Errorf("%s: accepted", c.name)
		}
	}
	// webdav public http must be refused; metadata too.
	for _, u := range []string{"http://dav.example.com", "http://169.254.169.254", "https://169.254.169.254"} {
		if err := Validate(&store.CloudMount{Name: "x5", Type: "webdav", URL: u, User: "u", Pass: "p"}, taken); err == nil {
			t.Errorf("accepted %s", u)
		}
	}
	// https to a public host is fine.
	if err := Validate(&store.CloudMount{Name: "x7", Type: "webdav", URL: "https://dav.example.com/x", User: "u", Pass: "p"}, taken); err != nil {
		t.Errorf("https public refused: %v", err)
	}
	// custom with a proper section.
	cfg := "[myremote]\ntype = s3\nendpoint = https://s3.example.com\n"
	if err := Validate(&store.CloudMount{Name: "x6", Type: "custom", Path: "myremote:bucket", Config: cfg}, taken); err != nil {
		t.Errorf("custom ok refused: %v", err)
	}
}

func TestRenderConf(t *testing.T) {
	stubSys(t)
	mounts := []store.CloudMount{
		{Name: "nas-backup", Type: "s3", Endpoint: "https://s3.example.com", Region: "eu-west-1", Path: "bucket/dir", AccessKey: "AK", SecretKey: "SK"},
		{Name: "dav", Type: "webdav", URL: "https://dav.example.com/base", Path: "sub", User: "alice", Pass: "pw"},
		{Name: "cust", Type: "custom", Path: "myremote:folder", Config: "[myremote]\ntype = s3\nendpoint = https://s3.example.com\n"},
	}
	conf, err := RenderConf(mounts)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"[strata-nas-backup]", "type = s3", "endpoint = https://s3.example.com", "region = eu-west-1",
		"access_key_id = AK", "secret_access_key = obsc(SK)", "force_path_style = true",
		"[strata-dav]", "type = webdav", "url = https://dav.example.com/base/sub", "user = alice", "pass = obsc(pw)",
		"[strata-cust]", "type = s3",
	} {
		if !strings.Contains(conf, want) {
			t.Errorf("conf missing %q:\n%s", want, conf)
		}
	}
	// The custom remote is renamed to strata-<name>.
	if strings.Contains(conf, "[myremote]") {
		t.Error("custom remote not renamed")
	}
	// No plaintext secret.
	if strings.Contains(conf, "SK") && strings.Contains(conf, "secret_access_key = SK") {
		t.Error("plaintext secret in conf")
	}
}

func TestUnit(t *testing.T) {
	m := store.CloudMount{Name: "photos", Type: "s3", Path: "b"}
	u := Unit(&m)
	for _, want := range []string{"strata-photos:", "/srv/strata/photos", "--config /var/lib/strata/cloudmount/rclone.conf", "strata-cloudmount-photos.service"} {
		if !strings.Contains(u, want) && !strings.Contains(u, "Description=StrataOS cloud folder photos") {
			t.Errorf("unit missing %q", want)
		}
	}
	for _, want := range []string{"Documentation=https://github.com/Nathplay15/StrataOS", "NoNewPrivileges=yes", "RestrictNamespaces=yes", "MemoryDenyWriteExecute=yes"} {
		if !strings.Contains(u, want) {
			t.Errorf("unit missing %q", want)
		}
	}
	// No mount-namespace sandbox: it would hide the FUSE mount from the host.
	for _, banned := range []string{"ProtectKernelLogs=", "ProtectSystem=", "PrivateTmp=", "ProtectHome=", "ProtectProc=", "InaccessiblePaths=", "PrivateDevices="} {
		if strings.Contains(u, banned) {
			t.Errorf("unit has %q: the mount would not propagate", banned)
		}
	}
	if strings.Contains(u, "--read-only") {
		t.Error("read-only on a writable mount")
	}
	m.ReadOnly = true
	if !strings.Contains(Unit(&m), "--read-only") {
		t.Error("read-only missing")
	}
}

func TestMaskRestore(t *testing.T) {
	m := store.CloudMount{Name: "a", Type: "s3", SecretKey: "SK", AccessKey: "AK"}
	MaskSecrets(&m)
	if m.SecretKey != Mask || m.AccessKey != "AK" {
		t.Errorf("masked: %+v", m)
	}
	prev := store.CloudMount{SecretKey: "OLD"}
	RestoreMasked(&m, &prev)
	if m.SecretKey != "OLD" {
		t.Errorf("not restored: %+v", m)
	}
	m2 := store.CloudMount{SecretKey: "NEW"}
	RestoreMasked(&m2, &prev)
	if m2.SecretKey != "NEW" {
		t.Errorf("new secret overwritten: %+v", m2)
	}
}

func TestParseINI(t *testing.T) {
	secs, order, err := parseINI("# c\n[a]\nk = v\n\n[b]\nx = y z\n")
	if err != nil || len(order) != 2 || secs["a"]["k"] != "v" || secs["b"]["x"] != "y z" {
		t.Errorf("%v %v %v", secs, order, err)
	}
	if _, _, err := parseINI("key without section"); err == nil {
		t.Error("accepted key outside section")
	}
	if _, _, err := parseINI("[a]\nno equals sign"); err == nil {
		t.Error("accepted non-pair")
	}
}
