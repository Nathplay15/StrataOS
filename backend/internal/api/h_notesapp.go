package api

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"strataos/internal/accounts"
	"strataos/internal/notes"
	"strataos/internal/store"
)

// The Notes app: family notes in Markdown (internal/notes), private or
// shared with people or groups, kept in <data dir>/notes. Every route checks
// that the caller may read (or change) the note; another account's private
// note answers "not found".

// appsOff lists the built-in apps turned off by an administrator (ids of the
// interface), for GET /api/ui (Lists keeps its own store: added there).
func appsOff(st *store.State) []string {
	out := []string{}
	if st.NotesApp.Off {
		out = append(out, "notes")
	}
	if st.RecipesApp.Off {
		out = append(out, "recipes")
	}
	return out
}

// notesStores: the notes of each data folder, opened once (a package value
// rather than a Server field: tests make many servers).
var notesStores sync.Map // data dir → *notesHolder

type notesHolder struct {
	once sync.Once
	db   *notes.Store
	err  error
}

func (s *Server) notesDB() (*notes.Store, error) {
	v, _ := notesStores.LoadOrStore(s.dataDir, &notesHolder{})
	h := v.(*notesHolder)
	h.once.Do(func() {
		h.db, h.err = notes.Open(filepath.Join(s.dataDir, "notes"))
		if h.db != nil {
			h.db.Keep = func() int {
				var k int
				s.store.Read(func(st *store.State) { k = st.NotesApp.Versions })
				return k
			}
		}
	})
	return h.db, h.err
}

// notesGroupsOf returns the groups of an account (a variable for tests).
var notesGroupsOf = accounts.AllGroupNames

// notesUserGone forgets the notes of a deleted account.
func (s *Server) notesUserGone(name string) {
	if db, err := s.notesDB(); err == nil {
		db.ForgetUser(name)
	}
}

const (
	notesDefaultQuotaMB = 1024
	notesDefaultFileMB  = 25
)

func notesLimits(st *store.State) (quota, file int64) {
	q, f := st.NotesApp.QuotaMB, st.NotesApp.FileMB
	if q <= 0 {
		q = notesDefaultQuotaMB
	}
	if f <= 0 {
		f = notesDefaultFileMB
	}
	return int64(q) << 20, int64(f) << 20
}

// notesCtx checks that the app is on and returns the store and the caller.
func (s *Server) notesCtx(r *http.Request) (*notes.Store, notes.Who, error) {
	off := false
	s.store.Read(func(st *store.State) { off = st.NotesApp.Off })
	if off {
		return nil, notes.Who{}, &Error{Status: http.StatusForbidden, Msg: "The Notes app is turned off by the administrator."}
	}
	db, err := s.notesDB()
	if err != nil {
		return nil, notes.Who{}, err
	}
	me := userOf(r)
	return db, notes.Who{User: me, Groups: notesGroupsOf(me)}, nil
}

// notesQuota checks the space left to the owner of a note.
func (s *Server) notesQuota(db *notes.Store, owner string) func(int64) error {
	return func(add int64) error {
		var limit int64
		s.store.Read(func(st *store.State) { limit, _ = notesLimits(st) })
		if db.Usage(owner)+add > limit {
			return notes.ErrQuota
		}
		return nil
	}
}

// notesErr turns the errors of the notes store into API errors.
func notesErr(err error) error {
	var ve *notes.ValidationError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ve):
		return badRequest(ve.Msg)
	case errors.Is(err, notes.ErrNotFound):
		return notFound(err.Error())
	case errors.Is(err, notes.ErrReadOnly), errors.Is(err, notes.ErrOwner):
		return &Error{Status: http.StatusForbidden, Msg: err.Error()}
	case errors.Is(err, notes.ErrConflict):
		return &Error{Status: http.StatusConflict, Msg: "This note was changed meanwhile (on another device or by someone else). Reload it to see the changes."}
	case errors.Is(err, notes.ErrQuota):
		return &Error{Status: http.StatusRequestEntityTooLarge, Msg: "No more space for notes on this account: delete attachments or old notes, or ask an administrator for more."}
	case errors.Is(err, notes.ErrTooMany):
		return badRequest(err.Error())
	}
	return err
}

// noteSummary is a note in the list.
type noteSummary struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Excerpt   string    `json:"excerpt"`
	Folder    string    `json:"folder"`
	Tags      []string  `json:"tags"`
	Owner     string    `json:"owner"`
	Mine      bool      `json:"mine"`
	Pinned    bool      `json:"pinned"`
	Shared    bool      `json:"shared"`
	CanEdit   bool      `json:"canEdit"`
	Files     int       `json:"files"`
	Tasks     int       `json:"tasks"`
	TasksDone int       `json:"tasksDone"`
	Updated   time.Time `json:"updated"`
	UpdatedBy string    `json:"updatedBy"`
}

// noteView is a whole note.
type noteView struct {
	noteSummary
	Body    string             `json:"body"`
	Rev     int                `json:"rev"`
	Created time.Time          `json:"created"`
	Share   notes.Share        `json:"share"`
	Attach  []notes.Attachment `json:"attachments"`
}

// excerpt is the start of the text, without Markdown marks.
func excerpt(body string) string {
	var b strings.Builder
	for _, l := range strings.Split(body, "\n") {
		l = strings.TrimSpace(l)
		l = strings.TrimLeft(l, "#>-*+ ")
		l = strings.TrimPrefix(l, "[ ] ")
		l = strings.TrimPrefix(l, "[x] ")
		l = strings.NewReplacer("**", "", "__", "", "~~", "", "`", "").Replace(l)
		if strings.HasPrefix(l, "![") || l == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString(" · ")
		}
		b.WriteString(l)
		if b.Len() > 200 {
			break
		}
	}
	e := b.String()
	if utf8.RuneCountInString(e) > 160 {
		e = string([]rune(e)[:160]) + "…"
	}
	return e
}

// countTasks counts the checkboxes of a note (- [ ] / - [x]).
func countTasks(body string) (all, done int) {
	for _, l := range strings.Split(body, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || !strings.ContainsRune("-*+", rune(l[0])) {
			continue
		}
		l = strings.TrimSpace(l[1:])
		switch {
		case strings.HasPrefix(l, "[ ]"):
			all++
		case strings.HasPrefix(l, "[x]"), strings.HasPrefix(l, "[X]"):
			all++
			done++
		}
	}
	return
}

func summarize(n *notes.Note, w notes.Who) noteSummary {
	all, done := countTasks(n.Body)
	return noteSummary{
		ID: n.ID, Title: n.Title, Excerpt: excerpt(n.Body), Folder: n.Folder, Tags: nonNil(n.Tags), Owner: n.Owner,
		Mine: n.Owns(w), Pinned: slices.Contains(n.PinnedBy, w.User), Shared: n.Shared(), CanEdit: n.CanEdit(w),
		Files: len(n.Files), Tasks: all, TasksDone: done, Updated: n.Updated, UpdatedBy: n.UpdatedBy,
	}
}

func viewNote(n *notes.Note, w notes.Who) noteView {
	v := noteView{noteSummary: summarize(n, w), Body: n.Body, Rev: n.Rev, Created: n.Created, Attach: nonNil(n.Files)}
	// Who else has it is the owner's business.
	if n.Owns(w) {
		v.Share = n.Share
	}
	v.Share.Users, v.Share.Groups = nonNil(v.Share.Users), nonNil(v.Share.Groups)
	return v
}

// noteInput is the body of POST and PUT /api/notes….
type noteInput struct {
	Rev    int       `json:"rev"`
	Title  *string   `json:"title"`
	Body   *string   `json:"body"`
	Folder *string   `json:"folder"`
	Tags   *[]string `json:"tags"`
}

func (in noteInput) input() notes.Input {
	return notes.Input{Title: in.Title, Body: in.Body, Folder: in.Folder, Tags: in.Tags}
}

// notesBody limits a JSON body (a note is at most 1 MB of text).
func notesBody(r *http.Request) {
	r.Body = http.MaxBytesReader(nil, r.Body, notes.MaxBody+64<<10)
}

// imageTypes are the attachments shown inline (never SVG: it can hold scripts).
var imageTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

func (s *Server) notesAppRoutes() {
	s.user("GET /api/notes", func(r *http.Request) (any, error) {
		db, w, err := s.notesCtx(r)
		if err != nil {
			return nil, err
		}
		q := r.URL.Query()
		list := db.Search(w, q.Get("q"))
		folder, tag := q.Get("folder"), q.Get("tag")
		out := []noteSummary{}
		for i := range list {
			n := &list[i]
			if folder != "" && (!n.Owns(w) || n.Folder != folder) {
				continue
			}
			if tag != "" && !slices.ContainsFunc(n.Tags, func(t string) bool { return strings.EqualFold(t, tag) }) {
				continue
			}
			out = append(out, summarize(n, w))
		}
		var limit int64
		s.store.Read(func(st *store.State) { limit, _ = notesLimits(st) })
		return map[string]any{
			"notes": out, "folders": db.Folders(w), "tags": db.Tags(w),
			"space": map[string]int64{"used": db.Usage(w.User), "limit": limit},
		}, nil
	})

	s.user("POST /api/notes", func(r *http.Request) (any, error) {
		db, w, err := s.notesCtx(r)
		if err != nil {
			return nil, err
		}
		notesBody(r)
		var in noteInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		n, err := db.Create(w, in.input(), s.notesQuota(db, w.User))
		if err != nil {
			return nil, notesErr(err)
		}
		return viewNote(&n, w), nil
	})

	s.user("GET /api/notes/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.notesCtx(r)
		if err != nil {
			return nil, err
		}
		n, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, notesErr(err)
		}
		return viewNote(&n, w), nil
	})

	// Saves the editor's changes; rev is the revision it started from (a
	// note changed meanwhile answers 409 and is not overwritten).
	s.user("PUT /api/notes/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.notesCtx(r)
		if err != nil {
			return nil, err
		}
		notesBody(r)
		var in noteInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		cur, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, notesErr(err)
		}
		n, err := db.Update(w, cur.ID, in.Rev, in.input(), s.notesQuota(db, cur.Owner))
		if err != nil {
			return nil, notesErr(err)
		}
		return viewNote(&n, w), nil
	})

	s.user("DELETE /api/notes/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.notesCtx(r)
		if err != nil {
			return nil, err
		}
		n, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, notesErr(err)
		}
		if err := db.Delete(w, n.ID); err != nil {
			return nil, notesErr(err)
		}
		s.audit(r, "notes", "Deleted the note "+strconv.Quote(n.Title))
		return nil, nil
	})

	s.user("PUT /api/notes/{id}/pin", func(r *http.Request) (any, error) {
		db, w, err := s.notesCtx(r)
		if err != nil {
			return nil, err
		}
		var req struct {
			Pinned bool `json:"pinned"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		n, err := db.Pin(w, r.PathValue("id"), req.Pinned)
		if err != nil {
			return nil, notesErr(err)
		}
		return viewNote(&n, w), nil
	})

	// Shares with accounts and groups (replaces the list; empty: private).
	s.user("PUT /api/notes/{id}/share", func(r *http.Request) (any, error) {
		db, w, err := s.notesCtx(r)
		if err != nil {
			return nil, err
		}
		var req notes.Share
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if _, err := db.Get(w, r.PathValue("id")); err != nil {
			return nil, notesErr(err)
		}
		users, err := s.usersExist(req.Users)
		if err != nil {
			return nil, err
		}
		if len(req.Groups) > notes.MaxShare {
			return nil, badRequest("too many groups")
		}
		known := map[string]bool{}
		for _, g := range notesGroups() {
			known[g] = true
		}
		for _, g := range req.Groups {
			if g = strings.TrimSpace(g); g != "" && !known[g] {
				return nil, badRequest("unknown group: " + g)
			}
		}
		n, err := db.SetShare(w, r.PathValue("id"), notes.Share{Users: users, Groups: req.Groups, Edit: req.Edit})
		if err != nil {
			return nil, notesErr(err)
		}
		who := append(slices.Clone(n.Share.Users), prefixed("@", n.Share.Groups)...)
		mode := "read only"
		if n.Share.Edit {
			mode = "can edit"
		}
		if len(who) == 0 {
			s.audit(r, "notes", "Note "+strconv.Quote(n.Title)+" made private")
		} else {
			s.audit(r, "notes", fmt.Sprintf("Note %q shared with %s (%s)", n.Title, strings.Join(who, ", "), mode))
		}
		return viewNote(&n, w), nil
	})

	// Who a note can be shared with: the accounts (but the caller) and the groups.
	s.user("GET /api/notes/people", func(r *http.Request) (any, error) {
		if _, _, err := s.notesCtx(r); err != nil {
			return nil, err
		}
		me := userOf(r)
		users := []string{}
		s.store.Read(func(st *store.State) {
			for _, u := range st.Users {
				if u.Username != me && !u.Disabled {
					users = append(users, u.Username)
				}
			}
		})
		slices.Sort(users)
		return map[string][]string{"users": users, "groups": nonNil(notesGroups())}, nil
	})

	s.user("GET /api/notes/{id}/versions", func(r *http.Request) (any, error) {
		db, w, err := s.notesCtx(r)
		if err != nil {
			return nil, err
		}
		vs, err := db.Versions(w, r.PathValue("id"))
		if err != nil {
			return nil, notesErr(err)
		}
		return vs, nil
	})

	s.user("GET /api/notes/{id}/versions/{rev}", func(r *http.Request) (any, error) {
		db, w, err := s.notesCtx(r)
		if err != nil {
			return nil, err
		}
		rev, _ := strconv.Atoi(r.PathValue("rev"))
		v, err := db.Version(w, r.PathValue("id"), rev)
		if err != nil {
			return nil, notesErr(err)
		}
		return v, nil
	})

	s.user("POST /api/notes/{id}/versions/{rev}/restore", func(r *http.Request) (any, error) {
		db, w, err := s.notesCtx(r)
		if err != nil {
			return nil, err
		}
		rev, _ := strconv.Atoi(r.PathValue("rev"))
		n, err := db.Restore(w, r.PathValue("id"), rev)
		if err != nil {
			return nil, notesErr(err)
		}
		return viewNote(&n, w), nil
	})

	s.user("DELETE /api/notes/{id}/files/{fid}", func(r *http.Request) (any, error) {
		db, w, err := s.notesCtx(r)
		if err != nil {
			return nil, err
		}
		return nil, notesErr(db.RemoveFile(w, r.PathValue("id"), r.PathValue("fid")))
	})

	// Raw body = the file; ?name= its name.
	s.record("POST /api/notes/{id}/files", "user")
	s.userRaw("POST /api/notes/{id}/files", func(w http.ResponseWriter, r *http.Request) {
		db, who, err := s.notesCtx(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		n, err := db.Get(who, r.PathValue("id"))
		if err != nil {
			writeErr(w, notesErr(err))
			return
		}
		var max int64
		s.store.Read(func(st *store.State) { _, max = notesLimits(st) })
		if r.ContentLength > max {
			writeErr(w, &Error{Status: http.StatusRequestEntityTooLarge, Msg: fmt.Sprintf("the file is too large (%d MB at most)", max>>20)})
			return
		}
		// The type comes from the content, never from the browser.
		head := make([]byte, 512)
		k, _ := io.ReadFull(r.Body, head)
		ctype := http.DetectContentType(head[:k])
		ctype, _, _ = strings.Cut(ctype, ";")
		body := io.MultiReader(strings.NewReader(string(head[:k])), r.Body)
		a, err := db.AddFile(who, n.ID, r.URL.Query().Get("name"), ctype, body, max, s.notesQuota(db, n.Owner))
		if err != nil {
			writeErr(w, notesErr(err))
			return
		}
		writeJSON(w, http.StatusOK, a)
	})

	s.record("GET /api/notes/{id}/files/{fid}", "user")
	s.userRaw("GET /api/notes/{id}/files/{fid}", func(w http.ResponseWriter, r *http.Request) {
		db, who, err := s.notesCtx(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		f, a, err := db.OpenFile(who, r.PathValue("id"), r.PathValue("fid"))
		if err != nil {
			writeErr(w, notesErr(err))
			return
		}
		defer f.Close()
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'unsafe-inline'; sandbox")
		h.Set("Cache-Control", "private, max-age=3600")
		disp := "attachment"
		if imageTypes[a.Type] || (a.Type == "application/pdf" && r.URL.Query().Get("download") == "") {
			disp = "inline"
		}
		if r.URL.Query().Get("download") != "" {
			disp = "attachment"
		}
		h.Set("Content-Disposition", disp+"; filename*=UTF-8''"+url.PathEscape(a.Name))
		ct := a.Type
		if ct == "" || (!imageTypes[ct] && ct != "application/pdf") {
			ct = "application/octet-stream"
		}
		h.Set("Content-Type", ct)
		http.ServeContent(w, r, "", a.Added, f)
	})

	// The note as a Markdown file.
	s.record("GET /api/notes/{id}/export.md", "user")
	s.userRaw("GET /api/notes/{id}/export.md", func(w http.ResponseWriter, r *http.Request) {
		db, who, err := s.notesCtx(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		n, err := db.Get(who, r.PathValue("id"))
		if err != nil {
			writeErr(w, notesErr(err))
			return
		}
		name := notes.CleanFileName(strings.NewReplacer("/", "-", ":", "-").Replace(n.Title))
		if n.Title == "" {
			name = "note"
		}
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(name+".md"))
		_, _ = io.WriteString(w, notesMarkdown(&n))
	})

	s.admin("GET /api/notes/settings", func(r *http.Request) (any, error) {
		return s.notesSettings(), nil
	})

	s.admin("PUT /api/notes/settings", func(r *http.Request) (any, error) {
		var req store.NotesApp
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.Versions < 0 || req.Versions > 200 || req.QuotaMB < 0 || req.QuotaMB > 1<<20 || req.FileMB < 0 || req.FileMB > 1024 {
			return nil, badRequest("invalid value")
		}
		if err := s.store.Update(func(st *store.State) error { st.NotesApp = req; return nil }); err != nil {
			return nil, err
		}
		if req.Off {
			s.audit(r, "notes", "Notes app turned off")
		} else {
			s.audit(r, "notes", "Notes app settings saved")
		}
		return s.notesSettings(), nil
	})
}

func prefixed(p string, in []string) []string {
	out := make([]string, len(in))
	for i, x := range in {
		out[i] = p + x
	}
	return out
}

// notesGroups lists the groups notes can be shared with (variable for tests).
var notesGroups = func() []string {
	gl, _ := accounts.ListGroups()
	out := []string{}
	for _, g := range gl {
		out = append(out, g.Name)
	}
	return out
}

// notesSettings is the administrator's view of the app.
func (s *Server) notesSettings() map[string]any {
	var set store.NotesApp
	s.store.Read(func(st *store.State) { set = st.NotesApp })
	count := 0
	if db, err := s.notesDB(); err == nil {
		count = db.Count()
	}
	if set.Versions <= 0 {
		set.Versions = notes.DefaultVersions
	}
	if set.QuotaMB <= 0 {
		set.QuotaMB = notesDefaultQuotaMB
	}
	if set.FileMB <= 0 {
		set.FileMB = notesDefaultFileMB
	}
	return map[string]any{"off": set.Off, "versions": set.Versions, "quotaMb": set.QuotaMB, "fileMb": set.FileMB, "count": count}
}

// notesMarkdown is a note as a Markdown document: its title, its tags and
// its text (attachments are named, they stay on the NAS).
func notesMarkdown(n *notes.Note) string {
	var b strings.Builder
	if n.Title != "" {
		b.WriteString("# " + n.Title + "\n\n")
	}
	if len(n.Tags) > 0 {
		b.WriteString(strings.Join(prefixed("#", n.Tags), " ") + "\n\n")
	}
	b.WriteString(strings.TrimRight(n.Body, "\n") + "\n")
	return b.String()
}
