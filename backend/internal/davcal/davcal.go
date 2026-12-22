// Package davcal serves the accounts' calendars (CalDAV) and address books
// (CardDAV) to iPhone, Android (DAVx⁵) and Thunderbird, without another
// server to maintain. The protocol is github.com/emersion/go-webdav (MIT);
// this package is its storage: one file per object, as the client named it,
// under <dataDir>/dav/<account>/{calendar,contacts}/, written atomically
// under a per-account lock, with a content ETag.
//
// Paths: principal /caldav/<account>/ (and /carddav/<account>/), home set
// …/<account>/calendars/ (…/addressbooks/), the account's own collection
// "default", and for calendars the ones Handler.Calendars adds (shared
// calendars of the agenda app, stored in their own folders).
package davcal

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/emersion/go-ical"
	"github.com/emersion/go-vcard"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/caldav"
	"github.com/emersion/go-webdav/carddav"
)

// Limits of one account.
const (
	MaxObjectSize = 1 << 20
	MaxObjects    = 20000
	// MaxTotalSize bounds what one list/query loads and parses in memory:
	// MaxObjects × MaxObjectSize would otherwise be ~20 GB per request.
	MaxTotalSize = 128 << 20
	// MaxQueryRange bounds a calendar time-range: a daily RRULE over a
	// wider range expands into an unbounded occurrence list.
	MaxQueryRange = 10 * 365 * 24 * time.Hour
)

// Handler serves /caldav/..., /carddav/... (and the /.well-known/ redirects)
// with HTTP Basic authentication delegated to Auth.
type Handler struct {
	Dir  string // <dataDir>/dav
	Auth func(w http.ResponseWriter, r *http.Request) (user string, ok bool)
	// Calendars lists the calendars an account reaches besides its own
	// (the agenda app: shared calendars and more of its own); nil: none.
	Calendars func(user string) []Calendar
	// PersonalName is the display name of the account's own calendar.
	PersonalName string
}

type ctxUser struct{}

func userFrom(ctx context.Context) string {
	u, _ := ctx.Value(ctxUser{}).(string)
	return u
}

var accountRe = regexp.MustCompile(`^[A-Za-z0-9._@-]{1,64}$`)

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/.well-known/caldav":
		http.Redirect(w, r, "/caldav/", http.StatusMovedPermanently)
		return
	case "/.well-known/carddav":
		http.Redirect(w, r, "/carddav/", http.StatusMovedPermanently)
		return
	}
	user, ok := h.Auth(w, r)
	if !ok {
		return
	}
	if !accountRe.MatchString(user) || user == "." || user == ".." {
		http.Error(w, "unsupported account name", http.StatusForbidden)
		return
	}
	// Another account's tree: refused before the protocol layer.
	kind, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if owner, _, _ := strings.Cut(rest, "/"); owner != "" && owner != user {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.ContentLength > MaxObjectSize {
		http.Error(w, "object too large", http.StatusRequestEntityTooLarge)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, MaxObjectSize)
	// Some clients send their PROPFIND/REPORT XML without a Content-Type.
	if (r.Method == "PROPFIND" || r.Method == "REPORT") && r.Header.Get("Content-Type") == "" {
		r.Header.Set("Content-Type", "application/xml")
	}
	if err := h.migrate(user); err != nil {
		http.Error(w, "storage unavailable", http.StatusInternalServerError)
		return
	}
	r = r.WithContext(context.WithValue(r.Context(), ctxUser{}, user))
	switch kind {
	case "caldav":
		(&caldav.Handler{Backend: &calBackend{h}, Prefix: "/caldav"}).ServeHTTP(w, r)
	case "carddav":
		(&carddav.Handler{Backend: &cardBackend{h}, Prefix: "/carddav"}).ServeHTTP(w, r)
	case "principals":
		// 0.15.0-0.15.1 principal: send clients to the calendar one.
		http.Redirect(w, r, "/caldav/"+user+"/", http.StatusPermanentRedirect)
	default:
		http.NotFound(w, r)
	}
}

// locks serialises the writes of one collection folder, across handlers
// (CalDAV, CardDAV and the web app write the same files).
var locks sync.Map // folder -> *sync.Mutex

func lockDir(dir string) func() {
	m, _ := locks.LoadOrStore(filepath.Clean(dir), &sync.Mutex{})
	mu := m.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// Coll is one collection: a folder of objects (one file each) and, over
// CalDAV/CardDAV, its URL path.
type Coll struct {
	Path string // /caldav/<account>/calendars/<id>/ ("" outside DAV)
	Dir  string
	Ext  string // .ics | .vcf
}

// Calendar is a calendar an account reaches besides its own: shared with
// it, or one more of its own (the agenda app keeps them under its folder).
type Calendar struct {
	ID          string // [a-z0-9-], never "default"
	Name        string
	Description string
	Color       string // #rrggbb
	Dir         string
	ReadOnly    bool
}

var collIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// ValidCalendarID tells whether id can name a calendar collection.
func ValidCalendarID(id string) bool { return collIDRe.MatchString(id) && id != "default" }

// UserCalendar / UserContacts are the account's own collections.
func (h *Handler) UserCalendar(user string) Coll {
	return Coll{Path: "/caldav/" + user + "/calendars/default/", Dir: filepath.Join(h.Dir, user, "calendar"), Ext: ".ics"}
}
func (h *Handler) UserContacts(user string) Coll {
	return Coll{Path: "/carddav/" + user + "/addressbooks/default/", Dir: filepath.Join(h.Dir, user, "contacts"), Ext: ".vcf"}
}

// ExtraCalendar is the collection of a calendar listed by Handler.Calendars.
func ExtraCalendar(user string, c Calendar) Coll {
	return Coll{Path: "/caldav/" + user + "/calendars/" + c.ID + "/", Dir: c.Dir, Ext: ".ics"}
}

var nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@+=~-]{0,199}$`)

// ValidName tells whether name can name an object of a collection with ext.
func ValidName(name, ext string) bool {
	return nameRe.MatchString(name) && strings.HasSuffix(strings.ToLower(name), ext)
}

func (c Coll) fileOf(name string) (string, error) {
	if !ValidName(name, c.Ext) {
		return "", webdav.NewHTTPError(http.StatusNotFound, errors.New("no such object"))
	}
	return filepath.Join(c.Dir, name), nil
}

// ETag is the version tag of an object's content.
func ETag(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16])
}

func etagOf(b []byte) string { return ETag(b) }

// Object is one stored object.
type Object struct {
	Name string
	Mod  time.Time
	Data []byte
}

func (o Object) ETag() string { return ETag(o.Data) }

// Read returns one object.
func (c Coll) Read(name string) (Object, error) {
	f, err := c.fileOf(name)
	if err != nil {
		return Object{}, err
	}
	st, err := os.Lstat(f)
	if err != nil || !st.Mode().IsRegular() || st.Size() > MaxObjectSize {
		return Object{}, webdav.NewHTTPError(http.StatusNotFound, errors.New("no such object"))
	}
	b, err := os.ReadFile(f)
	if err != nil {
		return Object{}, err
	}
	return Object{Name: name, Mod: st.ModTime(), Data: b}, nil
}

// List returns every object, by name, within MaxTotalSize.
func (c Coll) List() ([]Object, error) {
	ents, err := os.ReadDir(c.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var out []Object
	var total int64
	for _, e := range ents {
		if !e.Type().IsRegular() || !ValidName(e.Name(), c.Ext) {
			continue
		}
		if fi, err := e.Info(); err == nil {
			total += fi.Size()
			if total > MaxTotalSize {
				return nil, webdav.NewHTTPError(http.StatusInsufficientStorage, errors.New("collection too large to list"))
			}
		}
		if o, err := c.Read(e.Name()); err == nil {
			out = append(out, o)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Stamp is a cheap version of the collection's content: it changes when an
// object is added, replaced (written through a rename) or removed.
func (c Coll) Stamp() string {
	st, err := os.Stat(c.Dir)
	if err != nil {
		return ""
	}
	// The folder's time alone is too coarse (a few ms): each file's
	// identity (a write replaces the inode), size and time too.
	ents, err := os.ReadDir(c.Dir)
	if err != nil {
		return ""
	}
	h := sha256.New()
	fmt.Fprint(h, st.ModTime().UnixNano())
	for _, e := range ents {
		fi, err := e.Info()
		if err != nil {
			continue
		}
		var ino uint64
		if sys, ok := fi.Sys().(*syscall.Stat_t); ok {
			ino = sys.Ino
		}
		fmt.Fprint(h, "\x00", e.Name(), ino, fi.Size(), fi.ModTime().UnixNano())
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Errors of the conditional writes.
var (
	ErrExists    = webdav.NewHTTPError(http.StatusPreconditionFailed, errors.New("the object exists"))
	ErrMissing   = webdav.NewHTTPError(http.StatusPreconditionFailed, errors.New("the object does not exist"))
	ErrChanged   = webdav.NewHTTPError(http.StatusPreconditionFailed, errors.New("the object changed"))
	ErrTooMany   = webdav.NewHTTPError(http.StatusInsufficientStorage, errors.New("too many objects"))
	ErrTooLarge  = webdav.NewHTTPError(http.StatusRequestEntityTooLarge, errors.New("object too large"))
	ErrForbidden = webdav.NewHTTPError(http.StatusForbidden, errors.New("read-only calendar"))
)

// Put writes data as name after checking the conditions, under the
// folder's lock, through a temporary file renamed in place.
func (c Coll) Put(name string, data []byte, ifMatch, ifNoneMatch webdav.ConditionalMatch) (Object, error) {
	if len(data) > MaxObjectSize {
		return Object{}, ErrTooLarge
	}
	f, err := c.fileOf(name)
	if err != nil {
		return Object{}, webdav.NewHTTPError(http.StatusForbidden, errors.New("objects go in the collection, named <name>"+c.Ext))
	}
	defer lockDir(c.Dir)()
	cur, err := os.ReadFile(f)
	exists := err == nil
	if ifNoneMatch.IsSet() && exists {
		if ok, _ := ifNoneMatch.MatchETag(etagOf(cur)); ok || ifNoneMatch.IsWildcard() {
			return Object{}, ErrExists
		}
	}
	if ifMatch.IsSet() {
		if !exists {
			return Object{}, ErrMissing
		}
		if ok, _ := ifMatch.MatchETag(etagOf(cur)); !ok && !ifMatch.IsWildcard() {
			return Object{}, ErrChanged
		}
	}
	if !exists {
		if ents, _ := os.ReadDir(c.Dir); len(ents) >= MaxObjects {
			return Object{}, ErrTooMany
		}
	}
	if err := writeAtomic(f, data); err != nil {
		return Object{}, err
	}
	st, _ := os.Stat(f)
	return Object{Name: name, Mod: st.ModTime(), Data: data}, nil
}

// Delete removes an object (ifMatch: only at that version).
func (c Coll) Delete(name string, ifMatch webdav.ConditionalMatch) error {
	f, err := c.fileOf(name)
	if err != nil {
		return err
	}
	defer lockDir(c.Dir)()
	if ifMatch.IsSet() && !ifMatch.IsWildcard() {
		cur, err := os.ReadFile(f)
		if err != nil {
			return ErrMissing
		}
		if ok, _ := ifMatch.MatchETag(etagOf(cur)); !ok {
			return ErrChanged
		}
	}
	if err := os.Remove(f); errors.Is(err, os.ErrNotExist) {
		return webdav.NewHTTPError(http.StatusNotFound, err)
	} else if err != nil {
		return err
	}
	return nil
}

// Match is a condition on an object's ETag ("" = none).
func Match(etag string) webdav.ConditionalMatch {
	if etag == "" {
		return ""
	}
	return webdav.ConditionalMatch(`"` + strings.Trim(etag, `"`) + `"`)
}

// Any is the If-None-Match: * condition (create only).
const Any = webdav.ConditionalMatch("*")

func writeAtomic(f string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(f), ".put-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	if werr == nil {
		werr = tmp.Sync()
	}
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), f)
	}
	if werr != nil {
		_ = os.Remove(tmp.Name())
	}
	return werr
}

// splitPath cuts an object URL path into its collection path and name.
func splitPath(p string) (coll, name string) {
	coll, name = path.Split(p)
	return coll, name
}

// ---- CalDAV ----

type calBackend struct{ h *Handler }

func (b *calBackend) principal(u string) string { return "/caldav/" + u + "/" }

func (b *calBackend) CurrentUserPrincipal(ctx context.Context) (string, error) {
	return b.principal(userFrom(ctx)), nil
}
func (b *calBackend) CalendarHomeSetPath(ctx context.Context) (string, error) {
	return b.principal(userFrom(ctx)) + "calendars/", nil
}

type calColl struct {
	Coll
	cal caldav.Calendar
}

// colls are the calendars of the account: its own, then the others.
func (b *calBackend) colls(user string) []calColl {
	own := b.h.UserCalendar(user)
	name := b.h.PersonalName
	if name == "" {
		name = "StrataOS"
	}
	out := []calColl{{own, caldav.Calendar{Path: own.Path, Name: name, Description: "Calendar of " + user,
		MaxResourceSize: MaxObjectSize, SupportedComponentSet: []string{ical.CompEvent, ical.CompToDo}}}}
	if b.h.Calendars != nil {
		for _, c := range b.h.Calendars(user) {
			if !ValidCalendarID(c.ID) || c.Dir == "" {
				continue
			}
			cc := ExtraCalendar(user, c)
			out = append(out, calColl{cc, caldav.Calendar{Path: cc.Path, Name: c.Name, Description: c.Description, Color: c.Color,
				ReadOnly: c.ReadOnly, MaxResourceSize: MaxObjectSize, SupportedComponentSet: []string{ical.CompEvent, ical.CompToDo}}})
		}
	}
	return out
}

func (b *calBackend) coll(user, p string) (calColl, error) {
	p = strings.TrimSuffix(p, "/") + "/"
	for _, c := range b.colls(user) {
		if c.Path == p {
			return c, nil
		}
	}
	return calColl{}, webdav.NewHTTPError(http.StatusNotFound, errors.New("no such collection"))
}

// object resolves an object path to its collection and name.
func (b *calBackend) object(user, p string) (calColl, string, error) {
	dir, name := splitPath(p)
	c, err := b.coll(user, dir)
	if err != nil {
		return c, "", webdav.NewHTTPError(http.StatusNotFound, errors.New("no such object"))
	}
	return c, name, nil
}

func (b *calBackend) CreateCalendar(ctx context.Context, c *caldav.Calendar) error {
	return webdav.NewHTTPError(http.StatusForbidden, errors.New("calendars are created in the agenda of the web interface"))
}
func (b *calBackend) ListCalendars(ctx context.Context) ([]caldav.Calendar, error) {
	var out []caldav.Calendar
	for _, c := range b.colls(userFrom(ctx)) {
		out = append(out, c.cal)
	}
	return out, nil
}
func (b *calBackend) GetCalendar(ctx context.Context, p string) (*caldav.Calendar, error) {
	c, err := b.coll(userFrom(ctx), p)
	if err != nil {
		return nil, err
	}
	return &c.cal, nil
}

func toCal(p string, o Object) (caldav.CalendarObject, error) {
	cal, err := ical.NewDecoder(bytes.NewReader(o.Data)).Decode()
	if err != nil {
		return caldav.CalendarObject{}, err
	}
	return caldav.CalendarObject{Path: p, ModTime: o.Mod, ContentLength: int64(len(o.Data)), ETag: etagOf(o.Data), Data: cal}, nil
}

func (b *calBackend) GetCalendarObject(ctx context.Context, p string, req *caldav.CalendarCompRequest) (*caldav.CalendarObject, error) {
	c, name, err := b.object(userFrom(ctx), p)
	if err != nil {
		return nil, err
	}
	o, err := c.Read(name)
	if err != nil {
		return nil, err
	}
	co, err := toCal(p, o)
	return &co, err
}
func (b *calBackend) ListCalendarObjects(ctx context.Context, p string, req *caldav.CalendarCompRequest) ([]caldav.CalendarObject, error) {
	c, err := b.coll(userFrom(ctx), p)
	if err != nil {
		return nil, err
	}
	objs, err := c.List()
	if err != nil {
		return nil, err
	}
	out := make([]caldav.CalendarObject, 0, len(objs))
	for _, o := range objs {
		if co, err := toCal(c.Path+o.Name, o); err == nil {
			out = append(out, co)
		}
	}
	return out, nil
}
func validRange(start, end time.Time) bool {
	return start.IsZero() || end.IsZero() || (end.After(start) && end.Sub(start) <= MaxQueryRange)
}

func validCompFilter(f caldav.CompFilter) bool {
	if !validRange(f.Start, f.End) {
		return false
	}
	for _, pf := range f.Props {
		if !validRange(pf.Start, pf.End) {
			return false
		}
	}
	for _, c := range f.Comps {
		if !validCompFilter(c) {
			return false
		}
	}
	return true
}

func (b *calBackend) QueryCalendarObjects(ctx context.Context, p string, q *caldav.CalendarQuery) ([]caldav.CalendarObject, error) {
	if !validCompFilter(q.CompFilter) {
		return nil, webdav.NewHTTPError(http.StatusBadRequest, errors.New("time range too large"))
	}
	all, err := b.ListCalendarObjects(ctx, p, &q.CompRequest)
	if err != nil {
		return nil, err
	}
	return caldav.Filter(q, all)
}
func (b *calBackend) PutCalendarObject(ctx context.Context, p string, cal *ical.Calendar, opts *caldav.PutCalendarObjectOptions) (*caldav.CalendarObject, error) {
	c, name, err := b.object(userFrom(ctx), p)
	if err != nil {
		return nil, webdav.NewHTTPError(http.StatusForbidden, errors.New("objects go in a calendar, named <name>.ics"))
	}
	if c.cal.ReadOnly {
		return nil, ErrForbidden
	}
	var buf bytes.Buffer
	if err := ical.NewEncoder(&buf).Encode(cal); err != nil {
		return nil, webdav.NewHTTPError(http.StatusBadRequest, err)
	}
	o, err := c.Put(name, buf.Bytes(), opts.IfMatch, opts.IfNoneMatch)
	if err != nil {
		return nil, err
	}
	co, err := toCal(p, o)
	return &co, err
}
func (b *calBackend) DeleteCalendarObject(ctx context.Context, p string) error {
	c, name, err := b.object(userFrom(ctx), p)
	if err != nil {
		return err
	}
	if c.cal.ReadOnly {
		return ErrForbidden
	}
	return c.Delete(name, "")
}

// ---- CardDAV ----

type cardBackend struct{ h *Handler }

func (b *cardBackend) principal(u string) string { return "/carddav/" + u + "/" }

func (b *cardBackend) CurrentUserPrincipal(ctx context.Context) (string, error) {
	return b.principal(userFrom(ctx)), nil
}
func (b *cardBackend) AddressBookHomeSetPath(ctx context.Context) (string, error) {
	return b.principal(userFrom(ctx)) + "addressbooks/", nil
}
func (b *cardBackend) book(user string) carddav.AddressBook {
	return carddav.AddressBook{Path: b.h.UserContacts(user).Path, Name: "StrataOS", Description: "Contacts of " + user, MaxResourceSize: MaxObjectSize,
		SupportedAddressData: []carddav.AddressDataType{{ContentType: vcard.MIMEType, Version: "3.0"}, {ContentType: vcard.MIMEType, Version: "4.0"}}}
}
func (b *cardBackend) coll(user, p string) (Coll, error) {
	c := b.h.UserContacts(user)
	if strings.TrimSuffix(p, "/")+"/" != c.Path {
		return Coll{}, webdav.NewHTTPError(http.StatusNotFound, errors.New("no such collection"))
	}
	return c, nil
}
func (b *cardBackend) object(user, p string) (Coll, string, error) {
	dir, name := splitPath(p)
	c, err := b.coll(user, dir)
	if err != nil {
		return c, "", webdav.NewHTTPError(http.StatusNotFound, errors.New("no such object"))
	}
	return c, name, nil
}
func (b *cardBackend) ListAddressBooks(ctx context.Context) ([]carddav.AddressBook, error) {
	return []carddav.AddressBook{b.book(userFrom(ctx))}, nil
}
func (b *cardBackend) GetAddressBook(ctx context.Context, p string) (*carddav.AddressBook, error) {
	u := userFrom(ctx)
	if _, err := b.coll(u, p); err != nil {
		return nil, err
	}
	a := b.book(u)
	return &a, nil
}
func (b *cardBackend) CreateAddressBook(ctx context.Context, a *carddav.AddressBook) error {
	return webdav.NewHTTPError(http.StatusForbidden, errors.New("one address book per account"))
}
func (b *cardBackend) DeleteAddressBook(ctx context.Context, p string) error {
	return webdav.NewHTTPError(http.StatusForbidden, errors.New("the address book cannot be deleted"))
}

func toCard(p string, o Object) (carddav.AddressObject, error) {
	c, err := vcard.NewDecoder(bytes.NewReader(o.Data)).Decode()
	if err != nil {
		return carddav.AddressObject{}, err
	}
	return carddav.AddressObject{Path: p, ModTime: o.Mod, ContentLength: int64(len(o.Data)), ETag: etagOf(o.Data), Card: c}, nil
}

func (b *cardBackend) GetAddressObject(ctx context.Context, p string, req *carddav.AddressDataRequest) (*carddav.AddressObject, error) {
	c, name, err := b.object(userFrom(ctx), p)
	if err != nil {
		return nil, err
	}
	o, err := c.Read(name)
	if err != nil {
		return nil, err
	}
	ao, err := toCard(p, o)
	return &ao, err
}
func (b *cardBackend) ListAddressObjects(ctx context.Context, p string, req *carddav.AddressDataRequest) ([]carddav.AddressObject, error) {
	c, err := b.coll(userFrom(ctx), p)
	if err != nil {
		return nil, err
	}
	objs, err := c.List()
	if err != nil {
		return nil, err
	}
	out := make([]carddav.AddressObject, 0, len(objs))
	for _, o := range objs {
		if ao, err := toCard(c.Path+o.Name, o); err == nil {
			out = append(out, ao)
		}
	}
	return out, nil
}
func (b *cardBackend) QueryAddressObjects(ctx context.Context, p string, q *carddav.AddressBookQuery) ([]carddav.AddressObject, error) {
	all, err := b.ListAddressObjects(ctx, p, &q.DataRequest)
	if err != nil {
		return nil, err
	}
	if len(q.PropFilters) == 0 {
		// No filter: every card ("anyof" over nothing would match none).
		q2 := *q
		q2.FilterTest = carddav.FilterAllOf
		q = &q2
	}
	return carddav.Filter(q, all)
}
func (b *cardBackend) PutAddressObject(ctx context.Context, p string, card vcard.Card, opts *carddav.PutAddressObjectOptions) (*carddav.AddressObject, error) {
	c, name, err := b.object(userFrom(ctx), p)
	if err != nil {
		return nil, webdav.NewHTTPError(http.StatusForbidden, errors.New("objects go in the default collection, named <name>.vcf"))
	}
	var buf bytes.Buffer
	if err := vcard.NewEncoder(&buf).Encode(card); err != nil {
		return nil, webdav.NewHTTPError(http.StatusBadRequest, err)
	}
	o, err := c.Put(name, buf.Bytes(), opts.IfMatch, opts.IfNoneMatch)
	if err != nil {
		return nil, err
	}
	ao, err := toCard(p, o)
	return &ao, err
}
func (b *cardBackend) DeleteAddressObject(ctx context.Context, p string) error {
	c, name, err := b.object(userFrom(ctx), p)
	if err != nil {
		return err
	}
	return c.Delete(name, "")
}

// ---- Migration of the 0.15.0-0.15.1 single files ----

// migrate splits the old calendar.ics / addressbook.vcf of an account (one
// file of bare objects) into one object per file, once.
func (h *Handler) migrate(user string) error {
	for _, m := range []struct {
		old, obj string
		c        Coll
	}{{"calendar.ics", "VEVENT", h.UserCalendar(user)}, {"addressbook.vcf", "VCARD", h.UserContacts(user)}} {
		if err := migrateOne(filepath.Join(h.Dir, user, m.old), m.obj, m.c); err != nil {
			return err
		}
	}
	return nil
}

func migrateOne(oldPath, obj string, c Coll) error {
	if fi, err := os.Lstat(oldPath); err != nil || !fi.Mode().IsRegular() || fi.Size() > MaxTotalSize {
		return nil
	}
	defer lockDir(c.Dir)()
	data, err := os.ReadFile(oldPath)
	if err != nil {
		return nil // another request migrated it meanwhile
	}
	objs := blocks(string(data), obj)
	if obj == "VEVENT" {
		objs = append(objs, blocks(string(data), "VTODO")...)
	}
	for i, b := range objs {
		name := sanitize(uidOf(b))
		if name == "" {
			name = fmt.Sprintf("migrated-%d", i)
		}
		body := strings.ReplaceAll(strings.TrimRight(b, "\n"), "\r", "")
		body = strings.ReplaceAll(body, "\n", "\r\n") + "\r\n"
		if obj != "VCARD" {
			body = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//StrataOS//CalDAV//EN\r\n" + body + "END:VCALENDAR\r\n"
		}
		f := filepath.Join(c.Dir, name+c.Ext)
		if _, err := os.Stat(f); err == nil {
			continue
		}
		if err := writeAtomic(f, []byte(body)); err != nil {
			return err
		}
	}
	return os.Rename(oldPath, oldPath+".migrated")
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._@+=~-]`)

func sanitize(uid string) string {
	s := strings.TrimLeft(unsafeName.ReplaceAllString(uid, "_"), "._-~+=@")
	if len(s) > 150 {
		s = s[:150]
	}
	return s
}

var uidRe = regexp.MustCompile(`(?mi)^UID:([^\r\n]+)`)

// blocks splits a file into its objects (VEVENT, VTODO, VCARD...).
func blocks(data, obj string) []string {
	var out []string
	var cur []string
	in := false
	for _, l := range strings.Split(data, "\n") {
		up := strings.ToUpper(strings.TrimRight(l, "\r"))
		if up == "BEGIN:"+obj {
			in, cur = true, []string{l}
			continue
		}
		if in {
			cur = append(cur, l)
			if up == "END:"+obj {
				out = append(out, strings.Join(cur, "\n"))
				in = false
			}
		}
	}
	return out
}

func uidOf(block string) string {
	if m := uidRe.FindStringSubmatch(block); m != nil {
		return strings.TrimSpace(m[1])
	}
	return ""
}

// Status is the HTTP status of an error of this package or of go-webdav
// (whose error type is internal: its text starts with the code), or 0.
func Status(err error) int {
	if err == nil {
		return 0
	}
	var code int
	if _, e := fmt.Sscanf(err.Error(), "%d ", &code); e != nil || code < 400 || code > 599 {
		return 0
	}
	return code
}
