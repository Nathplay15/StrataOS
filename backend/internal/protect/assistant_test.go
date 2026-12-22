package protect

import (
	"regexp"
	"slices"
	"testing"
)

func TestSuggest(t *testing.T) {
	healthy := func(media string, offsite bool) Copy {
		return Copy{ID: media, Media: media, Offsite: offsite, Healthy: true}
	}
	cases := []struct {
		name   string
		copies []Copy
		usb    bool
		need   string
		first  string
		left   int
	}{
		{"nothing yet", nil, false, "offsite", TargetVault, 2},
		{"nothing, a USB disk plugged: off-site first all the same", nil, true, "offsite", TargetVault, 2},
		{"a USB copy only", []Copy{healthy(MediaUSB, false)}, true, "offsite", TargetVault, 1},
		{"a cloud copy only, USB plugged", []Copy{healthy(MediaCloud, true)}, true, "copy", TargetUSB, 1},
		{"a cloud copy only, no USB disk", []Copy{healthy(MediaCloud, true)}, false, "copy", TargetVault, 1},
		{"two copies on this NAS", []Copy{healthy(MediaNAS, false), healthy(MediaNAS, false)}, false, "offsite", TargetVault, 1},
		{"met", []Copy{healthy(MediaUSB, false), healthy(MediaCloud, true)}, true, "", "", 0},
		{"a failing copy does not count", []Copy{healthy(MediaUSB, false), {ID: "x", Media: MediaCloud, Offsite: true}}, true, "offsite", TargetVault, 1},
	}
	for _, c := range cases {
		s := Suggest(Assess(c.copies), c.usb)
		first := ""
		if len(s.Targets) > 0 {
			first = s.Targets[0]
		}
		if s.Need != c.need || first != c.first || s.Left != c.left {
			t.Errorf("%s: got need=%q first=%q left=%d, want %q %q %d", c.name, s.Need, first, s.Left, c.need, c.first, c.left)
		}
		if c.need != "" && !slices.Contains(s.Targets, TargetCloud) {
			t.Errorf("%s: the cloud is always offered", c.name)
		}
	}
}

func TestAssistantTask(t *testing.T) {
	src := []string{"/srv/strata/main/Photos"}
	u, err := AssistantTask(TargetUSB, "USB", src, "/srv/strata/usb/StrataOS backup", "pw")
	if err != nil || u.Kind != "restic" || u.DestType != "local" || u.Offsite || u.Cron == "" || u.KeepDaily != 7 || !u.Enabled || u.Password != "pw" {
		t.Fatalf("usb task: %+v %v", u, err)
	}
	v, err := AssistantTask(TargetVault, "Vault", src, "", "pw")
	if err != nil || v.DestType != "strataos" || !v.Offsite {
		t.Fatalf("vault task: %+v %v", v, err)
	}
	c, err := AssistantTask(TargetCloud, "Cloud", src, " /my-bucket/nas/ ", "pw")
	if err != nil || c.DestType != "s3" || c.DestPath != "my-bucket/nas" || !c.Offsite {
		t.Fatalf("cloud task: %+v %v", c, err)
	}
	if _, err := AssistantTask(TargetCloud, "Cloud", src, "", "pw"); err == nil {
		t.Error("a cloud copy needs a bucket")
	}
	if _, err := AssistantTask(TargetUSB, "USB", nil, "/srv/strata/usb/x", "pw"); err == nil {
		t.Error("no sources must be refused")
	}
	if _, err := AssistantTask("ftp", "x", src, "", "pw"); err == nil {
		t.Error("unknown target must be refused")
	}
	src[0] = "/changed"
	if u.Sources[0] != "/srv/strata/main/Photos" {
		t.Error("the sources must be copied")
	}
}

func TestNewPassword(t *testing.T) {
	re := regexp.MustCompile(`^[2-9a-z]{5}(-[2-9a-z]{5}){5}$`)
	a, b := NewPassword(), NewPassword()
	if !re.MatchString(a) || a == b {
		t.Fatalf("passwords %q %q", a, b)
	}
	if regexp.MustCompile(`[01ilo]`).MatchString(a + b) {
		t.Errorf("look-alike characters in %q %q", a, b)
	}
}
