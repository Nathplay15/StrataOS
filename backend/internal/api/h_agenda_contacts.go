package api

import (
	"bytes"
	"encoding/xml"
	"net"
	"net/http"
	"sort"
	"strings"
	"time"

	"strataos/internal/agenda"
	"strataos/internal/davcal"
	"strataos/internal/store"
)

type agendaContactView struct {
	ID      string         `json:"id"`
	ETag    string         `json:"etag"`
	Contact agenda.Contact `json:"contact"`
}

type agendaContactReq struct {
	Contact agenda.Contact `json:"contact"`
	ETag    string         `json:"etag"`
}

func (s *Server) agendaContactRoutes() {
	contacts := func(r *http.Request) davcal.Coll { return s.davHandler().UserContacts(userOf(r)) }

	s.agendaUser("GET /api/agenda/contacts", func(r *http.Request) (any, error) {
		objs, err := agendaObjects(contacts(r))
		if err != nil {
			return nil, agendaErr(err)
		}
		out := []agendaContactView{}
		for _, o := range objs {
			c, err := agenda.DecodeCard(o.Data)
			if err != nil {
				continue
			}
			out = append(out, agendaContactView{ID: o.Name, ETag: o.ETag(), Contact: agenda.ParseContact(c)})
		}
		sort.SliceStable(out, func(i, j int) bool {
			return strings.ToLower(out[i].Contact.Name) < strings.ToLower(out[j].Contact.Name)
		})
		return out, nil
	})

	s.agendaUser("POST /api/agenda/contacts", func(r *http.Request) (any, error) {
		var req agendaContactReq
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		req.Contact.UID = ""
		card, err := agenda.ApplyContact(nil, req.Contact, time.Now())
		if err != nil {
			return nil, agendaErr(err)
		}
		data, err := agenda.EncodeCard(card)
		if err != nil {
			return nil, err
		}
		o, err := contacts(r).Put(agenda.ParseContact(card).UID+".vcf", data, "", davcal.Any)
		if err != nil {
			return nil, agendaErr(err)
		}
		return map[string]string{"id": o.Name, "etag": o.ETag()}, nil
	})

	s.agendaUser("PUT /api/agenda/contacts/{name}", func(r *http.Request) (any, error) {
		var req agendaContactReq
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		coll := contacts(r)
		name := r.PathValue("name")
		cur, err := coll.Read(name)
		if err != nil {
			return nil, agendaErr(err)
		}
		if req.ETag != "" && req.ETag != cur.ETag() {
			return nil, agendaErr(davcal.ErrChanged)
		}
		old, err := agenda.DecodeCard(cur.Data)
		if err != nil {
			return nil, badRequest("this contact cannot be read here")
		}
		card, err := agenda.ApplyContact(old, req.Contact, time.Now())
		if err != nil {
			return nil, agendaErr(err)
		}
		data, err := agenda.EncodeCard(card)
		if err != nil {
			return nil, err
		}
		o, err := coll.Put(name, data, davcal.Match(cur.ETag()), "")
		if err != nil {
			return nil, agendaErr(err)
		}
		return map[string]string{"id": o.Name, "etag": o.ETag()}, nil
	})

	s.agendaUser("DELETE /api/agenda/contacts/{name}", func(r *http.Request) (any, error) {
		if err := contacts(r).Delete(r.PathValue("name"), davcal.Match(r.URL.Query().Get("etag"))); err != nil {
			return nil, agendaErr(err)
		}
		return nil, nil
	})

	s.userRaw("GET /api/agenda/contacts/export", func(w http.ResponseWriter, r *http.Request) {
		if err := s.agendaOn(); err != nil {
			writeErrLang(w, err, s.reqLang(r))
			return
		}
		objs, err := contacts(r).List()
		if err != nil {
			writeErrLang(w, agendaErr(err), s.reqLang(r))
			return
		}
		var buf bytes.Buffer
		for _, o := range objs {
			buf.Write(bytes.TrimRight(o.Data, "\r\n"))
			buf.WriteString("\r\n")
		}
		agendaAttachment(w, "text/vcard; charset=utf-8", "contacts.vcf", buf.Bytes())
	})

	s.agendaUser("POST /api/agenda/contacts/import", func(r *http.Request) (any, error) {
		var req struct {
			Data string `json:"data"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		cards, err := agenda.SplitVCF([]byte(req.Data), maxAgendaImport)
		if err != nil {
			return nil, badRequest("this file is not a contacts file (.vcf) the NAS can read")
		}
		coll := contacts(r)
		n, skipped := 0, 0
		for _, c := range cards {
			data, err := agenda.EncodeCard(c)
			if err == nil {
				_, err = coll.Put(agendaObjectName(agenda.ParseContact(c).UID, ".vcf"), data, "", "")
			}
			if err != nil {
				skipped++
				continue
			}
			n++
		}
		return map[string]int{"imported": n, "skipped": skipped}, nil
	})
}

// ---- "Sync with my phone" ----

func (s *Server) agendaHTTPSPort() string {
	if s.certs != nil && s.certs.HTTPSPort != "" {
		return s.certs.HTTPSPort
	}
	return "7443"
}

// agendaHost is the address the caller reaches the NAS at (without port).
func agendaHost(r *http.Request) string {
	h := r.Host
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	h = strings.Trim(h, "[]")
	if h == "" || strings.ContainsAny(h, "/\\ <>\"'&") {
		h, _ = hostname()
	}
	return h
}

func (s *Server) agendaSyncRoutes() {
	s.agendaUser("GET /api/agenda/sync", func(r *http.Request) (any, error) {
		var dav bool
		s.store.Read(func(st *store.State) { dav = st.Files.CalDAV })
		host, port := agendaHost(r), s.agendaHTTPSPort()
		base := "https://" + net.JoinHostPort(host, port)
		return map[string]any{"calDAV": dav, "user": userOf(r), "host": host, "port": port,
			"server": base, "caldav": base + "/caldav/", "carddav": base + "/carddav/"}, nil
	})

	// Turns on CalDAV / CardDAV (File services) from the sync guide.
	s.admin("POST /api/agenda/sync/enable", func(r *http.Request) (any, error) {
		if err := s.store.Update(func(st *store.State) error { st.Files.CalDAV = true; return nil }); err != nil {
			return nil, err
		}
		s.audit(r, "fileservices", "Calendars and address books (CalDAV / CardDAV) turned on")
		return nil, nil
	})

	// A configuration profile for iPhone and iPad: the calendar and contacts
	// accounts, without the password (the device asks for it).
	s.userRaw("GET /api/agenda/sync/apple.mobileconfig", func(w http.ResponseWriter, r *http.Request) {
		if err := s.agendaOn(); err != nil {
			writeErrLang(w, err, s.reqLang(r))
			return
		}
		agendaAttachment(w, "application/x-apple-aspen-config", "StrataOS.mobileconfig", appleProfile(agendaHost(r), s.agendaHTTPSPort(), userOf(r)))
	})
}

func xmlEsc(v string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(v))
	return b.String()
}

// appleProfile is the .mobileconfig of the CalDAV and CardDAV accounts.
func appleProfile(host, port, user string) []byte {
	id := func(kind string) string {
		// Stable per NAS address and account: installing again replaces it.
		return "io.github.nathplay15.strataos." + kind + "." + strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '.' {
				return r
			}
			return '-'
		}, host+"."+user)
	}
	uuid := func() string { return strings.ToUpper(agenda.NewUID()) }
	p := map[string]string{"host": xmlEsc(host), "port": xmlEsc(port), "user": xmlEsc(user)}
	tpl := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>PayloadContent</key>
	<array>
		<dict>
			<key>CalDAVAccountDescription</key><string>StrataOS ({user})</string>
			<key>CalDAVHostName</key><string>{host}</string>
			<key>CalDAVPort</key><integer>{port}</integer>
			<key>CalDAVPrincipalURL</key><string>/caldav/{user}/</string>
			<key>CalDAVUseSSL</key><true/>
			<key>CalDAVUsername</key><string>{user}</string>
			<key>PayloadDisplayName</key><string>CalDAV</string>
			<key>PayloadIdentifier</key><string>` + id("caldav") + `</string>
			<key>PayloadType</key><string>com.apple.caldav.account</string>
			<key>PayloadUUID</key><string>` + uuid() + `</string>
			<key>PayloadVersion</key><integer>1</integer>
		</dict>
		<dict>
			<key>CardDAVAccountDescription</key><string>StrataOS ({user})</string>
			<key>CardDAVHostName</key><string>{host}</string>
			<key>CardDAVPort</key><integer>{port}</integer>
			<key>CardDAVPrincipalURL</key><string>/carddav/{user}/</string>
			<key>CardDAVUseSSL</key><true/>
			<key>CardDAVUsername</key><string>{user}</string>
			<key>PayloadDisplayName</key><string>CardDAV</string>
			<key>PayloadIdentifier</key><string>` + id("carddav") + `</string>
			<key>PayloadType</key><string>com.apple.carddav.account</string>
			<key>PayloadUUID</key><string>` + uuid() + `</string>
			<key>PayloadVersion</key><integer>1</integer>
		</dict>
	</array>
	<key>PayloadDisplayName</key><string>StrataOS – {user}</string>
	<key>PayloadIdentifier</key><string>` + id("profile") + `</string>
	<key>PayloadRemovalDisallowed</key><false/>
	<key>PayloadType</key><string>Configuration</string>
	<key>PayloadUUID</key><string>` + uuid() + `</string>
	<key>PayloadVersion</key><integer>1</integer>
</dict>
</plist>
`
	for k, v := range p {
		tpl = strings.ReplaceAll(tpl, "{"+k+"}", v)
	}
	return []byte(tpl)
}
