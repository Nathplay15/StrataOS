package api

import "strataos/internal/store"

// appsOff lists the built-in apps turned off by an administrator (ids of the
// interface), for GET /api/ui.
func appsOff(st *store.State) []string {
	out := []string{}
	if st.ParcelsApp.Off {
		out = append(out, "parcels")
	}
	return out
}
