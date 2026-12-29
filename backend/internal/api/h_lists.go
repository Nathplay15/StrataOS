package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"strataos/internal/accounts"
	"strataos/internal/i18n"
	"strataos/internal/lists"
	"strataos/internal/store"
)

// Lists & home tasks (in-house app, 0.19.1): shopping lists and household
// tasks of the family, shared per list (private, people, a group, everyone),
// checked off live (GET /api/lists/events streams the changes), with
// repeating tasks, an assignee and reminders pushed to the browsers and
// phones of the accounts concerned. The data is in <dataDir>/lists (see
// package lists). Every route checks that the caller has the list; only its
// owner renames it, shares it, shows it on the TV or deletes it.

// listStores: the store of each data directory (one per Server; tests make many).
var listStores sync.Map // dataDir → *lists.Store

// Group lookups, replaced by tests (test accounts are not system accounts).
var (
	listGroupsOf  = accounts.UserGroups
	listAllGroups = accounts.ListGroups
)

func (s *Server) lists() *lists.Store {
	if v, ok := listStores.Load(s.dataDir); ok {
		return v.(*lists.Store)
	}
	st, err := lists.Open(filepath.Join(s.dataDir, "lists", "lists.json"))
	if err != nil {
		// A damaged file is kept for inspection; the app starts empty
		// and refuses to overwrite it (see listsBroken).
		slog.Error("lists: file unreadable", "err", err)
		st, _ = lists.Open("")
		listsBroken.Store(s.dataDir, true)
	}
	v, _ := listStores.LoadOrStore(s.dataDir, st)
	return v.(*lists.Store)
}

var listsBroken sync.Map

// listErr turns the refusals of package lists into answers.
func listErr(err error) error {
	if errors.Is(err, lists.ErrInvalid) {
		return badRequest(err.Error())
	}
	return err
}

// listsUpdate is Update of the store, refused while the file could not be read.
func (s *Server) listsUpdate(fn func(d *lists.Data) ([]string, error)) error {
	if _, bad := listsBroken.Load(s.dataDir); bad {
		return &Error{Status: http.StatusServiceUnavailable, Msg: "the lists file is damaged: restore it from a backup"}
	}
	return listErr(s.lists().Update(fn))
}

func (s *Server) listsOff() bool {
	off := false
	s.lists().Read(func(d *lists.Data) { off = d.Off })
	return off
}

// listsOn wraps a handler of the app: refused while an administrator turned it off.
func (s *Server) listsOn(h handler) handler {
	return func(r *http.Request) (any, error) {
		if s.listsOff() {
			return nil, &Error{Status: http.StatusForbidden, Msg: "the Lists app is turned off by the administrator"}
		}
		return h(r)
	}
}

// listView is a list as the interface reads it.
type listView struct {
	ID      string        `json:"id"`
	Name    string        `json:"name"`
	Kind    string        `json:"kind"`
	Owner   string        `json:"owner"`
	Mine    bool          `json:"mine"`
	Share   lists.Share   `json:"share"`
	TV      bool          `json:"tv"`
	Open    int           `json:"open"` // items left to buy / tasks left
	Total   int           `json:"total"`
	Late    int           `json:"late"` // tasks whose day is past
	Updated time.Time     `json:"updated"`
	Rev     int64         `json:"rev"`
	Items   []*lists.Item `json:"items,omitempty"`
	// Recent: products bought before, for quick adding.
	Recent []string `json:"recent,omitempty"`
}

func listViewOf(l *lists.List, me string, full bool, today string) listView {
	v := listView{ID: l.ID, Name: l.Name, Kind: l.Kind, Owner: l.Owner, Mine: l.Owner == me, Share: l.Share, TV: l.TV,
		Total: len(l.Items), Updated: l.Updated, Rev: l.Rev}
	if v.Share.Users == nil {
		v.Share.Users = []string{}
	}
	for _, it := range l.Items {
		if !it.Done {
			v.Open++
			if it.Due != "" && it.Due < today {
				v.Late++
			}
		}
	}
	if full {
		v.Items = l.Clone().Items
		v.Recent = recentOf(l)
	}
	return v
}

// recentOf: the products of a shopping list checked off before, newest
// first, without those still on the list.
func recentOf(l *lists.List) []string {
	if l.Kind != lists.KindShopping {
		return nil
	}
	open := map[string]bool{} // already on the list (to buy, or in the basket)
	for _, it := range l.Items {
		open[strings.ToLower(it.Text)] = true
	}
	out := []string{}
	for _, t := range listRecent(l) {
		if !open[strings.ToLower(t)] {
			out = append(out, t)
		}
	}
	return out
}

func today() string { return time.Now().Format(lists.DateLayout) }

// listFor returns a copy of a list the caller has (404 otherwise: another
// family's list is not even said to exist).
func (s *Server) listFor(r *http.Request, id string) (*lists.List, error) {
	me := userOf(r)
	var out *lists.List
	s.lists().Read(func(d *lists.Data) {
		for _, l := range d.Lists {
			if l.ID == id {
				out = l.Clone()
			}
		}
	})
	if out == nil || !out.Access(me, listGroupsOf) {
		return nil, notFound("list not found")
	}
	return out, nil
}

// listMembers: the accounts that have the list (for the assignee choice).
func (s *Server) listMembers(l *lists.List) []string {
	var out []string
	s.store.Read(func(st *store.State) {
		for _, u := range st.Users {
			if !u.Disabled && l.Access(u.Username, listGroupsOf) {
				out = append(out, u.Username)
			}
		}
	})
	slices.Sort(out)
	return out
}

func (s *Server) accountExists(name string) bool {
	ok := false
	s.store.Read(func(st *store.State) { ok = st.User(name) != nil })
	return ok
}

// itemReq is an item as sent by the interface; nil fields are left as they are.
type itemReq struct {
	Text     *string       `json:"text"`
	Qty      *string       `json:"qty"`
	Note     *string       `json:"note"`
	Done     *bool         `json:"done"`
	Due      *string       `json:"due"`
	Time     *string       `json:"time"`
	Repeat   *lists.Repeat `json:"repeat"`
	NoRepeat bool          `json:"noRepeat"`
	Assignee *string       `json:"assignee"`
	Remind   *bool         `json:"remind"`
}

// apply checks and applies req to it, for user, in list l.
func (s *Server) applyItem(l *lists.List, it *lists.Item, req itemReq, user string, members []string) error {
	var err error
	if req.Text != nil {
		if it.Text, err = lists.CleanText(*req.Text, lists.MaxText, false, false); err != nil {
			return err
		}
	}
	if req.Qty != nil {
		if it.Qty, err = lists.CleanText(*req.Qty, lists.MaxQty, true, false); err != nil {
			return err
		}
	}
	if req.Note != nil {
		if it.Note, err = lists.CleanText(*req.Note, lists.MaxNote, true, true); err != nil {
			return err
		}
	}
	taskChanged := false
	if req.Due != nil {
		it.Due, taskChanged = strings.TrimSpace(*req.Due), true
	}
	if req.Time != nil {
		it.Time, taskChanged = strings.TrimSpace(*req.Time), true
	}
	if req.Repeat != nil {
		r := *req.Repeat
		it.Repeat, taskChanged = &r, true
	}
	if req.NoRepeat {
		it.Repeat, taskChanged = nil, true
	}
	if req.Remind != nil {
		it.Remind = *req.Remind
	}
	if req.Assignee != nil {
		a := strings.TrimSpace(*req.Assignee)
		if a != "" && !slices.Contains(members, a) {
			return lists.Invalid("this person does not have the list")
		}
		it.Assignee = a
	}
	if it.Repeat != nil && it.Repeat.Unit == "month" && taskChanged && req.Repeat != nil {
		it.Repeat.MonthDay = 0 // from the (new) due day
	}
	if err := lists.CheckTask(it); err != nil {
		return err
	}
	if taskChanged {
		it.Reminded = ""
	}
	if req.Done != nil {
		switch {
		case *req.Done && !it.Done:
			lists.Complete(it, user, time.Now())
			if it.Done && l.Kind == lists.KindShopping {
				addRecent(l, it.Text)
			}
		case !*req.Done && it.Done:
			it.Done, it.DoneBy, it.DoneAt = false, "", time.Time{}
		}
	}
	return nil
}

// listRecent/addRecent: the products bought before (List.Recent).
func listRecent(l *lists.List) []string { return slices.Clone(l.Recent) }

func addRecent(l *lists.List, text string) {
	l.Recent = slices.DeleteFunc(l.Recent, func(t string) bool { return strings.EqualFold(t, text) })
	l.Recent = append([]string{text}, l.Recent...)
	if len(l.Recent) > lists.MaxRecent {
		l.Recent = l.Recent[:lists.MaxRecent]
	}
}

func (s *Server) listsRoutes() {
	// Whether the app is on (every account: the menu hides it when off).
	s.user("GET /api/lists/settings", func(r *http.Request) (any, error) {
		return map[string]any{"enabled": !s.listsOff()}, nil
	})
	s.admin("PUT /api/lists/settings", func(r *http.Request) (any, error) {
		var req struct {
			Enabled bool `json:"enabled"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		err := s.listsUpdate(func(d *lists.Data) ([]string, error) {
			d.Off = !req.Enabled
			return nil, nil
		})
		if err == nil {
			msg := "Lists app turned off"
			if req.Enabled {
				msg = "Lists app turned on"
			}
			s.audit(r, "lists", msg)
		}
		return map[string]any{"enabled": req.Enabled}, err
	})

	s.user("GET /api/lists", s.listsOn(func(r *http.Request) (any, error) {
		me, t := userOf(r), today()
		out := []listView{}
		s.lists().Read(func(d *lists.Data) {
			for _, l := range d.Lists {
				if l.Access(me, listGroupsOf) {
					out = append(out, listViewOf(l, me, false, t))
				}
			}
		})
		// Shopping lists first, then by name.
		slices.SortFunc(out, func(a, b listView) int {
			if a.Kind != b.Kind {
				return strings.Compare(a.Kind, b.Kind)
			}
			return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		})
		return out, nil
	}))

	s.user("POST /api/lists", s.listsOn(func(r *http.Request) (any, error) {
		var req struct {
			Name  string      `json:"name"`
			Kind  string      `json:"kind"`
			Share lists.Share `json:"share"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		me := userOf(r)
		name, err := lists.CleanText(req.Name, lists.MaxName, false, false)
		if err != nil {
			return nil, listErr(err)
		}
		kind, err := lists.ValidKind(req.Kind)
		if err != nil {
			return nil, listErr(err)
		}
		share, err := lists.CheckShare(req.Share, me, s.accountExists, listGroupsOf(me))
		if err != nil {
			return nil, listErr(err)
		}
		now := time.Now()
		l := &lists.List{ID: lists.NewID(), Name: name, Kind: kind, Owner: me, Share: share, Items: []*lists.Item{}, Created: now}
		err = s.listsUpdate(func(d *lists.Data) ([]string, error) {
			n := 0
			for _, x := range d.Lists {
				if x.Owner == me {
					n++
				}
			}
			if n >= lists.MaxListsPerOwner {
				return nil, lists.Invalid("too many lists")
			}
			d.Lists = append(d.Lists, l)
			return []string{l.ID}, nil
		})
		return map[string]string{"id": l.ID}, err
	}))

	s.user("GET /api/lists/{id}", s.listsOn(func(r *http.Request) (any, error) {
		l, err := s.listFor(r, r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		v := listViewOf(l, userOf(r), true, today())
		return map[string]any{"list": v, "members": nonNil(s.listMembers(l))}, nil
	}))

	// The owner renames, shares, shows on the TV.
	s.user("PUT /api/lists/{id}", s.listsOn(func(r *http.Request) (any, error) {
		var req struct {
			Name  *string      `json:"name"`
			Share *lists.Share `json:"share"`
			TV    *bool        `json:"tv"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		id, me := r.PathValue("id"), userOf(r)
		l, err := s.listFor(r, id)
		if err != nil {
			return nil, err
		}
		if l.Owner != me {
			return nil, &Error{Status: http.StatusForbidden, Msg: "only the owner of the list can change it"}
		}
		var name string
		if req.Name != nil {
			if name, err = lists.CleanText(*req.Name, lists.MaxName, false, false); err != nil {
				return nil, listErr(err)
			}
		}
		var share lists.Share
		if req.Share != nil {
			if share, err = lists.CheckShare(*req.Share, me, s.accountExists, listGroupsOf(me)); err != nil {
				return nil, listErr(err)
			}
		}
		err = s.listsUpdate(func(d *lists.Data) ([]string, error) {
			for _, x := range d.Lists {
				if x.ID != id || x.Owner != me {
					continue
				}
				if req.Name != nil {
					x.Name = name
				}
				if req.Share != nil {
					x.Share = share
				}
				if req.TV != nil {
					x.TV = *req.TV
				}
				return []string{id}, nil
			}
			return nil, notFound("list not found")
		})
		if err == nil && req.Share != nil {
			s.audit(r, "lists", "list "+id+" shared: "+share.Mode)
		}
		return nil, err
	}))

	s.user("DELETE /api/lists/{id}", s.listsOn(func(r *http.Request) (any, error) {
		id, me := r.PathValue("id"), userOf(r)
		l, err := s.listFor(r, id)
		if err != nil {
			return nil, err
		}
		if l.Owner != me {
			return nil, &Error{Status: http.StatusForbidden, Msg: "only the owner of the list can delete it"}
		}
		return nil, s.listsUpdate(func(d *lists.Data) ([]string, error) {
			d.Lists = slices.DeleteFunc(d.Lists, func(x *lists.List) bool { return x.ID == id && x.Owner == me })
			return []string{id}, nil
		})
	}))

	// Items: everyone who has the list adds, changes, checks off and removes.
	s.user("POST /api/lists/{id}/items", s.listsOn(func(r *http.Request) (any, error) {
		var req itemReq
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.Text == nil {
			return nil, badRequest("the text is empty")
		}
		id, me := r.PathValue("id"), userOf(r)
		l, err := s.listFor(r, id)
		if err != nil {
			return nil, err
		}
		members := s.listMembers(l)
		it := &lists.Item{ID: lists.NewID(), AddedBy: me, Added: time.Now()}
		err = s.listsUpdate(func(d *lists.Data) ([]string, error) {
			for _, x := range d.Lists {
				if x.ID != id {
					continue
				}
				if len(x.Items) >= lists.MaxItems {
					return nil, lists.Invalid("the list is full")
				}
				if err := s.applyItem(x, it, req, me, members); err != nil {
					return nil, err
				}
				// The same product still to buy: the new quantity replaces
				// nothing, it is simply not added twice.
				if x.Kind == lists.KindShopping {
					for _, o := range x.Items {
						if !o.Done && strings.EqualFold(o.Text, it.Text) {
							if it.Qty != "" {
								o.Qty = it.Qty
							}
							*it = *o
							return []string{id}, nil
						}
					}
				}
				x.Items = append(x.Items, it)
				return []string{id}, nil
			}
			return nil, notFound("list not found")
		})
		return it, err
	}))

	s.user("PUT /api/lists/{id}/items/{item}", s.listsOn(func(r *http.Request) (any, error) {
		var req itemReq
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		id, iid, me := r.PathValue("id"), r.PathValue("item"), userOf(r)
		l, err := s.listFor(r, id)
		if err != nil {
			return nil, err
		}
		members := s.listMembers(l)
		var out lists.Item
		err = s.listsUpdate(func(d *lists.Data) ([]string, error) {
			for _, x := range d.Lists {
				if x.ID != id {
					continue
				}
				it := x.Item(iid)
				if it == nil {
					return nil, notFound("item not found")
				}
				if err := s.applyItem(x, it, req, me, members); err != nil {
					return nil, err
				}
				out = *it
				return []string{id}, nil
			}
			return nil, notFound("list not found")
		})
		return out, err
	}))

	s.user("DELETE /api/lists/{id}/items/{item}", s.listsOn(func(r *http.Request) (any, error) {
		id, iid := r.PathValue("id"), r.PathValue("item")
		if _, err := s.listFor(r, id); err != nil {
			return nil, err
		}
		return nil, s.listsUpdate(func(d *lists.Data) ([]string, error) {
			for _, x := range d.Lists {
				if x.ID == id {
					x.Items = slices.DeleteFunc(x.Items, func(it *lists.Item) bool { return it.ID == iid })
					return []string{id}, nil
				}
			}
			return nil, notFound("list not found")
		})
	}))

	// Takes the checked items off the list (after the shopping).
	s.user("POST /api/lists/{id}/clear", s.listsOn(func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		if _, err := s.listFor(r, id); err != nil {
			return nil, err
		}
		n := 0
		err := s.listsUpdate(func(d *lists.Data) ([]string, error) {
			for _, x := range d.Lists {
				if x.ID == id {
					before := len(x.Items)
					x.Items = slices.DeleteFunc(x.Items, func(it *lists.Item) bool { return it.Done })
					n = before - len(x.Items)
					return []string{id}, nil
				}
			}
			return nil, notFound("list not found")
		})
		return map[string]int{"removed": n}, err
	}))

	// The people a list can be shared with: the members of the caller's
	// groups (other names can be typed), and the caller's groups.
	s.user("GET /api/lists/people", s.listsOn(func(r *http.Request) (any, error) {
		me := userOf(r)
		mine := listGroupsOf(me)
		type person struct {
			Name     string `json:"name"`
			FullName string `json:"fullName,omitempty"`
		}
		names := map[string]bool{}
		if all, err := listAllGroups(); err == nil {
			for _, g := range all {
				if slices.Contains(mine, g.Name) {
					for _, m := range g.Members {
						names[m] = true
					}
				}
			}
		}
		people := []person{}
		s.store.Read(func(st *store.State) {
			for _, u := range st.Users {
				if names[u.Username] && u.Username != me && !u.Disabled {
					people = append(people, person{u.Username, u.FullName})
				}
			}
		})
		slices.SortFunc(people, func(a, b person) int { return strings.Compare(a.Name, b.Name) })
		return map[string]any{"people": people, "groups": nonNil(mine)}, nil
	}))

	// What I have to do: the tasks of my lists due today or late, assigned
	// to me or to nobody (the start of the page, and the phone widget).
	s.user("GET /api/lists/today", s.listsOn(func(r *http.Request) (any, error) {
		return s.listsToday(userOf(r)), nil
	}))

	// Live changes: one event per change of a list the caller has (or of
	// one just taken from them: the page then reads its lists again). A
	// comment every 25 s keeps proxies from closing the stream; the page
	// reconnects when it ends (and reads its lists every minute anyway).
	s.userRaw("GET /api/lists/events", func(w http.ResponseWriter, r *http.Request) {
		if s.listsOff() {
			writeErr(w, &Error{Status: http.StatusForbidden, Msg: "the Lists app is turned off by the administrator"})
			return
		}
		fl, ok := w.(http.Flusher)
		if !ok {
			writeErr(w, badRequest("streaming is not supported by this connection"))
			return
		}
		me := userOf(r)
		ch, stop := s.lists().Subscribe()
		defer stop()
		// Lists this account had when the stream started: a change of
		// one of them is told even when the account just lost it.
		had := map[string]bool{}
		s.lists().Read(func(d *lists.Data) {
			for _, l := range d.Lists {
				if l.Access(me, listGroupsOf) {
					had[l.ID] = true
				}
			}
		})
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, ": ok\n\n")
		fl.Flush()
		ping := time.NewTicker(25 * time.Second)
		defer ping.Stop()
		end := time.NewTimer(10 * time.Minute)
		defer end.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-end.C:
				return
			case <-s.loopStop:
				return
			case <-ping.C:
				fmt.Fprint(w, ": ping\n\n")
				fl.Flush()
			case id := <-ch:
				var rev int64
				access := false
				s.lists().Read(func(d *lists.Data) {
					for _, l := range d.Lists {
						if l.ID == id {
							access, rev = l.Access(me, listGroupsOf), l.Rev
						}
					}
				})
				if !access && !had[id] {
					continue
				}
				had[id] = access
				b, _ := json.Marshal(map[string]any{"list": id, "rev": rev})
				fmt.Fprintf(w, "data: %s\n\n", b)
				fl.Flush()
			}
		}
	})

	// The TV row (read-only): the lists their owners chose to show on the
	// TV, with what is left to buy or to do. Anyone using the TV sees them.
	s.user("GET /api/tv/lists", func(r *http.Request) (any, error) {
		type tvItem struct {
			Text     string `json:"text"`
			Qty      string `json:"qty,omitempty"`
			Due      string `json:"due,omitempty"`
			Time     string `json:"time,omitempty"`
			Assignee string `json:"assignee,omitempty"`
		}
		type tvList struct {
			ID    string   `json:"id"`
			Name  string   `json:"name"`
			Kind  string   `json:"kind"`
			Items []tvItem `json:"items"`
		}
		out := []tvList{}
		if s.listsOff() {
			return out, nil
		}
		s.lists().Read(func(d *lists.Data) {
			for _, l := range d.Lists {
				if !l.TV {
					continue
				}
				v := tvList{ID: l.ID, Name: l.Name, Kind: l.Kind, Items: []tvItem{}}
				for _, it := range l.Items {
					if !it.Done && len(v.Items) < 30 {
						v.Items = append(v.Items, tvItem{it.Text, it.Qty, it.Due, it.Time, it.Assignee})
					}
				}
				out = append(out, v)
			}
		})
		return out, nil
	})
}

// todayTask is a task due today or late, with its list.
type todayTask struct {
	List     string      `json:"list"`
	ListName string      `json:"listName"`
	Item     *lists.Item `json:"item"`
	Late     bool        `json:"late"`
}

func (s *Server) listsToday(me string) []todayTask {
	t := today()
	out := []todayTask{}
	s.lists().Read(func(d *lists.Data) {
		for _, l := range d.Lists {
			if l.Kind != lists.KindTasks || !l.Access(me, listGroupsOf) {
				continue
			}
			for _, it := range l.Items {
				if it.Done || it.Due == "" || it.Due > t || (it.Assignee != "" && it.Assignee != me) {
					continue
				}
				c := *it
				out = append(out, todayTask{List: l.ID, ListName: l.Name, Item: &c, Late: it.Due < t})
			}
		}
	})
	slices.SortFunc(out, func(a, b todayTask) int {
		return strings.Compare(a.Item.Due+a.Item.Time, b.Item.Due+b.Item.Time)
	})
	return out
}

// listsLoop sends the reminders of tasks, checked every minute.
func (s *Server) listsLoop() {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-s.loopStop:
			return
		case <-tick.C:
			s.listsRemind(time.Now())
		}
	}
}

type listReminder struct {
	to   []string
	list string
	name string
	text string
	at   string
}

// listsRemind sends the reminders due at now, once per occurrence.
func (s *Server) listsRemind(now time.Time) []listReminder {
	if !s.appInstalled("lists") {
		return nil // uninstalled: its background work stops (h_appstore.go)
	}
	if s.listsOff() {
		return nil
	}
	var members []string
	s.store.Read(func(st *store.State) {
		for _, u := range st.Users {
			if !u.Disabled {
				members = append(members, u.Username)
			}
		}
	})
	var sent []listReminder
	err := s.listsUpdate(func(d *lists.Data) ([]string, error) {
		var changed []string
		for _, l := range d.Lists {
			if l.Kind != lists.KindTasks {
				continue
			}
			for _, it := range l.Items {
				if !lists.ReminderDue(it, now) {
					continue
				}
				it.Reminded = lists.OccurrenceKey(it)
				sent = append(sent, listReminder{to: lists.Recipients(l, it, members, listGroupsOf), list: l.ID, name: l.Name, text: it.Text, at: it.Time})
				if !slices.Contains(changed, l.ID) {
					changed = append(changed, l.ID)
				}
			}
		}
		if len(changed) == 0 {
			return nil, errNoChange
		}
		return changed, nil
	})
	if err != nil {
		return nil
	}
	for _, rm := range sent {
		for _, u := range rm.to {
			s.pushListReminder(u, rm)
		}
	}
	return sent
}

var errNoChange = errors.New("no change")

// pushListReminder pushes a reminder to every browser and phone of user
// that receives notifications, in that account's language.
func (s *Server) pushListReminder(user string, rm listReminder) {
	var devs []store.MobileDevice
	lang := ""
	s.store.Read(func(st *store.State) {
		lang = st.MessageLang()
		if u := st.User(user); u != nil && !u.Disabled {
			if u.Lang != "" {
				lang = u.Lang
			}
			for _, d := range u.MobileDevices {
				if d.PushURL != "" {
					devs = append(devs, d)
				}
			}
		}
	})
	msg := i18n.Key(lang, "{0} (list {1})", rm.text, rm.name)
	if rm.at != "" {
		msg = i18n.Key(lang, "{0} at {1} (list {2})", rm.text, rm.at, rm.name)
	}
	e := mobileEvent{Time: time.Now(), Level: "info", Subject: i18n.T(lang, "Reminder"), Message: msg, Kind: "lists", Link: "/lists?list=" + rm.list}
	for _, d := range devs {
		s.bg.Add(1)
		go func() {
			defer s.bg.Done()
			if err := s.pushDevice(user, d, e); err != nil {
				slog.Info("lists: reminder not pushed", "user", user, "device", d.Name, "err", err)
			}
		}()
	}
}

// listsUserGone forgets a deleted account: its own lists go (a new account
// with the same name gets nothing of them), it leaves the others' sharing
// and the tasks it was given have nobody assigned.
func (s *Server) listsUserGone(name string) {
	err := s.listsUpdate(func(d *lists.Data) ([]string, error) {
		var changed []string
		d.Lists = slices.DeleteFunc(d.Lists, func(l *lists.List) bool { return l.Owner == name })
		for _, l := range d.Lists {
			mod := false
			if slices.Contains(l.Share.Users, name) {
				l.Share.Users = slices.DeleteFunc(l.Share.Users, func(u string) bool { return u == name })
				mod = true
			}
			for _, it := range l.Items {
				if it.Assignee == name {
					it.Assignee = ""
					mod = true
				}
			}
			if mod {
				changed = append(changed, l.ID)
			}
		}
		return changed, nil
	})
	if err != nil {
		slog.Warn("lists: deleted account not forgotten", "user", name, "err", err)
	}
}
