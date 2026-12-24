package api

import (
	"fmt"
	"reflect"
	"strings"

	"strataos/internal/confbackup"
	"strataos/internal/mail"
	"strataos/internal/store"
)

// The mail server's settings in the configuration backup: in its encrypted
// part only (DKIM private keys, the relay password). An import replaces
// the settings; accounts missing here lose their mailbox entry, and the
// server is turned on only when its packages are installed.

func (s *Server) mailBackup() *store.Mail {
	var c store.Mail
	s.store.Read(func(st *store.State) { c = st.Mail })
	if len(c.Domains) == 0 && !c.Enabled {
		return nil
	}
	return &c
}

func (s *Server) mailPlan(c *store.Mail) confbackup.Section {
	sec := confbackup.Section{ID: "mail", Items: []confbackup.Item{}}
	if c == nil {
		return sec
	}
	var cur store.Mail
	s.store.Read(func(st *store.State) { cur = st.Mail })
	var names []string
	for _, d := range c.Domains {
		names = append(names, d.Name)
	}
	it := confbackup.Item{Key: "mail", Name: "Mail server (" + strings.Join(names, ", ") + ")", Action: confbackup.Update}
	switch {
	case reflect.DeepEqual(*c, cur):
		it.Action = confbackup.Same
	case c.Enabled && !mail.Installed():
		it.Detail = "the mail server is not installed here: its settings are restored, turned off"
	default:
		it.Changes = append(it.Changes, fmt.Sprintf("%d mailbox(es), %d alias(es)", len(c.Accounts), len(c.Aliases)))
	}
	sec.Items = append(sec.Items, it)
	return sec
}

func (im *importer) mail() {
	if im.p.secrets == nil || im.p.secrets.Mail == nil {
		return
	}
	im.each("mail", func(it confbackup.Item) error {
		c := *im.p.secrets.Mail
		if c.Enabled && !mail.Installed() {
			c.Enabled = false
		}
		if c.Volume != "" && !pathOnVolumeFn(im.s, c.Volume) {
			c.Volume = "" // the first volume of this NAS
		}
		var known []string
		im.s.store.Read(func(st *store.State) { known = mailEligible(st) })
		mailForget(&c, known)
		if err := mail.Validate(&c, known); err != nil {
			return err
		}
		if err := im.s.store.Update(func(st *store.State) error { st.Mail = c; return nil }); err != nil {
			return err
		}
		return im.s.applyMail()
	})
}
