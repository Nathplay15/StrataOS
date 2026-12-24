package saasbackup

// Microsoft 365 / Outlook.com / OneDrive through Microsoft Graph v1.0:
// mail (delta queries per folder, messages as MIME), contacts, calendars
// and OneDrive (drive delta). Shapes from the Graph reference
// (learn.microsoft.com/graph/api/...); not tried on a real account.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"strataos/internal/store"
)

type graphPage struct {
	Value     []json.RawMessage `json:"value"`
	NextLink  string            `json:"@odata.nextLink"`
	DeltaLink string            `json:"@odata.deltaLink"`
}

// msUserPath is "/me" (one account) or "/users/{id}".
func msUserPath(a *store.SaaSAccount, u store.SaaSUser) string {
	if a.Mode == "org" {
		return "/users/" + url.PathEscape(u.ID)
	}
	return "/me"
}

// graphAll reads every page of a collection.
func graphAll(ctx context.Context, c *client, u string, each func(json.RawMessage) error) error {
	for u != "" {
		var pg graphPage
		if err := c.getJSON(ctx, u, &pg); err != nil {
			return err
		}
		for _, v := range pg.Value {
			if err := each(v); err != nil {
				return err
			}
		}
		u = pg.NextLink
	}
	return nil
}

// MSMe reads the signed-in account.
func MSMe(ctx context.Context, accessToken string) (store.SaaSUser, error) {
	c := &client{token: func(context.Context, bool) (string, error) { return accessToken, nil }}
	var me struct {
		ID, DisplayName, UserPrincipalName, Mail string
	}
	if err := c.getJSON(ctx, MSGraph+"/me?$select=id,displayName,userPrincipalName,mail", &me); err != nil {
		return store.SaaSUser{}, err
	}
	email := me.Mail
	if email == "" {
		email = me.UserPrincipalName
	}
	return store.SaaSUser{ID: me.ID, Email: email, Name: me.DisplayName}, nil
}

// msUsers lists the users of a tenant (enabled ones).
func (c *Conn) msUsers(ctx context.Context) ([]store.SaaSUser, error) {
	api := c.api("", nil)
	var out []store.SaaSUser
	err := graphAll(ctx, api, MSGraph+"/users?$select=id,displayName,userPrincipalName,mail,accountEnabled&$top=999", func(raw json.RawMessage) error {
		var u struct {
			ID, DisplayName, UserPrincipalName, Mail string
			AccountEnabled                           *bool
		}
		if json.Unmarshal(raw, &u) != nil || u.ID == "" {
			return nil
		}
		if u.AccountEnabled != nil && !*u.AccountEnabled {
			return nil
		}
		email := u.Mail
		if email == "" {
			email = u.UserPrincipalName
		}
		out = append(out, store.SaaSUser{ID: u.ID, Email: email, Name: u.DisplayName})
		return nil
	})
	if IsStatus(err, http.StatusForbidden) {
		return nil, fmt.Errorf("the app may not list the users: grant it the application permission User.Read.All (with the administrator's consent)")
	}
	return out, err
}

// ---- Mail ----

type msFolder struct {
	ID, Path string
}

func (s *userSync) msFolders(ctx context.Context) ([]msFolder, error) {
	var out []msFolder
	var walk func(u, prefix string, depth int) error
	walk = func(u, prefix string, depth int) error {
		return graphAll(ctx, s.api, u, func(raw json.RawMessage) error {
			var f struct {
				ID               string `json:"id"`
				DisplayName      string `json:"displayName"`
				ChildFolderCount int    `json:"childFolderCount"`
			}
			if json.Unmarshal(raw, &f) != nil || f.ID == "" {
				return nil
			}
			p := path.Join(prefix, Clean(f.DisplayName))
			out = append(out, msFolder{f.ID, p})
			if f.ChildFolderCount > 0 && depth < 12 {
				return walk(MSGraph+s.up+"/mailFolders/"+url.PathEscape(f.ID)+"/childFolders?$top=100", p, depth+1)
			}
			return nil
		})
	}
	err := walk(MSGraph+s.up+"/mailFolders?$top=100", "", 0)
	return out, err
}

func (s *userSync) msMail(ctx context.Context) error {
	folders, err := s.msFolders(ctx)
	if err != nil {
		return err
	}
	for i, f := range folders {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		s.progress(float64(i) / float64(len(folders)))
		if err := s.msMailFolder(ctx, f); err != nil {
			if errors.Is(err, ErrReconnect) || ctx.Err() != nil {
				return err
			}
			s.stats.fail("%s: mail folder %s: %v", s.user.Email, f.Path, err)
		}
		_ = s.save()
	}
	return nil
}

func (s *userSync) msMailFolder(ctx context.Context, f msFolder) error {
	link := s.man.MailDelta[f.ID]
	fresh := link == ""
	if fresh {
		link = MSGraph + s.up + "/mailFolders/" + url.PathEscape(f.ID) + "/messages/delta?$select=id,subject,receivedDateTime"
	}
	for link != "" {
		var pg graphPage
		err := s.api.getJSON(ctx, link, &pg)
		if err != nil && !fresh && (IsStatus(err, http.StatusGone) || IsStatus(err, http.StatusBadRequest)) {
			// The delta state expired: list the folder again (copied
			// messages are skipped).
			delete(s.man.MailDelta, f.ID)
			return s.msMailFolder(ctx, f)
		}
		if err != nil {
			return err
		}
		for _, raw := range pg.Value {
			var m struct {
				ID       string          `json:"id"`
				Subject  string          `json:"subject"`
				Received time.Time       `json:"receivedDateTime"`
				Removed  json.RawMessage `json:"@removed"`
			}
			if json.Unmarshal(raw, &m) != nil || m.ID == "" {
				continue
			}
			key := f.ID + "/" + m.ID
			if len(m.Removed) > 0 {
				if p, ok := s.man.Mail[key]; ok {
					if err := s.m.remove(p); err != nil {
						s.stats.fail("%s: %v", p, err)
					}
					delete(s.man.Mail, key)
				}
				continue
			}
			if p, ok := s.man.Mail[key]; ok && s.m.exists(p) {
				continue // messages do not change
			}
			p := path.Join("Mail", f.Path, mailName(m.Received, m.Subject, m.ID))
			if err := s.download(ctx, MSGraph+s.up+"/messages/"+url.PathEscape(m.ID)+"/$value", p, m.Received); err != nil {
				if errors.Is(err, ErrReconnect) || ctx.Err() != nil {
					return err
				}
				if IsStatus(err, http.StatusNotFound) {
					continue // deleted meanwhile
				}
				s.stats.fail("%s: message %q: %v", s.user.Email, m.Subject, err)
				continue
			}
			s.man.Mail[key] = p
			s.stats.New++
			if s.stats.New%200 == 0 {
				_ = s.save()
			}
		}
		if pg.DeltaLink != "" {
			s.man.MailDelta[f.ID] = pg.DeltaLink
		}
		link = pg.NextLink
	}
	return nil
}

// ---- Contacts ----

type msContact struct {
	ID             string   `json:"id"`
	DisplayName    string   `json:"displayName"`
	GivenName      string   `json:"givenName"`
	Surname        string   `json:"surname"`
	CompanyName    string   `json:"companyName"`
	JobTitle       string   `json:"jobTitle"`
	PersonalNotes  string   `json:"personalNotes"`
	Birthday       string   `json:"birthday"`
	MobilePhone    string   `json:"mobilePhone"`
	BusinessPhones []string `json:"businessPhones"`
	HomePhones     []string `json:"homePhones"`
	EmailAddresses []struct {
		Address string `json:"address"`
	} `json:"emailAddresses"`
	HomeAddress     msAddress `json:"homeAddress"`
	BusinessAddress msAddress `json:"businessAddress"`
	OtherAddress    msAddress `json:"otherAddress"`
}

type msAddress struct {
	Street, City, State, PostalCode, CountryOrRegion string
}

func (a msAddress) to(t string) (address, bool) {
	x := address{t, a.Street, a.City, a.State, a.PostalCode, a.CountryOrRegion}
	return x, a.Street+a.City+a.State+a.PostalCode+a.CountryOrRegion != ""
}

func (m msContact) contact() contact {
	c := contact{UID: m.ID, Name: m.DisplayName, Given: m.GivenName, Family: m.Surname, Org: m.CompanyName, Title: m.JobTitle, Note: m.PersonalNotes}
	if len(m.Birthday) >= 10 && !strings.HasPrefix(m.Birthday, "0001") {
		c.Birthday = m.Birthday[:10]
	}
	for _, e := range m.EmailAddresses {
		if e.Address != "" {
			c.Emails = append(c.Emails, typed{"INTERNET", e.Address})
		}
	}
	if m.MobilePhone != "" {
		c.Phones = append(c.Phones, typed{"CELL", m.MobilePhone})
	}
	for _, p := range m.BusinessPhones {
		c.Phones = append(c.Phones, typed{"WORK", p})
	}
	for _, p := range m.HomePhones {
		c.Phones = append(c.Phones, typed{"HOME", p})
	}
	for t, a := range map[string]msAddress{"HOME": m.HomeAddress, "WORK": m.BusinessAddress, "OTHER": m.OtherAddress} {
		if x, ok := a.to(t); ok {
			c.Addrs = append(c.Addrs, x)
		}
	}
	return c
}

func (s *userSync) msContacts(ctx context.Context) error {
	books := []msFolder{{ID: "", Path: "Contacts"}}
	err := graphAll(ctx, s.api, MSGraph+s.up+"/contactFolders?$top=100", func(raw json.RawMessage) error {
		var f struct{ ID, DisplayName string }
		if json.Unmarshal(raw, &f) == nil && f.ID != "" {
			books = append(books, msFolder{f.ID, Clean(f.DisplayName)})
		}
		return nil
	})
	if err != nil {
		return err
	}
	keep := map[string]bool{}
	for _, b := range books {
		u := MSGraph + s.up + "/contacts?$top=500"
		if b.ID != "" {
			u = MSGraph + s.up + "/contactFolders/" + url.PathEscape(b.ID) + "/contacts?$top=500"
		}
		var list []contact
		if err := graphAll(ctx, s.api, u, func(raw json.RawMessage) error {
			var m msContact
			if json.Unmarshal(raw, &m) == nil && m.ID != "" {
				list = append(list, m.contact())
			}
			return nil
		}); err != nil {
			return err
		}
		rel := path.Join("Contacts", b.Path+".vcf")
		if keep[rel] {
			rel = path.Join("Contacts", withID(b.Path+".vcf", b.ID))
		}
		keep[rel] = true
		if err := s.m.writeIfChanged(rel, vcards(list)); err != nil {
			return err
		}
	}
	s.m.removeStale("Contacts", keep)
	return nil
}

// ---- Calendars ----

type msTime struct {
	DateTime string `json:"dateTime"`
	TimeZone string `json:"timeZone"`
}

// parse reads a Graph date-time (UTC unless the Prefer header says otherwise).
func (t msTime) parse() time.Time {
	loc := time.UTC
	if t.TimeZone != "" && t.TimeZone != "UTC" {
		if l, err := time.LoadLocation(t.TimeZone); err == nil {
			loc = l
		}
	}
	v, err := time.ParseInLocation("2006-01-02T15:04:05.9999999", t.DateTime, loc)
	if err != nil {
		return time.Time{}
	}
	return v
}

type msRecurrence struct {
	Pattern struct {
		Type           string   `json:"type"`
		Interval       int      `json:"interval"`
		Month          int      `json:"month"`
		DayOfMonth     int      `json:"dayOfMonth"`
		DaysOfWeek     []string `json:"daysOfWeek"`
		FirstDayOfWeek string   `json:"firstDayOfWeek"`
		Index          string   `json:"index"`
	} `json:"pattern"`
	Range struct {
		Type                string `json:"type"`
		EndDate             string `json:"endDate"`
		NumberOfOccurrences int    `json:"numberOfOccurrences"`
	} `json:"range"`
}

var msDays = map[string]string{"sunday": "SU", "monday": "MO", "tuesday": "TU", "wednesday": "WE", "thursday": "TH", "friday": "FR", "saturday": "SA"}
var msIndex = map[string]string{"first": "1", "second": "2", "third": "3", "fourth": "4", "last": "-1"}

// rrule turns a Graph recurrence into an RRULE line ("" when unknown).
func (r *msRecurrence) rrule(allDay bool) string {
	if r == nil {
		return ""
	}
	p := r.Pattern
	days := func(prefix string) string {
		var d []string
		for _, x := range p.DaysOfWeek {
			if v, ok := msDays[strings.ToLower(x)]; ok {
				d = append(d, prefix+v)
			}
		}
		return strings.Join(d, ",")
	}
	var parts []string
	switch p.Type {
	case "daily":
		parts = []string{"FREQ=DAILY"}
	case "weekly":
		parts = []string{"FREQ=WEEKLY"}
		if d := days(""); d != "" {
			parts = append(parts, "BYDAY="+d)
		}
		if w, ok := msDays[strings.ToLower(p.FirstDayOfWeek)]; ok {
			parts = append(parts, "WKST="+w)
		}
	case "absoluteMonthly":
		parts = []string{"FREQ=MONTHLY", "BYMONTHDAY=" + strconv.Itoa(p.DayOfMonth)}
	case "relativeMonthly":
		parts = []string{"FREQ=MONTHLY", "BYDAY=" + days(msIndex[p.Index])}
	case "absoluteYearly":
		parts = []string{"FREQ=YEARLY", "BYMONTH=" + strconv.Itoa(p.Month), "BYMONTHDAY=" + strconv.Itoa(p.DayOfMonth)}
	case "relativeYearly":
		parts = []string{"FREQ=YEARLY", "BYMONTH=" + strconv.Itoa(p.Month), "BYDAY=" + days(msIndex[p.Index])}
	default:
		return ""
	}
	if p.Interval > 1 {
		parts = append(parts, "INTERVAL="+strconv.Itoa(p.Interval))
	}
	switch r.Range.Type {
	case "endDate":
		if d, err := time.Parse("2006-01-02", r.Range.EndDate); err == nil {
			if allDay {
				parts = append(parts, "UNTIL="+d.Format("20060102"))
			} else {
				parts = append(parts, "UNTIL="+d.Format("20060102")+"T235959Z")
			}
		}
	case "numbered":
		if r.Range.NumberOfOccurrences > 0 {
			parts = append(parts, "COUNT="+strconv.Itoa(r.Range.NumberOfOccurrences))
		}
	}
	return "RRULE:" + strings.Join(parts, ";")
}

type msEvent struct {
	ID          string `json:"id"`
	ICalUID     string `json:"iCalUId"`
	Subject     string `json:"subject"`
	BodyPreview string `json:"bodyPreview"`
	Body        struct {
		ContentType string `json:"contentType"`
		Content     string `json:"content"`
	} `json:"body"`
	Start      msTime        `json:"start"`
	End        msTime        `json:"end"`
	IsAllDay   bool          `json:"isAllDay"`
	Cancelled  bool          `json:"isCancelled"`
	Type       string        `json:"type"`
	Modified   time.Time     `json:"lastModifiedDateTime"`
	Recurrence *msRecurrence `json:"recurrence"`
	Location   struct {
		DisplayName string `json:"displayName"`
	} `json:"location"`
}

func (m msEvent) event() event {
	e := event{UID: m.ICalUID, Summary: m.Subject, Location: m.Location.DisplayName, Start: m.Start.parse(), End: m.End.parse(), AllDay: m.IsAllDay, Updated: m.Modified}
	if e.UID == "" {
		e.UID = m.ID
	}
	e.Description = m.Body.Content
	if !strings.EqualFold(m.Body.ContentType, "text") {
		e.Description = m.BodyPreview
	}
	if m.Cancelled {
		e.Status = "cancelled"
	}
	if r := m.Recurrence.rrule(m.IsAllDay); r != "" {
		e.RRule = []string{r}
	}
	return e
}

func (s *userSync) msCalendars(ctx context.Context) error {
	var cals []msFolder
	if err := graphAll(ctx, s.api, MSGraph+s.up+"/calendars?$top=100", func(raw json.RawMessage) error {
		var f struct{ ID, Name string }
		if json.Unmarshal(raw, &f) == nil && f.ID != "" {
			cals = append(cals, msFolder{f.ID, f.Name})
		}
		return nil
	}); err != nil {
		return err
	}
	text := &client{token: s.api.token, header: http.Header{"Prefer": {`outlook.body-content-type="text"`, `outlook.timezone="UTC"`}}}
	keep := map[string]bool{}
	for _, cal := range cals {
		var list []event
		// Single events and series masters (occurrences come from the RRULE).
		if err := graphAll(ctx, text, MSGraph+s.up+"/calendars/"+url.PathEscape(cal.ID)+"/events?$top=500", func(raw json.RawMessage) error {
			var m msEvent
			if json.Unmarshal(raw, &m) == nil && m.ID != "" && m.Type != "occurrence" {
				list = append(list, m.event())
			}
			return nil
		}); err != nil {
			return err
		}
		rel := path.Join("Calendars", Clean(cal.Path)+".ics")
		if keep[rel] {
			rel = path.Join("Calendars", withID(Clean(cal.Path)+".ics", cal.ID))
		}
		keep[rel] = true
		if err := s.m.writeIfChanged(rel, icalendar(cal.Path, list, s.now)); err != nil {
			return err
		}
	}
	s.m.removeStale("Calendars", keep)
	return nil
}

// ---- OneDrive ----

type msItem struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"lastModifiedDateTime"`
	Parent   struct {
		ID string `json:"id"`
	} `json:"parentReference"`
	File *struct {
		Hashes struct {
			QuickXor string `json:"quickXorHash"`
			SHA1     string `json:"sha1Hash"`
			SHA256   string `json:"sha256Hash"`
		} `json:"hashes"`
	} `json:"file"`
	Folder  json.RawMessage `json:"folder"`
	Root    json.RawMessage `json:"root"`
	Deleted json.RawMessage `json:"deleted"`
	CTag    string          `json:"cTag"`
}

func (it msItem) hash() string {
	if it.File == nil {
		return ""
	}
	switch h := it.File.Hashes; {
	case h.QuickXor != "":
		return "qx:" + h.QuickXor
	case h.SHA256 != "":
		return "sha256:" + h.SHA256
	case h.SHA1 != "":
		return "sha1:" + h.SHA1
	}
	return "ctag:" + it.CTag
}

func (s *userSync) msFiles(ctx context.Context) error {
	link := s.man.DriveDelta
	fresh := link == ""
	if fresh {
		link = MSGraph + s.up + "/drive/root/delta"
		s.man.Tree = map[string]Node{}
	}
	for link != "" {
		var pg graphPage
		err := s.api.getJSON(ctx, link, &pg)
		if err != nil && !fresh && (IsStatus(err, http.StatusGone) || IsStatus(err, http.StatusBadRequest)) {
			s.man.DriveDelta = "" // the delta state expired: read the whole drive again
			return s.msFiles(ctx)
		}
		if err != nil {
			if fresh && IsStatus(err, http.StatusNotFound) {
				return nil // no OneDrive for this user (no licence)
			}
			return err
		}
		for _, raw := range pg.Value {
			var it msItem
			if json.Unmarshal(raw, &it) != nil || it.ID == "" {
				continue
			}
			if len(it.Deleted) > 0 {
				delete(s.man.Tree, it.ID)
				continue
			}
			if len(it.Root) > 0 {
				s.man.DriveRoot = it.ID
				continue
			}
			if it.File == nil && len(it.Folder) == 0 {
				continue // OneNote notebooks and other packages: no content to download
			}
			s.man.Tree[it.ID] = Node{Name: it.Name, Parent: it.Parent.ID, Dir: it.File == nil, Hash: it.hash(), Size: it.Size, Mod: it.Modified}
		}
		if pg.DeltaLink != "" {
			s.man.DriveDelta = pg.DeltaLink
		}
		link = pg.NextLink
	}
	return s.applyTree(ctx, func(id string) string {
		return MSGraph + s.up + "/drive/items/" + url.PathEscape(id) + "/content"
	})
}

// applyTree brings the copy in line with the drive described by
// man.Tree: new and changed files are downloaded, renamed and moved ones
// renamed, deleted ones removed.
func (s *userSync) applyTree(ctx context.Context, contentURL func(id string) string) error {
	paths := treePaths(s.man.Tree, s.man.DriveRoot)
	// Deleted (or now unreachable) files.
	for id, rec := range s.man.Files {
		if _, ok := paths[id]; !ok {
			if err := s.m.remove(rec.Path); err != nil {
				s.stats.fail("%s: %v", rec.Path, err)
			}
			delete(s.man.Files, id)
		}
	}
	// Moves first (a file may take the place of another).
	for id, p := range paths {
		rec, ok := s.man.Files[id]
		n := s.man.Tree[id]
		if ok && rec.Path != p && rec.Hash == n.Hash {
			if err := s.m.move(rec.Path, p); err == nil {
				rec.Path = p
				s.man.Files[id] = rec
				s.stats.Changed++
			}
		}
	}
	i := 0
	for id, p := range paths {
		i++
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n := s.man.Tree[id]
		rec, ok := s.man.Files[id]
		if ok && rec.Path == p && rec.Hash == n.Hash && s.m.exists(p) {
			continue
		}
		s.progress(float64(i) / float64(len(paths)))
		if err := s.download(ctx, contentURL(id), p, n.Mod); err != nil {
			if errors.Is(err, ErrReconnect) || ctx.Err() != nil {
				return err
			}
			s.stats.fail("%s: %s: %v", s.user.Email, p, err)
			continue
		}
		if ok && rec.Path != p && s.m.exists(rec.Path) {
			_ = s.m.keepOld(rec.Path) // moved and changed: the old place is a version
		}
		if ok {
			s.stats.Changed++
		} else {
			s.stats.New++
		}
		s.man.Files[id] = FileRec{Path: p, Hash: n.Hash, Size: n.Size, Mod: n.Mod}
		if (s.stats.New+s.stats.Changed)%100 == 0 {
			_ = s.save()
		}
	}
	return nil
}

// treePaths gives each file of a tree its path under Files/ (names made
// unique: a drive may hold two files of the same name).
func treePaths(tree map[string]Node, root string) map[string]string {
	dirs := map[string]string{}
	var dirOf func(id string, depth int) string
	dirOf = func(id string, depth int) string {
		if id == "" || id == root || depth > 64 {
			return "Files"
		}
		if p, ok := dirs[id]; ok {
			return p
		}
		n, ok := tree[id]
		if !ok || !n.Dir {
			return "Files" // parent unknown (shared from someone else): at the top
		}
		p := path.Join(dirOf(n.Parent, depth+1), Clean(n.Name))
		dirs[id] = p
		return p
	}
	out := map[string]string{}
	used := map[string]string{}
	ids := make([]string, 0, len(tree))
	for id := range tree {
		ids = append(ids, id)
	}
	sortStrings(ids)
	for _, id := range ids {
		n := tree[id]
		if n.Dir {
			continue
		}
		p := path.Join(dirOf(n.Parent, 0), Clean(n.Name))
		if other, taken := used[strings.ToLower(p)]; taken && other != id {
			p = path.Join(path.Dir(p), withID(path.Base(p), id))
		}
		used[strings.ToLower(p)] = id
		out[id] = p
	}
	return out
}

// ---- Putting files back into OneDrive ----

// msUploadChunk: upload sessions take multiples of 320 KiB.
const msUploadChunk = 32 * 320 * 1024

func (c *Conn) msUpload(ctx context.Context, u store.SaaSUser, dest string, r io.Reader, size int64) error {
	api := c.api("", nil)
	up := msUserPath(&c.A, u)
	item := MSGraph + up + "/drive/root:/" + escapePath(dest) + ":"
	if size <= 4<<20 {
		b, err := io.ReadAll(io.LimitReader(r, 4<<20+1))
		if err != nil {
			return err
		}
		resp, err := api.do(ctx, http.MethodPut, item+"/content?@microsoft.graph.conflictBehavior=rename", b, "application/octet-stream", nil)
		if err != nil {
			return err
		}
		resp.Body.Close()
		return nil
	}
	var sess struct {
		UploadURL string `json:"uploadUrl"`
	}
	if err := api.sendJSON(ctx, http.MethodPost, item+"/createUploadSession", map[string]any{"item": map[string]string{"@microsoft.graph.conflictBehavior": "rename"}}, &sess); err != nil {
		return err
	}
	if sess.UploadURL == "" {
		return fmt.Errorf("OneDrive gave no upload address")
	}
	buf := make([]byte, msUploadChunk)
	var off int64
	for off < size {
		n, err := io.ReadFull(r, buf[:min(int64(len(buf)), size-off)])
		if err != nil {
			return err
		}
		// The upload address carries its own authorisation: no bearer token.
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, sess.UploadURL, bytes.NewReader(buf[:n]))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", off, off+int64(n)-1, size))
		resp, err := HTTP.Do(req)
		if err != nil {
			return err
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		if resp.StatusCode/100 != 2 {
			return apiErr(resp.StatusCode, body)
		}
		off += int64(n)
	}
	return nil
}

func escapePath(p string) string {
	parts := strings.Split(p, "/")
	for i, x := range parts {
		parts[i] = url.PathEscape(x)
	}
	return strings.Join(parts, "/")
}
