package api

import "strataos/internal/store"

// appsOff lists the built-in apps turned off by an administrator (ids of the
// interface), for GET /api/ui.
func appsOff(st *store.State) []string {
	out := []string{}
	if st.KittyApp.Off {
		out = append(out, "kitty")
	}
	return out
}
