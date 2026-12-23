package api

import (
	"errors"
	"log/slog"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"strataos/internal/accounts"
	"strataos/internal/lists"
	"strataos/internal/meals"
	"strataos/internal/recipes"
	"strataos/internal/store"
)

// Meal planning (in-house app, 0.19.1): the family's weekly meal plans
// (package meals), shared per plan like the lists of the Lists app
// (private, people, a group, everyone). A meal is a recipe of the Recipes
// app, read with the rights of the caller (someone who cannot read the
// recipe sees only the title it had when it was planned), or a free text.
// The shopping list is made by the interface: GET …/ingredients gives the
// ingredients of the recipes of the week, the page scales and merges them
// and adds them to a shopping list of the Lists app with its own API.
// Every route checks that the caller has the plan (another family's plan
// answers 404, administrators included); only its owner renames, shares
// or deletes it.

// mealStores: the store of each data directory (tests make many servers).
var mealStores sync.Map // dataDir → *meals.Store

var mealsBroken sync.Map

// mealsGroupsOf returns the groups of an account (replaced by tests).
var (
	mealsGroupsOf  = accounts.UserGroups
	mealsAllGroups = accounts.ListGroups
)

const mealsBodyMax = 64 << 10

func (s *Server) meals() *meals.Store {
	if v, ok := mealStores.Load(s.dataDir); ok {
		return v.(*meals.Store)
	}
	st, err := meals.Open(filepath.Join(s.dataDir, "meals", "meals.json"))
	if err != nil {
		// A damaged file is kept for inspection; the app starts empty
		// and refuses to overwrite it.
		slog.Error("meals: file unreadable", "err", err)
		st, _ = meals.Open("")
		mealsBroken.Store(s.dataDir, true)
	}
	v, _ := mealStores.LoadOrStore(s.dataDir, st)
	return v.(*meals.Store)
}

func mealsErr(err error) error {
	if errors.Is(err, meals.ErrInvalid) {
		return badRequest(err.Error())
	}
	return err
}

func (s *Server) mealsUpdate(fn func(d *meals.Data) ([]string, error)) error {
	if _, bad := mealsBroken.Load(s.dataDir); bad {
		return &Error{Status: http.StatusServiceUnavailable, Msg: "the meal plans file is damaged: restore it from a backup"}
	}
	return mealsErr(s.meals().Update(fn))
}

// mealsOn wraps a handler of the app: refused while an administrator
// turned it off; the body is limited.
func (s *Server) mealsOn(h handler) handler {
	return func(r *http.Request) (any, error) {
		off := false
		s.store.Read(func(st *store.State) { off = st.MealsApp.Off })
		if off {
			return nil, forbidden("The Meal planning app is turned off by the administrator.")
		}
		r.Body = http.MaxBytesReader(nil, r.Body, mealsBodyMax)
		return h(r)
	}
}

// mealsUserGone forgets the plans of a deleted account.
func (s *Server) mealsUserGone(name string) {
	if _, bad := mealsBroken.Load(s.dataDir); bad {
		return
	}
	if err := s.meals().ForgetUser(name); err != nil {
		slog.Warn("meals: forget user", "user", name, "err", err)
	}
}

// planFor returns a copy of a plan the caller has (404 otherwise).
func (s *Server) planFor(r *http.Request, id string) (*meals.Plan, error) {
	me := userOf(r)
	var out *meals.Plan
	s.meals().Read(func(d *meals.Data) {
		for _, p := range d.Plans {
			if p.ID == id {
				out = p.Clone()
			}
		}
	})
	if out == nil || !out.Access(me, mealsGroupsOf) {
		return nil, notFound("meal plan not found")
	}
	return out, nil
}

// planView is a plan as the interface reads it.
type planView struct {
	ID       string      `json:"id"`
	Name     string      `json:"name"`
	Owner    string      `json:"owner"`
	Mine     bool        `json:"mine"`
	Share    lists.Share `json:"share"`
	Servings int         `json:"servings"`
	Slots    []string    `json:"slots"`
	Updated  time.Time   `json:"updated"`
	Rev      int64       `json:"rev"`
}

func planViewOf(p *meals.Plan, me string) planView {
	v := planView{ID: p.ID, Name: p.Name, Owner: p.Owner, Mine: p.Owner == me, Share: p.Share, Servings: p.Servings,
		Slots: nonNil(p.Slots), Updated: p.Updated, Rev: p.Rev}
	// Who else has it is the owner's business.
	if !v.Mine {
		v.Share.Users = nil
	}
	v.Share.Users = nonNil(v.Share.Users)
	return v
}

// mealView is a meal with what the caller may know of its recipe.
type mealView struct {
	*meals.Meal
	// RecipeOK: the caller can open the recipe (then title is its title
	// now, cover its photo and recipeServings its servings).
	RecipeOK       bool   `json:"recipeOk"`
	Cover          string `json:"cover"`
	RecipeServings int    `json:"recipeServings"`
}

// mealRecipes reads recipes with the caller's rights, each once.
type mealRecipes struct {
	db   *recipes.Store
	who  recipes.Who
	seen map[string]*recipes.Recipe
}

func (s *Server) mealRecipes(me string) *mealRecipes {
	mr := &mealRecipes{seen: map[string]*recipes.Recipe{}}
	off := false
	s.store.Read(func(st *store.State) { off = st.RecipesApp.Off })
	if off {
		return mr
	}
	if db, err := s.recipesDB(); err == nil {
		mr.db, mr.who = db, recipes.Who{User: me, Groups: recipesGroupsOf(me)}
	}
	return mr
}

// get returns the recipe if the caller can read it (nil otherwise).
func (mr *mealRecipes) get(id string) *recipes.Recipe {
	if id == "" || mr.db == nil {
		return nil
	}
	if rc, ok := mr.seen[id]; ok {
		return rc
	}
	var out *recipes.Recipe
	if rc, err := mr.db.Get(mr.who, id); err == nil {
		out = &rc
	}
	mr.seen[id] = out
	return out
}

func (mr *mealRecipes) view(m *meals.Meal) mealView {
	v := mealView{Meal: m}
	if rc := mr.get(m.Recipe); rc != nil {
		v.RecipeOK, v.Title, v.RecipeServings = true, rc.Title, rc.Servings
		if len(rc.Photos) > 0 {
			v.Cover = rc.Photos[0].ID
		}
	}
	return v
}

// weekRange reads ?from= (a day, today by default) and ?days= (7 by
// default, at most 28).
func weekRange(r *http.Request) (from, to string, err error) {
	from = r.URL.Query().Get("from")
	if from == "" {
		from = today()
	}
	if _, err := meals.ParseDay(from); err != nil {
		return "", "", badRequest("invalid day")
	}
	days := qInt(r, "days", 7)
	if days < 1 || days > meals.MaxCopyDays {
		return "", "", badRequest("invalid number of days")
	}
	return from, meals.AddDays(from, days), nil
}

// mealReq is a meal as sent by the interface; nil fields are left as they are.
type mealReq struct {
	Day      *string `json:"day"`
	Slot     *string `json:"slot"`
	Recipe   *string `json:"recipe"`
	Title    *string `json:"title"`
	Servings *int    `json:"servings"`
	Note     *string `json:"note"`
}

// applyMeal checks and applies a request to a meal; a recipe must be one
// the caller can read (its title is kept for those who cannot).
func applyMeal(m *meals.Meal, req mealReq, defServings int, mr *mealRecipes) error {
	if req.Day != nil {
		if _, err := meals.ParseDay(*req.Day); err != nil {
			return err
		}
		m.Day = *req.Day
	}
	if req.Slot != nil {
		if err := meals.ValidSlot(*req.Slot); err != nil {
			return err
		}
		m.Slot = *req.Slot
	}
	if req.Recipe != nil && *req.Recipe != m.Recipe {
		if *req.Recipe != "" {
			rc := mr.get(*req.Recipe)
			if rc == nil {
				return meals.Invalid("recipe not found")
			}
			m.Title = rc.Title
		}
		m.Recipe = *req.Recipe
	}
	// The title of a free text (a recipe has its own).
	if req.Title != nil && m.Recipe == "" {
		t, err := meals.CleanTitle(*req.Title)
		if err != nil {
			return err
		}
		m.Title = t
	}
	if m.Title == "" {
		return meals.Invalid("the text is empty")
	}
	if req.Servings != nil || m.Servings == 0 {
		n := 0
		if req.Servings != nil {
			n = *req.Servings
		}
		v, err := meals.CheckServings(n, defServings)
		if err != nil {
			return err
		}
		m.Servings = v
	}
	if req.Note != nil {
		n, err := meals.CleanNote(*req.Note)
		if err != nil {
			return err
		}
		m.Note = n
	}
	if m.Day == "" || m.Slot == "" {
		return meals.Invalid("choose a day and a moment of the day")
	}
	return nil
}

// planReq is a plan as sent by its owner; nil fields are left as they are.
type planReq struct {
	Name     *string      `json:"name"`
	Share    *lists.Share `json:"share"`
	Servings *int         `json:"servings"`
	Slots    []string     `json:"slots"`
}

func (s *Server) applyPlan(p *meals.Plan, req planReq) error {
	if req.Name != nil {
		n, err := meals.CleanName(*req.Name)
		if err != nil {
			return err
		}
		p.Name = n
	}
	if req.Share != nil {
		sh, err := lists.CheckShare(*req.Share, p.Owner, s.accountExists, mealsGroupsOf(p.Owner))
		if err != nil {
			return err
		}
		p.Share = sh
	}
	if req.Servings != nil {
		n, err := meals.CheckServings(*req.Servings, meals.DefaultServings)
		if err != nil {
			return err
		}
		p.Servings = n
	}
	if req.Slots != nil {
		sl, err := meals.CleanSlots(req.Slots)
		if err != nil {
			return err
		}
		p.Slots = sl
	}
	return nil
}

// mealsSettings is the administrator's view of the app.
func (s *Server) mealsSettings() map[string]any {
	off := false
	s.store.Read(func(st *store.State) { off = st.MealsApp.Off })
	return map[string]any{"off": off, "count": s.meals().Count()}
}

// withPlan runs fn on the stored plan id (which the caller has).
func (s *Server) withPlan(id string, fn func(p *meals.Plan) error) error {
	return s.mealsUpdate(func(d *meals.Data) ([]string, error) {
		for _, p := range d.Plans {
			if p.ID == id {
				if err := fn(p); err != nil {
					return nil, err
				}
				return []string{id}, nil
			}
		}
		return nil, notFound("meal plan not found")
	})
}

func (s *Server) mealsRoutes() {
	s.admin("GET /api/meals/settings", func(r *http.Request) (any, error) {
		return s.mealsSettings(), nil
	})
	s.admin("PUT /api/meals/settings", func(r *http.Request) (any, error) {
		r.Body = http.MaxBytesReader(nil, r.Body, mealsBodyMax)
		var req store.MealsApp
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := s.store.Update(func(st *store.State) error { st.MealsApp = req; return nil }); err != nil {
			return nil, err
		}
		if req.Off {
			s.audit(r, "meals", "Meal planning app turned off")
		} else {
			s.audit(r, "meals", "Meal planning app turned on")
		}
		return s.mealsSettings(), nil
	})

	// The plans of the caller (theirs and those shared with them).
	s.user("GET /api/meals", s.mealsOn(func(r *http.Request) (any, error) {
		me := userOf(r)
		out := []planView{}
		s.meals().Read(func(d *meals.Data) {
			for _, p := range d.Plans {
				if p.Access(me, mealsGroupsOf) {
					out = append(out, planViewOf(p, me))
				}
			}
		})
		// Mine first, then by name.
		slices.SortFunc(out, func(a, b planView) int {
			if a.Mine != b.Mine {
				if a.Mine {
					return -1
				}
				return 1
			}
			return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		})
		recipesOn := false
		s.store.Read(func(st *store.State) { recipesOn = !st.RecipesApp.Off })
		return map[string]any{"plans": out, "recipes": recipesOn, "today": today()}, nil
	}))

	s.user("POST /api/meals", s.mealsOn(func(r *http.Request) (any, error) {
		var req planReq
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		me := userOf(r)
		now := time.Now()
		p := &meals.Plan{ID: lists.NewID(), Owner: me, Share: lists.Share{Mode: lists.SharePrivate}, Servings: meals.DefaultServings,
			Slots: slices.Clone(meals.DefaultSlots), Meals: []*meals.Meal{}, Created: now}
		if req.Name == nil {
			return nil, badRequest("the text is empty")
		}
		if err := s.applyPlan(p, req); err != nil {
			return nil, mealsErr(err)
		}
		err := s.mealsUpdate(func(d *meals.Data) ([]string, error) {
			n := 0
			for _, x := range d.Plans {
				if x.Owner == me {
					n++
				}
			}
			if n >= meals.MaxPlansPerOwner {
				return nil, meals.Invalid("too many meal plans")
			}
			d.Plans = append(d.Plans, p)
			return []string{p.ID}, nil
		})
		if err != nil {
			return nil, err
		}
		return planViewOf(p, me), nil
	}))

	// The people a plan can be shared with: the members of the caller's
	// groups (other names can be typed), and the caller's groups.
	s.user("GET /api/meals/people", s.mealsOn(func(r *http.Request) (any, error) {
		me := userOf(r)
		mine := mealsGroupsOf(me)
		type person struct {
			Name     string `json:"name"`
			FullName string `json:"fullName,omitempty"`
		}
		names := map[string]bool{}
		if all, err := mealsAllGroups(); err == nil {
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

	// A plan and its meals from ?from= for ?days= days.
	s.user("GET /api/meals/{id}", s.mealsOn(func(r *http.Request) (any, error) {
		p, err := s.planFor(r, r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		from, to, err := weekRange(r)
		if err != nil {
			return nil, err
		}
		me := userOf(r)
		mr := s.mealRecipes(me)
		out := []mealView{}
		for _, m := range p.Between(from, to) {
			out = append(out, mr.view(m))
		}
		return map[string]any{"plan": planViewOf(p, me), "from": from, "to": to, "meals": out}, nil
	}))

	// The owner renames, shares, changes the servings and moments shown.
	s.user("PUT /api/meals/{id}", s.mealsOn(func(r *http.Request) (any, error) {
		var req planReq
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		id, me := r.PathValue("id"), userOf(r)
		p, err := s.planFor(r, id)
		if err != nil {
			return nil, err
		}
		if p.Owner != me {
			return nil, forbidden("Only the owner of the plan can do this.")
		}
		err = s.withPlan(id, func(x *meals.Plan) error { return s.applyPlan(x, req) })
		if err != nil {
			return nil, err
		}
		out, err := s.planFor(r, id)
		if err != nil {
			return nil, err
		}
		if req.Share != nil {
			s.audit(r, "meals", "meal plan "+id+" shared: "+out.Share.Mode)
		}
		return planViewOf(out, me), nil
	}))

	s.user("DELETE /api/meals/{id}", s.mealsOn(func(r *http.Request) (any, error) {
		id, me := r.PathValue("id"), userOf(r)
		p, err := s.planFor(r, id)
		if err != nil {
			return nil, err
		}
		if p.Owner != me {
			return nil, forbidden("Only the owner of the plan can do this.")
		}
		err = s.mealsUpdate(func(d *meals.Data) ([]string, error) {
			d.Plans = slices.DeleteFunc(d.Plans, func(x *meals.Plan) bool { return x.ID == id })
			return nil, nil
		})
		return map[string]bool{"ok": err == nil}, err
	}))

	// Meals: everyone who has the plan adds, moves, changes and removes.
	s.user("POST /api/meals/{id}/meals", s.mealsOn(func(r *http.Request) (any, error) {
		var req mealReq
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		id, me := r.PathValue("id"), userOf(r)
		p, err := s.planFor(r, id)
		if err != nil {
			return nil, err
		}
		mr := s.mealRecipes(me)
		m := &meals.Meal{ID: lists.NewID(), AddedBy: me, Added: time.Now()}
		if err := applyMeal(m, req, p.Servings, mr); err != nil {
			return nil, mealsErr(err)
		}
		err = s.withPlan(id, func(x *meals.Plan) error {
			x.Prune(today())
			if len(x.Meals) >= meals.MaxMeals {
				return meals.Invalid("the plan is full")
			}
			x.Meals = append(x.Meals, m)
			return nil
		})
		if err != nil {
			return nil, err
		}
		return mr.view(m), nil
	}))

	// Changes a meal: another day or moment (drag and drop), servings, text.
	s.user("PUT /api/meals/{id}/meals/{meal}", s.mealsOn(func(r *http.Request) (any, error) {
		var req mealReq
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		id, mid, me := r.PathValue("id"), r.PathValue("meal"), userOf(r)
		if _, err := s.planFor(r, id); err != nil {
			return nil, err
		}
		mr := s.mealRecipes(me)
		var out meals.Meal
		err := s.withPlan(id, func(x *meals.Plan) error {
			m := x.Meal(mid)
			if m == nil {
				return notFound("meal not found")
			}
			if err := applyMeal(m, req, x.Servings, mr); err != nil {
				return err
			}
			out = *m
			return nil
		})
		if err != nil {
			return nil, err
		}
		return mr.view(&out), nil
	}))

	s.user("DELETE /api/meals/{id}/meals/{meal}", s.mealsOn(func(r *http.Request) (any, error) {
		id, mid := r.PathValue("id"), r.PathValue("meal")
		if _, err := s.planFor(r, id); err != nil {
			return nil, err
		}
		err := s.withPlan(id, func(x *meals.Plan) error {
			n := len(x.Meals)
			x.Meals = slices.DeleteFunc(x.Meals, func(m *meals.Meal) bool { return m.ID == mid })
			if len(x.Meals) == n {
				return notFound("meal not found")
			}
			return nil
		})
		return map[string]bool{"ok": err == nil}, err
	}))

	// Copies the meals of some days onto others (last week onto this one).
	s.user("POST /api/meals/{id}/copy", s.mealsOn(func(r *http.Request) (any, error) {
		var req struct {
			From string `json:"from"`
			To   string `json:"to"`
			Days int    `json:"days"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		id, me := r.PathValue("id"), userOf(r)
		if _, err := s.planFor(r, id); err != nil {
			return nil, err
		}
		n := 0
		err := s.withPlan(id, func(x *meals.Plan) error {
			x.Prune(today())
			var err error
			n, err = x.CopyDays(req.From, req.To, req.Days, me, time.Now())
			return err
		})
		return map[string]int{"copied": n}, err
	}))

	// Removes the meals of some days (?from=, ?days=).
	s.user("POST /api/meals/{id}/clear", s.mealsOn(func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		if _, err := s.planFor(r, id); err != nil {
			return nil, err
		}
		from, to, err := weekRange(r)
		if err != nil {
			return nil, err
		}
		n := 0
		err = s.withPlan(id, func(x *meals.Plan) error {
			k := len(x.Meals)
			x.Meals = slices.DeleteFunc(x.Meals, func(m *meals.Meal) bool { return m.Day >= from && m.Day < to })
			n = k - len(x.Meals)
			return nil
		})
		return map[string]int{"removed": n}, err
	}))

	// The ingredients of the recipes planned from ?from= for ?days= days,
	// for the shopping list: per meal, its servings, the recipe's servings
	// and its ingredient lines (the page scales and merges them). Meals
	// without a recipe, or whose recipe the caller cannot read, are listed
	// apart.
	s.user("GET /api/meals/{id}/ingredients", s.mealsOn(func(r *http.Request) (any, error) {
		p, err := s.planFor(r, r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		from, to, err := weekRange(r)
		if err != nil {
			return nil, err
		}
		type mealIngredients struct {
			ID             string   `json:"id"`
			Day            string   `json:"day"`
			Slot           string   `json:"slot"`
			Title          string   `json:"title"`
			Servings       int      `json:"servings"`
			RecipeServings int      `json:"recipeServings"`
			Ingredients    []string `json:"ingredients"`
		}
		type other struct {
			ID    string `json:"id"`
			Day   string `json:"day"`
			Slot  string `json:"slot"`
			Title string `json:"title"`
			// Why: "text" (no recipe) or "hidden" (a recipe the caller cannot read).
			Why string `json:"why"`
		}
		mr := s.mealRecipes(userOf(r))
		out, others := []mealIngredients{}, []other{}
		for _, m := range p.Between(from, to) {
			rc := mr.get(m.Recipe)
			switch {
			case rc != nil:
				out = append(out, mealIngredients{m.ID, m.Day, m.Slot, rc.Title, m.Servings, rc.Servings, nonNil(rc.Ingredients)})
			case m.Recipe != "":
				others = append(others, other{m.ID, m.Day, m.Slot, m.Title, "hidden"})
			default:
				others = append(others, other{m.ID, m.Day, m.Slot, m.Title, "text"})
			}
		}
		return map[string]any{"from": from, "to": to, "meals": out, "others": others}, nil
	}))
}
