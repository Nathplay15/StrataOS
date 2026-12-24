package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"strataos/internal/jobs"
	"strataos/internal/mail"
	"strataos/internal/storage"
	"strataos/internal/store"
	"strataos/internal/sys"
)

// The mail server's extras: out-of-office replies set by each account, the
// Let's Encrypt certificate, the mail ports in the NAS firewall, and moving
// the mail to another volume.

// mailMoving is set while the mail is copied to another volume: the
// configuration is not applied meanwhile.
var mailMoving atomic.Bool

var errMailMoving = &Error{Status: http.StatusConflict, Msg: "the mail is being moved to another volume: wait for the end of the move"}

// mailLEDirs are the folders holding the Let's Encrypt certificates
// StrataOS obtains: the interface's (HTTP-01 cache, DNS-01) and the app
// domains' (one name or a wildcard).
func (s *Server) mailLEDirs() []string {
	t := filepath.Join(s.dataDir, "tls")
	return []string{filepath.Join(t, "acme"), filepath.Join(t, "acme-dns"), filepath.Join(t, "domains"), filepath.Join(t, "dns01")}
}

// mailLECert is the Let's Encrypt certificate for the mail server's name,
// if StrataOS has one.
func (s *Server) mailLECert(c store.Mail) (mail.CertBundle, bool) {
	if c.Hostname == "" {
		return mail.CertBundle{}, false
	}
	return mail.PickCert(c.Hostname, time.Now(), mail.ReadBundleFiles(s.mailLEDirs()...))
}

// mailCertFiles returns the certificate files the mail server uses: the
// Let's Encrypt certificate for its name (copied where Postfix and Dovecot
// read it) when there is one, else the NAS certificate as before.
// changed tells whether the copied files are new (a renewal: the services
// read them again).
func (s *Server) mailCertFiles(c store.Mail) (cert, key string, le, changed bool) {
	if b, ok := s.mailLECert(c); ok {
		if cert, key, changed, err := mail.ExportCert(b); err == nil {
			return cert, key, true, changed
		}
	} else if _, err := os.Stat(mail.MailTLSDir); err == nil {
		mail.RemoveExportedCert()
	}
	if s.certs != nil {
		cert, key = s.certs.Files()
	}
	return cert, key, false, false
}

// mailCertID identifies the certificate files' content (a renewal changes it).
func mailCertID(cert, key string) string {
	h := sha256.New()
	for _, p := range []string{cert, key} {
		b, _ := os.ReadFile(p)
		h.Write(b)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// mailVacationScripts renders the out-of-office script of each account.
func mailVacationScripts(c store.Mail, now time.Time) map[string]string {
	out := map[string]string{}
	for u, v := range c.Vacations {
		if sc := mail.RenderVacation(v, mail.AccountAddresses(c, u), now); sc != "" {
			out[u] = sc
		}
	}
	return out
}

type mailVacationOut struct {
	store.MailVacation
	State string `json:"state"`
}

func mailVacationView(v store.MailVacation) mailVacationOut {
	return mailVacationOut{MailVacation: v, State: mail.VacationState(v, time.Now())}
}

// mailOldCopySize is the size of the copy left by a move (0 if none).
func mailOldCopySize(p string) int64 {
	if p == "" {
		return 0
	}
	out, err := sys.Run("du", "-sb", "--", p)
	if err != nil {
		return 0
	}
	f := strings.Fields(out)
	if len(f) == 0 {
		return 0
	}
	n, _ := strconv.ParseInt(f[0], 10, 64)
	return n
}

// mailFirewall opens (or closes) the mail ports in the NAS firewall: one
// accept rule marked as the mail page's. Opening is only ever asked by an
// administrator on the page; closing also happens when the mail server is
// turned off or uninstalled.
func (s *Server) mailFirewall(ctx context.Context, open bool) error {
	fwState.Lock()
	onTrial := fwState.trial != nil
	fwState.Unlock()
	fw := s.fwConfig()
	has := mail.HasFirewallRule(fw.Host.Rules)
	var c store.Mail
	s.store.Read(func(st *store.State) { c = st.Mail })
	if !open && !has {
		return nil
	}
	if onTrial {
		return errors.New("a firewall change is on trial: confirm it or roll it back first")
	}
	if open {
		fw.Host.Rules = mail.WithFirewallRule(fw.Host.Rules, c)
	} else {
		fw.Host.Rules = mail.WithoutFirewallRule(fw.Host.Rules)
	}
	if err := fw.Validate(); err != nil {
		return err
	}
	return s.fwSave(ctx, fw)
}

// mailOldCopyOK tells whether p is a copy left by a move: a folder named
// .strata-mail.old* at the top of a volume.
func mailOldCopyOK(p string) bool {
	p = filepath.Clean(p)
	return strings.HasPrefix(p, storage.MountRoot+"/") && strings.HasPrefix(filepath.Base(p), mail.OldFolder)
}

// mailOldName is a free name for the copy left on a volume.
func mailOldName(volume string) string {
	p := filepath.Join(volume, mail.OldFolder)
	if _, err := os.Lstat(p); err != nil {
		return p
	}
	return p + "-" + time.Now().Format("20060102-150405")
}

// mailMove copies the mail to another volume, checks the copy, switches
// to it and starts the services again. The old folder stays, renamed,
// until deleted from the page. On any error before the switch, nothing
// changes and the services start again on the old folder.
func (s *Server) mailMove(ctx context.Context, volume string, j *jobs.Job) error {
	defer mailMoving.Store(false)
	var c store.Mail
	s.store.Read(func(st *store.State) { c = st.Mail })
	from := s.mailRoot(c)
	to := filepath.Join(volume, mail.Folder)
	tmp := to + ".moving"
	_ = os.RemoveAll(tmp) // a move cut short before
	used, _ := mailDiskUsage(from)
	if err := mail.MoveRoom(used, freeSpace(volume)); err != nil {
		return err
	}
	wasOn := c.Enabled && mail.Installed()
	if wasOn {
		j.Logf("stopping the mail server")
		if err := mail.StopForMove(); err != nil {
			mail.StartAfterMove()
			return err
		}
	}
	restart := func() {
		if wasOn {
			mail.StartAfterMove()
		}
	}
	j.SetProgress(0.1)
	if err := mail.Copy(ctx, from, tmp, j.Logf); err != nil {
		restart()
		return err
	}
	j.SetProgress(0.8)
	if err := os.Rename(tmp, to); err != nil {
		_ = os.RemoveAll(tmp)
		restart()
		return err
	}
	old := mailOldName(filepath.Dir(from))
	if err := os.Rename(from, old); err != nil {
		_ = os.RemoveAll(to)
		restart()
		return fmt.Errorf("the old folder could not be set aside: %v", err)
	}
	if err := s.store.Update(func(st *store.State) error {
		st.Mail.Volume = volume
		st.Mail.OldCopy = old
		return nil
	}); err != nil {
		_ = os.Rename(old, from)
		_ = os.RemoveAll(to)
		restart()
		return err
	}
	j.Logf("the mail is now in %s; the old copy stays in %s until you delete it", to, old)
	mailMoving.Store(false)
	j.SetProgress(0.9)
	if wasOn {
		if err := s.applyMail(); err != nil {
			return err
		}
	}
	return nil
}

// mailDiskUsage is the size of a folder in bytes (du).
func mailDiskUsage(p string) (int64, error) {
	out, err := sys.Run("du", "-sb", "--", p)
	if err != nil {
		return 0, err
	}
	f := strings.Fields(out)
	if len(f) == 0 {
		return 0, errors.New("du: no output")
	}
	return strconv.ParseInt(f[0], 10, 64)
}

func (s *Server) mailExtraRoutes() {
	// The account's own out-of-office reply (each account only its own).
	s.user("PUT /api/me/mail/vacation", func(r *http.Request) (any, error) {
		me := userOf(r)
		var v store.MailVacation
		if err := decode(r, &v); err != nil {
			return nil, err
		}
		if err := mail.ValidateVacation(&v); err != nil {
			return nil, badErr(err)
		}
		var c store.Mail
		var accts []mail.Account
		s.store.Read(func(st *store.State) {
			c = st.Mail
			accts = mailAccountsOf(st)
		})
		has := false
		for _, b := range mail.Mailboxes(c, accts) {
			has = has || b.User == me
		}
		// Turning a reply off always works (the mailbox may be gone since).
		if _, had := c.Vacations[me]; !(c.Enabled && has) && (v.Enabled || !had) {
			return nil, notFound("you have no mailbox on this NAS")
		}
		if err := s.store.Update(func(st *store.State) error {
			if st.Mail.Vacations == nil {
				st.Mail.Vacations = map[string]store.MailVacation{}
			}
			if !v.Enabled && v.Message == "" && v.Subject == "" && v.Start == "" && v.End == "" {
				delete(st.Mail.Vacations, me)
			} else {
				st.Mail.Vacations[me] = v
			}
			return nil
		}); err != nil {
			return nil, err
		}
		if v.Enabled {
			s.audit(r, "mail", "Out-of-office reply turned on")
		} else {
			s.audit(r, "mail", "Out-of-office reply turned off")
		}
		if !mail.Installed() {
			return mailVacationView(v), nil
		}
		if err := s.applyMail(); err != nil {
			if errors.Is(err, errMailMoving) {
				return mailVacationView(v), nil // written at the end of the move
			}
			return nil, &Error{Status: http.StatusUnprocessableEntity, Msg: err.Error()}
		}
		return mailVacationView(v), nil
	})

	// Opens or closes the mail ports in the NAS firewall.
	s.admin("POST /api/mail/firewall", func(r *http.Request) (any, error) {
		var req struct {
			Open bool `json:"open"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		var on bool
		s.store.Read(func(st *store.State) { on = st.Firewall != nil && st.Firewall.Host.Enabled })
		if req.Open && !on {
			return nil, badRequest("the NAS firewall is off: nothing to open")
		}
		if err := s.mailFirewall(r.Context(), req.Open); err != nil {
			return nil, &Error{Status: http.StatusConflict, Msg: err.Error()}
		}
		if req.Open {
			s.audit(r, "mail", "Opened the mail ports in the NAS firewall")
		} else {
			s.audit(r, "mail", "Closed the mail ports in the NAS firewall")
		}
		return nil, nil
	})

	// Moves the mail to another volume (a job: stop, copy, check, switch, start).
	s.admin("POST /api/mail/move", func(r *http.Request) (any, error) {
		var req struct {
			Volume string `json:"volume"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		vol := filepath.Clean(req.Volume)
		if req.Volume == "" || !strings.HasPrefix(vol, storage.MountRoot+"/") || !pathOnVolumeFn(s, vol) {
			return nil, badRequest("choose a mounted volume for the mail")
		}
		var c store.Mail
		s.store.Read(func(st *store.State) { c = st.Mail })
		from := s.mailRoot(c)
		if from == "" || !mailHasMail(from) {
			return nil, badRequest("there is no mail to move yet: just choose the volume in the settings")
		}
		if s.mailVolume(c) == vol {
			return nil, badRequest("the mail is already on this volume")
		}
		to := filepath.Join(vol, mail.Folder)
		if _, err := os.Lstat(to); err == nil {
			return nil, &Error{Status: http.StatusConflict, Msg: "that volume already has a mail folder (" + to + "): move or delete it first"}
		}
		used, err := mailDiskUsage(from)
		if err != nil {
			return nil, err
		}
		if err := mail.MoveRoom(used, freeSpace(vol)); err != nil {
			return nil, &Error{Status: http.StatusInsufficientStorage, Msg: err.Error()}
		}
		if !mailMoving.CompareAndSwap(false, true) {
			return nil, errMailMoving
		}
		s.audit(r, "mail", "Moving the mail to "+vol)
		return s.jobs.Start("mail", "Moving the mail to "+vol, userOf(r), func(ctx context.Context, j *jobs.Job) error {
			return s.mailMove(ctx, vol, j)
		}), nil
	})

	// Deletes the copy a move left on the previous volume.
	s.admin("DELETE /api/mail/old-copy", func(r *http.Request) (any, error) {
		var p string
		s.store.Read(func(st *store.State) { p = st.Mail.OldCopy })
		if p == "" {
			return nil, notFound("no old copy")
		}
		if mailOldCopyOK(p) {
			if err := os.RemoveAll(p); err != nil {
				return nil, err
			}
		}
		if err := s.store.Update(func(st *store.State) error { st.Mail.OldCopy = ""; return nil }); err != nil {
			return nil, err
		}
		s.audit(r, "mail", "Deleted the old copy of the mail ("+p+")")
		return nil, nil
	})
}
