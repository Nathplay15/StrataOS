package api

import (
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"strataos/internal/accounts"
	"strataos/internal/photos"
	"strataos/internal/store"
)

// Albums of the Photos app. An album is a named selection of photos of one
// account (its owner). Family albums (0.19.1, h_albums_family.go): the
// owner shares it with people and groups, who view it or also add their
// own photos (role "add"), comment and like.
//
// Photos never move: an album only lists paths. Each photo is shown, to
// everyone who may see the album, while the account that added it (the
// owner, or a contributor) is still in the album and can still read it now
// (share permissions and ACLs, checked on every request) — like a share
// link, where the owner chose what to show. Nobody can add a photo they
// cannot read themselves.

// albumView is an album as listed in Photos.
type albumView struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Count   int       `json:"count"`
	Cover   string    `json:"cover,omitempty"`
	Created time.Time `json:"created"`
	Shared  bool      `json:"shared"`
	// From is the owner, when the album was received (shared with me).
	From string `json:"from,omitempty"`
	// With are the accounts the album is shared with (the owner only).
	With []string `json:"with,omitempty"`
	// Family albums: the caller's role (owner | add | view), the people and
	// groups it is shared with (the owner only), comments and likes.
	Role     string              `json:"role"`
	Members  []store.AlbumMember `json:"members,omitempty"`
	Comments int                 `json:"comments,omitempty"`
	Likes    int                 `json:"likes,omitempty"`
}

// Album roles of the caller.
const (
	roleOwner = "owner"
	roleAdd   = store.AlbumAdd
	roleView  = store.AlbumView
)

// albumUserGroups returns the groups of an account (a variable for the tests).
var albumUserGroups = accounts.UserGroups

func validAlbumName(n string) (string, error) {
	n = strings.TrimSpace(n)
	if n == "" || utf8.RuneCountInString(n) > 80 || strings.ContainsAny(n, "\n\r") {
		return "", badRequest("invalid album name")
	}
	return n, nil
}

// albumRole is the role of an account in an album ("" = none). With, the
// sharing of 0.18, reads as view-only members. Family albums turned off by
// an administrator leave the owner alone with her album.
func albumRole(a *store.Album, me string, groups []string, familyOff bool) string {
	if a.Owner == me {
		return roleOwner
	}
	if familyOff || me == "" {
		return ""
	}
	role := ""
	if slices.Contains(a.With, me) {
		role = roleView
	}
	for _, m := range a.Members {
		if (!m.Group && m.Name == me) || (m.Group && slices.Contains(groups, m.Name)) {
			if m.Role == store.AlbumAdd {
				return roleAdd
			}
			role = roleView
		}
	}
	return role
}

// groupCache looks the groups of accounts up once per request.
type groupCache map[string][]string

func (g groupCache) of(user string) []string {
	if v, ok := g[user]; ok {
		return v
	}
	v := albumUserGroups(user)
	g[user] = v
	return v
}

// cloneAlbum is a deep copy, safe outside the store lock.
func cloneAlbum(x *store.Album) store.Album {
	a := *x
	a.Items = slices.Clone(x.Items)
	a.With = slices.Clone(x.With)
	a.Members = slices.Clone(x.Members)
	a.Comments = slices.Clone(x.Comments)
	if x.AddedBy != nil {
		a.AddedBy = make(map[string]string, len(x.AddedBy))
		for k, v := range x.AddedBy {
			a.AddedBy[k] = v
		}
	}
	if x.Likes != nil {
		a.Likes = make(map[string][]string, len(x.Likes))
		for k, v := range x.Likes {
			a.Likes[k] = slices.Clone(v)
		}
	}
	return a
}

// albumFor returns a copy of an album the caller may see, and her role.
func (s *Server) albumFor(r *http.Request, id string) (store.Album, string, error) {
	var a store.Album
	var off, found bool
	s.store.Read(func(st *store.State) {
		if x := st.AlbumRef(id); x != nil {
			a, found = cloneAlbum(x), true
		}
		off = st.Photos.FamilyOff
	})
	if !found {
		return a, "", notFound("album not found")
	}
	me := userOf(r)
	var groups []string
	if a.Owner != me && !off {
		groups = albumUserGroups(me)
	}
	role := albumRole(&a, me, groups, off)
	if role == "" {
		return store.Album{}, "", notFound("album not found")
	}
	return a, role, nil
}

// adderOf is the account a photo of the album was added by.
func adderOf(a *store.Album, p string) string {
	if who := a.AddedBy[p]; who != "" {
		return who
	}
	return a.Owner
}

// albumAllow is the predicate of the photos of an album everyone who sees
// it is shown: in the album, and readable now by the account that added it,
// who is still in the album. One ACL predicate per adder (made once).
func (s *Server) albumAllow(a store.Album, gc groupCache) func(string) bool {
	var off bool
	s.store.Read(func(st *store.State) { off = st.Photos.FamilyOff })
	in := make(map[string]bool, len(a.Items))
	for _, p := range a.Items {
		in[p] = true
	}
	preds := map[string]func(string) bool{}
	return func(p string) bool {
		if !in[p] {
			return false
		}
		who := adderOf(&a, p)
		pred, ok := preds[who]
		if !ok {
			if who != a.Owner && albumRole(&a, who, gc.of(who), off) == "" {
				pred = func(string) bool { return false }
			} else {
				pred = s.ownerAllow(who)
			}
			preds[who] = pred
		}
		return pred(p)
	}
}

func (s *Server) albumRoutes() {
	s.user("GET /api/photos/albums", func(r *http.Request) (any, error) {
		me := userOf(r)
		out := []albumView{}
		shared := map[string]bool{}
		var albums []store.Album
		var off bool
		s.store.Read(func(st *store.State) {
			for _, l := range st.Links {
				if l.Album != "" && (l.Expires.IsZero() || time.Now().Before(l.Expires)) {
					shared[l.Album] = true
				}
			}
			for _, a := range st.Photos.Albums {
				albums = append(albums, cloneAlbum(a))
			}
			off = st.Photos.FamilyOff
		})
		gc := groupCache{}
		for _, a := range albums {
			var groups []string
			if a.Owner != me && !off {
				groups = gc.of(me)
			}
			role := albumRole(&a, me, groups, off)
			if role == "" {
				continue
			}
			v := albumView{ID: a.ID, Name: a.Name, Created: a.Created, Role: role, Comments: len(a.Comments)}
			if role != roleOwner {
				// Received: it says who shared it.
				v.From = a.Owner
			} else {
				v.Shared = shared[a.ID] || len(a.With) > 0 || len(a.Members) > 0
				v.With = slices.Clone(a.With)
				v.Members = slices.Clone(a.Members)
			}
			allow := s.albumAllow(a, gc)
			var newest int64
			for _, p := range a.Items {
				it, ok := photos.Default.Get(p)
				if !ok || !allow(p) {
					continue
				}
				v.Count++
				if it.Date > newest {
					newest, v.Cover = it.Date, p
				}
			}
			for _, l := range a.Likes {
				v.Likes += len(l)
			}
			out = append(out, v)
		}
		slices.SortFunc(out, func(a, b albumView) int { return b.Created.Compare(a.Created) })
		return out, nil
	})

	s.user("POST /api/photos/albums", func(r *http.Request) (any, error) {
		var req struct {
			Name  string   `json:"name"`
			Items []string `json:"items"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		name, err := validAlbumName(req.Name)
		if err != nil {
			return nil, err
		}
		items, err := s.checkAlbumItems(r, req.Items)
		if err != nil {
			return nil, err
		}
		a := &store.Album{ID: newLinkID()[:12], Name: name, Owner: userOf(r), Items: items, Created: time.Now()}
		err = s.store.Update(func(st *store.State) error {
			if len(st.Photos.Albums) >= 10000 {
				return badRequest("too many albums")
			}
			st.Photos.Albums = append(st.Photos.Albums, a)
			return nil
		})
		return map[string]string{"id": a.ID}, err
	})

	// Rename (the owner) and/or add or remove photos: the owner adds and
	// removes any; a contributor adds hers and takes back only hers.
	s.user("PUT /api/photos/albums/{id}", func(r *http.Request) (any, error) {
		var req struct {
			Name   string   `json:"name"`
			Add    []string `json:"add"`
			Remove []string `json:"remove"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if len(req.Remove) > 50000 {
			return nil, badRequest("too many photos")
		}
		id, me := r.PathValue("id"), userOf(r)
		_, role, err := s.albumFor(r, id)
		if err != nil {
			return nil, err
		}
		owner := role == roleOwner
		if (req.Name != "" && !owner) || (len(req.Add) > 0 && role != roleOwner && role != roleAdd) {
			return nil, forbidden("only the owner of the album can change this")
		}
		var name string
		if req.Name != "" {
			n, err := validAlbumName(req.Name)
			if err != nil {
				return nil, err
			}
			name = n
		}
		add, err := s.checkAlbumItems(r, req.Add)
		if err != nil {
			return nil, err
		}
		added := 0
		err = s.store.Update(func(st *store.State) error {
			a := st.AlbumRef(id)
			if a == nil {
				return notFound("album not found")
			}
			if name != "" {
				a.Name = name
			}
			for _, p := range add {
				if slices.Contains(a.Items, p) {
					continue
				}
				a.Items = append(a.Items, p)
				added++
				if !owner {
					if a.AddedBy == nil {
						a.AddedBy = map[string]string{}
					}
					a.AddedBy[p] = me
				}
			}
			if len(req.Remove) > 0 {
				drop := map[string]bool{}
				for _, p := range req.Remove {
					if owner || a.AddedBy[p] == me {
						drop[p] = true
					}
				}
				a.Items = slices.DeleteFunc(a.Items, func(p string) bool { return drop[p] })
				for p := range drop {
					delete(a.AddedBy, p)
					delete(a.Likes, p)
				}
				a.Comments = slices.DeleteFunc(a.Comments, func(c store.AlbumComment) bool { return c.Photo != "" && drop[c.Photo] })
			}
			if len(a.Items) > 50000 {
				return badRequest("too many photos in the album")
			}
			if added > 0 && albumShared(a) {
				addAlbumEventLocked(st, store.AlbumEvent{Album: id, User: me, Kind: "add", Count: added})
			}
			return nil
		})
		if err == nil && added > 0 {
			s.albumNotify(id, me, "add", added)
		}
		return nil, err
	})

	s.user("DELETE /api/photos/albums/{id}", func(r *http.Request) (any, error) {
		id, me := r.PathValue("id"), userOf(r)
		_, role, err := s.albumFor(r, id)
		if err != nil {
			return nil, err
		}
		if role != roleOwner {
			return nil, forbidden("only the owner of the album can change this")
		}
		return nil, s.store.Update(func(st *store.State) error {
			st.Photos.Albums = slices.DeleteFunc(st.Photos.Albums, func(a *store.Album) bool { return a.ID == id && a.Owner == me })
			st.Photos.Activity = slices.DeleteFunc(st.Photos.Activity, func(e store.AlbumEvent) bool { return e.Album == id })
			// Its share links go with it.
			st.Links = slices.DeleteFunc(st.Links, func(l *store.ShareLink) bool { return l.Album == id && l.Owner == me })
			return nil
		})
	})

	s.albumFamilyRoutes()
}

// albumShared tells whether an album is seen by anyone but its owner.
func albumShared(a *store.Album) bool { return len(a.With) > 0 || len(a.Members) > 0 }

// usersExist keeps the names that really are accounts, without duplicates.
// A name that does not exist refuses the whole share: a typo must not share
// with nobody, and it must not share with a stranger either.
func (s *Server) usersExist(names []string) ([]string, error) {
	if len(names) > 100 {
		return nil, badRequest("too many users")
	}
	var out []string
	var err error
	s.store.Read(func(st *store.State) {
		for _, n := range names {
			n = strings.TrimSpace(n)
			if n == "" || slices.Contains(out, n) {
				continue
			}
			if st.User(n) == nil {
				err = badRequest("unknown account: " + n)
				return
			}
			out = append(out, n)
		}
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ownerAllow is the ACL predicate of an album owner (or contributor): a
// received album (or a public album link) only shows photos the account
// that added them can still read, and a disabled or deleted account shows
// nothing.
func (s *Server) ownerAllow(owner string) func(string) bool {
	admin, ok := false, false
	s.store.Read(func(st *store.State) {
		if u := st.User(owner); u != nil && !u.Disabled {
			admin, ok = u.Role == "admin", true
		}
	})
	if !ok {
		return func(string) bool { return false }
	}
	return s.aclAllowFor(owner, admin)
}

// sharedWithMe reports whether path is a photo of an album the caller sees
// that its adder can still read now (see sharedTarget).
func (s *Server) sharedWithMe(r *http.Request, path string) bool {
	_, ok := s.sharedTarget(r, path)
	return ok
}

// sharedTarget returns, read-only, the photo path of an album the caller
// sees, as the account that added it reaches it: that account's current
// access is checked on every request (a share closed to her closes the
// album photo too), and she must still be in the album.
func (s *Server) sharedTarget(r *http.Request, path string) (target, bool) {
	me := userOf(r)
	var albums []store.Album
	var off bool
	s.store.Read(func(st *store.State) {
		off = st.Photos.FamilyOff
		for _, a := range st.Photos.Albums {
			if slices.Contains(a.Items, path) {
				albums = append(albums, cloneAlbum(a))
			}
		}
	})
	gc := groupCache{}
	for _, a := range albums {
		var groups []string
		if a.Owner != me && !off {
			groups = gc.of(me)
		}
		if albumRole(&a, me, groups, off) == "" {
			continue
		}
		if t, ok := s.albumPhotoTarget(&a, path, gc, off); ok {
			return t, true
		}
	}
	return target{}, false
}

// albumPhotoTarget locates a photo of an album, read-only, as the account
// that added it (still in the album, enabled) reaches it now.
func (s *Server) albumPhotoTarget(a *store.Album, path string, gc groupCache, off bool) (target, bool) {
	who := adderOf(a, path)
	if who != a.Owner && albumRole(a, who, gc.of(who), off) == "" {
		return target{}, false
	}
	var admin, ok bool
	s.store.Read(func(st *store.State) {
		if u := st.User(who); u != nil && !u.Disabled {
			admin, ok = u.Role == "admin", true
		}
	})
	if !ok {
		return target{}, false
	}
	t, err := s.locateFor(who, admin, path)
	if err != nil || !t.acc.read || t.acc.ancestor || t.rel == "." {
		return target{}, false
	}
	if !s.aclAllowFor(who, admin)(path) {
		return target{}, false // closed by ACL since it was added
	}
	t.acc.write, t.acc.e2eWrite = false, false
	return t, true
}

// checkAlbumItems keeps indexed photos the user can read.
func (s *Server) checkAlbumItems(r *http.Request, items []string) ([]string, error) {
	if len(items) > 50000 {
		return nil, badRequest("too many photos")
	}
	allow := s.aclAllow(r)
	out := []string{}
	for _, p := range items {
		p = filepath.Clean(p)
		if _, ok := photos.Default.Get(p); !ok || !allow(p) {
			return nil, notFound("photo not found: " + filepath.Base(p))
		}
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out, nil
}
