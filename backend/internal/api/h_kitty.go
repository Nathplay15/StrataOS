package api

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"strataos/internal/accounts"
	"strataos/internal/kitty"
	"strataos/internal/store"
)

// The Kitty app: shared expenses of a trip, flatmates… (internal/kitty),
// kept in <data dir>/kitty. It only keeps accounts and suggests who pays
// whom: it never moves money. Every route checks that the caller may read
// (or change) the group; another account's group answers "not found".

// kittyStores: the groups of each data folder, opened once (a package
// value rather than a Server field: tests make many servers).
var kittyStores sync.Map // data dir → *kittyHolder

type kittyHolder struct {
	once sync.Once
	db   *kitty.Store
	err  error
}

func (s *Server) kittyDB() (*kitty.Store, error) {
	v, _ := kittyStores.LoadOrStore(s.dataDir, &kittyHolder{})
	h := v.(*kittyHolder)
	h.once.Do(func() { h.db, h.err = kitty.Open(filepath.Join(s.dataDir, "kitty")) })
	return h.db, h.err
}

// kittyGroupsOf returns the groups of an account (a variable for tests).
var kittyGroupsOf = accounts.AllGroupNames

// kittyGroups lists the groups a kitty can be shared with (variable for tests).
var kittyGroups = func() []string {
	gl, _ := accounts.ListGroups()
	out := []string{}
	for _, g := range gl {
		out = append(out, g.Name)
	}
	return out
}

// kittyUserGone hands over or forgets the groups of a deleted account.
func (s *Server) kittyUserGone(name string) {
	if db, err := s.kittyDB(); err == nil {
		db.ForgetUser(name)
	}
}

// kittyCtx checks that the app is on and returns the store and the caller.
func (s *Server) kittyCtx(r *http.Request) (*kitty.Store, kitty.Who, error) {
	off := false
	s.store.Read(func(st *store.State) { off = st.KittyApp.Off })
	if off {
		return nil, kitty.Who{}, &Error{Status: http.StatusForbidden, Msg: "The Kitty app is turned off by the administrator."}
	}
	db, err := s.kittyDB()
	if err != nil {
		return nil, kitty.Who{}, err
	}
	me := userOf(r)
	return db, kitty.Who{User: me, Groups: kittyGroupsOf(me)}, nil
}

// kittyErr turns the errors of the kitty store into API errors.
func kittyErr(err error) error {
	var ve *kitty.ValidationError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ve):
		return badRequest(ve.Msg)
	case errors.Is(err, kitty.ErrNotFound), errors.Is(err, kitty.ErrNoExp):
		return notFound(err.Error())
	case errors.Is(err, kitty.ErrReadOnly), errors.Is(err, kitty.ErrOwner):
		return &Error{Status: http.StatusForbidden, Msg: err.Error()}
	case errors.Is(err, kitty.ErrTooMany):
		return badRequest(err.Error())
	}
	return err
}

// kittySummary is a group in the list.
type kittySummary struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Currency string    `json:"currency"`
	Owner    string    `json:"owner"`
	Mine     bool      `json:"mine"`
	CanEdit  bool      `json:"canEdit"`
	Closed   bool      `json:"closed"`
	Shared   bool      `json:"shared"`
	Names    []string  `json:"names"` // of the participants
	Count    int       `json:"count"` // expenses (repayments left out)
	Total    int64     `json:"total"`
	Me       string    `json:"me"`        // the caller's participant ID ("" when not taking part)
	Balance  int64     `json:"myBalance"` // the caller's balance (0 when not taking part)
	Updated  time.Time `json:"updated"`
}

// kittyExpense is an expense with its amount in the group's currency and
// what each participant owes of it.
type kittyExpense struct {
	kitty.Expense
	Base   int64        `json:"base"`
	Shares []kitty.Part `json:"shares"`
}

// kittyView is a whole group.
type kittyView struct {
	kittySummary
	Rates    map[string]float64 `json:"rates"`
	Members  []kitty.Member     `json:"members"`
	Expenses []kittyExpense     `json:"expenses"`
	Share    kitty.Share        `json:"share"`
	Balances []kitty.Balance    `json:"balances"`
	Settle   []kitty.Transfer   `json:"settle"`
}

func kittySum(g *kitty.Group, w kitty.Who, sum kitty.Summary) kittySummary {
	out := kittySummary{
		ID: g.ID, Name: g.Name, Currency: g.Currency, Owner: g.Owner, Mine: g.Owns(w), CanEdit: g.CanEdit(w), Closed: g.Closed,
		Shared: g.Shared(), Names: []string{}, Total: sum.Total, Updated: g.Updated,
	}
	for _, m := range g.Members {
		out.Names = append(out.Names, m.Name)
	}
	for _, e := range g.Expenses {
		if e.Kind != kitty.KindTransfer {
			out.Count++
		}
	}
	if m := g.MemberOf(w.User); m != nil {
		out.Me = m.ID
		for _, b := range sum.Balances {
			if b.Member == m.ID {
				out.Balance = b.Balance
			}
		}
	}
	return out
}

func viewKitty(g *kitty.Group, w kitty.Who) kittyView {
	sum := g.Sum()
	v := kittyView{kittySummary: kittySum(g, w, sum), Rates: g.Rates, Members: nonNil(g.Members), Expenses: []kittyExpense{},
		Balances: nonNil(sum.Balances), Settle: nonNil(sum.Settle)}
	if v.Rates == nil {
		v.Rates = map[string]float64{}
	}
	for i := range g.Expenses {
		e := &g.Expenses[i]
		x := kittyExpense{Expense: *e, Base: g.Base(e), Shares: g.Shares(e)}
		x.For = nonNil(x.For)
		v.Expenses = append(v.Expenses, x)
	}
	// Newest first: by date, then by the order they were written.
	slices.SortStableFunc(v.Expenses, func(a, b kittyExpense) int {
		if c := strings.Compare(b.Date, a.Date); c != 0 {
			return c
		}
		return b.Created.Compare(a.Created)
	})
	// Who else has it is the owner's business.
	if g.Owns(w) {
		v.Share = g.Share
	}
	v.Share.Users, v.Share.Groups = nonNil(v.Share.Users), nonNil(v.Share.Groups)
	return v
}

// kittyBody limits a JSON body.
func kittyBody(r *http.Request) {
	r.Body = http.MaxBytesReader(nil, r.Body, 256<<10)
}

// kittyUsers checks the accounts named as participants.
func (s *Server) kittyUsers(in ...kitty.MemberInput) error {
	var names []string
	for _, m := range in {
		if u := strings.TrimSpace(m.User); u != "" {
			names = append(names, u)
		}
	}
	_, err := s.usersExist(names)
	return err
}

func (s *Server) kittyRoutes() {
	s.user("GET /api/kitty", func(r *http.Request) (any, error) {
		db, w, err := s.kittyCtx(r)
		if err != nil {
			return nil, err
		}
		out := []kittySummary{}
		for _, g := range db.List(w) {
			out = append(out, kittySum(&g, w, g.Sum()))
		}
		return map[string]any{"groups": out}, nil
	})

	s.user("POST /api/kitty", func(r *http.Request) (any, error) {
		db, w, err := s.kittyCtx(r)
		if err != nil {
			return nil, err
		}
		kittyBody(r)
		var req struct {
			kitty.Settings
			Members []kitty.MemberInput `json:"members"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if len(req.Members) > kitty.MaxMembers {
			return nil, badRequest(fmt.Sprintf("too many participants (%d at most)", kitty.MaxMembers))
		}
		if err := s.kittyUsers(req.Members...); err != nil {
			return nil, err
		}
		name := w.User
		s.store.Read(func(st *store.State) {
			if u := st.User(w.User); u != nil && strings.TrimSpace(u.FullName) != "" {
				name = strings.TrimSpace(u.FullName)
			}
		})
		g, err := db.Create(w, name, req.Settings, req.Members)
		if err != nil {
			return nil, kittyErr(err)
		}
		return viewKitty(&g, w), nil
	})

	// Who a group can be shared with or take part: the accounts (but the
	// caller) and the groups.
	s.user("GET /api/kitty/people", func(r *http.Request) (any, error) {
		if _, _, err := s.kittyCtx(r); err != nil {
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
		return map[string][]string{"users": users, "groups": nonNil(kittyGroups())}, nil
	})

	s.user("GET /api/kitty/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.kittyCtx(r)
		if err != nil {
			return nil, err
		}
		g, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, kittyErr(err)
		}
		return viewKitty(&g, w), nil
	})

	// Name, main currency and exchange rates.
	s.user("PUT /api/kitty/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.kittyCtx(r)
		if err != nil {
			return nil, err
		}
		kittyBody(r)
		var req kitty.Settings
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		g, err := db.Update(w, r.PathValue("id"), req)
		if err != nil {
			return nil, kittyErr(err)
		}
		return viewKitty(&g, w), nil
	})

	s.user("DELETE /api/kitty/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.kittyCtx(r)
		if err != nil {
			return nil, err
		}
		g, err := db.Delete(w, r.PathValue("id"))
		if err != nil {
			return nil, kittyErr(err)
		}
		s.audit(r, "kitty", "Deleted the kitty "+strconv.Quote(g.Name))
		return nil, nil
	})

	// Closes a settled group (read only) or reopens it.
	s.user("PUT /api/kitty/{id}/closed", func(r *http.Request) (any, error) {
		db, w, err := s.kittyCtx(r)
		if err != nil {
			return nil, err
		}
		var req struct {
			Closed bool `json:"closed"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		g, err := db.SetClosed(w, r.PathValue("id"), req.Closed)
		if err != nil {
			return nil, kittyErr(err)
		}
		return viewKitty(&g, w), nil
	})

	s.user("POST /api/kitty/{id}/members", func(r *http.Request) (any, error) {
		db, w, err := s.kittyCtx(r)
		if err != nil {
			return nil, err
		}
		kittyBody(r)
		var req kitty.MemberInput
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if _, err := db.Get(w, r.PathValue("id")); err != nil {
			return nil, kittyErr(err)
		}
		if err := s.kittyUsers(req); err != nil {
			return nil, err
		}
		g, err := db.AddMember(w, r.PathValue("id"), req)
		if err != nil {
			return nil, kittyErr(err)
		}
		return viewKitty(&g, w), nil
	})

	s.user("PUT /api/kitty/{id}/members/{mid}", func(r *http.Request) (any, error) {
		db, w, err := s.kittyCtx(r)
		if err != nil {
			return nil, err
		}
		kittyBody(r)
		var req kitty.MemberInput
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if _, err := db.Get(w, r.PathValue("id")); err != nil {
			return nil, kittyErr(err)
		}
		if err := s.kittyUsers(req); err != nil {
			return nil, err
		}
		g, err := db.UpdateMember(w, r.PathValue("id"), r.PathValue("mid"), req)
		if err != nil {
			return nil, kittyErr(err)
		}
		return viewKitty(&g, w), nil
	})

	s.user("DELETE /api/kitty/{id}/members/{mid}", func(r *http.Request) (any, error) {
		db, w, err := s.kittyCtx(r)
		if err != nil {
			return nil, err
		}
		g, err := db.RemoveMember(w, r.PathValue("id"), r.PathValue("mid"))
		if err != nil {
			return nil, kittyErr(err)
		}
		return viewKitty(&g, w), nil
	})

	// An expense, or a repayment (kind "transfer") recorded once made.
	s.user("POST /api/kitty/{id}/expenses", func(r *http.Request) (any, error) {
		db, w, err := s.kittyCtx(r)
		if err != nil {
			return nil, err
		}
		kittyBody(r)
		var req kitty.ExpenseInput
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		g, _, err := db.AddExpense(w, r.PathValue("id"), req)
		if err != nil {
			return nil, kittyErr(err)
		}
		return viewKitty(&g, w), nil
	})

	s.user("PUT /api/kitty/{id}/expenses/{eid}", func(r *http.Request) (any, error) {
		db, w, err := s.kittyCtx(r)
		if err != nil {
			return nil, err
		}
		kittyBody(r)
		var req kitty.ExpenseInput
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		g, err := db.UpdateExpense(w, r.PathValue("id"), r.PathValue("eid"), req)
		if err != nil {
			return nil, kittyErr(err)
		}
		return viewKitty(&g, w), nil
	})

	s.user("DELETE /api/kitty/{id}/expenses/{eid}", func(r *http.Request) (any, error) {
		db, w, err := s.kittyCtx(r)
		if err != nil {
			return nil, err
		}
		g, _, err := db.DeleteExpense(w, r.PathValue("id"), r.PathValue("eid"))
		if err != nil {
			return nil, kittyErr(err)
		}
		return viewKitty(&g, w), nil
	})

	// Shares with accounts and groups (replaces the list; empty: private).
	s.user("PUT /api/kitty/{id}/share", func(r *http.Request) (any, error) {
		db, w, err := s.kittyCtx(r)
		if err != nil {
			return nil, err
		}
		kittyBody(r)
		var req kitty.Share
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if _, err := db.Get(w, r.PathValue("id")); err != nil {
			return nil, kittyErr(err)
		}
		users, err := s.usersExist(req.Users)
		if err != nil {
			return nil, err
		}
		if len(req.Groups) > kitty.MaxShare {
			return nil, badRequest("too many groups")
		}
		known := map[string]bool{}
		for _, g := range kittyGroups() {
			known[g] = true
		}
		for _, g := range req.Groups {
			if g = strings.TrimSpace(g); g != "" && !known[g] {
				return nil, badRequest("unknown group: " + g)
			}
		}
		g, err := db.SetShare(w, r.PathValue("id"), kitty.Share{Users: users, Groups: req.Groups, Edit: req.Edit})
		if err != nil {
			return nil, kittyErr(err)
		}
		who := slices.Clone(g.Share.Users)
		for _, x := range g.Share.Groups {
			who = append(who, "@"+x)
		}
		mode := "read only"
		if g.Share.Edit {
			mode = "can edit"
		}
		if len(who) == 0 {
			s.audit(r, "kitty", "Kitty "+strconv.Quote(g.Name)+" made private")
		} else {
			s.audit(r, "kitty", fmt.Sprintf("Kitty %q shared with %s (%s)", g.Name, strings.Join(who, ", "), mode))
		}
		return viewKitty(&g, w), nil
	})

	s.admin("GET /api/kitty/settings", func(r *http.Request) (any, error) {
		return s.kittySettings(), nil
	})

	s.admin("PUT /api/kitty/settings", func(r *http.Request) (any, error) {
		var req store.KittyApp
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := s.store.Update(func(st *store.State) error { st.KittyApp = req; return nil }); err != nil {
			return nil, err
		}
		if req.Off {
			s.audit(r, "kitty", "Kitty app turned off")
		} else {
			s.audit(r, "kitty", "Kitty app turned on")
		}
		return s.kittySettings(), nil
	})
}

// kittySettings is the administrator's view of the app.
func (s *Server) kittySettings() map[string]any {
	var set store.KittyApp
	s.store.Read(func(st *store.State) { set = st.KittyApp })
	count := 0
	if db, err := s.kittyDB(); err == nil {
		count = db.Count()
	}
	return map[string]any{"off": set.Off, "count": count}
}
