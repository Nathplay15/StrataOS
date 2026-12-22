package api

import (
	"log/slog"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"strataos/internal/accounts"
	"strataos/internal/confbackup"
	"strataos/internal/i18n"
	"strataos/internal/photos"
	"strataos/internal/store"
)

// Family albums (0.19.1): sharing with people and groups (view or add
// photos), comments and likes, the family activity feed and its
// notifications. The album basics are in h_albums.go.

// albumGroupList lists the groups an album can be shared with (a
// variable for the tests).
var albumGroupList = func() []string {
	gl, err := accounts.ListGroups()
	if err != nil {
		return nil
	}
	var out []string
	for _, g := range gl {
		if !g.System && !accounts.SensitiveGroup(g.Name) {
			out = append(out, g.Name)
		}
	}
	return out
}

// errFamilyOff: an administrator turned the family albums off.
var errFamilyOff = forbidden("family albums are turned off on this NAS")

// albumEventView is a line of the feed as an account sees it.
type albumEventView struct {
	store.AlbumEvent
	AlbumName string `json:"albumName"`
	UserName  string `json:"userName"` // full name, else the account
	Cover     string `json:"cover,omitempty"`
}

// albumCommentView is a comment with the name of its author.
type albumCommentView struct {
	store.AlbumComment
	UserName string `json:"userName"`
	Mine     bool   `json:"mine,omitempty"`
}

// cleanComment keeps the text of a comment as plain text: control
// characters out (new lines kept), trimmed, at most MaxCommentRunes. It is
// always shown as text (never as HTML), so markup is just text.
func cleanComment(s string) (string, error) {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\n' {
			return r
		}
		if unicode.IsControl(r) || r == ' ' || r == ' ' || (r >= '‪' && r <= '‮') || (r >= '⁦' && r <= '⁩') {
			return -1
		}
		return r
	}, strings.ReplaceAll(s, "\r\n", "\n")))
	if s == "" {
		return "", badRequest("the comment is empty")
	}
	if utf8.RuneCountInString(s) > store.MaxCommentRunes {
		return "", badRequest("the comment is too long")
	}
	return s, nil
}

// addAlbumEventLocked records a line of the feed (the store lock is held).
// Photos added by the same person to the same album within ten minutes
// make one line ("Alice added 12 photos"), moved to the top as new.
func addAlbumEventLocked(st *store.State, e store.AlbumEvent) int64 {
	p := &st.Photos
	if p.NextEvent < 1 {
		p.NextEvent = 1
		for _, x := range p.Activity {
			p.NextEvent = max(p.NextEvent, x.ID+1)
		}
	}
	e.Time = time.Now()
	if e.Kind == "add" && len(p.Activity) > 0 {
		last := p.Activity[len(p.Activity)-1]
		if last.Kind == "add" && last.Album == e.Album && last.User == e.User && e.Time.Sub(last.Time) < 10*time.Minute {
			e.Count += last.Count
			p.Activity = p.Activity[:len(p.Activity)-1]
		}
	}
	e.ID = p.NextEvent
	p.NextEvent++
	p.Activity = append(p.Activity, e)
	if n := len(p.Activity); n > store.MaxAlbumActivity {
		p.Activity = slices.Clone(p.Activity[n-store.MaxAlbumActivity:])
	}
	return e.ID
}

// albumAudience lists the accounts who see an album, its owner included
// (the members of its groups too), enabled ones only.
func (s *Server) albumAudience(a *store.Album) []string {
	var users []string
	s.store.Read(func(st *store.State) {
		for _, u := range st.Users {
			if !u.Disabled {
				users = append(users, u.Username)
			}
		}
	})
	gc := groupCache{}
	var out []string
	for _, u := range users {
		var groups []string
		if u != a.Owner && slices.ContainsFunc(a.Members, func(m store.AlbumMember) bool { return m.Group }) {
			groups = gc.of(u)
		}
		if albumRole(a, u, groups, false) != "" {
			out = append(out, u)
		}
	}
	return out
}

// albumNotify tells the other people of an album what someone did: a push
// to their phones and installed web apps (the feed in Photos shows it too).
// Comments and likes go to the owner and to whoever the photo belongs to;
// added photos go to everyone.
func (s *Server) albumNotify(albumID, actor, kind string, count int, photo ...string) {
	s.bg.Go(func() {
		var a store.Album
		var found, off bool
		s.store.Read(func(st *store.State) {
			if x := st.AlbumRef(albumID); x != nil {
				a, found = cloneAlbum(x), true
			}
			off = st.Photos.FamilyOff
		})
		if !found || off || !albumShared(&a) {
			return
		}
		var to []string
		switch kind {
		case "add":
			to = s.albumAudience(&a)
		default:
			to = []string{a.Owner}
			if len(photo) > 0 && photo[0] != "" {
				to = append(to, adderOf(&a, photo[0]))
			}
		}
		var targets []pushTarget
		lang := map[string]string{}
		var name string
		var nasLang string
		s.store.Read(func(st *store.State) {
			nasLang = st.Settings.NotifyLang
			name = actor
			if u := st.User(actor); u != nil && u.FullName != "" {
				name = u.FullName
			}
			for _, who := range to {
				if who == actor {
					continue
				}
				u := st.User(who)
				if u == nil || u.Disabled {
					continue
				}
				lang[who] = firstNonEmpty(u.Lang, st.Settings.NotifyLang)
				for _, d := range u.MobileDevices {
					if d.PushURL != "" && !slices.ContainsFunc(targets, func(t pushTarget) bool { return t.dev.ID == d.ID && t.user == who }) {
						targets = append(targets, pushTarget{who, d})
					}
				}
			}
		})
		key, args := albumEventKey(kind, count), []string{name, a.Name, strconv.Itoa(count)}
		for _, t := range targets {
			l := firstNonEmpty(lang[t.user], nasLang)
			e := mobileEvent{Time: time.Now(), Level: "info", Subject: i18n.T(l, "Family albums"), Message: i18n.Key(l, key, args...), Kind: "photos", Action: "open", Link: "/photos"}
			if err := s.pushDevice(t.user, t.dev, e); err != nil {
				slog.Debug("album notification not pushed", "user", t.user, "err", err)
			}
		}
	})
}

// albumEventKey is the server text of a feed line ({0} the person, {1} the
// album, {2} the count).
func albumEventKey(kind string, count int) string {
	switch kind {
	case "add":
		if count == 1 {
			return "{0} added a photo to {1}"
		}
		return "{0} added {2} photos to {1}"
	case "comment":
		return "{0} commented in {1}"
	case "like":
		return "{0} liked a photo of {1}"
	case "share":
		return "{0} shared the album {1} with you"
	}
	return "{0} changed {1}"
}

func (s *Server) familyOff() bool {
	var off bool
	s.store.Read(func(st *store.State) { off = st.Photos.FamilyOff })
	return off
}

// albumPhotoVisible checks that photo ("" = the album itself) is in the
// album and shown to its people now.
func (s *Server) albumPhotoVisible(a store.Album, photo string) error {
	if photo == "" {
		return nil
	}
	if !s.albumAllow(a, groupCache{})(photo) {
		return notFound("photo not found")
	}
	if _, ok := photos.Default.Get(photo); !ok {
		return notFound("photo not found")
	}
	return nil
}

func (s *Server) albumFamilyRoutes() {
	// Whether family albums are on (anyone: the page adapts), and the switch
	// (administrators).
	s.user("GET /api/photos/albums/settings", func(r *http.Request) (any, error) {
		return map[string]bool{"family": !s.familyOff()}, nil
	})
	s.admin("PUT /api/photos/albums/settings", func(r *http.Request) (any, error) {
		var req struct {
			Family bool `json:"family"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		err := s.store.Update(func(st *store.State) error { st.Photos.FamilyOff = !req.Family; return nil })
		if err == nil {
			s.audit(r, "photos", map[bool]string{true: "Family albums turned on", false: "Family albums turned off"}[req.Family])
		}
		return map[string]bool{"family": req.Family}, err
	})

	// The people and groups an album can be shared with.
	s.user("GET /api/photos/albums/people", func(r *http.Request) (any, error) {
		if s.familyOff() {
			return nil, errFamilyOff
		}
		me := userOf(r)
		type person struct {
			Name     string `json:"name"`
			FullName string `json:"fullName,omitempty"`
		}
		users := []person{}
		s.store.Read(func(st *store.State) {
			for _, u := range st.Users {
				if !u.Disabled && u.Username != me {
					users = append(users, person{u.Username, u.FullName})
				}
			}
		})
		groups := albumGroupList()
		if groups == nil {
			groups = []string{}
		}
		return map[string]any{"users": users, "groups": groups}, nil
	})

	// Share with people and groups (members, each with a role), or, as in
	// 0.18, with accounts in view only (with). Replaces the list; an empty
	// one takes the sharing off. The owner only.
	s.user("PUT /api/photos/albums/{id}/share", func(r *http.Request) (any, error) {
		var req struct {
			With    []string            `json:"with"`
			Members []store.AlbumMember `json:"members"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		id, me := r.PathValue("id"), userOf(r)
		a, role, err := s.albumFor(r, id)
		if err != nil {
			return nil, err
		}
		if role != roleOwner {
			return nil, forbidden("only the owner of the album can change this")
		}
		if s.familyOff() {
			return nil, errFamilyOff
		}
		members, err := s.checkAlbumMembers(req.With, req.Members, me)
		if err != nil {
			return nil, err
		}
		before := s.albumAudience(&a)
		var with []string
		err = s.store.Update(func(st *store.State) error {
			x := st.AlbumRef(id)
			if x == nil || x.Owner != me {
				return notFound("album not found")
			}
			x.With, x.Members = nil, members
			if len(members) > 0 {
				addAlbumEventLocked(st, store.AlbumEvent{Album: id, User: me, Kind: "share"})
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		names := []string{}
		for _, m := range members {
			if !m.Group {
				with = append(with, m.Name)
			}
			names = append(names, map[bool]string{true: "@", false: ""}[m.Group]+m.Name+" ("+m.Role+")")
		}
		s.audit(r, "album share", id+": "+strings.Join(names, ", "))
		// The people who just received it are told.
		a.With, a.Members = nil, members
		var fresh []string
		for _, u := range s.albumAudience(&a) {
			if u != me && !slices.Contains(before, u) {
				fresh = append(fresh, u)
			}
		}
		if len(fresh) > 0 {
			s.albumShareNotify(id, me, fresh)
		}
		if with == nil {
			with = []string{}
		}
		return map[string]any{"with": with, "members": members}, nil
	})

	// Comments of an album (photo="") or of one of its photos, with the
	// likes.
	s.user("GET /api/photos/albums/{id}/comments", func(r *http.Request) (any, error) {
		a, _, err := s.albumFor(r, r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		photo := cleanPhotoParam(r.URL.Query().Get("photo"))
		if err := s.albumPhotoVisible(a, photo); err != nil {
			return nil, err
		}
		me := userOf(r)
		names := s.fullNames()
		out := []albumCommentView{}
		for _, c := range a.Comments {
			if c.Photo == photo {
				out = append(out, albumCommentView{c, firstNonEmpty(names[c.User], c.User), c.User == me})
			}
		}
		likes := slices.Clone(a.Likes[photo])
		likeNames := []string{}
		for _, u := range likes {
			likeNames = append(likeNames, firstNonEmpty(names[u], u))
		}
		return map[string]any{"comments": out, "likes": len(likes), "liked": slices.Contains(likes, me), "likedBy": likeNames}, nil
	})

	s.user("POST /api/photos/albums/{id}/comments", func(r *http.Request) (any, error) {
		var req struct {
			Photo string `json:"photo"`
			Text  string `json:"text"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		id, me := r.PathValue("id"), userOf(r)
		a, _, err := s.albumFor(r, id)
		if err != nil {
			return nil, err
		}
		if s.familyOff() {
			return nil, errFamilyOff
		}
		photo := cleanPhotoParam(req.Photo)
		if err := s.albumPhotoVisible(a, photo); err != nil {
			return nil, err
		}
		text, err := cleanComment(req.Text)
		if err != nil {
			return nil, err
		}
		c := store.AlbumComment{ID: newLinkID()[:12], User: me, Photo: photo, Text: text, Time: time.Now()}
		err = s.store.Update(func(st *store.State) error {
			x := st.AlbumRef(id)
			if x == nil {
				return notFound("album not found")
			}
			x.Comments = append(x.Comments, c)
			if n := len(x.Comments); n > store.MaxAlbumComments {
				x.Comments = slices.Clone(x.Comments[n-store.MaxAlbumComments:])
			}
			addAlbumEventLocked(st, store.AlbumEvent{Album: id, User: me, Kind: "comment", Photo: photo})
			return nil
		})
		if err != nil {
			return nil, err
		}
		s.albumNotify(id, me, "comment", 0, photo)
		return c, nil
	})

	// Its author or the owner of the album deletes a comment.
	s.user("DELETE /api/photos/albums/{id}/comments/{cid}", func(r *http.Request) (any, error) {
		id, cid, me := r.PathValue("id"), r.PathValue("cid"), userOf(r)
		_, role, err := s.albumFor(r, id)
		if err != nil {
			return nil, err
		}
		return nil, s.store.Update(func(st *store.State) error {
			x := st.AlbumRef(id)
			if x == nil {
				return notFound("album not found")
			}
			i := slices.IndexFunc(x.Comments, func(c store.AlbumComment) bool { return c.ID == cid })
			if i < 0 {
				return notFound("comment not found")
			}
			if x.Comments[i].User != me && role != roleOwner {
				return forbidden("only its author or the owner of the album can delete this comment")
			}
			x.Comments = slices.Delete(x.Comments, i, i+1)
			return nil
		})
	})

	// Like (on) or unlike a photo of the album, or the album (photo "").
	s.user("PUT /api/photos/albums/{id}/like", func(r *http.Request) (any, error) {
		var req struct {
			Photo string `json:"photo"`
			On    bool   `json:"on"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		id, me := r.PathValue("id"), userOf(r)
		a, _, err := s.albumFor(r, id)
		if err != nil {
			return nil, err
		}
		if s.familyOff() {
			return nil, errFamilyOff
		}
		photo := cleanPhotoParam(req.Photo)
		if err := s.albumPhotoVisible(a, photo); err != nil {
			return nil, err
		}
		changed := false
		n := 0
		err = s.store.Update(func(st *store.State) error {
			x := st.AlbumRef(id)
			if x == nil {
				return notFound("album not found")
			}
			cur := x.Likes[photo]
			has := slices.Contains(cur, me)
			switch {
			case req.On && !has:
				if x.Likes == nil {
					x.Likes = map[string][]string{}
				}
				x.Likes[photo] = append(cur, me)
				changed = true
				addAlbumEventLocked(st, store.AlbumEvent{Album: id, User: me, Kind: "like", Photo: photo})
			case !req.On && has:
				x.Likes[photo] = slices.DeleteFunc(slices.Clone(cur), func(u string) bool { return u == me })
				if len(x.Likes[photo]) == 0 {
					delete(x.Likes, photo)
				}
			}
			n = len(x.Likes[photo])
			return nil
		})
		if err == nil && changed {
			s.albumNotify(id, me, "like", 0, photo)
		}
		return map[string]any{"likes": n, "liked": req.On}, err
	})

	// The family activity feed: what happened in the albums the caller sees
	// (newest first), and how many lines she has not read.
	s.user("GET /api/photos/activity", func(r *http.Request) (any, error) {
		if s.familyOff() {
			return map[string]any{"items": []albumEventView{}, "unread": 0, "family": false}, nil
		}
		me := userOf(r)
		limit := min(max(qInt(r, "limit", 50), 1), 200)
		var events []store.AlbumEvent
		albums := map[string]store.Album{}
		var seen int64
		s.store.Read(func(st *store.State) {
			events = slices.Clone(st.Photos.Activity)
			for _, a := range st.Photos.Albums {
				albums[a.ID] = cloneAlbum(a)
			}
			seen = st.Photos.Seen[me]
		})
		names := s.fullNames()
		gc := groupCache{}
		roles := map[string]string{}
		allows := map[string]func(string) bool{}
		covers := map[string]string{}
		out := []albumEventView{}
		unread := 0
		for i := len(events) - 1; i >= 0 && len(out) < limit; i-- {
			e := events[i]
			a, ok := albums[e.Album]
			if !ok {
				continue
			}
			role, done := roles[a.ID]
			if !done {
				var groups []string
				if a.Owner != me {
					groups = gc.of(me)
				}
				role = albumRole(&a, me, groups, false)
				roles[a.ID] = role
			}
			if role == "" {
				continue
			}
			if allows[a.ID] == nil {
				allows[a.ID] = s.albumAllow(a, gc)
			}
			allow := allows[a.ID]
			if e.Photo != "" && !allow(e.Photo) {
				e.Photo = "" // no longer shown: the line stays, without the picture
			}
			if _, ok := covers[a.ID]; !ok {
				covers[a.ID] = albumCover(a, allow)
			}
			v := albumEventView{AlbumEvent: e, AlbumName: a.Name, UserName: firstNonEmpty(names[e.User], e.User), Cover: firstNonEmpty(e.Photo, covers[a.ID])}
			if e.ID > seen && e.User != me {
				unread++
			}
			out = append(out, v)
		}
		return map[string]any{"items": out, "unread": unread, "family": true}, nil
	})

	// Marks the feed as read up to an id (0: all of it).
	s.user("POST /api/photos/activity/read", func(r *http.Request) (any, error) {
		var req struct {
			UpTo int64 `json:"upTo"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		me := userOf(r)
		return nil, s.store.Update(func(st *store.State) error {
			last := st.Photos.NextEvent - 1
			if req.UpTo <= 0 || req.UpTo > last {
				req.UpTo = last
			}
			if st.Photos.Seen == nil {
				st.Photos.Seen = map[string]int64{}
			}
			if req.UpTo > st.Photos.Seen[me] || st.Photos.Seen[me] > last {
				st.Photos.Seen[me] = req.UpTo
			}
			return nil
		})
	})
}

// albumShareNotify tells the people who just received an album.
func (s *Server) albumShareNotify(id, actor string, to []string) {
	s.bg.Go(func() {
		var a store.Album
		var found bool
		var targets []pushTarget
		lang := map[string]string{}
		name := actor
		s.store.Read(func(st *store.State) {
			if x := st.AlbumRef(id); x != nil {
				a, found = cloneAlbum(x), true
			}
			if u := st.User(actor); u != nil && u.FullName != "" {
				name = u.FullName
			}
			for _, who := range to {
				if u := st.User(who); u != nil && !u.Disabled {
					lang[who] = firstNonEmpty(u.Lang, st.Settings.NotifyLang)
					for _, d := range u.MobileDevices {
						if d.PushURL != "" {
							targets = append(targets, pushTarget{who, d})
						}
					}
				}
			}
		})
		if !found {
			return
		}
		for _, t := range targets {
			l := lang[t.user]
			e := mobileEvent{Time: time.Now(), Level: "info", Subject: i18n.T(l, "Family albums"), Message: i18n.Key(l, albumEventKey("share", 0), name, a.Name), Kind: "photos", Action: "open", Link: "/photos"}
			if err := s.pushDevice(t.user, t.dev, e); err != nil {
				slog.Debug("album notification not pushed", "user", t.user, "err", err)
			}
		}
	})
}

// albumCover is the newest photo of the album shown to its people.
func albumCover(a store.Album, allow func(string) bool) string {
	var cover string
	var newest int64
	for _, p := range a.Items {
		it, ok := photos.Default.Get(p)
		if ok && it.Date > newest && allow(p) {
			newest, cover = it.Date, p
		}
	}
	return cover
}

// checkAlbumMembers validates the sharing of an album: accounts that exist
// (a typo refuses the whole list), groups that can be shared with, roles
// view or add; never the owner herself, no duplicates.
func (s *Server) checkAlbumMembers(with []string, members []store.AlbumMember, owner string) ([]store.AlbumMember, error) {
	if len(with)+len(members) > store.MaxAlbumMembers {
		return nil, badRequest("too many people")
	}
	all := slices.Clone(members)
	for _, w := range with {
		all = append(all, store.AlbumMember{Name: w, Role: store.AlbumView})
	}
	var users []string
	for _, m := range all {
		if !m.Group {
			users = append(users, m.Name)
		}
	}
	if _, err := s.usersExist(users); err != nil {
		return nil, err
	}
	var groups []string
	out := []store.AlbumMember{}
	for _, m := range all {
		m.Name = strings.TrimSpace(m.Name)
		if m.Name == "" || (!m.Group && m.Name == owner) {
			continue
		}
		if m.Role == "" {
			m.Role = store.AlbumView
		}
		if m.Role != store.AlbumView && m.Role != store.AlbumAdd {
			return nil, badRequest("invalid role")
		}
		if m.Group {
			if groups == nil {
				groups = albumGroupList()
			}
			if !slices.Contains(groups, m.Name) {
				return nil, badRequest("unknown group: " + m.Name)
			}
		}
		if i := slices.IndexFunc(out, func(x store.AlbumMember) bool { return x.Name == m.Name && x.Group == m.Group }); i >= 0 {
			if m.Role == store.AlbumAdd {
				out[i].Role = store.AlbumAdd
			}
			continue
		}
		out = append(out, m)
	}
	return out, nil
}

// fullNames maps accounts to their full names.
func (s *Server) fullNames() map[string]string {
	out := map[string]string{}
	s.store.Read(func(st *store.State) {
		for _, u := range st.Users {
			if u.FullName != "" {
				out[u.Username] = u.FullName
			}
		}
	})
	return out
}

func cleanPhotoParam(p string) string {
	if p == "" {
		return ""
	}
	return filepath.Clean("/" + p)
}

// albums (configuration import) creates the albums of the file that are
// missing here, owner and texts checked like through the interface.
func (im *importer) albums() {
	im.each("albums", func(it confbackup.Item) error {
		i := slices.IndexFunc(im.p.full.Albums, func(a store.Album) bool { return a.ID == it.Key })
		if i < 0 {
			return notFound("album not found")
		}
		a := cloneAlbum(&im.p.full.Albums[i])
		name, err := validAlbumName(a.Name)
		if err != nil {
			return err
		}
		a.Name = name
		if a.ID == "" || len(a.ID) > 40 || len(a.Items) > 50000 || len(a.Members)+len(a.With) > store.MaxAlbumMembers {
			return badRequest("invalid album")
		}
		for k := range a.Items {
			a.Items[k] = filepath.Clean(a.Items[k])
		}
		var comments []store.AlbumComment
		for _, c := range a.Comments {
			if t, err := cleanComment(c.Text); err == nil {
				c.Text = t
				comments = append(comments, c)
			}
		}
		if n := len(comments); n > store.MaxAlbumComments {
			comments = comments[n-store.MaxAlbumComments:]
		}
		a.Comments = comments
		a.Members = slices.DeleteFunc(a.Members, func(m store.AlbumMember) bool {
			return m.Name == "" || (m.Role != store.AlbumView && m.Role != store.AlbumAdd)
		})
		return im.s.store.Update(func(st *store.State) error {
			if st.User(a.Owner) == nil {
				return notFound("account not found: " + a.Owner)
			}
			if st.AlbumRef(a.ID) != nil {
				return nil
			}
			if len(st.Photos.Albums) >= 10000 {
				return badRequest("too many albums")
			}
			st.Photos.Albums = append(st.Photos.Albums, &a)
			return nil
		})
	})
}
