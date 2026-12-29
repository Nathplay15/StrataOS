package api

import "strataos/internal/store"

// appsOff lists the built-in apps turned off by an administrator (ids of the
// interface, the "app" field of the menu items), for GET /api/ui: they leave
// the users' menus, the desktop and the search; administrators keep them to
// turn them on again. Lists and Pets keep their switch in their own store: added by
// uiInfo.
func appsOff(st *store.State) []string {
	out := []string{}
	if st.NotesApp.Off {
		out = append(out, "notes")
	}
	if st.RecipesApp.Off {
		out = append(out, "recipes")
	}
	if budgetAppOff(st) {
		out = append(out, "budget")
	}
	if st.WarrantyApp.Off {
		out = append(out, "warranty")
	}
	if st.JournalApp.Off {
		out = append(out, "journal")
	}
	if papersOff(st) {
		out = append(out, "papers")
	}
	if st.LoansApp.Off {
		out = append(out, "loans")
	}
	if st.UpkeepApp.Off {
		out = append(out, "upkeep")
	}
	if st.KittyApp.Off {
		out = append(out, "kitty")
	}
	if st.EmergencyApp.Off {
		out = append(out, "emergency")
	}
	if st.GuestsApp.Off {
		out = append(out, "guests")
	}
	if st.HealthApp.Off {
		out = append(out, "health")
	}
	if st.ParcelsApp.Off {
		out = append(out, "parcels")
	}
	if st.GardenApp.Off {
		out = append(out, "garden")
	}
	if st.SubscriptionsApp.Off {
		out = append(out, "subscriptions")
	}
	if st.ChatApp.Off {
		out = append(out, "chat")
	}
	if st.NewsApp.Off {
		out = append(out, "news")
	}
	if st.LibraryApp.Off {
		out = append(out, "library")
	}
	if st.MusicApp.Off {
		out = append(out, "music")
	}
	if st.MealsApp.Off {
		out = append(out, "meals")
	}
	if st.DashboardApp.Off {
		out = append(out, "dashboard")
	}
	if st.SchoolApp.Off {
		out = append(out, "school")
	}
	if st.FamilyTreeApp.Off {
		out = append(out, "familytree")
	}
	if st.Photos.FamilyOff {
		out = append(out, "albums")
	}
	// The apps turned off without a switch of their own (h_appstore.go).
	out = append(out, st.AppStore.Disabled...)
	return out
}
