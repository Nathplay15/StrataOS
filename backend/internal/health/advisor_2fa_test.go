package health

import "testing"

// Two-factor authentication is "important" (red) only when the NAS is
// reachable from outside; at home it is recommended.
func TestAdmin2FASeverity(t *testing.T) {
	sev := func(f Facts) string {
		for _, it := range Advise(f, nil) {
			if it.ID == "admin-2fa" {
				return it.Severity
			}
		}
		return ""
	}
	if s := sev(Facts{AdminsNo2FA: []string{"admin"}}); s != "medium" {
		t.Fatalf("at home: %s", s)
	}
	if s := sev(Facts{AdminsNo2FA: []string{"admin"}, Tailscale: true}); s != "high" {
		t.Fatalf("Tailscale: %s", s)
	}
	if s := sev(Facts{AdminsNo2FA: []string{"admin"}, Exposure: []string{"nas.example.com"}}); s != "high" {
		t.Fatalf("exposed: %s", s)
	}
}
