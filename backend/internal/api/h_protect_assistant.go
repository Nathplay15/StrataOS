package api

// The 3-2-1 assistant (Backup page, 3-2-1 card): it says which copy to add
// next and creates its backup task with good defaults, encrypted, so a
// beginner only gives the place (a USB disk, the vault of a friend's NAS,
// a cloud bucket) and writes down the password.

import (
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"strataos/internal/backup"
	"strataos/internal/protect"
	"strataos/internal/storage"
	"strataos/internal/store"
)

// assistantSources are the folders the assistant backs up: every shared
// folder of the NAS (its volumes when there is no share yet).
func assistantSources(st *store.State) []string {
	out := []string{}
	for _, sh := range st.Shares {
		if !slices.Contains(out, sh.Path) {
			out = append(out, sh.Path)
		}
	}
	return out
}

// usbPlugged tells whether a USB disk is plugged in, prepared or not.
func (s *Server) usbPlugged() bool {
	return len(s.usbDisks()) > 0
}

func (s *Server) protectAssistantRoutes() {
	s.admin("POST /api/protection/assistant", func(r *http.Request) (any, error) {
		var req struct {
			Target string `json:"target"` // usb | vault | cloud
			// USB: the mounted volume of the disk (from /api/backups/sources).
			USBPath string `json:"usbPath"`
			// Vault: what /api/backups/vault-pair returned.
			VaultURL   string `json:"vaultUrl"`
			VaultToken string `json:"vaultToken"`
			VaultCert  string `json:"vaultCert"`
			AppendOnly bool   `json:"appendOnly"`
			// Cloud (S3-compatible).
			S3Endpoint string `json:"s3Endpoint"`
			Bucket     string `json:"bucket"`
			AccessKey  string `json:"accessKey"`
			SecretKey  string `json:"secretKey"`
			RunNow     bool   `json:"runNow"`
			// Name of the task, in the language of the page (a default otherwise).
			Name string `json:"name"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		var sources []string
		s.store.Read(func(st *store.State) { sources = assistantSources(st) })
		dest, name := "", ""
		switch req.Target {
		case protect.TargetUSB:
			p := filepath.Clean(req.USBPath)
			if !strings.HasPrefix(p, storage.MountRoot+"/") || !storage.IsMountpoint(p) || !storage.OnUSB(p) {
				return nil, badRequest("choose a USB disk prepared for the backups")
			}
			dest, name = p+"/StrataOS backup", "Copy to the USB disk"
		case protect.TargetVault:
			if req.VaultURL == "" || req.VaultToken == "" || req.VaultCert == "" {
				return nil, badRequest("pair with the vault of the other NAS first")
			}
			name = "Off-site copy to another NAS"
		case protect.TargetCloud:
			if !strings.HasPrefix(req.S3Endpoint, "https://") || strings.TrimSpace(req.AccessKey) == "" || strings.TrimSpace(req.SecretKey) == "" {
				return nil, badRequest("give the endpoint (https://…), the key ID and the secret key of the bucket")
			}
			dest, name = req.Bucket, "Off-site copy to the cloud"
		}
		if n := strings.TrimSpace(req.Name); n != "" && len(n) <= 120 && !strings.ContainsAny(n, "\n\r") {
			name = n
		}
		pw := protect.NewPassword()
		t, err := protect.AssistantTask(req.Target, name, sources, dest, pw)
		if err != nil {
			return nil, badErr(err)
		}
		t.VaultURL, t.VaultToken, t.VaultCert, t.AppendOnly = req.VaultURL, req.VaultToken, req.VaultCert, req.AppendOnly
		if req.Target == protect.TargetCloud {
			t.S3Endpoint, t.AccessKey, t.SecretKey = strings.TrimRight(strings.TrimSpace(req.S3Endpoint), "/"), strings.TrimSpace(req.AccessKey), strings.TrimSpace(req.SecretKey)
		}
		if err := backup.Validate(&t); err != nil {
			return nil, badErr(err)
		}
		if err := s.sameDiskCheck(r, t, ""); err != nil {
			return nil, err
		}
		err = s.store.Update(func(st *store.State) error {
			t.ID, t.CreatedAt, t.History = shortID(), time.Now(), []store.ScheduleRun{}
			c := t
			st.Backups = append(st.Backups, &c)
			return nil
		})
		if err != nil {
			return nil, err
		}
		s.audit(r, "backup", "3-2-1 assistant: created the backup task "+t.Name)
		out := map[string]any{"task": maskBackup(t), "password": pw}
		if req.RunNow {
			if j, err := s.runBackup(t.ID, userOf(r), true); err == nil {
				out["job"] = j
			}
		}
		return out, nil
	})
}
