package saasbackup

// Google accounts and Google Workspace: Gmail API (messages as raw MIME,
// incremental through the history), People API (contacts), Calendar API
// and Drive API v3 (Google Docs, Sheets and Slides exported as Office
// files). Shapes from developers.google.com reference pages; not tried on
// a real account.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"strataos/internal/store"
)

// GmailUpload is the media upload endpoint of the Gmail API.
var GmailUpload = "https://gmail.googleapis.com/upload/gmail/v1"

// googleUsers lists the active users of a Workspace domain, acting as its administrator.
func (c *Conn) googleUsers(ctx context.Context) ([]store.SaaSUser, error) {
	api := c.api(c.A.Admin, []string{GoogleDirectoryScope})
	var out []store.SaaSUser
	tok := ""
	for {
		var pg struct {
			Users []struct {
				ID           string `json:"id"`
				PrimaryEmail string `json:"primaryEmail"`
				Suspended    bool   `json:"suspended"`
				Name         struct {
					FullName string `json:"fullName"`
				} `json:"name"`
			} `json:"users"`
			Next string `json:"nextPageToken"`
		}
		err := api.getJSON(ctx, q(DirectoryAPI+"/users", "customer", "my_customer", "maxResults", "500", "pageToken", tok), &pg)
		if IsStatus(err, http.StatusForbidden) || IsStatus(err, http.StatusUnauthorized) {
			return nil, fmt.Errorf("the service account may not list the users: check the domain-wide delegation (scopes) and that %s is an administrator", c.A.Admin)
		}
		if err != nil {
			return nil, err
		}
		for _, u := range pg.Users {
			if !u.Suspended && u.PrimaryEmail != "" {
				out = append(out, store.SaaSUser{ID: u.ID, Email: u.PrimaryEmail, Name: u.Name.FullName})
			}
		}
		if pg.Next == "" {
			return out, nil
		}
		tok = pg.Next
	}
}

// ---- Gmail ----

// labelFolder chooses the folder of a message from its labels.
func labelFolder(ids []string, names map[string]string) string {
	for _, sys := range []struct{ id, name string }{{"INBOX", "Inbox"}, {"SENT", "Sent"}, {"DRAFT", "Drafts"}, {"SPAM", "Spam"}, {"TRASH", "Trash"}} {
		for _, l := range ids {
			if l == sys.id {
				return sys.name
			}
		}
	}
	for _, l := range ids {
		if n, ok := names[l]; ok && n != "" {
			return Clean(n)
		}
	}
	return "Archive"
}

func (s *userSync) gLabels(ctx context.Context) (map[string]string, error) {
	var res struct {
		Labels []struct{ ID, Name, Type string } `json:"labels"`
	}
	if err := s.api.getJSON(ctx, GmailAPI+"/users/me/labels", &res); err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, l := range res.Labels {
		if strings.EqualFold(l.Type, "user") {
			out[l.ID] = strings.ReplaceAll(l.Name, "/", " - ")
		}
	}
	return out, nil
}

func (s *userSync) gMail(ctx context.Context) error {
	labels, err := s.gLabels(ctx)
	if err != nil {
		return err
	}
	var prof struct {
		HistoryID string `json:"historyId"`
	}
	if err := s.api.getJSON(ctx, GmailAPI+"/users/me/profile", &prof); err != nil {
		return err
	}
	if s.man.GmailHistory != "" {
		err := s.gMailHistory(ctx, labels)
		if err == nil {
			return nil
		}
		if !IsStatus(err, http.StatusNotFound) {
			return err
		}
		// History too old: list everything again (copied messages are skipped).
		s.man.GmailHistory = ""
	}
	seen := map[string]bool{}
	var ids []string
	tok := ""
	for {
		var pg struct {
			Messages []struct{ ID string } `json:"messages"`
			Next     string                `json:"nextPageToken"`
		}
		if err := s.api.getJSON(ctx, q(GmailAPI+"/users/me/messages", "maxResults", "500", "pageToken", tok), &pg); err != nil {
			return err
		}
		for _, m := range pg.Messages {
			if !seen[m.ID] {
				seen[m.ID] = true
				ids = append(ids, m.ID)
			}
		}
		if pg.Next == "" {
			break
		}
		tok = pg.Next
	}
	for i, id := range ids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		s.progress(float64(i) / float64(max(len(ids), 1)))
		if err := s.gMessage(ctx, id, labels); err != nil {
			return err
		}
	}
	// Messages gone from the mailbox.
	for id, p := range s.man.Mail {
		if !seen[id] {
			_ = s.m.remove(p)
			delete(s.man.Mail, id)
		}
	}
	s.man.GmailHistory = prof.HistoryID
	return nil
}

// gMessage copies one message (errors of the message itself are counted, not returned).
func (s *userSync) gMessage(ctx context.Context, id string, labels map[string]string) error {
	if p, ok := s.man.Mail[id]; ok && s.m.exists(p) {
		return nil
	}
	var msg struct {
		ID           string   `json:"id"`
		LabelIDs     []string `json:"labelIds"`
		Raw          string   `json:"raw"`
		InternalDate string   `json:"internalDate"`
	}
	err := s.api.getJSON(ctx, GmailAPI+"/users/me/messages/"+url.PathEscape(id)+"?format=raw", &msg)
	if err != nil {
		if errors.Is(err, ErrReconnect) || ctx.Err() != nil {
			return err
		}
		if !IsStatus(err, http.StatusNotFound) {
			s.stats.fail("%s: message %s: %v", s.user.Email, id, err)
		}
		return nil
	}
	raw, err := base64.URLEncoding.DecodeString(padB64(msg.Raw))
	if err != nil {
		s.stats.fail("%s: message %s: unreadable content", s.user.Email, id)
		return nil
	}
	subject, at := mailHeader(raw)
	if ms, err := strconv.ParseInt(msg.InternalDate, 10, 64); err == nil && ms > 0 {
		at = time.UnixMilli(ms)
	}
	p := path.Join("Mail", labelFolder(msg.LabelIDs, labels), mailName(at, subject, id))
	if _, err := s.m.write(p, bytes.NewReader(raw), at); err != nil {
		s.stats.fail("%s: %s: %v", s.user.Email, p, err)
		return nil
	}
	s.man.Mail[id] = p
	s.stats.New++
	if s.stats.New%200 == 0 {
		_ = s.save()
	}
	return nil
}

// padB64 adds the padding Gmail may leave out.
func padB64(s string) string {
	s = strings.TrimRight(s, "=")
	if m := len(s) % 4; m != 0 {
		s += strings.Repeat("=", 4-m)
	}
	return s
}

func (s *userSync) gMailHistory(ctx context.Context, labels map[string]string) error {
	tok := ""
	last := s.man.GmailHistory
	for {
		var pg struct {
			History []struct {
				MessagesAdded []struct {
					Message struct{ ID string } `json:"message"`
				} `json:"messagesAdded"`
				MessagesDeleted []struct {
					Message struct{ ID string } `json:"message"`
				} `json:"messagesDeleted"`
			} `json:"history"`
			Next      string `json:"nextPageToken"`
			HistoryID string `json:"historyId"`
		}
		u := GmailAPI + "/users/me/history?" + url.Values{"startHistoryId": {s.man.GmailHistory}, "historyTypes": {"messageAdded", "messageDeleted"}, "maxResults": {"500"}}.Encode()
		if tok != "" {
			u += "&pageToken=" + url.QueryEscape(tok)
		}
		if err := s.api.getJSON(ctx, u, &pg); err != nil {
			return err
		}
		for _, h := range pg.History {
			for _, d := range h.MessagesDeleted {
				if p, ok := s.man.Mail[d.Message.ID]; ok {
					_ = s.m.remove(p)
					delete(s.man.Mail, d.Message.ID)
				}
			}
			for _, a := range h.MessagesAdded {
				if err := s.gMessage(ctx, a.Message.ID, labels); err != nil {
					return err
				}
			}
		}
		if pg.HistoryID != "" {
			last = pg.HistoryID
		}
		if pg.Next == "" {
			break
		}
		tok = pg.Next
	}
	s.man.GmailHistory = last
	return nil
}

// ---- Contacts (People API) ----

type gPerson struct {
	ResourceName string `json:"resourceName"`
	Names        []struct {
		DisplayName, GivenName, FamilyName string
	} `json:"names"`
	EmailAddresses []struct{ Value, Type string } `json:"emailAddresses"`
	PhoneNumbers   []struct{ Value, Type string } `json:"phoneNumbers"`
	Addresses      []struct {
		Type, StreetAddress, City, Region, PostalCode, Country string
	} `json:"addresses"`
	Organizations []struct{ Name, Title string } `json:"organizations"`
	Birthdays     []struct {
		Date struct{ Year, Month, Day int } `json:"date"`
	} `json:"birthdays"`
	Biographies []struct{ Value string } `json:"biographies"`
}

func (g gPerson) contact() contact {
	c := contact{UID: g.ResourceName}
	if len(g.Names) > 0 {
		c.Name, c.Given, c.Family = g.Names[0].DisplayName, g.Names[0].GivenName, g.Names[0].FamilyName
	}
	for _, e := range g.EmailAddresses {
		c.Emails = append(c.Emails, typed{e.Type, e.Value})
	}
	for _, p := range g.PhoneNumbers {
		t := p.Type
		if strings.EqualFold(t, "mobile") {
			t = "CELL"
		}
		c.Phones = append(c.Phones, typed{t, p.Value})
	}
	for _, a := range g.Addresses {
		c.Addrs = append(c.Addrs, address{a.Type, a.StreetAddress, a.City, a.Region, a.PostalCode, a.Country})
	}
	if len(g.Organizations) > 0 {
		c.Org, c.Title = g.Organizations[0].Name, g.Organizations[0].Title
	}
	if len(g.Birthdays) > 0 {
		d := g.Birthdays[0].Date
		if d.Month > 0 && d.Day > 0 {
			if d.Year > 0 {
				c.Birthday = fmt.Sprintf("%04d-%02d-%02d", d.Year, d.Month, d.Day)
			} else {
				c.Birthday = fmt.Sprintf("--%02d%02d", d.Month, d.Day)
			}
		}
	}
	if len(g.Biographies) > 0 {
		c.Note = g.Biographies[0].Value
	}
	return c
}

func (s *userSync) gContacts(ctx context.Context) error {
	var list []contact
	tok := ""
	for {
		var pg struct {
			Connections []gPerson `json:"connections"`
			Next        string    `json:"nextPageToken"`
		}
		u := q(PeopleAPI+"/people/me/connections", "personFields", "names,emailAddresses,phoneNumbers,addresses,organizations,birthdays,biographies", "pageSize", "1000", "pageToken", tok)
		if err := s.api.getJSON(ctx, u, &pg); err != nil {
			return err
		}
		for _, p := range pg.Connections {
			list = append(list, p.contact())
		}
		if pg.Next == "" {
			break
		}
		tok = pg.Next
	}
	return s.m.writeIfChanged("Contacts/Contacts.vcf", vcards(list))
}

// ---- Calendar ----

type gTime struct {
	Date     string    `json:"date"`
	DateTime time.Time `json:"dateTime"`
}

func (t gTime) parse() (time.Time, bool) {
	if t.Date != "" {
		d, err := time.Parse("2006-01-02", t.Date)
		return d, err == nil
	}
	return t.DateTime, false
}

func (s *userSync) gCalendars(ctx context.Context) error {
	type cal struct{ ID, Name string }
	var cals []cal
	tok := ""
	for {
		var pg struct {
			Items []struct {
				ID, Summary, SummaryOverride, AccessRole string
			} `json:"items"`
			Next string `json:"nextPageToken"`
		}
		if err := s.api.getJSON(ctx, q(CalendarAPI+"/users/me/calendarList", "maxResults", "250", "pageToken", tok), &pg); err != nil {
			return err
		}
		for _, c := range pg.Items {
			// The owner's calendars and those shared for writing (not
			// subscribed public calendars such as holidays).
			if c.AccessRole != "owner" && c.AccessRole != "writer" {
				continue
			}
			n := c.SummaryOverride
			if n == "" {
				n = c.Summary
			}
			cals = append(cals, cal{c.ID, n})
		}
		if pg.Next == "" {
			break
		}
		tok = pg.Next
	}
	keep := map[string]bool{}
	for _, c := range cals {
		var list []event
		tok := ""
		for {
			var pg struct {
				Items []struct {
					ID          string    `json:"id"`
					ICalUID     string    `json:"iCalUID"`
					Status      string    `json:"status"`
					Summary     string    `json:"summary"`
					Description string    `json:"description"`
					Location    string    `json:"location"`
					Start       gTime     `json:"start"`
					End         gTime     `json:"end"`
					Recurrence  []string  `json:"recurrence"`
					Updated     time.Time `json:"updated"`
				} `json:"items"`
				Next string `json:"nextPageToken"`
			}
			if err := s.api.getJSON(ctx, q(CalendarAPI+"/calendars/"+url.PathEscape(c.ID)+"/events", "maxResults", "2500", "pageToken", tok), &pg); err != nil {
				return err
			}
			for _, e := range pg.Items {
				if e.Status == "cancelled" {
					continue
				}
				st, allDay := e.Start.parse()
				en, _ := e.End.parse()
				uid := e.ICalUID
				if uid == "" {
					uid = e.ID
				}
				list = append(list, event{UID: uid, Summary: e.Summary, Description: e.Description, Location: e.Location, Start: st, End: en, AllDay: allDay, RRule: e.Recurrence, Updated: e.Updated, Status: map[string]string{"tentative": "tentative", "confirmed": "confirmed"}[e.Status]})
			}
			if pg.Next == "" {
				break
			}
			tok = pg.Next
		}
		rel := path.Join("Calendars", Clean(c.Name)+".ics")
		if keep[rel] {
			rel = path.Join("Calendars", withID(Clean(c.Name)+".ics", c.ID))
		}
		keep[rel] = true
		if err := s.m.writeIfChanged(rel, icalendar(c.Name, list, s.now)); err != nil {
			return err
		}
	}
	s.m.removeStale("Calendars", keep)
	return nil
}

// ---- Drive ----

// googleExport: the Office format a Google document is saved as.
var googleExport = map[string]struct{ mime, ext string }{
	"application/vnd.google-apps.document":     {"application/vnd.openxmlformats-officedocument.wordprocessingml.document", ".docx"},
	"application/vnd.google-apps.spreadsheet":  {"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", ".xlsx"},
	"application/vnd.google-apps.presentation": {"application/vnd.openxmlformats-officedocument.presentationml.presentation", ".pptx"},
	"application/vnd.google-apps.drawing":      {"application/pdf", ".pdf"},
}

const gFolder = "application/vnd.google-apps.folder"

func (s *userSync) gDrive(ctx context.Context) error {
	var root struct{ ID string }
	if err := s.api.getJSON(ctx, DriveAPI+"/files/root?fields=id", &root); err != nil {
		return err
	}
	tree := map[string]Node{}
	urls := map[string]string{}
	tok := ""
	for {
		var pg struct {
			Files []struct {
				ID           string    `json:"id"`
				Name         string    `json:"name"`
				MimeType     string    `json:"mimeType"`
				Parents      []string  `json:"parents"`
				MD5          string    `json:"md5Checksum"`
				Size         string    `json:"size"`
				ModifiedTime time.Time `json:"modifiedTime"`
			} `json:"files"`
			Next string `json:"nextPageToken"`
		}
		u := q(DriveAPI+"/files", "q", "'me' in owners and trashed = false", "spaces", "drive", "pageSize", "1000",
			"fields", "nextPageToken,files(id,name,mimeType,parents,md5Checksum,size,modifiedTime)", "pageToken", tok)
		if err := s.api.getJSON(ctx, u, &pg); err != nil {
			return err
		}
		for _, f := range pg.Files {
			parent := ""
			if len(f.Parents) > 0 {
				parent = f.Parents[0]
			}
			n := Node{Name: f.Name, Parent: parent, Mod: f.ModifiedTime}
			switch {
			case f.MimeType == gFolder:
				n.Dir = true
			case strings.HasPrefix(f.MimeType, "application/vnd.google-apps."):
				ex, ok := googleExport[f.MimeType]
				if !ok {
					continue // forms, sites, maps, shortcuts: nothing to download
				}
				n.Name += ex.ext
				n.Hash = "mod:" + f.ModifiedTime.UTC().Format(time.RFC3339Nano)
				urls[f.ID] = DriveAPI + "/files/" + url.PathEscape(f.ID) + "/export?mimeType=" + url.QueryEscape(ex.mime)
			default:
				n.Hash = "md5:" + f.MD5
				if f.MD5 == "" {
					n.Hash = "mod:" + f.ModifiedTime.UTC().Format(time.RFC3339Nano)
				}
				n.Size, _ = strconv.ParseInt(f.Size, 10, 64)
				urls[f.ID] = DriveAPI + "/files/" + url.PathEscape(f.ID) + "?alt=media"
			}
			tree[f.ID] = n
		}
		if pg.Next == "" {
			break
		}
		tok = pg.Next
	}
	s.man.Tree, s.man.DriveRoot = tree, root.ID
	return s.applyTree(ctx, func(id string) string { return urls[id] })
}

// ---- Putting files and messages back into Google ----

// gCreateFolder makes a Drive folder (drive.file: the NAS sees only what it made).
func (c *Conn) gCreateFolder(ctx context.Context, subject, name, parent string) (string, error) {
	api := c.api(subject, Scopes("google", "org", c.A.Data, true))
	meta := map[string]any{"name": name, "mimeType": gFolder}
	if parent != "" {
		meta["parents"] = []string{parent}
	}
	var res struct{ ID string }
	if err := api.sendJSON(ctx, http.MethodPost, DriveAPI+"/files?fields=id", meta, &res); err != nil {
		return "", err
	}
	return res.ID, nil
}

// gUpload uploads a file into a Drive folder (resumable upload).
func (c *Conn) gUpload(ctx context.Context, subject, name, parent string, r io.Reader, size int64) error {
	api := c.api(subject, Scopes("google", "org", c.A.Data, true))
	meta, _ := json.Marshal(map[string]any{"name": name, "parents": []string{parent}})
	resp, err := api.do(ctx, http.MethodPost, DriveUpload+"/files?uploadType=resumable", meta, "application/json; charset=UTF-8",
		http.Header{"X-Upload-Content-Length": {strconv.FormatInt(size, 10)}})
	if err != nil {
		return err
	}
	resp.Body.Close()
	loc := resp.Header.Get("Location")
	if loc == "" {
		return fmt.Errorf("Google Drive gave no upload address")
	}
	tok, err := api.token(ctx, false)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, loc, r)
	if err != nil {
		return err
	}
	req.ContentLength = size
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err = HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return apiErr(resp.StatusCode, b)
	}
	return nil
}

// MaxImport is the largest message Gmail imports.
const MaxImport = 50 << 20

// gImport puts a message back into the mailbox (Inbox), as Gmail's own
// import does: its date and headers are kept.
func (c *Conn) gImport(ctx context.Context, subject string, raw []byte) error {
	api := c.api(subject, Scopes("google", "org", c.A.Data, true))
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	h := textproto.MIMEHeader{"Content-Type": {"application/json; charset=UTF-8"}}
	pw, _ := mw.CreatePart(h)
	_, _ = pw.Write([]byte(`{"labelIds":["INBOX"]}`))
	pw, _ = mw.CreatePart(textproto.MIMEHeader{"Content-Type": {"message/rfc822"}})
	_, _ = pw.Write(raw)
	_ = mw.Close()
	resp, err := api.do(ctx, http.MethodPost, GmailUpload+"/users/me/messages/import?uploadType=multipart&internalDateSource=dateHeader",
		body.Bytes(), "multipart/related; boundary="+mw.Boundary(), nil)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}
