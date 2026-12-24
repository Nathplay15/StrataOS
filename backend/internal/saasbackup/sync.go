// Package saasbackup backs up Microsoft 365 and Google accounts (mail,
// contacts, calendars, OneDrive / Google Drive) into a folder of the NAS,
// through the providers' official APIs, read-only. Each run brings the
// copy up to date (only what changed is downloaded); versions are kept by
// a datastore snapshot after the run (deduplicated, restic) or, without a
// datastore, by moving replaced and deleted items to a dated folder.
package saasbackup

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"strataos/internal/store"
)

// Progress reports a percentage and log lines.
type Progress struct {
	Set func(float64)
	Log func(string, ...any)
}

type userSync struct {
	c     *Conn
	user  store.SaaSUser
	dir   string // folder of the user
	up    string // Graph: /me or /users/{id}
	api   *client
	m     *mirror
	man   *Manifest
	root  *os.Root
	stats *Stats
	now   time.Time
	p     Progress
	from  float64 // share of the progress bar of this user and kind
	span  float64
}

func (s *userSync) save() error { return saveManifest(s.root, s.dir, s.man) }

func (s *userSync) progress(f float64) {
	if s.p.Set != nil {
		s.p.Set(s.from + s.span*min(max(f, 0), 1))
	}
}

// download stores the answer of u at rel.
func (s *userSync) download(ctx context.Context, u, rel string, mod time.Time) error {
	rc, err := s.api.get(ctx, u)
	if err != nil {
		return err
	}
	defer rc.Close()
	_, err = s.m.write(rel, rc, mod)
	return err
}

// UserDir is the folder of a user in the account's folder.
func UserDir(email string) string { return Clean(strings.ToLower(email)) }

// Users lists the users of an organisation (to choose from).
func (c *Conn) Users(ctx context.Context) ([]store.SaaSUser, error) {
	var list []store.SaaSUser
	var err error
	if c.A.Provider == "google" {
		list, err = c.googleUsers(ctx)
	} else {
		list, err = c.msUsers(ctx)
	}
	sort.Slice(list, func(i, j int) bool { return strings.ToLower(list[i].Email) < strings.ToLower(list[j].Email) })
	return list, err
}

// Run brings the copy of every user of the account up to date. versions:
// keep replaced and deleted items in a dated folder (no datastore).
func Run(ctx context.Context, c *Conn, versions bool, p Progress) (Stats, error) {
	var st Stats
	a := &c.A
	if a.Folder == "" {
		return st, fmt.Errorf("no folder chosen for the copy")
	}
	if err := os.MkdirAll(a.Folder, 0o750); err != nil {
		return st, err
	}
	root, err := os.OpenRoot(a.Folder)
	if err != nil {
		return st, err
	}
	defer root.Close()

	users := []store.SaaSUser{{ID: "me", Email: a.Email}}
	if a.Mode == "org" {
		users = slices.Clone(a.Users)
		if a.AllUsers {
			all, err := c.Users(ctx)
			if err != nil {
				return st, err
			}
			users = all
			c.A.Users = all
		}
		if len(users) == 0 {
			return st, fmt.Errorf("no user chosen in the organisation")
		}
	}
	now := time.Now()
	stamp := ""
	if versions {
		stamp = now.Format(stampLayout)
	}
	var kindErrs []string
	kinds := []string{}
	for _, k := range AllData {
		if slices.Contains(a.Data, k) {
			kinds = append(kinds, k)
		}
	}
	steps := float64(len(users) * max(len(kinds), 1))
	step := 0.0
	for _, u := range users {
		if ctx.Err() != nil {
			return st, ctx.Err()
		}
		if u.Email == "" {
			continue
		}
		st.Users++
		dir := UserDir(u.Email)
		s := &userSync{c: c, user: u, dir: dir, root: root, stats: &st, now: now, p: p,
			m:   &mirror{root: root, user: dir, stamp: stamp, stats: &st},
			man: loadManifest(root, dir)}
		if p.Log != nil {
			p.Log("%s", u.Email)
		}
		for _, k := range kinds {
			s.from, s.span = 100*step/steps, 100/steps
			step++
			s.progress(0)
			err := s.runKind(ctx, k)
			if serr := s.save(); serr != nil && err == nil {
				err = serr
			}
			if err == nil {
				continue
			}
			if errors.Is(err, ErrReconnect) || ctx.Err() != nil {
				return st, err
			}
			msg := fmt.Sprintf("%s, %s: %v", u.Email, k, explainKind(c.A.Provider, k, err))
			if p.Log != nil {
				p.Log("%s", msg)
			}
			kindErrs = append(kindErrs, msg)
		}
	}
	if p.Set != nil {
		p.Set(100)
	}
	if len(kindErrs) > 0 {
		return st, errors.New(strings.Join(kindErrs, "; "))
	}
	return st, nil
}

func (s *userSync) runKind(ctx context.Context, k string) error {
	a := &s.c.A
	if a.Provider == "google" {
		subject := ""
		if a.Mode == "org" {
			subject = s.user.Email
		}
		s.api = s.c.api(subject, Scopes("google", "org", a.Data, a.WriteBack))
		switch k {
		case Mail:
			return s.gMail(ctx)
		case Contacts:
			return s.gContacts(ctx)
		case Calendars:
			return s.gCalendars(ctx)
		case Files:
			return s.gDrive(ctx)
		}
		return nil
	}
	s.api = s.c.api("", nil)
	s.up = msUserPath(a, s.user)
	switch k {
	case Mail:
		return s.msMail(ctx)
	case Contacts:
		return s.msContacts(ctx)
	case Calendars:
		return s.msCalendars(ctx)
	case Files:
		return s.msFiles(ctx)
	}
	return nil
}

// explainKind says in plain words why a kind of data could not be read.
func explainKind(provider, kind string, err error) error {
	if !IsStatus(err, http.StatusForbidden) && !IsStatus(err, http.StatusUnauthorized) {
		var ae *APIError
		if errors.As(err, &ae) && ae.Status == http.StatusBadRequest && provider == "google" && strings.Contains(ae.Msg, "not enabled") {
			return fmt.Errorf("this Google API is not turned on in the Google Cloud project: turn it on (APIs & Services → Library)")
		}
		return err
	}
	perm := map[string]map[string]string{
		"microsoft": {Mail: "Mail.Read", Contacts: "Contacts.Read", Calendars: "Calendars.Read", Files: "Files.Read"},
		"google":    {Mail: "Gmail API, gmail.readonly", Contacts: "People API, contacts.readonly", Calendars: "Calendar API, calendar.readonly", Files: "Drive API, drive.readonly"},
	}[provider][kind]
	var ae *APIError
	if errors.As(err, &ae) && provider == "google" && strings.Contains(strings.ToLower(ae.Msg), "has not been used") {
		return fmt.Errorf("this Google API is not turned on in the Google Cloud project (%s): turn it on, then run again", perm)
	}
	return fmt.Errorf("access refused: the app is not allowed to read this (%s)", perm)
}

func sortStrings(s []string) { sort.Strings(s) }
