package api

import (
	"encoding/base64"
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
	"strataos/internal/budget"
	"strataos/internal/store"
)

// The Budget app: household budgets (internal/budget), private or shared
// with people or groups, kept in <data dir>/budget. Plain tracking: no bank
// connection, no bank credential, statements imported as files. Every route
// checks that the caller may read (or change) the budget; another
// account's private budget answers "not found".

// budgetAppOff: the administrator turned the Budget app off (for the
// appsOff list of GET /api/ui).
func budgetAppOff(st *store.State) bool { return st.BudgetApp.Off }

// appsOff lists the built-in apps turned off by an administrator (ids of the
// interface), for GET /api/ui.
func appsOff(st *store.State) []string {
	out := []string{}
	if budgetAppOff(st) {
		out = append(out, "budget")
	}
	return out
}

// budgetStores: the budgets of each data folder, opened once (a package
// value rather than a Server field: tests make many servers).
var budgetStores sync.Map // data dir → *budgetHolder

type budgetHolder struct {
	once sync.Once
	db   *budget.Store
	err  error
}

func (s *Server) budgetDB() (*budget.Store, error) {
	v, _ := budgetStores.LoadOrStore(s.dataDir, &budgetHolder{})
	h := v.(*budgetHolder)
	h.once.Do(func() { h.db, h.err = budget.Open(filepath.Join(s.dataDir, "budget")) })
	return h.db, h.err
}

// budgetGroupsOf returns the groups of an account (a variable for tests).
var budgetGroupsOf = accounts.AllGroupNames

// budgetGroups lists the groups a budget can be shared with (variable for tests).
var budgetGroups = func() []string {
	gl, _ := accounts.ListGroups()
	out := []string{}
	for _, g := range gl {
		out = append(out, g.Name)
	}
	return out
}

// budgetUserGone forgets the budgets of a deleted account.
func (s *Server) budgetUserGone(name string) {
	if db, err := s.budgetDB(); err == nil {
		db.ForgetUser(name)
	}
}

// budgetCtx checks that the app is on and returns the store and the caller.
func (s *Server) budgetCtx(r *http.Request) (*budget.Store, budget.Who, error) {
	off := false
	s.store.Read(func(st *store.State) { off = budgetAppOff(st) })
	if off {
		return nil, budget.Who{}, &Error{Status: http.StatusForbidden, Msg: "The Budget app is turned off by the administrator."}
	}
	db, err := s.budgetDB()
	if err != nil {
		return nil, budget.Who{}, err
	}
	me := userOf(r)
	return db, budget.Who{User: me, Groups: budgetGroupsOf(me)}, nil
}

// budgetErr turns the errors of the budget store into API errors.
func budgetErr(err error) error {
	var ve *budget.ValidationError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ve):
		return badRequest(ve.Msg)
	case errors.Is(err, budget.ErrNotFound), errors.Is(err, budget.ErrItem):
		return notFound(err.Error())
	case errors.Is(err, budget.ErrReadOnly), errors.Is(err, budget.ErrOwner):
		return &Error{Status: http.StatusForbidden, Msg: err.Error()}
	case errors.Is(err, budget.ErrTooMany):
		return badRequest(fmt.Sprintf("too many budgets (%d at most)", budget.MaxBooks))
	case errors.Is(err, budget.ErrFileSize):
		return &Error{Status: http.StatusRequestEntityTooLarge, Msg: err.Error()}
	case errors.Is(err, budget.ErrEmptyFile), errors.Is(err, budget.ErrManyRows), errors.Is(err, budget.ErrNoColumns):
		return badRequest(err.Error())
	}
	return err
}

// bookSummary is a budget in the list.
type bookSummary struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Currency  string    `json:"currency"`
	Owner     string    `json:"owner"`
	Mine      bool      `json:"mine"`
	Shared    bool      `json:"shared"`
	CanEdit   bool      `json:"canEdit"`
	Accounts  int       `json:"accounts"`
	Tx        int       `json:"tx"`
	Updated   time.Time `json:"updated"`
	UpdatedBy string    `json:"updatedBy"`
}

type accountView struct {
	budget.Account
	Balance int64 `json:"balance"`
	Tx      int   `json:"tx"`
}

// bookView is a whole budget, without its transactions (they come by month).
type bookView struct {
	bookSummary
	AccountList []accountView      `json:"accountList"`
	Categories  []budget.Category  `json:"categories"`
	Rules       []budget.Rule      `json:"rules"`
	Recurring   []budget.Recurring `json:"recurring"`
	Imports     []budget.Import    `json:"imports"`
	Share       budget.Share       `json:"share"`
	// First: the month of the oldest transaction ("" when none).
	First string `json:"first"`
}

func summarizeBook(b *budget.Book, w budget.Who) bookSummary {
	return bookSummary{ID: b.ID, Name: b.Name, Currency: b.Currency, Owner: b.Owner, Mine: b.Owns(w), Shared: b.Shared(), CanEdit: b.CanEdit(w),
		Accounts: len(b.Accounts), Tx: len(b.Tx), Updated: b.Updated, UpdatedBy: b.UpdatedBy}
}

func viewBook(b *budget.Book, w budget.Who) bookView {
	v := bookView{bookSummary: summarizeBook(b, w), AccountList: []accountView{}, Categories: nonNil(b.Categories), Rules: nonNil(b.Rules),
		Recurring: nonNil(b.Recurring), Imports: []budget.Import{}}
	counts := map[string]int{}
	for i := range b.Tx {
		counts[b.Tx[i].Account]++
		if d := b.Tx[i].Date; len(d) >= 7 && (v.First == "" || d[:7] < v.First) {
			v.First = d[:7]
		}
	}
	for _, a := range b.Accounts {
		v.AccountList = append(v.AccountList, accountView{Account: a, Balance: b.Balance(a.ID), Tx: counts[a.ID]})
	}
	// The latest imports, newest first.
	for i := len(b.Imports) - 1; i >= 0 && len(v.Imports) < 20; i-- {
		v.Imports = append(v.Imports, b.Imports[i])
	}
	// Who else has it is the owner's business.
	if b.Owns(w) {
		v.Share = b.Share
	}
	v.Share.Users, v.Share.Groups = nonNil(v.Share.Users), nonNil(v.Share.Groups)
	return v
}

// budgetChange runs a change of the parts of a budget and answers the
// budget as it is after it.
func (s *Server) budgetChange(r *http.Request, fn func(b *budget.Book) error) (any, error) {
	db, w, err := s.budgetCtx(r)
	if err != nil {
		return nil, err
	}
	b, err := db.Change(w, r.PathValue("id"), false, fn)
	if err != nil {
		return nil, budgetErr(err)
	}
	return viewBook(&b, w), nil
}

// budgetItemRoutes wires POST, PUT and DELETE of one kind of part
// (accounts, categories…).
func budgetItemRoutes[T any](s *Server, path string, add func(b *budget.Book, in T) error, update func(b *budget.Book, id string, in T) error, del func(b *budget.Book, id string) error) {
	s.user("POST /api/budget/{id}/"+path, func(r *http.Request) (any, error) {
		var in T
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return s.budgetChange(r, func(b *budget.Book) error { return add(b, in) })
	})
	s.user("PUT /api/budget/{id}/"+path+"/{item}", func(r *http.Request) (any, error) {
		var in T
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return s.budgetChange(r, func(b *budget.Book) error { return update(b, r.PathValue("item"), in) })
	})
	s.user("DELETE /api/budget/{id}/"+path+"/{item}", func(r *http.Request) (any, error) {
		return s.budgetChange(r, func(b *budget.Book) error { return del(b, r.PathValue("item")) })
	})
}

// budgetImportRequest is the body of POST /api/budget/{id}/import.
type budgetImportRequest struct {
	Account string `json:"account"`
	Name    string `json:"name"`
	// Data: the file, base64 (the bytes as the bank wrote them: the
	// server reads their encoding).
	Data    string          `json:"data"`
	Mapping *budget.Mapping `json:"mapping"`
	// Preview: read the file and say what would be added, add nothing.
	Preview bool `json:"preview"`
}

type previewRow struct {
	budget.Row
	Category string `json:"category"`
}

func (s *Server) budgetRoutes() {
	s.user("GET /api/budget", func(r *http.Request) (any, error) {
		db, w, err := s.budgetCtx(r)
		if err != nil {
			return nil, err
		}
		out := []bookSummary{}
		for _, b := range db.List(w) {
			out = append(out, summarizeBook(&b, w))
		}
		return map[string]any{"budgets": out}, nil
	})

	s.user("POST /api/budget", func(r *http.Request) (any, error) {
		db, w, err := s.budgetCtx(r)
		if err != nil {
			return nil, err
		}
		var req struct {
			Name     string            `json:"name"`
			Currency string            `json:"currency"`
			Defaults bool              `json:"defaults"`
			Names    map[string]string `json:"names"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if len(req.Names) > 50 {
			return nil, badRequest("invalid value")
		}
		b, err := db.Create(w, req.Name, req.Currency, req.Defaults, req.Names)
		if err != nil {
			return nil, budgetErr(err)
		}
		return viewBook(&b, w), nil
	})

	// Who a budget can be shared with: the accounts (but the caller) and the groups.
	s.user("GET /api/budget/people", func(r *http.Request) (any, error) {
		if _, _, err := s.budgetCtx(r); err != nil {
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
		return map[string][]string{"users": users, "groups": nonNil(budgetGroups())}, nil
	})

	s.user("GET /api/budget/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.budgetCtx(r)
		if err != nil {
			return nil, err
		}
		b, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, budgetErr(err)
		}
		return viewBook(&b, w), nil
	})

	s.user("PUT /api/budget/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.budgetCtx(r)
		if err != nil {
			return nil, err
		}
		var req struct {
			Name     string `json:"name"`
			Currency string `json:"currency"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		b, err := db.Rename(w, r.PathValue("id"), req.Name, req.Currency)
		if err != nil {
			return nil, budgetErr(err)
		}
		return viewBook(&b, w), nil
	})

	s.user("DELETE /api/budget/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.budgetCtx(r)
		if err != nil {
			return nil, err
		}
		b, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, budgetErr(err)
		}
		if err := db.Delete(w, b.ID); err != nil {
			return nil, budgetErr(err)
		}
		s.audit(r, "budget", "Deleted the budget "+strconv.Quote(b.Name))
		return nil, nil
	})

	// Shares with accounts and groups (replaces the list; empty: private).
	s.user("PUT /api/budget/{id}/share", func(r *http.Request) (any, error) {
		db, w, err := s.budgetCtx(r)
		if err != nil {
			return nil, err
		}
		var req budget.Share
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if _, err := db.Get(w, r.PathValue("id")); err != nil {
			return nil, budgetErr(err)
		}
		users, err := s.usersExist(req.Users)
		if err != nil {
			return nil, err
		}
		if len(req.Groups) > budget.MaxShare {
			return nil, badRequest("too many groups")
		}
		known := budgetGroups()
		for _, g := range req.Groups {
			if g = strings.TrimSpace(g); g != "" && !slices.Contains(known, g) {
				return nil, badRequest("unknown group: " + g)
			}
		}
		b, err := db.SetShare(w, r.PathValue("id"), budget.Share{Users: users, Groups: req.Groups, Edit: req.Edit})
		if err != nil {
			return nil, budgetErr(err)
		}
		who := append(slices.Clone(b.Share.Users), prefixedWith("@", b.Share.Groups)...)
		mode := "read only"
		if b.Share.Edit {
			mode = "can change"
		}
		if len(who) == 0 {
			s.audit(r, "budget", "Budget "+strconv.Quote(b.Name)+" made private")
		} else {
			s.audit(r, "budget", fmt.Sprintf("Budget %q shared with %s (%s)", b.Name, strings.Join(who, ", "), mode))
		}
		return viewBook(&b, w), nil
	})

	// A month: its totals, categories, transactions and recurring expenses,
	// with the twelve months up to it.
	s.user("GET /api/budget/{id}/month", func(r *http.Request) (any, error) {
		db, w, err := s.budgetCtx(r)
		if err != nil {
			return nil, err
		}
		b, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, budgetErr(err)
		}
		q := r.URL.Query()
		m := q.Get("m")
		if m == "" {
			m = time.Now().Format("2006-01")
		}
		if !budget.ValidMonth(m) {
			return nil, badRequest("invalid month")
		}
		acc := q.Get("account")
		if acc != "" && b.Account(acc) == nil {
			return nil, notFound(budget.ErrItem.Error())
		}
		return map[string]any{"view": b.Month(m, acc), "history": b.History(m, 12, acc)}, nil
	})

	// Expenses that come back every month and are not recurring expenses yet.
	s.user("GET /api/budget/{id}/suggestions", func(r *http.Request) (any, error) {
		db, w, err := s.budgetCtx(r)
		if err != nil {
			return nil, err
		}
		b, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, budgetErr(err)
		}
		return nonNil(b.Suggest(time.Now().Format("2006-01-02"))), nil
	})

	budgetItemRoutes(s, "accounts",
		func(b *budget.Book, in budget.AccountInput) error { _, err := b.AddAccount(in); return err },
		(*budget.Book).UpdateAccount, (*budget.Book).DeleteAccount)
	budgetItemRoutes(s, "categories",
		func(b *budget.Book, in budget.CategoryInput) error { _, err := b.AddCategory(in); return err },
		(*budget.Book).UpdateCategory, (*budget.Book).DeleteCategory)
	budgetItemRoutes(s, "rules",
		func(b *budget.Book, in budget.RuleInput) error {
			if _, err := b.AddRule(in); err != nil {
				return err
			}
			b.ApplyRules()
			return nil
		},
		func(b *budget.Book, id string, in budget.RuleInput) error {
			if err := b.UpdateRule(id, in); err != nil {
				return err
			}
			b.ApplyRules()
			return nil
		},
		(*budget.Book).DeleteRule)
	budgetItemRoutes(s, "recurring",
		func(b *budget.Book, in budget.RecurringInput) error { _, err := b.AddRecurring(in); return err },
		(*budget.Book).UpdateRecurring, (*budget.Book).DeleteRecurring)
	budgetItemRoutes(s, "tx",
		func(b *budget.Book, in budget.TxInput) error { _, err := b.AddTx(in); return err },
		func(b *budget.Book, id string, in budget.TxInput) error { _, err := b.UpdateTx(id, in); return err },
		(*budget.Book).DeleteTx)

	// Classifies a transaction and, with remember, every transaction whose
	// label holds the same text from now on (a rule).
	s.user("PUT /api/budget/{id}/tx/{item}/category", func(r *http.Request) (any, error) {
		var req struct {
			Category string `json:"category"`
			Remember string `json:"remember"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.budgetChange(r, func(b *budget.Book) error {
			t, err := b.UpdateTx(r.PathValue("item"), budget.TxInput{Category: &req.Category})
			if err != nil {
				return err
			}
			if strings.TrimSpace(req.Remember) != "" && req.Category != "" {
				sign := -1
				if t.Amount > 0 {
					sign = 1
				}
				if _, err := b.AddRule(budget.RuleInput{Match: req.Remember, Category: req.Category, Sign: sign}); err != nil {
					return err
				}
				b.ApplyRules()
			}
			return nil
		})
	})

	// Runs the rules again on the transactions they classified and on those
	// not classified yet.
	s.user("POST /api/budget/{id}/rules/apply", func(r *http.Request) (any, error) {
		n := 0
		v, err := s.budgetChange(r, func(b *budget.Book) error { n = b.ApplyRules(); return nil })
		if err != nil {
			return nil, err
		}
		return map[string]any{"changed": n, "budget": v}, nil
	})

	s.user("POST /api/budget/{id}/import", func(r *http.Request) (any, error) {
		db, w, err := s.budgetCtx(r)
		if err != nil {
			return nil, err
		}
		var req budgetImportRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if len(req.Data) > base64.StdEncoding.EncodedLen(budget.MaxImportBytes)+8 {
			return nil, budgetErr(budget.ErrFileSize)
		}
		data, err := base64.StdEncoding.DecodeString(req.Data)
		if err != nil {
			return nil, badRequest("the file could not be read")
		}
		cur, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, budgetErr(err)
		}
		if !cur.CanEdit(w) {
			return nil, budgetErr(budget.ErrReadOnly)
		}
		if cur.Account(req.Account) == nil {
			return nil, badRequest("choose the account of this statement")
		}
		p, perr := budget.Parse(data, req.Mapping)
		if req.Preview {
			// A file whose columns were not found still answers them, to choose.
			if perr != nil && !(errors.Is(perr, budget.ErrNoColumns) && p != nil) {
				return nil, budgetErr(perr)
			}
			fresh, dup := cur.Fresh(req.Account, p.Rows)
			sample := []previewRow{}
			for _, row := range fresh[:min(len(fresh), 12)] {
				name := ""
				if c := cur.Category(cur.Classify(row.Label, row.Amount)); c != nil {
					name = c.Name
				}
				sample = append(sample, previewRow{Row: row, Category: name})
			}
			from, to := "", ""
			for _, row := range p.Rows {
				if from == "" || row.Date < from {
					from = row.Date
				}
				if row.Date > to {
					to = row.Date
				}
			}
			found := ""
			if perr != nil {
				found = perr.Error()
			}
			return map[string]any{"format": p.Format, "columns": nonNil(p.Columns), "mapping": p.Mapping, "ignored": p.Ignored,
				"lines": nonNil(p.Lines), "count": len(p.Rows), "new": len(fresh), "duplicates": dup, "sample": sample, "from": from, "to": to, "problem": found}, nil
		}
		if perr != nil {
			return nil, budgetErr(perr)
		}
		var im budget.Import
		classified := 0
		b, err := db.Change(w, cur.ID, false, func(b *budget.Book) error {
			var err error
			im, classified, err = b.AddRows(req.Account, req.Name, p.Format, w.User, time.Now().UTC().Truncate(time.Second), p.Rows)
			return err
		})
		if err != nil {
			return nil, budgetErr(err)
		}
		s.audit(r, "budget", fmt.Sprintf("Bank statement imported into the budget %q: %d transactions", b.Name, im.Added))
		return map[string]any{"import": im, "classified": classified, "budget": viewBook(&b, w)}, nil
	})

	// Takes an import back: the transactions it added go.
	s.user("DELETE /api/budget/{id}/imports/{item}", func(r *http.Request) (any, error) {
		return s.budgetChange(r, func(b *budget.Book) error {
			_, err := b.UndoImport(r.PathValue("item"))
			return err
		})
	})

	s.admin("GET /api/budget/settings", func(r *http.Request) (any, error) {
		return s.budgetSettings(), nil
	})

	s.admin("PUT /api/budget/settings", func(r *http.Request) (any, error) {
		var req store.BudgetApp
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := s.store.Update(func(st *store.State) error { st.BudgetApp = req; return nil }); err != nil {
			return nil, err
		}
		if req.Off {
			s.audit(r, "budget", "Budget app turned off")
		} else {
			s.audit(r, "budget", "Budget app turned on")
		}
		return s.budgetSettings(), nil
	})
}

func prefixedWith(p string, in []string) []string {
	out := make([]string, len(in))
	for i, x := range in {
		out[i] = p + x
	}
	return out
}

// budgetSettings is the administrator's view of the app.
func (s *Server) budgetSettings() map[string]any {
	var set store.BudgetApp
	s.store.Read(func(st *store.State) { set = st.BudgetApp })
	count := 0
	if db, err := s.budgetDB(); err == nil {
		count = db.Count()
	}
	return map[string]any{"off": set.Off, "count": count}
}
