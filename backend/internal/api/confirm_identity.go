package api

import (
	"net/http"

	"strataos/internal/store"
)

// requireConfirm gates an action that hands out a durable way in — an API
// token, an S3 key, a device pairing code, a second factor — behind a fresh
// proof of identity, so a stolen or forgotten signed-in session cannot
// quietly create a credential that survives it. The proof is the account
// password (the directory's for directory accounts); an account without a
// password (created by an identity provider) proves it by a session opened
// in the last 15 minutes, like the recovery codes (confirmIdentity).
// Attempts go through the same limiter as the other confirmations, so the
// password cannot be guessed through this door either.
func (s *Server) requireConfirm(r *http.Request, password string) error {
	me, ip := userOf(r), clientIP(r)
	if !s.limiter.attempt(limitKey("confirm", ip, me)) {
		return &Error{Status: http.StatusTooManyRequests, Msg: "too many failed attempts, try again in a few minutes"}
	}
	if !s.confirmIdentity(r, me, password) {
		var noPassword bool
		s.store.Read(func(st *store.State) {
			if u := st.User(me); u != nil {
				noPassword = u.PasswordHash == "" && u.Source == ""
			}
		})
		if noPassword {
			return badRequest("sign in again first")
		}
		return badRequest("incorrect password")
	}
	s.limiter.reset(limitKey("confirm", ip, me))
	return nil
}
