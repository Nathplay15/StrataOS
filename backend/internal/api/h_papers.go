package api

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"strataos/internal/accounts"
	"strataos/internal/ftsearch"
	"strataos/internal/papers"
	"strataos/internal/storage"
	"strataos/internal/store"
)

// The "My papers" app: family papers (bills, taxes, identity papers…)
// scanned on a phone or added as files (internal/papers), read by OCR,
// filed by category, with reminders before an end of validity. Private by
// default, shared per paper or per category, read only. Every route checks
// that the caller may read (or change) the paper; another account's private
// paper answers "not found".

const (
	papersDefaultQuotaMB = 2048
	papersDefaultFileMB  = 50
)

// papersFreeMargin: free space kept on the disk of the papers (a variable
// for tests).
var papersFreeMargin int64 = 512 << 20

// papersOff reports whether the administrator turned the app off.
func papersOff(st *store.State) bool { return st.PapersApp.Off }

// papersStores: the papers store of each data folder (a package value
// rather than a Server field: tests make many servers). An error is not
// kept: the disk of the papers may simply not be mounted yet.
var papersStores sync.Map // data dir → *papersHolder

type papersHolder struct {
	mu sync.Mutex
	db *papers.Store
}

// papersDir picks the folder of the papers once: a hidden folder of the
// first data volume (the system disk is small and not backed up), or the
// data folder of the daemon when there is no volume yet.
func (s *Server) papersDir() (dir string, tentative bool, err error) {
	s.store.Read(func(st *store.State) { dir = st.PapersApp.Dir })
	if dir == "" {
		dir = filepath.Join(s.dataDir, "papers")
		if root := s.appDataRoot(); root != "" {
			dir = filepath.Join(root, ".strata-papers")
		} else if !papersHasData(dir) {
			// No data volume yet (a NAS being set up) and nothing stored:
			// the folder is not chosen for good, so the papers go to the
			// data volume once there is one.
			return dir, true, nil
		}
		if err := s.store.Update(func(st *store.State) error {
			if st.PapersApp.Dir == "" {
				st.PapersApp.Dir = dir
			}
			dir = st.PapersApp.Dir
			return nil
		}); err != nil {
			return "", false, err
		}
	}
	// A folder on a data volume: the volume must be there, or the papers
	// would be written on the system disk under its mount point.
	if strings.HasPrefix(dir, storage.MountRoot+"/") && !storage.IsMountpoint(filepath.Dir(dir)) {
		return "", false, &Error{Status: http.StatusServiceUnavailable, Msg: "The disk holding the papers is not available."}
	}
	return dir, false, nil
}

// papersHasData reports whether papers were already stored in dir.
func papersHasData(dir string) bool {
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if e.Name() != ".tmp" {
			return true
		}
	}
	return false
}

func (s *Server) papersDB() (*papers.Store, error) {
	v, _ := papersStores.LoadOrStore(s.dataDir, &papersHolder{})
	h := v.(*papersHolder)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.db != nil {
		return h.db, nil
	}
	dir, tentative, err := s.papersDir()
	if err != nil {
		return nil, err
	}
	db, err := papers.Open(dir)
	if err != nil {
		return nil, err
	}
	if !tentative {
		h.db = db
	}
	return db, nil
}

// papersGroupsOf returns the groups of an account (a variable for tests).
var papersGroupsOf = accounts.AllGroupNames

// papersGroups lists the groups papers can be shared with (variable for tests).
var papersGroups = func() []string {
	gl, _ := accounts.ListGroups()
	out := []string{}
	for _, g := range gl {
		out = append(out, g.Name)
	}
	return out
}

// papersUserGone forgets the papers of a deleted account.
func (s *Server) papersUserGone(name string) {
	if !s.papersUsed() {
		return
	}
	if db, err := s.papersDB(); err == nil {
		db.ForgetUser(name)
	}
}

func papersLimits(st *store.State) (quota, file int64) {
	q, f := st.PapersApp.QuotaMB, st.PapersApp.FileMB
	if q <= 0 {
		q = papersDefaultQuotaMB
	}
	if f <= 0 {
		f = papersDefaultFileMB
	}
	return int64(q) << 20, int64(f) << 20
}

// papersCtx checks that the app is on and returns the store and the caller.
func (s *Server) papersCtx(r *http.Request) (*papers.Store, papers.Who, error) {
	off := false
	s.store.Read(func(st *store.State) { off = papersOff(st) })
	if off {
		return nil, papers.Who{}, &Error{Status: http.StatusForbidden, Msg: "The My papers app is turned off by the administrator."}
	}
	db, err := s.papersDB()
	if err != nil {
		return nil, papers.Who{}, err
	}
	me := userOf(r)
	return db, papers.Who{User: me, Groups: papersGroupsOf(me)}, nil
}

// papersQuota checks the space left to an account and on the disk.
func (s *Server) papersQuota(db *papers.Store) func(used, add int64) error {
	return func(used, add int64) error {
		var limit int64
		s.store.Read(func(st *store.State) { limit, _ = papersLimits(st) })
		if used+add > limit {
			return papers.ErrQuota
		}
		var fs syscall.Statfs_t
		if syscall.Statfs(db.Dir(), &fs) == nil && int64(fs.Bavail)*int64(fs.Bsize) < add+papersFreeMargin {
			return &Error{Status: http.StatusInsufficientStorage, Msg: "The disk is full."}
		}
		return nil
	}
}

// papersErr turns the errors of the papers store into API errors.
func papersErr(err error) error {
	var ve *papers.ValidationError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ve):
		return badRequest(ve.Msg)
	case errors.Is(err, papers.ErrNotFound):
		return notFound(err.Error())
	case errors.Is(err, papers.ErrReadOnly):
		return &Error{Status: http.StatusForbidden, Msg: err.Error()}
	case errors.Is(err, papers.ErrQuota):
		return &Error{Status: http.StatusRequestEntityTooLarge, Msg: "No more space for papers on this account: delete old papers, or ask an administrator for more."}
	case errors.Is(err, papers.ErrTooMany):
		return badRequest(err.Error())
	}
	return err
}

// paperView is a paper as the app shows it.
type paperView struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Category    string    `json:"category"`
	CategorySet bool      `json:"categorySet"`
	Note        string    `json:"note"`
	FileName    string    `json:"fileName"`
	Type        string    `json:"type"`
	Size        int64     `json:"size"`
	Pages       int       `json:"pages"`
	Thumb       bool      `json:"thumb"`
	Scan        bool      `json:"scan"`
	Added       time.Time `json:"added"`
	Updated     time.Time `json:"updated"`
	Expiry      string    `json:"expiry"`
	Due         string    `json:"due"`
	Issued      string    `json:"issued"`
	RemindDays  int       `json:"remindDays"`
	OCR         string    `json:"ocr"`
	Words       int       `json:"words"`
	Owner       string    `json:"owner"`
	Mine        bool      `json:"mine"`
	// SharedVia: how the caller reads someone else's paper ("paper",
	// "category"); Shared: the owner shared it with someone.
	SharedVia string       `json:"sharedVia"`
	Shared    bool         `json:"shared"`
	Share     papers.Share `json:"share"`
	Snippet   string       `json:"snippet"`
}

func (s *Server) viewPaper(db *papers.Store, d *papers.Doc, w papers.Who) paperView {
	v := paperView{ID: d.ID, Title: d.Title, Category: d.Category, CategorySet: d.CategorySet, Note: d.Note, FileName: d.FileName,
		Type: d.Type, Size: d.Size, Pages: d.Pages, Thumb: d.Thumb, Scan: d.Scan, Added: d.Added, Updated: d.Updated,
		Expiry: d.Expiry, Due: d.Due, Issued: d.Issued, RemindDays: d.RemindDays, OCR: d.OCR, Words: d.Words,
		Owner: d.Owner, Mine: d.Owner == w.User, SharedVia: db.SharedVia(d, w), Share: papers.Share{Users: []string{}, Groups: []string{}}}
	// Who else reads it is the owner's business.
	if v.Mine {
		v.Share = papers.Share{Users: nonNil(d.Share.Users), Groups: nonNil(d.Share.Groups)}
		o := db.OwnerOf(d.Owner)
		v.Shared = !d.Share.Empty() || !o.Shares[d.Category].Empty()
	}
	return v
}

// papersUpload reads a new paper from a multipart form: either one "file"
// (a PDF, JPEG or PNG dropped in the app) or "page" parts (the JPEG pages
// of a scan, made into one PDF), with an optional "thumb" (JPEG preview)
// and "title". The file goes to a temporary file of the papers folder.
func papersUpload(db *papers.Store, r *http.Request, maxFile int64) (in papers.New, tmp string, thumb []byte, err error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return in, "", nil, badRequest("a multipart form is expected")
	}
	var pages [][]byte
	var pageBytes int64
	var file *os.File
	defer func() {
		if file != nil {
			file.Close()
			if err != nil {
				_ = os.Remove(file.Name())
			}
		}
	}()
	tooLarge := &Error{Status: http.StatusRequestEntityTooLarge, Msg: fmt.Sprintf("the paper is too large (%d MB at most)", maxFile>>20)}
	for {
		p, perr := mr.NextPart()
		if perr == io.EOF {
			break
		}
		if perr != nil {
			return in, "", nil, badRequest("invalid form: " + perr.Error())
		}
		switch p.FormName() {
		case "title":
			b, _ := io.ReadAll(io.LimitReader(p, 4<<10))
			in.Title = string(b)
		case "thumb":
			b, _ := io.ReadAll(io.LimitReader(p, 512<<10+1))
			if papers.ThumbOK(b) {
				thumb = b
			}
		case "page":
			if len(pages) >= papers.MaxPages {
				return in, "", nil, badRequest(fmt.Sprintf("too many pages (%d at most)", papers.MaxPages))
			}
			b, rerr := io.ReadAll(io.LimitReader(p, papers.MaxPageBytes+1))
			if rerr != nil {
				return in, "", nil, badRequest("upload cut short")
			}
			if _, _, _, verr := papers.JPEGSize(b); verr != nil {
				return in, "", nil, papersErr(verr)
			}
			pageBytes += int64(len(b))
			if pageBytes > maxFile {
				return in, "", nil, tooLarge
			}
			pages = append(pages, b)
		case "file":
			if file != nil {
				return in, "", nil, badRequest("one file at a time")
			}
			in.FileName = p.FileName()
			if file, err = db.TempFile(); err != nil {
				return in, "", nil, err
			}
			// The type comes from the content, never from the browser.
			head := make([]byte, 512)
			k, _ := io.ReadFull(p, head)
			switch ct, _, _ := strings.Cut(http.DetectContentType(head[:k]), ";"); ct {
			case "application/pdf", "image/jpeg", "image/png":
				in.Type = ct
			default:
				return in, "", nil, badRequest("This kind of file cannot be added: PDF, JPEG or PNG only.")
			}
			n, werr := io.Copy(file, io.LimitReader(io.MultiReader(bytes.NewReader(head[:k]), p), maxFile+1))
			if werr != nil {
				return in, "", nil, badRequest("upload cut short")
			}
			if n > maxFile {
				return in, "", nil, tooLarge
			}
		}
		p.Close()
	}
	switch {
	case file != nil && len(pages) > 0:
		return in, "", nil, badRequest("a file or scanned pages, not both")
	case len(pages) > 0:
		if file, err = db.TempFile(); err != nil {
			return in, "", nil, err
		}
		if err = papers.WritePDF(file, pages); err != nil {
			return in, "", nil, papersErr(err)
		}
		in.Type, in.Pages, in.Scan = "application/pdf", len(pages), true
	case file == nil:
		return in, "", nil, badRequest("no file")
	}
	return in, file.Name(), thumb, nil
}

func (s *Server) papersRoutes() {
	s.user("GET /api/papers", func(r *http.Request) (any, error) {
		db, w, err := s.papersCtx(r)
		if err != nil {
			return nil, err
		}
		q := r.URL.Query()
		hits := db.Search(w, q.Get("q"), q.Get("category"))
		out := []paperView{}
		for i := range hits {
			v := s.viewPaper(db, &hits[i].Doc, w)
			v.Snippet = hits[i].Snippet
			out = append(out, v)
		}
		// Counts per category and the dates coming, over everything the
		// caller reads (not only what the search found).
		counts := map[string]int{}
		reminders := []papers.Reminder{}
		pending := 0
		now := time.Now()
		for _, h := range db.Search(w, "", "") {
			counts[h.Category]++
			if h.Owner == w.User {
				reminders = append(reminders, h.Upcoming(now, 120)...)
				if h.OCR == papers.OCRPending {
					pending++
				}
			}
		}
		slices.SortFunc(reminders, func(a, b papers.Reminder) int { return a.DaysLeft - b.DaysLeft })
		cats := []map[string]any{}
		own := db.OwnerOf(w.User)
		for _, c := range papers.Categories {
			cats = append(cats, map[string]any{"id": c, "count": counts[c], "shared": !own.Shares[c].Empty()})
		}
		var limit int64
		s.store.Read(func(st *store.State) { limit, _ = papersLimits(st) })
		return map[string]any{
			"papers": out, "categories": cats, "reminders": reminders, "pending": pending,
			"ocr":   ftsearch.OCRAvailable(),
			"space": map[string]int64{"used": db.Usage(w.User), "limit": limit},
		}, nil
	})

	s.record("POST /api/papers", "user")
	s.userRaw("POST /api/papers", func(rw http.ResponseWriter, r *http.Request) {
		db, w, err := s.papersCtx(r)
		if err != nil {
			writeErr(rw, err)
			return
		}
		var maxFile int64
		s.store.Read(func(st *store.State) { _, maxFile = papersLimits(st) })
		r.Body = http.MaxBytesReader(rw, r.Body, maxFile+int64(papers.MaxPages)*(64<<10)+(1<<20))
		in, tmp, thumb, err := papersUpload(db, r, maxFile)
		if err != nil {
			writeErr(rw, err)
			return
		}
		d, err := db.Add(w, in, tmp, thumb, s.papersQuota(db))
		if err != nil {
			_ = os.Remove(tmp)
			writeErr(rw, papersErr(err))
			return
		}
		s.papersKick()
		s.audit(r, "papers", "Paper added: "+strconv.Quote(d.Title))
		writeJSON(rw, http.StatusOK, s.viewPaper(db, &d, w))
	})

	s.user("GET /api/papers/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.papersCtx(r)
		if err != nil {
			return nil, err
		}
		d, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, papersErr(err)
		}
		return s.viewPaper(db, &d, w), nil
	})

	s.user("GET /api/papers/{id}/text", func(r *http.Request) (any, error) {
		db, w, err := s.papersCtx(r)
		if err != nil {
			return nil, err
		}
		text, err := db.Text(w, r.PathValue("id"))
		if err != nil {
			return nil, papersErr(err)
		}
		return map[string]string{"text": text}, nil
	})

	s.user("PUT /api/papers/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.papersCtx(r)
		if err != nil {
			return nil, err
		}
		r.Body = http.MaxBytesReader(nil, r.Body, 64<<10)
		var in papers.Input
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		d, err := db.Update(w, r.PathValue("id"), in)
		if err != nil {
			return nil, papersErr(err)
		}
		return s.viewPaper(db, &d, w), nil
	})

	s.user("DELETE /api/papers/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.papersCtx(r)
		if err != nil {
			return nil, err
		}
		d, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, papersErr(err)
		}
		if err := db.Delete(w, d.ID); err != nil {
			return nil, papersErr(err)
		}
		s.audit(r, "papers", "Paper deleted: "+strconv.Quote(d.Title))
		return nil, nil
	})

	// Reads the text again (after text recognition was installed).
	s.user("POST /api/papers/{id}/read", func(r *http.Request) (any, error) {
		db, w, err := s.papersCtx(r)
		if err != nil {
			return nil, err
		}
		d, err := db.Requeue(w, r.PathValue("id"))
		if err != nil {
			return nil, papersErr(err)
		}
		s.papersKick()
		return s.viewPaper(db, &d, w), nil
	})

	// Shares one paper with accounts and groups (replaces the list; empty: private).
	s.user("PUT /api/papers/{id}/share", func(r *http.Request) (any, error) {
		db, w, err := s.papersCtx(r)
		if err != nil {
			return nil, err
		}
		r.Body = http.MaxBytesReader(nil, r.Body, 64<<10)
		var req papers.Share
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if _, err := db.Get(w, r.PathValue("id")); err != nil {
			return nil, papersErr(err)
		}
		sh, err := s.papersCheckShare(req)
		if err != nil {
			return nil, err
		}
		d, err := db.SetShare(w, r.PathValue("id"), sh)
		if err != nil {
			return nil, papersErr(err)
		}
		s.papersAuditShare(r, "Paper "+strconv.Quote(d.Title), d.Share)
		return s.viewPaper(db, &d, w), nil
	})

	// The caller's categories: who reads each one, and the caller's own words
	// (PUT: one category, by its id).
	s.user("GET /api/papers/categories", func(r *http.Request) (any, error) {
		db, w, err := s.papersCtx(r)
		if err != nil {
			return nil, err
		}
		o := db.OwnerOf(w.User)
		out := []map[string]any{}
		for _, c := range papers.Categories {
			sh := o.Shares[c]
			out = append(out, map[string]any{"id": c, "share": papers.Share{Users: nonNil(sh.Users), Groups: nonNil(sh.Groups)},
				"keywords": nonNil(o.Keywords[c])})
		}
		return out, nil
	})

	s.user("PUT /api/papers/categories", func(r *http.Request) (any, error) {
		db, w, err := s.papersCtx(r)
		if err != nil {
			return nil, err
		}
		r.Body = http.MaxBytesReader(nil, r.Body, 64<<10)
		var req struct {
			ID       string       `json:"id"`
			Share    papers.Share `json:"share"`
			Keywords []string     `json:"keywords"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		cat := req.ID
		if !papers.ValidCategory(cat) {
			return nil, notFound("unknown category")
		}
		sh, err := s.papersCheckShare(req.Share)
		if err != nil {
			return nil, err
		}
		before := db.OwnerOf(w.User).Shares[cat]
		if err := db.SetCategory(w, cat, sh, req.Keywords); err != nil {
			return nil, papersErr(err)
		}
		if !slices.Equal(before.Users, sh.Users) || !slices.Equal(before.Groups, sh.Groups) {
			s.papersAuditShare(r, "Category "+cat+" of the papers", sh)
		}
		return nil, nil
	})

	// Who papers can be shared with: the accounts (but the caller) and the groups.
	s.user("GET /api/papers/people", func(r *http.Request) (any, error) {
		if _, _, err := s.papersCtx(r); err != nil {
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
		return map[string][]string{"users": users, "groups": nonNil(papersGroups())}, nil
	})

	s.record("GET /api/papers/{id}/file", "user")
	s.userRaw("GET /api/papers/{id}/file", func(rw http.ResponseWriter, r *http.Request) {
		db, w, err := s.papersCtx(r)
		if err != nil {
			writeErr(rw, err)
			return
		}
		f, d, err := db.OpenFile(w, r.PathValue("id"))
		if err != nil {
			writeErr(rw, papersErr(err))
			return
		}
		defer f.Close()
		h := rw.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'unsafe-inline'; sandbox")
		h.Set("Cache-Control", "private, max-age=3600")
		name := d.FileName
		if name == "" || strings.ToLower(filepath.Ext(name)) != d.FileExt() && !(d.FileExt() == ".jpg" && strings.EqualFold(filepath.Ext(name), ".jpeg")) {
			name = papersFileName(d.Title, d.ID) + d.FileExt()
		}
		disp := "inline"
		if r.URL.Query().Get("download") != "" {
			disp = "attachment"
		}
		h.Set("Content-Disposition", disp+"; filename*=UTF-8''"+url.PathEscape(name))
		h.Set("Content-Type", d.Type)
		http.ServeContent(rw, r, "", d.Updated, f)
	})

	s.record("GET /api/papers/{id}/thumb", "user")
	s.userRaw("GET /api/papers/{id}/thumb", func(rw http.ResponseWriter, r *http.Request) {
		db, w, err := s.papersCtx(r)
		if err != nil {
			writeErr(rw, err)
			return
		}
		f, d, err := db.OpenThumb(w, r.PathValue("id"))
		if err != nil {
			writeErr(rw, papersErr(err))
			return
		}
		defer f.Close()
		rw.Header().Set("X-Content-Type-Options", "nosniff")
		rw.Header().Set("Cache-Control", "private, max-age=86400")
		rw.Header().Set("Content-Type", "image/jpeg")
		http.ServeContent(rw, r, "", d.Added, f)
	})

	s.admin("GET /api/papers/settings", func(r *http.Request) (any, error) {
		return s.papersSettings(), nil
	})

	s.admin("PUT /api/papers/settings", func(r *http.Request) (any, error) {
		var req struct {
			Off     bool `json:"off"`
			QuotaMB int  `json:"quotaMb"`
			FileMB  int  `json:"fileMb"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.QuotaMB < 0 || req.QuotaMB > 1<<22 || req.FileMB < 0 || req.FileMB > 2048 {
			return nil, badRequest("invalid value")
		}
		if err := s.store.Update(func(st *store.State) error {
			st.PapersApp.Off, st.PapersApp.QuotaMB, st.PapersApp.FileMB = req.Off, req.QuotaMB, req.FileMB
			return nil
		}); err != nil {
			return nil, err
		}
		if req.Off {
			s.audit(r, "papers", "My papers app turned off")
		} else {
			s.audit(r, "papers", "My papers app settings saved")
		}
		return s.papersSettings(), nil
	})

	// Adds the papers folder to a backup of folders of this NAS.
	s.admin("POST /api/papers/backup", func(r *http.Request) (any, error) {
		var req struct {
			Task string `json:"task"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		db, err := s.papersDB()
		if err != nil {
			return nil, err
		}
		dir := db.Dir()
		name := ""
		err = s.store.Update(func(st *store.State) error {
			b := st.Backup(req.Task)
			if b == nil {
				return notFound("backup task not found")
			}
			if !papersBackupAddable(b) {
				return badRequest("this backup cannot hold the papers (it must back up folders of this NAS)")
			}
			name = b.Name
			for _, src := range b.Sources {
				if papersCovers(src, dir) {
					return nil
				}
			}
			b.Sources = append(b.Sources, dir)
			return nil
		})
		if err != nil {
			return nil, err
		}
		s.audit(r, "backup", "My papers added to the backup "+name)
		return s.papersSettings(), nil
	})
}

// papersCheckShare keeps the accounts and groups that exist.
func (s *Server) papersCheckShare(req papers.Share) (papers.Share, error) {
	users, err := s.usersExist(req.Users)
	if err != nil {
		return papers.Share{}, err
	}
	if len(req.Groups) > papers.MaxShare {
		return papers.Share{}, badRequest("too many groups")
	}
	known := papersGroups()
	groups := []string{}
	for _, g := range req.Groups {
		if g = strings.TrimSpace(g); g == "" || slices.Contains(groups, g) {
			continue
		}
		if !slices.Contains(known, g) {
			return papers.Share{}, badRequest("unknown group: " + g)
		}
		groups = append(groups, g)
	}
	return papers.Share{Users: nonNil(users), Groups: groups}, nil
}

func (s *Server) papersAuditShare(r *http.Request, what string, sh papers.Share) {
	who := slices.Clone(sh.Users)
	for _, g := range sh.Groups {
		who = append(who, "@"+g)
	}
	if len(who) == 0 {
		s.audit(r, "papers", what+" made private")
	} else {
		s.audit(r, "papers", what+" shared with "+strings.Join(who, ", ")+" (read only)")
	}
}

// papersFileName makes a file name of a title.
func papersFileName(title, id string) string {
	name := strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\:*?"<>|`, r) || r < 32 {
			return '-'
		}
		return r
	}, strings.TrimSpace(title))
	if name == "" {
		name = "paper-" + id
	}
	return name
}

// papersBackupAddable: a backup of folders of this NAS (rsync or restic).
func papersBackupAddable(b *store.BackupTask) bool {
	return b.SourceType == "" && (b.Kind == "rsync" || b.Kind == "restic") && b.DestType != "" && b.Datastore == ""
}

// papersCovers tells whether a backup source holds dir.
func papersCovers(src, dir string) bool {
	src, dir = filepath.Clean(src), filepath.Clean(dir)
	return src == dir || strings.HasPrefix(dir, strings.TrimSuffix(src, "/")+"/")
}

// papersSettings is the administrator's view of the app.
func (s *Server) papersSettings() map[string]any {
	var set store.PapersApp
	var backups []map[string]any
	dir := ""
	count := 0
	if db, err := s.papersDB(); err == nil {
		count, dir = db.Count(), db.Dir()
	}
	s.store.Read(func(st *store.State) {
		set = st.PapersApp
		for _, b := range st.Backups {
			covers := false
			if b.SourceType == "" && dir != "" {
				for _, src := range b.Sources {
					covers = covers || papersCovers(src, dir)
				}
			}
			if addable := papersBackupAddable(b); covers || addable {
				backups = append(backups, map[string]any{"id": b.ID, "name": b.Name, "covers": covers, "addable": addable})
			}
		}
	})
	if set.QuotaMB <= 0 {
		set.QuotaMB = papersDefaultQuotaMB
	}
	if set.FileMB <= 0 {
		set.FileMB = papersDefaultFileMB
	}
	if dir == "" {
		dir = set.Dir
	}
	return map[string]any{"off": set.Off, "quotaMb": set.QuotaMB, "fileMb": set.FileMB, "count": count, "dir": dir,
		"onSystemDisk": !strings.HasPrefix(dir, storage.MountRoot+"/"), "ocr": ftsearch.OCRAvailable(), "backups": nonNil(backups)}
}
