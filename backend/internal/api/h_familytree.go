package api

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"strataos/internal/accounts"
	"strataos/internal/familytree"
	"strataos/internal/journal"
	"strataos/internal/photos"
	"strataos/internal/store"
)

// The Family tree app ("Arbre généalogique"): trees of people and families
// (internal/familytree), owned by one account and private or shared with
// people or groups, read only or with changes; kept in <data dir>/familytree.
// GEDCOM files come in (an import makes a new private tree) and go out.
//
// Every route checks that the caller may read the tree (another account's
// private tree answers "not found") and, for a change, may change it. A
// person's photos are paths of the photo index: the editor must be able to
// read a photo to add it, and it is shown while the account that added it
// can still read it (the rule of the shared albums). A person's memories are
// ids of Journal entries: an editor links only memories they can read, and
// each reader sees only the memories the Journal lets them read.

var familyTreeStores sync.Map // data dir → *familyTreeHolder

type familyTreeHolder struct {
	once sync.Once
	db   *familytree.Store
	err  error
}

func (s *Server) familyTreeDB() (*familytree.Store, error) {
	v, _ := familyTreeStores.LoadOrStore(s.dataDir, &familyTreeHolder{})
	h := v.(*familyTreeHolder)
	h.once.Do(func() { h.db, h.err = familytree.Open(filepath.Join(s.dataDir, "familytree")) })
	return h.db, h.err
}

// familyTreeGroupsOf returns the groups of an account (a variable for tests).
var familyTreeGroupsOf = accounts.AllGroupNames

// familyTreeGroups lists the groups trees can be shared with (a variable for tests).
var familyTreeGroups = func() []string {
	gl, _ := accounts.ListGroups()
	out := []string{}
	for _, g := range gl {
		out = append(out, g.Name)
	}
	return out
}

// familyTreeUserGone forgets the trees of a deleted account.
func (s *Server) familyTreeUserGone(name string) {
	if db, err := s.familyTreeDB(); err == nil {
		db.ForgetUser(name)
	}
}

// familyTreeCtx checks that the app is on and returns the store and the caller.
func (s *Server) familyTreeCtx(r *http.Request) (*familytree.Store, familytree.Who, error) {
	off := false
	s.store.Read(func(st *store.State) { off = st.FamilyTreeApp.Off })
	if off {
		return nil, familytree.Who{}, &Error{Status: http.StatusForbidden, Msg: "The Family tree app is turned off by the administrator."}
	}
	db, err := s.familyTreeDB()
	if err != nil {
		return nil, familytree.Who{}, err
	}
	me := userOf(r)
	return db, familytree.Who{User: me, Groups: familyTreeGroupsOf(me)}, nil
}

func familyTreeErr(err error) error {
	if msg, ok := familytree.IsValidation(err); ok {
		return badRequest(msg)
	}
	switch {
	case err == nil:
		return nil
	case errors.Is(err, familytree.ErrNotFound):
		return notFound(err.Error())
	case errors.Is(err, familytree.ErrOwner), errors.Is(err, familytree.ErrReadOnly):
		return &Error{Status: http.StatusForbidden, Msg: err.Error()}
	case errors.Is(err, familytree.ErrTooMany):
		return badRequest("Too many family trees on this NAS.")
	}
	return err
}

func familyTreeBody(r *http.Request) {
	r.Body = http.MaxBytesReader(nil, r.Body, 512<<10)
}

// familyTreeMemory is a Journal entry linked to a person, as a reader sees it.
type familyTreeMemory struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Day   string `json:"day"`
}

// familyTreePerson is a person for the caller.
type familyTreePerson struct {
	familytree.Person
	Photos []string `json:"photos"`
	// Missing: photos that can no longer be shown (editors only).
	Missing int `json:"missing,omitempty"`
	// Memories: the linked Journal entries the caller may read.
	Memories []familyTreeMemory `json:"memories"`
}

// familyTreeView is a tree for the caller.
type familyTreeView struct {
	ID       string              `json:"id"`
	Name     string              `json:"name"`
	Owner    string              `json:"owner"`
	Mine     bool                `json:"mine"`
	CanEdit  bool                `json:"canEdit"`
	Shared   bool                `json:"shared"`
	Share    *familytree.Share   `json:"share,omitempty"` // the owner only
	Root     string              `json:"root"`
	People   []familyTreePerson  `json:"people"`
	Families []familytree.Family `json:"families"`
	Updated  time.Time           `json:"updated"`
}

// familyTreeViewer builds the views of one request: photo predicates of the
// accounts that added photos, and the caller's Journal.
type familyTreeViewer struct {
	s       *Server
	w       familytree.Who
	allows  map[string]func(string) bool
	journal *journal.Store // nil: the Journal is off
	jw      journal.Who
}

func (s *Server) familyTreeViewer(w familytree.Who) *familyTreeViewer {
	v := &familyTreeViewer{s: s, w: w, allows: map[string]func(string) bool{}, jw: journal.Who{User: w.User, Groups: w.Groups}}
	off := false
	s.store.Read(func(st *store.State) { off = st.JournalApp.Off })
	if !off {
		if db, err := s.journalDB(); err == nil {
			v.journal = db
		}
	}
	return v
}

// photoVisible: the photo is in the index and the account that added it can read it now.
func (v *familyTreeViewer) photoVisible(p familytree.Photo) (photos.Item, bool) {
	it, ok := photos.Default.Get(p.Path)
	if !ok {
		return photos.Item{}, false
	}
	if v.allows[p.By] == nil {
		v.allows[p.By] = v.s.ownerAllow(p.By)
	}
	if !v.allows[p.By](p.Path) {
		return photos.Item{}, false
	}
	return it, true
}

// memory returns a Journal entry the caller may read.
func (v *familyTreeViewer) memory(id string) (familyTreeMemory, bool) {
	if v.journal == nil {
		return familyTreeMemory{}, false
	}
	e, err := v.journal.Get(v.jw, id)
	if err != nil {
		return familyTreeMemory{}, false
	}
	title := e.Title
	if title == "" {
		title = cutRunes(e.Text, 80)
	}
	return familyTreeMemory{ID: e.ID, Title: title, Day: e.Day}, true
}

func cutRunes(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func (v *familyTreeViewer) view(t *familytree.Tree) familyTreeView {
	out := familyTreeView{ID: t.ID, Name: t.Name, Owner: t.Owner, Mine: t.Owns(v.w), CanEdit: t.CanEdit(v.w), Shared: t.Shared(),
		Root: t.Root, People: make([]familyTreePerson, 0, len(t.People)), Families: t.Families, Updated: t.Updated}
	if out.Mine {
		sh := t.Share
		out.Share = &sh
	}
	for _, p := range t.People {
		fp := familyTreePerson{Person: p, Photos: []string{}, Memories: []familyTreeMemory{}}
		fp.Person.Photos, fp.Person.Journal = nil, nil
		for _, ph := range p.Photos {
			if _, ok := v.photoVisible(ph); ok {
				fp.Photos = append(fp.Photos, ph.Path)
			} else if out.CanEdit {
				fp.Missing++
			}
		}
		for _, id := range p.Journal {
			if m, ok := v.memory(id); ok {
				fp.Memories = append(fp.Memories, m)
			}
		}
		slices.SortFunc(fp.Memories, func(a, b familyTreeMemory) int { return strings.Compare(a.Day, b.Day) })
		out.People = append(out.People, fp)
	}
	return out
}

// familyTreePersonInput is what the editor sends about a person.
type familyTreePersonInput struct {
	familytree.PersonInput
	Photos  []string `json:"photos"`
	Journal []string `json:"journal"`
	// For a new person: who they are linked to, and how.
	To     string `json:"to"`
	As     string `json:"as"`
	Family string `json:"family"`
}

// complete turns the lists the editor sent into the person's lists: a photo
// already there keeps who added it, a new one must be readable by the
// caller; a new memory must be one the caller may read, and the memories
// the caller cannot see stay.
func (s *Server) familyTreeComplete(r *http.Request, in *familyTreePersonInput, cur *familytree.Person) error {
	if len(in.Photos) > familytree.MaxPhotos {
		return badRequest("Too many photos.")
	}
	if len(in.Journal) > familytree.MaxJournal {
		return badRequest("Too many memories.")
	}
	me := userOf(r)
	var allow func(string) bool
	in.PersonInput.Photos = nil
	for _, p := range in.Photos {
		p = filepath.Clean(p)
		if cur != nil {
			if i := slices.IndexFunc(cur.Photos, func(x familytree.Photo) bool { return x.Path == p }); i >= 0 {
				in.PersonInput.Photos = append(in.PersonInput.Photos, cur.Photos[i])
				continue
			}
		}
		if allow == nil {
			allow = s.aclAllow(r)
		}
		if _, ok := photos.Default.Get(p); !ok || !filepath.IsAbs(p) || !allow(p) {
			return notFound("photo not found: " + filepath.Base(p))
		}
		in.PersonInput.Photos = append(in.PersonInput.Photos, familytree.Photo{Path: p, By: me})
	}
	v := s.familyTreeViewer(familytree.Who{User: me, Groups: familyTreeGroupsOf(me)})
	in.PersonInput.Journal = nil
	for _, id := range in.Journal {
		if cur != nil && slices.Contains(cur.Journal, id) {
			in.PersonInput.Journal = append(in.PersonInput.Journal, id)
			continue
		}
		if !familytree.JournalIDRe.MatchString(id) {
			return badRequest("Invalid memory.")
		}
		if _, ok := v.memory(id); !ok {
			return notFound("memory not found")
		}
		in.PersonInput.Journal = append(in.PersonInput.Journal, id)
	}
	if cur != nil {
		for _, id := range cur.Journal {
			if _, ok := v.memory(id); !ok && !slices.Contains(in.PersonInput.Journal, id) {
				in.PersonInput.Journal = append(in.PersonInput.Journal, id)
			}
		}
	}
	return familyTreeErr(in.PersonInput.Clean())
}

// familyTreeCheckShare checks the people and groups a tree is shared with.
func (s *Server) familyTreeCheckShare(sh familytree.Share) (familytree.Share, error) {
	users, err := s.usersExist(sh.Users)
	if err != nil {
		return familytree.Share{}, err
	}
	groups := familyTreeGroups()
	for _, g := range sh.Groups {
		if g = strings.TrimSpace(g); g != "" && !slices.Contains(groups, g) {
			return familytree.Share{}, badRequest("unknown group: " + g)
		}
	}
	return familytree.Share{Users: users, Groups: sh.Groups, Edit: sh.Edit}, nil
}

func relation(as string) (familytree.Relation, error) {
	switch r := familytree.Relation(as); r {
	case familytree.AsParent, familytree.AsChild, familytree.AsPartner:
		return r, nil
	}
	return "", badRequest("Invalid link.")
}

var familyTreeFileRe = regexp.MustCompile(`[^\p{L}\p{N} ._-]+`)

func (s *Server) familyTreeRoutes() {
	s.user("GET /api/familytree/trees", func(r *http.Request) (any, error) {
		db, w, err := s.familyTreeCtx(r)
		if err != nil {
			return nil, err
		}
		return map[string]any{"trees": db.List(w)}, nil
	})

	s.user("POST /api/familytree/trees", func(r *http.Request) (any, error) {
		db, w, err := s.familyTreeCtx(r)
		if err != nil {
			return nil, err
		}
		familyTreeBody(r)
		var in struct {
			Name  string            `json:"name"`
			Share *familytree.Share `json:"share"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		var sh familytree.Share
		if in.Share != nil {
			if sh, err = s.familyTreeCheckShare(*in.Share); err != nil {
				return nil, err
			}
		}
		t, err := db.Create(w, in.Name, sh)
		if err != nil {
			return nil, familyTreeErr(err)
		}
		return s.familyTreeViewer(w).view(&t), nil
	})

	// A GEDCOM file (the body, as is) becomes a new private tree. ?name=
	// names it.
	s.user("POST /api/familytree/import", func(r *http.Request) (any, error) {
		db, w, err := s.familyTreeCtx(r)
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, familytree.MaxImport+1))
		if err != nil {
			return nil, badRequest(fmt.Sprintf("This file is too big (%d MB at most).", familytree.MaxImport>>20))
		}
		parsed, rep, err := familytree.Parse(data, r.URL.Query().Get("name"))
		if err != nil {
			return nil, familyTreeErr(err)
		}
		t, err := db.AddTree(w, parsed)
		if err != nil {
			return nil, familyTreeErr(err)
		}
		s.audit(r, "familytree", "Family tree imported from a GEDCOM file: "+t.Name)
		return map[string]any{"tree": map[string]any{"id": t.ID, "name": t.Name}, "report": rep}, nil
	})

	s.user("GET /api/familytree/trees/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.familyTreeCtx(r)
		if err != nil {
			return nil, err
		}
		t, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, familyTreeErr(err)
		}
		return s.familyTreeViewer(w).view(&t), nil
	})

	// The name of the tree and the person it opens on (editors).
	s.user("PUT /api/familytree/trees/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.familyTreeCtx(r)
		if err != nil {
			return nil, err
		}
		familyTreeBody(r)
		var in struct {
			Name string `json:"name"`
			Root string `json:"root"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		t, err := db.Rename(w, r.PathValue("id"), in.Name, in.Root)
		if err != nil {
			return nil, familyTreeErr(err)
		}
		return s.familyTreeViewer(w).view(&t), nil
	})

	s.user("PUT /api/familytree/trees/{id}/share", func(r *http.Request) (any, error) {
		db, w, err := s.familyTreeCtx(r)
		if err != nil {
			return nil, err
		}
		familyTreeBody(r)
		var req familytree.Share
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		// Not the owner: refused before the names are checked.
		cur, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, familyTreeErr(err)
		}
		if !cur.Owns(w) {
			return nil, familyTreeErr(familytree.ErrOwner)
		}
		sh, err := s.familyTreeCheckShare(req)
		if err != nil {
			return nil, err
		}
		t, err := db.SetShare(w, cur.ID, sh)
		if err != nil {
			return nil, familyTreeErr(err)
		}
		return s.familyTreeViewer(w).view(&t), nil
	})

	s.user("DELETE /api/familytree/trees/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.familyTreeCtx(r)
		if err != nil {
			return nil, err
		}
		cur, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, familyTreeErr(err)
		}
		if err := db.Delete(w, cur.ID); err != nil {
			return nil, familyTreeErr(err)
		}
		s.audit(r, "familytree", "Family tree deleted: "+cur.Name)
		return nil, nil
	})

	// The chart of many generations around ?root= (the tree's own when
	// left out): ?up= generations of ancestors and ?down= of descendants
	// (12 at most each), laid out by the server; ?living=hide is the chart
	// "to share" (printed for others): people who may be alive keep only
	// their surname, as in the GEDCOM export, and lose their photo.
	s.user("GET /api/familytree/trees/{id}/chart", func(r *http.Request) (any, error) {
		db, w, err := s.familyTreeCtx(r)
		if err != nil {
			return nil, err
		}
		t, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, familyTreeErr(err)
		}
		q := r.URL.Query()
		gens := func(k string, def int) int {
			n, err := strconv.Atoi(q.Get(k))
			if err != nil {
				return def
			}
			return n
		}
		c := familytree.MakeChart(&t, familytree.ChartOptions{Root: q.Get("root"), Up: gens("up", 4), Down: gens("down", 2), HideLiving: q.Get("living") == "hide"})
		// The first photo each shown person still has, for the boxes.
		photos := map[string]string{}
		v := s.familyTreeViewer(w)
		for _, n := range c.Nodes {
			if _, done := photos[n.ID]; done || n.Living {
				continue
			}
			if p := t.Person(n.ID); p != nil {
				for _, ph := range p.Photos {
					if _, ok := v.photoVisible(ph); ok {
						photos[n.ID] = ph.Path
						break
					}
				}
			}
		}
		return map[string]any{"name": t.Name, "chart": c, "photos": photos}, nil
	})

	// The tree as a GEDCOM file; ?living=hide leaves out the details of the
	// people who may be alive (a file for others).
	s.record("GET /api/familytree/trees/{id}/export", "user")
	s.userRaw("GET /api/familytree/trees/{id}/export", func(rw http.ResponseWriter, r *http.Request) {
		db, w, err := s.familyTreeCtx(r)
		if err != nil {
			writeErr(rw, err)
			return
		}
		t, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			writeErr(rw, familyTreeErr(err))
			return
		}
		b := familytree.Export(&t, familytree.ExportOptions{HideLiving: r.URL.Query().Get("living") == "hide", Source: "StrataOS", Version: s.version})
		name := strings.TrimSpace(familyTreeFileRe.ReplaceAllString(t.Name, ""))
		if name == "" {
			name = "family-tree"
		}
		rw.Header().Set("Content-Type", "text/plain; charset=utf-8")
		rw.Header().Set("X-Content-Type-Options", "nosniff")
		rw.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name + ".ged"}))
		_, _ = rw.Write(b)
	})

	// A new person, linked or not to someone of the tree ("to", "as":
	// parent, child or partner of "to"; "family": the couple a child goes to).
	s.user("POST /api/familytree/trees/{id}/people", func(r *http.Request) (any, error) {
		db, w, err := s.familyTreeCtx(r)
		if err != nil {
			return nil, err
		}
		familyTreeBody(r)
		var in familyTreePersonInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		cur, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, familyTreeErr(err)
		}
		if !cur.CanEdit(w) {
			return nil, familyTreeErr(familytree.ErrReadOnly)
		}
		var rel familytree.Relation
		if in.To != "" {
			if rel, err = relation(in.As); err != nil {
				return nil, err
			}
		}
		if err := s.familyTreeComplete(r, &in, nil); err != nil {
			return nil, err
		}
		t, pid, err := db.AddPerson(w, cur.ID, in.PersonInput, in.To, rel, in.Family)
		if err != nil {
			return nil, familyTreeErr(err)
		}
		return map[string]any{"person": pid, "tree": s.familyTreeViewer(w).view(&t)}, nil
	})

	s.user("PUT /api/familytree/trees/{id}/people/{pid}", func(r *http.Request) (any, error) {
		db, w, err := s.familyTreeCtx(r)
		if err != nil {
			return nil, err
		}
		familyTreeBody(r)
		var in familyTreePersonInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		cur, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, familyTreeErr(err)
		}
		if !cur.CanEdit(w) {
			return nil, familyTreeErr(familytree.ErrReadOnly)
		}
		p := cur.Person(r.PathValue("pid"))
		if p == nil {
			return nil, notFound("person not found")
		}
		if err := s.familyTreeComplete(r, &in, p); err != nil {
			return nil, err
		}
		t, err := db.UpdatePerson(w, cur.ID, p.ID, in.PersonInput)
		if err != nil {
			return nil, familyTreeErr(err)
		}
		return s.familyTreeViewer(w).view(&t), nil
	})

	s.user("DELETE /api/familytree/trees/{id}/people/{pid}", func(r *http.Request) (any, error) {
		db, w, err := s.familyTreeCtx(r)
		if err != nil {
			return nil, err
		}
		t, err := db.RemovePerson(w, r.PathValue("id"), r.PathValue("pid"))
		if err != nil {
			return nil, familyTreeErr(err)
		}
		return s.familyTreeViewer(w).view(&t), nil
	})

	// Links two people already in the tree: "other" becomes a parent, a
	// child or a partner of {pid}.
	s.user("POST /api/familytree/trees/{id}/people/{pid}/links", func(r *http.Request) (any, error) {
		db, w, err := s.familyTreeCtx(r)
		if err != nil {
			return nil, err
		}
		familyTreeBody(r)
		var in struct {
			As     string `json:"as"`
			Other  string `json:"other"`
			Family string `json:"family"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		rel, err := relation(in.As)
		if err != nil {
			return nil, err
		}
		t, err := db.Link(w, r.PathValue("id"), r.PathValue("pid"), rel, in.Other, in.Family)
		if err != nil {
			return nil, familyTreeErr(err)
		}
		return s.familyTreeViewer(w).view(&t), nil
	})

	// Removes a link: ?as=parent|child|partner&other=.
	s.user("DELETE /api/familytree/trees/{id}/people/{pid}/links", func(r *http.Request) (any, error) {
		db, w, err := s.familyTreeCtx(r)
		if err != nil {
			return nil, err
		}
		rel, err := relation(r.URL.Query().Get("as"))
		if err != nil {
			return nil, err
		}
		t, err := db.Unlink(w, r.PathValue("id"), r.PathValue("pid"), rel, r.URL.Query().Get("other"))
		if err != nil {
			return nil, familyTreeErr(err)
		}
		return s.familyTreeViewer(w).view(&t), nil
	})

	// The marriage of a couple and the order of their children.
	s.user("PUT /api/familytree/trees/{id}/families/{fid}", func(r *http.Request) (any, error) {
		db, w, err := s.familyTreeCtx(r)
		if err != nil {
			return nil, err
		}
		familyTreeBody(r)
		var in familytree.FamilyInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		t, err := db.UpdateFamily(w, r.PathValue("id"), r.PathValue("fid"), in)
		if err != nil {
			return nil, familyTreeErr(err)
		}
		return s.familyTreeViewer(w).view(&t), nil
	})

	// A photo of a person, as a thumbnail (size s or l), for whoever reads
	// the tree, while the account that added it can still read it.
	s.record("GET /api/familytree/trees/{id}/people/{pid}/photo", "user")
	s.userRaw("GET /api/familytree/trees/{id}/people/{pid}/photo", func(rw http.ResponseWriter, r *http.Request) {
		db, w, err := s.familyTreeCtx(r)
		if err != nil {
			writeErr(rw, err)
			return
		}
		t, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			writeErr(rw, familyTreeErr(err))
			return
		}
		p := t.Person(r.PathValue("pid"))
		path := filepath.Clean(r.URL.Query().Get("path"))
		var ph *familytree.Photo
		if p != nil {
			if i := slices.IndexFunc(p.Photos, func(x familytree.Photo) bool { return x.Path == path }); i >= 0 {
				ph = &p.Photos[i]
			}
		}
		if ph == nil {
			writeErr(rw, notFound("photo not found"))
			return
		}
		it, ok := s.familyTreeViewer(w).photoVisible(*ph)
		if !ok {
			writeErr(rw, notFound("photo not found"))
			return
		}
		size := r.URL.Query().Get("size")
		if size != "l" {
			size = "s"
		}
		thumb, err := photos.Thumb(r.Context(), it, size)
		if err != nil {
			writeErr(rw, &Error{Status: http.StatusUnprocessableEntity, Msg: err.Error()})
			return
		}
		f, err := os.Open(thumb)
		if err != nil {
			writeErr(rw, notFound("thumbnail unavailable"))
			return
		}
		defer f.Close()
		rw.Header().Set("Content-Type", "image/jpeg")
		rw.Header().Set("X-Content-Type-Options", "nosniff")
		rw.Header().Set("Cache-Control", "private, max-age=604800")
		http.ServeContent(rw, r, "photo.jpg", time.Unix(it.Mtime, 0), f)
	})

	// The caller's Journal memories to link to a person (?q= words): only
	// those the Journal lets the caller read; none when it is off.
	s.user("GET /api/familytree/memories", func(r *http.Request) (any, error) {
		_, w, err := s.familyTreeCtx(r)
		if err != nil {
			return nil, err
		}
		v := s.familyTreeViewer(w)
		out := []familyTreeMemory{}
		if v.journal == nil {
			return map[string]any{"journal": false, "memories": out}, nil
		}
		q := r.URL.Query().Get("q")
		if len(q) > 200 {
			return nil, badRequest("invalid search")
		}
		for _, e := range v.journal.List(v.jw) {
			if !journal.Matches(&e, q) {
				continue
			}
			title := e.Title
			if title == "" {
				title = cutRunes(e.Text, 80)
			}
			out = append(out, familyTreeMemory{ID: e.ID, Title: title, Day: e.Day})
			if len(out) == 50 {
				break
			}
		}
		return map[string]any{"journal": true, "memories": out}, nil
	})

	// The accounts and groups a tree can be shared with.
	s.user("GET /api/familytree/people", func(r *http.Request) (any, error) {
		if _, _, err := s.familyTreeCtx(r); err != nil {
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
		return map[string][]string{"users": users, "groups": nonNil(familyTreeGroups())}, nil
	})

	s.admin("GET /api/familytree/settings", func(r *http.Request) (any, error) {
		return s.familyTreeSettings(), nil
	})

	s.admin("PUT /api/familytree/settings", func(r *http.Request) (any, error) {
		var req store.FamilyTreeApp
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := s.store.Update(func(st *store.State) error { st.FamilyTreeApp = req; return nil }); err != nil {
			return nil, err
		}
		if req.Off {
			s.audit(r, "familytree", "Family tree app turned off")
		} else {
			s.audit(r, "familytree", "Family tree app turned on")
		}
		return s.familyTreeSettings(), nil
	})
}

// familyTreeSettings is the administrator's view of the app.
func (s *Server) familyTreeSettings() map[string]any {
	var set store.FamilyTreeApp
	s.store.Read(func(st *store.State) { set = st.FamilyTreeApp })
	trees, people := 0, 0
	if db, err := s.familyTreeDB(); err == nil {
		trees, people = db.Count()
	}
	return map[string]any{"off": set.Off, "trees": trees, "people": people}
}
