package api

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"strataos/internal/dl"
	"strataos/internal/lists"
	"strataos/internal/pets"
	"strataos/internal/store"
)

// StrataOS's own apps in the App Center behave like the items of a store:
// each is installed or not, and an installed app may be turned off
// (disabled). The core of the NAS (Files, Storage, the Control Panel…) is
// not listed here: it is always there and cannot be uninstalled.
//
//   - Installed (store.AppStore.Removed lists the others): the app is in the
//     menus, the desktop and the search, its API answers and its
//     background work (reminders, indexing, feeds) runs.
//   - Disabled: still installed, its data and settings kept, but out of the
//     users' menus, its API refused and its background work stopped;
//     turned on again in one click. The apps with a switch of their own
//     (Notes, Budget…) keep it (their settings endpoints keep working),
//     the others are listed in store.AppStore.Disabled.
//   - Not installed: out of every menu (administrators too), its API
//     answers 404 "app not installed" to everyone, its background work
//     stops, its desktop icons and widgets are removed. Its data is kept,
//     unless the administrator chose to delete it (password asked again).
//
// An upgraded NAS keeps every app it had (an app turned off stays turned
// off: disabled); a new NAS gets the starter set at the setup wizard.

// builtinApp is one of StrataOS's own apps that can be uninstalled.
type builtinApp struct {
	ID string
	// Gate: API path prefixes of the app (answered 404 while it is not
	// installed); Open: paths under them that stay reachable (its settings,
	// shared thumbnails).
	Gate []string
	Open []string
	// Data: what it keeps under the data folder of StrataOS (deleted on
	// request at uninstall); Cache: the stores it keeps open, forgotten then.
	Data  []string
	Cache *sync.Map
	// State: what it keeps in the state file, cleared with its data.
	State func(st *store.State)
	// Switch: the app's own on/off setting in the state (true: off). Nil:
	// a switch of the store (AppStore.Disabled), or one of its own store
	// (Lists, Pets: see appOffGet).
	Switch func(st *store.State) *bool
	// Widgets: the desktop widgets that show the app.
	Widgets []string
	// Starter: installed on a new NAS.
	Starter bool
}

// builtinApps lists the apps that can be uninstalled (ids of the interface:
// the "app" field of the menus, frontend/src/lib/strataApps.ts).
var builtinApps = []builtinApp{
	{ID: "photos", Gate: []string{"/api/photos"}, Open: []string{"/api/photos/thumb"}, Widgets: []string{"photos"}, Starter: true},
	{ID: "albums", Gate: []string{"/api/photos/albums"}, Switch: func(st *store.State) *bool { return &st.Photos.FamilyOff }, Starter: true},
	{ID: "media", Gate: []string{"/api/cinema"}, Data: []string{"cinema-posters"}, Starter: true},
	{ID: "downloads", Gate: []string{"/api/downloads"}},
	{ID: "agenda", Gate: []string{"/api/agenda"}, Data: []string{"agenda", "dav"}, Starter: true},
	{ID: "dashboard", Gate: []string{"/api/dashboard"}, Switch: func(st *store.State) *bool { return &st.DashboardApp.Off }},
	{ID: "notes", Gate: []string{"/api/notes"}, Data: []string{"notes"}, Cache: &notesStores, Switch: func(st *store.State) *bool { return &st.NotesApp.Off }, Starter: true},
	{ID: "lists", Gate: []string{"/api/lists"}, Data: []string{"lists"}, Cache: &listStores, Starter: true},
	{ID: "recipes", Gate: []string{"/api/recipes"}, Data: []string{"recipes"}, Cache: &recipesStores, Switch: func(st *store.State) *bool { return &st.RecipesApp.Off }},
	{ID: "budget", Gate: []string{"/api/budget"}, Data: []string{"budget"}, Cache: &budgetStores, Switch: func(st *store.State) *bool { return &st.BudgetApp.Off }},
	{ID: "warranty", Gate: []string{"/api/warranty"}, Data: []string{"warranty"}, Cache: &warrantyStores, Switch: func(st *store.State) *bool { return &st.WarrantyApp.Off }},
	{ID: "journal", Gate: []string{"/api/journal"}, Data: []string{"journal"}, Cache: &journalStores, Switch: func(st *store.State) *bool { return &st.JournalApp.Off }},
	{ID: "familytree", Gate: []string{"/api/familytree"}, Data: []string{"familytree"}, Cache: &familyTreeStores, Switch: func(st *store.State) *bool { return &st.FamilyTreeApp.Off }},
	{ID: "papers", Gate: []string{"/api/papers"}, Data: []string{"papers"}, Cache: &papersStores, Switch: func(st *store.State) *bool { return &st.PapersApp.Off }},
	{ID: "loans", Gate: []string{"/api/loans"}, Data: []string{"loans"}, Cache: &loansStores, Switch: func(st *store.State) *bool { return &st.LoansApp.Off }},
	{ID: "upkeep", Gate: []string{"/api/upkeep"}, Data: []string{"upkeep"}, Cache: &upkeepStores, Switch: func(st *store.State) *bool { return &st.UpkeepApp.Off }},
	{ID: "kitty", Gate: []string{"/api/kitty"}, Data: []string{"kitty"}, Cache: &kittyStores, Switch: func(st *store.State) *bool { return &st.KittyApp.Off }},
	{ID: "emergency", Gate: []string{"/api/emergency"}, Data: []string{"emergency"}, Cache: &emergencyStores, Switch: func(st *store.State) *bool { return &st.EmergencyApp.Off }},
	{ID: "pets", Gate: []string{"/api/pets"}, Data: []string{"pets"}, Cache: &petStores},
	{ID: "guests", Gate: []string{"/api/guests", "/api/g"}, State: func(st *store.State) { st.GuestsApp.Homes, st.GuestsApp.Passes = nil, nil }, Switch: func(st *store.State) *bool { return &st.GuestsApp.Off }},
	{ID: "health", Gate: []string{"/api/healthbook"}, Data: []string{"healthbook"}, Cache: &healthStores, Switch: func(st *store.State) *bool { return &st.HealthApp.Off }},
	{ID: "parcels", Gate: []string{"/api/parcels"}, Data: []string{"parcels"}, Cache: &parcelStores, Switch: func(st *store.State) *bool { return &st.ParcelsApp.Off }},
	{ID: "garden", Gate: []string{"/api/garden"}, Data: []string{"garden"}, Cache: &gardenStores, Switch: func(st *store.State) *bool { return &st.GardenApp.Off }},
	{ID: "subscriptions", Gate: []string{"/api/subscriptions"}, Data: []string{"subscriptions"}, Cache: &subsStores, Switch: func(st *store.State) *bool { return &st.SubscriptionsApp.Off }},
	{ID: "chat", Gate: []string{"/api/chat"}, Data: []string{"chat"}, Cache: &chatStores, Switch: func(st *store.State) *bool { return &st.ChatApp.Off }},
	{ID: "news", Gate: []string{"/api/news"}, Data: []string{"news"}, Cache: &newsStores, Switch: func(st *store.State) *bool { return &st.NewsApp.Off }},
	{ID: "library", Gate: []string{"/api/library"}, Data: []string{"library"}, Cache: &libraryStores, Switch: func(st *store.State) *bool { return &st.LibraryApp.Off }},
	{ID: "music", Gate: []string{"/api/music"}, Data: []string{"music"}, Cache: &musicStores, Switch: func(st *store.State) *bool { return &st.MusicApp.Off }, Starter: true},
	{ID: "meals", Gate: []string{"/api/meals"}, Data: []string{"meals"}, Cache: &mealStores, Switch: func(st *store.State) *bool { return &st.MealsApp.Off }},
	{ID: "school", Gate: []string{"/api/school"}, Data: []string{"school"}, Cache: &schoolStores, Switch: func(st *store.State) *bool { return &st.SchoolApp.Off }},
}

// builtinAppByID finds an app that can be uninstalled.
func builtinAppByID(id string) *builtinApp {
	for i := range builtinApps {
		if builtinApps[i].ID == id {
			return &builtinApps[i]
		}
	}
	return nil
}

// starterRemoved: the apps a new NAS does not install (offered in the App Center).
func starterRemoved() []string {
	var out []string
	for _, a := range builtinApps {
		if !a.Starter {
			out = append(out, a.ID)
		}
	}
	slices.Sort(out)
	return out
}

// newNASApps installs the starter set on a new NAS (setup wizard).
func newNASApps(st *store.State) {
	st.AppStore.Removed = starterRemoved()
	st.AppStore.Disabled = nil
}

// appInstalled tells whether one of StrataOS's apps is installed (an id
// that is not an app of the store always is).
func (s *Server) appInstalled(id string) bool {
	in := true
	s.store.Read(func(st *store.State) { in = st.AppStore.Installed(id) })
	return in
}

// appRuns: installed and not turned off.
func (s *Server) appRuns(id string) bool {
	return s.appInstalled(id) && !s.appOffGet(id)
}

// appOffGet tells whether an installed app is turned off (disabled).
func (s *Server) appOffGet(id string) bool {
	switch id {
	case "lists":
		return s.listsOff()
	case "pets":
		return s.petsOff()
	}
	a := builtinAppByID(id)
	if a == nil {
		return false
	}
	off := false
	s.store.Read(func(st *store.State) {
		if a.Switch != nil {
			off = *a.Switch(st)
		} else {
			off = st.AppStore.IsDisabled(id)
		}
	})
	return off
}

// appOffSet turns an app off or on, through its own switch when it has one.
func (s *Server) appOffSet(ctx context.Context, id string, off bool) error {
	switch id {
	case "lists":
		return s.listsUpdate(func(d *lists.Data) ([]string, error) { d.Off = off; return nil, nil })
	case "pets":
		return s.petsUpdate(func(d *pets.Data) ([]string, error) { d.Off = off; return nil, nil })
	}
	a := builtinAppByID(id)
	if a == nil {
		return notFound("unknown app")
	}
	err := s.store.Update(func(st *store.State) error {
		if a.Switch != nil {
			*a.Switch(st) = off
		} else {
			st.AppStore.SetDisabled(id, off)
		}
		return nil
	})
	if err == nil && off {
		s.appStopped(ctx, id)
	}
	return err
}

// appStopped stops what an app runs outside the daemon's loops (the loops
// check appRuns/appInstalled at each turn).
func (s *Server) appStopped(ctx context.Context, id string) {
	if id == "downloads" {
		var set store.DLSettings
		_ = s.store.Update(func(st *store.State) error {
			st.Settings.Downloads.Enabled = false
			set = st.Settings.Downloads
			return nil
		})
		if dl.Installed() {
			_ = dl.Apply(ctx, set)
		}
	}
}

// appGate answers the API of an app that is not installed (404) or turned
// off without a switch of its own (403); the apps with their own switch
// refuse their API themselves. It returns true when it answered.
func (s *Server) appGate(w http.ResponseWriter, r *http.Request) bool {
	p := r.URL.Path
	if !strings.HasPrefix(p, "/api/") {
		return false
	}
	var app *builtinApp
	best := 0
	for i := range builtinApps {
		a := &builtinApps[i]
		for _, g := range a.Gate {
			if (p == g || strings.HasPrefix(p, g+"/")) && len(g) > best {
				app, best = a, len(g)
			}
		}
	}
	if app == nil {
		return false
	}
	// Its settings stay reachable (administrators), and what it lists as open.
	open := slices.Clone(app.Open)
	for _, g := range app.Gate {
		open = append(open, g+"/settings")
	}
	for _, o := range open {
		if p == o || strings.HasPrefix(p, o+"/") {
			// A path kept open, unless a longer gate (an app inside an
			// app: family albums in photos) claimed it.
			if len(o) >= best {
				return false
			}
		}
	}
	var installed, disabled bool
	s.store.Read(func(st *store.State) {
		installed = st.AppStore.Installed(app.ID)
		disabled = app.Switch == nil && st.AppStore.IsDisabled(app.ID)
	})
	switch {
	case !installed:
		writeErrLang(w, &Error{Status: http.StatusNotFound, Msg: "app not installed"}, s.reqLang(r))
		return true
	case disabled && app.ID != "lists" && app.ID != "pets":
		writeErrLang(w, &Error{Status: http.StatusForbidden, Msg: "this app is turned off by the administrator"}, s.reqLang(r))
		return true
	}
	return false
}

// appsNotInstalled lists the apps that are not installed.
func appsNotInstalled(st *store.State) []string {
	out := []string{}
	for _, a := range builtinApps {
		if !st.AppStore.Installed(a.ID) {
			out = append(out, a.ID)
		}
	}
	return out
}

// builtinAppState is one app in GET /api/store/builtin.
type builtinAppState struct {
	ID        string   `json:"id"`
	Installed bool     `json:"installed"`
	Enabled   bool     `json:"enabled"`
	Starter   bool     `json:"starter"`
	Size      int64    `json:"size"` // bytes kept under the data folder
	Data      []string `json:"data"` // where it keeps them
}

func (s *Server) builtinAppStates() []builtinAppState {
	out := make([]builtinAppState, 0, len(builtinApps))
	for _, a := range builtinApps {
		x := builtinAppState{ID: a.ID, Installed: s.appInstalled(a.ID), Starter: a.Starter, Data: []string{}}
		x.Enabled = x.Installed && !s.appOffGet(a.ID)
		for _, d := range a.Data {
			p := filepath.Join(s.dataDir, d)
			x.Data = append(x.Data, p)
			x.Size += dirSize(p)
		}
		out = append(out, x)
	}
	return out
}

// appInstall installs an app (or turns it on again): back in the menus, its
// API and background work running. Its first use creates its folders.
func (s *Server) appInstall(id string) error {
	a := builtinAppByID(id)
	if a == nil {
		return notFound("unknown app")
	}
	if err := s.store.Update(func(st *store.State) error {
		st.AppStore.SetInstalled(id, true)
		return nil
	}); err != nil {
		return err
	}
	// Installed means on: its own switch too.
	return s.appOffSet(context.Background(), id, false)
}

// appUninstall removes an app: out of the menus, desktops and widgets of
// every account, its API answering 404, its background work stopped. Its
// data is deleted only on request.
func (s *Server) appUninstall(ctx context.Context, id string, deleteData bool) error {
	a := builtinAppByID(id)
	if a == nil {
		return notFound("unknown app")
	}
	if err := s.store.Update(func(st *store.State) error {
		st.AppStore.SetInstalled(id, false)
		st.AppStore.SetDisabled(id, false)
		for _, u := range st.Users {
			appOffDesktop(u, id, a.Widgets)
		}
		if deleteData && a.State != nil {
			a.State(st)
		}
		return nil
	}); err != nil {
		return err
	}
	s.appStopped(ctx, id)
	if !deleteData {
		return nil
	}
	if a.Cache != nil {
		a.Cache.Delete(s.dataDir)
	}
	for _, d := range a.Data {
		if err := os.RemoveAll(filepath.Join(s.dataDir, d)); err != nil {
			return err
		}
	}
	return nil
}

// appOffDesktop removes an app's icon and widgets from a desktop.
func appOffDesktop(u *store.User, id string, widgets []string) {
	delete(u.Desktop, id)
	if u.DesktopGroups != nil {
		for i := range *u.DesktopGroups {
			g := &(*u.DesktopGroups)[i]
			g.Apps = slices.DeleteFunc(g.Apps, func(x string) bool { return x == id })
		}
	}
	if u.DesktopWidgets != nil && len(widgets) > 0 {
		w := slices.DeleteFunc(slices.Clone(*u.DesktopWidgets), func(x string) bool { return slices.Contains(widgets, x) })
		u.DesktopWidgets = &w
	}
}

func (s *Server) appStoreRoutes() {
	s.admin("GET /api/store/builtin", func(r *http.Request) (any, error) {
		return s.builtinAppStates(), nil
	})
	s.admin("POST /api/store/builtin/{id}/install", func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		if err := s.appInstall(id); err != nil {
			return nil, err
		}
		s.audit(r, "apps", "App "+id+" installed")
		return s.builtinAppStates(), nil
	})
	s.admin("POST /api/store/builtin/{id}/enable", func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		if !s.appInstalled(id) || builtinAppByID(id) == nil {
			return nil, notFound("app not installed")
		}
		if err := s.appOffSet(r.Context(), id, false); err != nil {
			return nil, err
		}
		s.audit(r, "apps", "App "+id+" turned on")
		return s.builtinAppStates(), nil
	})
	s.admin("POST /api/store/builtin/{id}/disable", func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		if !s.appInstalled(id) || builtinAppByID(id) == nil {
			return nil, notFound("app not installed")
		}
		if err := s.appOffSet(r.Context(), id, true); err != nil {
			return nil, err
		}
		s.audit(r, "apps", "App "+id+" turned off")
		return s.builtinAppStates(), nil
	})
	s.admin("POST /api/store/builtin/{id}/uninstall", func(r *http.Request) (any, error) {
		var req struct {
			DeleteData bool   `json:"deleteData"`
			Password   string `json:"password"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		id := r.PathValue("id")
		if builtinAppByID(id) == nil {
			// The core of the NAS (Files, Storage…) is not in the list.
			return nil, badRequest("this app is part of the system and cannot be uninstalled")
		}
		if !s.appInstalled(id) {
			return nil, notFound("app not installed")
		}
		if req.DeleteData {
			if err := s.requireConfirm(r, req.Password); err != nil {
				return nil, err
			}
		}
		if err := s.appUninstall(r.Context(), id, req.DeleteData); err != nil {
			return nil, err
		}
		if req.DeleteData {
			s.audit(r, "apps", "App "+id+" uninstalled with its data")
		} else {
			s.audit(r, "apps", "App "+id+" uninstalled (data kept)")
		}
		return s.builtinAppStates(), nil
	})
	// The whole set at once (configuration backup, restore): installed and
	// turned-off apps; nothing is deleted.
	s.admin("GET /api/store/apps", func(r *http.Request) (any, error) {
		return s.appStoreSet(), nil
	})
	s.admin("PUT /api/store/apps", func(r *http.Request) (any, error) {
		var req store.AppStore
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := s.appStoreApply(r.Context(), req); err != nil {
			return nil, err
		}
		s.audit(r, "apps", "Installed apps restored")
		return s.appStoreSet(), nil
	})
}

// appStoreSet is the installed set: the apps not installed and the
// installed apps turned off (whatever switch they use).
func (s *Server) appStoreSet() store.AppStore {
	var out store.AppStore
	for _, a := range builtinApps {
		if !s.appInstalled(a.ID) {
			out.Removed = append(out.Removed, a.ID)
		} else if s.appOffGet(a.ID) {
			out.Disabled = append(out.Disabled, a.ID)
		}
	}
	slices.Sort(out.Removed)
	slices.Sort(out.Disabled)
	return out
}

// appStoreApply sets the installed set (unknown ids are ignored: a file
// from a newer version).
func (s *Server) appStoreApply(ctx context.Context, set store.AppStore) error {
	for _, a := range builtinApps {
		switch {
		case slices.Contains(set.Removed, a.ID):
			if s.appInstalled(a.ID) {
				if err := s.appUninstall(ctx, a.ID, false); err != nil {
					return err
				}
			}
		default:
			if !s.appInstalled(a.ID) {
				if err := s.appInstall(a.ID); err != nil {
					return err
				}
			}
			if off := slices.Contains(set.Disabled, a.ID); off != s.appOffGet(a.ID) {
				if err := s.appOffSet(ctx, a.ID, off); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
