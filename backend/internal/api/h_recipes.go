package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"strataos/internal/accounts"
	"strataos/internal/netguard"
	"strataos/internal/recipes"
	"strataos/internal/store"
)

// The Recipes app: family recipes (internal/recipes) with photos, scalable
// ingredients, steps and tags, private or shared with people or groups,
// kept in <data dir>/recipes. Every route checks that the caller may read
// (or change) the recipe; another account's private recipe answers "not
// found". A recipe can be imported from a web page (its schema.org block):
// the page is fetched by the NAS through netguard, so only public addresses
// are reached.

// appsOff lists the built-in apps turned off by an administrator (ids of the
// interface), for GET /api/ui.
func appsOff(st *store.State) []string {
	out := []string{}
	if st.RecipesApp.Off {
		out = append(out, "recipes")
	}
	return out
}

// recipesStores: the recipes of each data folder, opened once (a package
// value rather than a Server field: tests make many servers).
var recipesStores sync.Map // data dir → *recipesHolder

type recipesHolder struct {
	once sync.Once
	db   *recipes.Store
	err  error
}

func (s *Server) recipesDB() (*recipes.Store, error) {
	v, _ := recipesStores.LoadOrStore(s.dataDir, &recipesHolder{})
	h := v.(*recipesHolder)
	h.once.Do(func() { h.db, h.err = recipes.Open(filepath.Join(s.dataDir, "recipes")) })
	return h.db, h.err
}

// recipesGroupsOf returns the groups of an account (a variable for tests).
var recipesGroupsOf = accounts.AllGroupNames

// recipesGroups lists the groups recipes can be shared with (variable for tests).
var recipesGroups = func() []string {
	gl, _ := accounts.ListGroups()
	out := []string{}
	for _, g := range gl {
		out = append(out, g.Name)
	}
	return out
}

// recipesUserGone forgets the recipes of a deleted account.
func (s *Server) recipesUserGone(name string) {
	if db, err := s.recipesDB(); err == nil {
		db.ForgetUser(name)
	}
}

const (
	recipesDefaultQuotaMB = 1024
	recipesDefaultPhotoMB = 15
	// recipesPageMax: the largest web page read for an import.
	recipesPageMax = 4 << 20
)

func recipesLimits(st *store.State) (quota, photo int64) {
	q, p := st.RecipesApp.QuotaMB, st.RecipesApp.PhotoMB
	if q <= 0 {
		q = recipesDefaultQuotaMB
	}
	if p <= 0 {
		p = recipesDefaultPhotoMB
	}
	return int64(q) << 20, int64(p) << 20
}

// recipesCtx checks that the app is on and returns the store and the caller.
func (s *Server) recipesCtx(r *http.Request) (*recipes.Store, recipes.Who, error) {
	off := false
	s.store.Read(func(st *store.State) { off = st.RecipesApp.Off })
	if off {
		return nil, recipes.Who{}, forbidden("The Recipes app is turned off by the administrator.")
	}
	db, err := s.recipesDB()
	if err != nil {
		return nil, recipes.Who{}, err
	}
	me := userOf(r)
	return db, recipes.Who{User: me, Groups: recipesGroupsOf(me)}, nil
}

// recipesQuota checks the space left to the owner of a recipe.
func (s *Server) recipesQuota(db *recipes.Store, owner string) func(int64) error {
	return func(add int64) error {
		var limit int64
		s.store.Read(func(st *store.State) { limit, _ = recipesLimits(st) })
		if db.Usage(owner)+add > limit {
			return recipes.ErrQuota
		}
		return nil
	}
}

// recipesErr turns the errors of the recipes store into API errors.
func recipesErr(err error) error {
	var ve *recipes.ValidationError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ve):
		return badRequest(ve.Msg)
	case errors.Is(err, recipes.ErrNotFound):
		return notFound("recipe not found")
	case errors.Is(err, recipes.ErrReadOnly):
		return forbidden("This recipe is shared with you read only.")
	case errors.Is(err, recipes.ErrOwner):
		return forbidden("Only the owner of the recipe can do this.")
	case errors.Is(err, recipes.ErrConflict):
		return &Error{Status: http.StatusConflict, Msg: "This recipe was changed meanwhile (on another device or by someone else). Reload it to see the changes."}
	case errors.Is(err, recipes.ErrQuota):
		return &Error{Status: http.StatusRequestEntityTooLarge, Msg: "No more space for recipes on this account: delete photos or old recipes, or ask an administrator for more."}
	case errors.Is(err, recipes.ErrTooMany):
		return badRequest("too many recipes")
	case errors.Is(err, recipes.ErrNotImage):
		return badRequest("This file is not a photo (JPEG, PNG, WebP or GIF).")
	}
	return err
}

// recipeSummary is a recipe in the list.
type recipeSummary struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	Servings    int       `json:"servings"`
	PrepMin     int       `json:"prepMin"`
	CookMin     int       `json:"cookMin"`
	Tags        []string  `json:"tags"`
	Owner       string    `json:"owner"`
	Mine        bool      `json:"mine"`
	Favorite    bool      `json:"favorite"`
	Shared      bool      `json:"shared"`
	CanEdit     bool      `json:"canEdit"`
	Cover       string    `json:"cover"` // photo id, "" without photo
	Ingredients int       `json:"ingredientCount"`
	Updated     time.Time `json:"updated"`
}

// recipeView is a whole recipe.
type recipeView struct {
	recipeSummary
	Ingredients []string        `json:"ingredients"`
	Steps       []string        `json:"steps"`
	Notes       string          `json:"notes"`
	Source      string          `json:"source"`
	Photos      []recipes.Photo `json:"photos"`
	Share       recipes.Share   `json:"share"`
	Rev         int             `json:"rev"`
	Created     time.Time       `json:"created"`
	UpdatedBy   string          `json:"updatedBy"`
}

func summarizeRecipe(r *recipes.Recipe, w recipes.Who) recipeSummary {
	desc := r.Description
	if rs := []rune(desc); len(rs) > 200 {
		desc = string(rs[:199]) + "…"
	}
	out := recipeSummary{
		ID: r.ID, Title: r.Title, Description: desc, Servings: r.Servings, PrepMin: r.PrepMin, CookMin: r.CookMin, Tags: nonNil(r.Tags),
		Owner: r.Owner, Mine: r.Owns(w), Favorite: r.Favorite(w.User), Shared: r.Shared(), CanEdit: r.CanEdit(w),
		Ingredients: len(r.Ingredients), Updated: r.Updated,
	}
	if len(r.Photos) > 0 {
		out.Cover = r.Photos[0].ID
	}
	return out
}

func viewRecipe(r *recipes.Recipe, w recipes.Who) recipeView {
	v := recipeView{recipeSummary: summarizeRecipe(r, w), Ingredients: nonNil(r.Ingredients), Steps: nonNil(r.Steps), Notes: r.Notes,
		Source: r.Source, Photos: nonNil(r.Photos), Rev: r.Rev, Created: r.Created, UpdatedBy: r.UpdatedBy}
	v.Description = r.Description
	// Who else has it is the owner's business.
	if r.Owns(w) {
		v.Share = r.Share
	}
	v.Share.Users, v.Share.Groups = nonNil(v.Share.Users), nonNil(v.Share.Groups)
	return v
}

// recipeInput is the body of POST and PUT /api/recipes….
type recipeInput struct {
	Rev int `json:"rev"`
	recipes.Input
}

// recipesBody limits a JSON body.
func recipesBody(r *http.Request) {
	r.Body = http.MaxBytesReader(nil, r.Body, recipes.MaxBody)
}

// recipesHTTP fetches a web page or photo for an import (replaced in
// tests: no network). Only public addresses are reached (netguard).
var recipesHTTP = func(ctx context.Context, raw string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; StrataOS-Recipes/1.0)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,image/*;q=0.8,*/*;q=0.5")
	return recipesClient.Do(req)
}

var recipesClient = netguard.Client(netguard.Options{Timeout: 20 * time.Second, MaxRedirects: 4})

// recipesImports limits the imports running at once (each fetches a page).
var recipesImports = make(chan struct{}, 3)

// checkImportURL refuses anything but a public web address.
func checkImportURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if raw == "" || len(raw) > recipes.MaxSource || err != nil {
		return nil, badRequest("Enter the address of the recipe's web page (https://…).")
	}
	if err := netguard.CheckURL(u, false); err != nil {
		return nil, badRequest("Only the address of a public web page can be imported.")
	}
	u.Fragment = ""
	return u, nil
}

// fetchRecipePage reads the page of a recipe (HTML, at most recipesPageMax).
func fetchRecipePage(ctx context.Context, u *url.URL) ([]byte, *url.URL, error) {
	resp, err := recipesHTTP(ctx, u.String())
	if err != nil {
		if errors.Is(err, netguard.ErrBlocked) {
			return nil, nil, badRequest("Only the address of a public web page can be imported.")
		}
		return nil, nil, badRequest("The page could not be reached. Check the address and the NAS's Internet connection.")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, badRequest(fmt.Sprintf("The site refused to give the page (error %d).", resp.StatusCode))
	}
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		mt, _, _ := mime.ParseMediaType(ct)
		if mt != "text/html" && mt != "application/xhtml+xml" {
			return nil, nil, badRequest("This address is not a web page.")
		}
	}
	page, err := io.ReadAll(io.LimitReader(resp.Body, recipesPageMax))
	if err != nil {
		return nil, nil, badRequest("The page could not be reached. Check the address and the NAS's Internet connection.")
	}
	final := u
	if resp.Request != nil && resp.Request.URL != nil {
		final = resp.Request.URL
	}
	return page, final, nil
}

// importPhoto adds the first photo of an imported recipe that can be read
// (errors are ignored: the recipe is there without its photo).
func (s *Server) importPhoto(ctx context.Context, db *recipes.Store, w recipes.Who, id string, images []string) {
	var max int64
	s.store.Read(func(st *store.State) { _, max = recipesLimits(st) })
	for i, img := range images {
		if i == 2 {
			return
		}
		u, err := url.Parse(img)
		if err != nil || netguard.CheckURL(u, false) != nil {
			continue
		}
		resp, err := recipesHTTP(ctx, u.String())
		if err != nil {
			continue
		}
		ok := func() bool {
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK || resp.ContentLength > max {
				return false
			}
			ctype, body := sniffPhoto(resp.Body)
			_, err := db.AddPhoto(w, id, ctype, body, max, s.recipesQuota(db, w.User))
			return err == nil
		}()
		if ok {
			return
		}
	}
}

// sniffPhoto finds the type of a photo from its first bytes (never from
// what the browser or the site says).
func sniffPhoto(r io.Reader) (string, io.Reader) {
	head := make([]byte, 512)
	k, _ := io.ReadFull(r, head)
	ctype, _, _ := strings.Cut(http.DetectContentType(head[:k]), ";")
	return ctype, io.MultiReader(bytes.NewReader(head[:k]), r)
}

func (s *Server) recipesRoutes() {
	s.user("GET /api/recipes", func(r *http.Request) (any, error) {
		db, w, err := s.recipesCtx(r)
		if err != nil {
			return nil, err
		}
		q := r.URL.Query()
		query, tag := q.Get("q"), q.Get("tag")
		out := []recipeSummary{}
		for _, rc := range db.List(w) {
			if !recipes.Matches(&rc, query) {
				continue
			}
			if tag != "" && !slices.ContainsFunc(rc.Tags, func(t string) bool { return strings.EqualFold(t, tag) }) {
				continue
			}
			out = append(out, summarizeRecipe(&rc, w))
		}
		var limit int64
		canImport := false
		s.store.Read(func(st *store.State) { limit, _ = recipesLimits(st); canImport = !st.RecipesApp.NoImport })
		return map[string]any{
			"recipes": out, "tags": nonNil(db.Tags(w)), "canImport": canImport,
			"space": map[string]int64{"used": db.Usage(w.User), "limit": limit},
		}, nil
	})

	s.user("POST /api/recipes", func(r *http.Request) (any, error) {
		db, w, err := s.recipesCtx(r)
		if err != nil {
			return nil, err
		}
		recipesBody(r)
		var in recipeInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		rc, err := db.Create(w, in.Input, s.recipesQuota(db, w.User))
		if err != nil {
			return nil, recipesErr(err)
		}
		return viewRecipe(&rc, w), nil
	})

	// Imports a recipe from a web page (schema.org) and saves it.
	s.user("POST /api/recipes/import", func(r *http.Request) (any, error) {
		db, w, err := s.recipesCtx(r)
		if err != nil {
			return nil, err
		}
		noImport := false
		s.store.Read(func(st *store.State) { noImport = st.RecipesApp.NoImport })
		if noImport {
			return nil, forbidden("Importing recipes from the web is turned off by the administrator.")
		}
		recipesBody(r)
		var req struct {
			URL string `json:"url"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		u, err := checkImportURL(req.URL)
		if err != nil {
			return nil, err
		}
		select {
		case recipesImports <- struct{}{}:
			defer func() { <-recipesImports }()
		default:
			return nil, &Error{Status: http.StatusTooManyRequests, Msg: "Other recipes are being imported: try again in a moment."}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
		defer cancel()
		page, final, err := fetchRecipePage(ctx, u)
		if err != nil {
			return nil, err
		}
		im, err := recipes.ParsePage(page, final)
		if err != nil {
			return nil, badRequest("No recipe found on this page: the site does not describe it in the usual way. Write it by hand instead.")
		}
		rc, err := db.Create(w, im.Input(u.String()), s.recipesQuota(db, w.User))
		if err != nil {
			return nil, recipesErr(err)
		}
		s.importPhoto(ctx, db, w, rc.ID, im.Images)
		if got, err := db.Get(w, rc.ID); err == nil {
			rc = got
		}
		s.audit(r, "recipes", fmt.Sprintf("Recipe %q imported from %s", rc.Title, u.Hostname()))
		return viewRecipe(&rc, w), nil
	})

	// Who a recipe can be shared with: the accounts (but the caller) and the groups.
	s.user("GET /api/recipes/people", func(r *http.Request) (any, error) {
		if _, _, err := s.recipesCtx(r); err != nil {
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
		return map[string][]string{"users": users, "groups": nonNil(recipesGroups())}, nil
	})

	s.user("GET /api/recipes/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.recipesCtx(r)
		if err != nil {
			return nil, err
		}
		rc, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, recipesErr(err)
		}
		return viewRecipe(&rc, w), nil
	})

	// Saves the changes; rev is the revision they start from (a recipe
	// changed meanwhile answers 409 and is not overwritten).
	s.user("PUT /api/recipes/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.recipesCtx(r)
		if err != nil {
			return nil, err
		}
		recipesBody(r)
		var in recipeInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		cur, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, recipesErr(err)
		}
		rc, err := db.Update(w, cur.ID, in.Rev, in.Input, s.recipesQuota(db, cur.Owner))
		if err != nil {
			return nil, recipesErr(err)
		}
		return viewRecipe(&rc, w), nil
	})

	s.user("DELETE /api/recipes/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.recipesCtx(r)
		if err != nil {
			return nil, err
		}
		rc, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, recipesErr(err)
		}
		if err := db.Delete(w, rc.ID); err != nil {
			return nil, recipesErr(err)
		}
		s.audit(r, "recipes", "Deleted the recipe "+strconv.Quote(rc.Title))
		return nil, nil
	})

	s.user("PUT /api/recipes/{id}/favorite", func(r *http.Request) (any, error) {
		db, w, err := s.recipesCtx(r)
		if err != nil {
			return nil, err
		}
		var req struct {
			Favorite bool `json:"favorite"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		rc, err := db.SetFavorite(w, r.PathValue("id"), req.Favorite)
		if err != nil {
			return nil, recipesErr(err)
		}
		return viewRecipe(&rc, w), nil
	})

	// Shares with accounts and groups (replaces the list; empty: private).
	s.user("PUT /api/recipes/{id}/share", func(r *http.Request) (any, error) {
		db, w, err := s.recipesCtx(r)
		if err != nil {
			return nil, err
		}
		var req recipes.Share
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if _, err := db.Get(w, r.PathValue("id")); err != nil {
			return nil, recipesErr(err)
		}
		users, err := s.usersExist(req.Users)
		if err != nil {
			return nil, err
		}
		if len(req.Groups) > recipes.MaxShare {
			return nil, badRequest("too many groups")
		}
		known := recipesGroups()
		for _, g := range req.Groups {
			if g = strings.TrimSpace(g); g != "" && !slices.Contains(known, g) {
				return nil, badRequest("unknown group: " + g)
			}
		}
		rc, err := db.SetShare(w, r.PathValue("id"), recipes.Share{Users: users, Groups: req.Groups, Edit: req.Edit})
		if err != nil {
			return nil, recipesErr(err)
		}
		who := slices.Clone(rc.Share.Users)
		for _, g := range rc.Share.Groups {
			who = append(who, "@"+g)
		}
		mode := "read only"
		if rc.Share.Edit {
			mode = "can edit"
		}
		if len(who) == 0 {
			s.audit(r, "recipes", "Recipe "+strconv.Quote(rc.Title)+" made private")
		} else {
			s.audit(r, "recipes", fmt.Sprintf("Recipe %q shared with %s (%s)", rc.Title, strings.Join(who, ", "), mode))
		}
		return viewRecipe(&rc, w), nil
	})

	s.user("PUT /api/recipes/{id}/cover", func(r *http.Request) (any, error) {
		db, w, err := s.recipesCtx(r)
		if err != nil {
			return nil, err
		}
		var req struct {
			Photo string `json:"photo"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		rc, err := db.SetCover(w, r.PathValue("id"), req.Photo)
		if err != nil {
			return nil, recipesErr(err)
		}
		return viewRecipe(&rc, w), nil
	})

	s.user("DELETE /api/recipes/{id}/photos/{pid}", func(r *http.Request) (any, error) {
		db, w, err := s.recipesCtx(r)
		if err != nil {
			return nil, err
		}
		return nil, recipesErr(db.RemovePhoto(w, r.PathValue("id"), r.PathValue("pid")))
	})

	// Raw body = the photo.
	s.record("POST /api/recipes/{id}/photos", "user")
	s.userRaw("POST /api/recipes/{id}/photos", func(w http.ResponseWriter, r *http.Request) {
		db, who, err := s.recipesCtx(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		rc, err := db.Get(who, r.PathValue("id"))
		if err != nil {
			writeErr(w, recipesErr(err))
			return
		}
		var max int64
		s.store.Read(func(st *store.State) { _, max = recipesLimits(st) })
		if r.ContentLength > max {
			writeErr(w, &Error{Status: http.StatusRequestEntityTooLarge, Msg: fmt.Sprintf("The photo is too large (%d MB at most).", max>>20)})
			return
		}
		ctype, body := sniffPhoto(r.Body)
		p, err := db.AddPhoto(who, rc.ID, ctype, body, max, s.recipesQuota(db, rc.Owner))
		if err != nil {
			writeErr(w, recipesErr(err))
			return
		}
		writeJSON(w, http.StatusOK, p)
	})

	s.record("GET /api/recipes/{id}/photos/{pid}", "user")
	s.userRaw("GET /api/recipes/{id}/photos/{pid}", func(w http.ResponseWriter, r *http.Request) {
		db, who, err := s.recipesCtx(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		f, p, err := db.OpenPhoto(who, r.PathValue("id"), r.PathValue("pid"))
		if err != nil {
			writeErr(w, recipesErr(err))
			return
		}
		defer f.Close()
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
		h.Set("Cache-Control", "private, max-age=86400")
		ct := p.Type
		if !recipes.PhotoTypes[ct] {
			ct = "application/octet-stream"
		}
		h.Set("Content-Type", ct)
		http.ServeContent(w, r, "", p.Added, f)
	})

	s.admin("GET /api/recipes/settings", func(r *http.Request) (any, error) {
		return s.recipesSettings(), nil
	})

	// Changes the settings: only the fields sent change.
	s.admin("PUT /api/recipes/settings", func(r *http.Request) (any, error) {
		var req store.RecipesApp
		s.store.Read(func(st *store.State) { req = st.RecipesApp })
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.QuotaMB < 0 || req.QuotaMB > 1<<20 || req.PhotoMB < 0 || req.PhotoMB > 200 {
			return nil, badRequest("invalid value")
		}
		if err := s.store.Update(func(st *store.State) error { st.RecipesApp = req; return nil }); err != nil {
			return nil, err
		}
		if req.Off {
			s.audit(r, "recipes", "Recipes app turned off")
		} else {
			s.audit(r, "recipes", "Recipes app settings saved")
		}
		return s.recipesSettings(), nil
	})
}

// recipesSettings is the administrator's view of the app.
func (s *Server) recipesSettings() map[string]any {
	var set store.RecipesApp
	s.store.Read(func(st *store.State) { set = st.RecipesApp })
	count := 0
	if db, err := s.recipesDB(); err == nil {
		count = db.Count()
	}
	if set.QuotaMB <= 0 {
		set.QuotaMB = recipesDefaultQuotaMB
	}
	if set.PhotoMB <= 0 {
		set.PhotoMB = recipesDefaultPhotoMB
	}
	return map[string]any{"off": set.Off, "quotaMb": set.QuotaMB, "photoMb": set.PhotoMB, "noImport": set.NoImport, "count": count}
}
