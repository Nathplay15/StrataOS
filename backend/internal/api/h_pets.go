package api

import (
	"bytes"
	"errors"
	"image"
	_ "image/jpeg" // photo checks
	_ "image/png"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"strataos/internal/accounts"
	"strataos/internal/i18n"
	"strataos/internal/pets"
	"strataos/internal/store"
)

// Pets (in-house app, 0.19.1): the family's animals with their vaccines,
// vet visits, treatments, food, weight curve and reminders, and a
// pet-sitter sheet opened without an account through a guest link
// (/pet/<token>, GET /api/pet-sheet/{token}). The data is in
// <dataDir>/pets (see package pets). Every route checks that the caller has
// the pet (404 otherwise, administrators included); only its owner shares
// it, makes or removes the guest link and deletes it.

// petStores: the store of each data directory (one per Server; tests make many).
var (
	petStores sync.Map // dataDir → *pets.Store
	petBroken sync.Map // dataDir → true when the file could not be read
)

// Group lookups, replaced by tests (test accounts are not system accounts).
var (
	petGroupsOf  = accounts.UserGroups
	petAllGroups = accounts.ListGroups
)

func (s *Server) pets() *pets.Store {
	if v, ok := petStores.Load(s.dataDir); ok {
		return v.(*pets.Store)
	}
	st, err := pets.Open(filepath.Join(s.dataDir, "pets", "pets.json"))
	if err != nil {
		// A damaged file is kept for inspection; the app starts empty
		// and refuses to overwrite it.
		slog.Error("pets: file unreadable", "err", err)
		st, _ = pets.Open("")
		petBroken.Store(s.dataDir, true)
	}
	v, _ := petStores.LoadOrStore(s.dataDir, st)
	return v.(*pets.Store)
}

func (s *Server) petPhotoDir() string { return filepath.Join(s.dataDir, "pets", "photos") }

func petErr(err error) error {
	if errors.Is(err, pets.ErrInvalid) {
		return badRequest(err.Error())
	}
	return err
}

// petsUpdate is Update of the store, refused while the file could not be read.
func (s *Server) petsUpdate(fn func(d *pets.Data) ([]string, error)) error {
	if _, bad := petBroken.Load(s.dataDir); bad {
		return &Error{Status: http.StatusServiceUnavailable, Msg: "the pets file is damaged: restore it from a backup"}
	}
	return petErr(s.pets().Update(fn))
}

func (s *Server) petsOff() bool {
	off := false
	s.pets().Read(func(d *pets.Data) { off = d.Off })
	return off
}

var errPetsOff = &Error{Status: http.StatusForbidden, Msg: "the Pets app is turned off by the administrator"}

// petsOn wraps a handler of the app: refused while an administrator turned it off.
func (s *Server) petsOn(h handler) handler {
	return func(r *http.Request) (any, error) {
		if s.petsOff() {
			return nil, errPetsOff
		}
		return h(r)
	}
}

func petToday() string { return time.Now().Format(pets.DateLayout) }

// petEdit runs fn on the pet id if the caller has it (ownerOnly: if the
// caller owns it), and saves.
func (s *Server) petEdit(r *http.Request, id string, ownerOnly bool, fn func(p *pets.Pet) error) error {
	me := userOf(r)
	return s.petsUpdate(func(d *pets.Data) ([]string, error) {
		for _, p := range d.Pets {
			if p.ID != id || !p.Access(me, petGroupsOf) {
				continue
			}
			if ownerOnly && p.Owner != me {
				return nil, &Error{Status: http.StatusForbidden, Msg: "only the owner of the pet can do this"}
			}
			if err := fn(p); err != nil {
				return nil, err
			}
			return []string{id}, nil
		}
		return nil, notFound("pet not found")
	})
}

// petFor returns a copy of a pet the caller has (404 otherwise).
func (s *Server) petFor(r *http.Request, id string) (*pets.Pet, error) {
	me := userOf(r)
	var out *pets.Pet
	s.pets().Read(func(d *pets.Data) {
		for _, p := range d.Pets {
			if p.ID == id && p.Access(me, petGroupsOf) {
				out = p.Clone()
			}
		}
	})
	if out == nil {
		return nil, notFound("pet not found")
	}
	return out, nil
}

func (s *Server) petAccountExists(name string) bool {
	ok := false
	s.store.Read(func(st *store.State) { ok = st.User(name) != nil })
	return ok
}

// petSummary is a pet in the list of pets.
type petSummary struct {
	ID      string       `json:"id"`
	Name    string       `json:"name"`
	Species string       `json:"species"`
	Breed   string       `json:"breed,omitempty"`
	Sex     string       `json:"sex,omitempty"`
	Birth   string       `json:"birth,omitempty"`
	Owner   string       `json:"owner"`
	Mine    bool         `json:"mine"`
	Share   pets.Share   `json:"share"`
	Photo   bool         `json:"photo"`
	Updated time.Time    `json:"updated"`
	Weight  *pets.Weight `json:"weight,omitempty"` // the latest
	Next    []pets.Due   `json:"next"`             // the first planned cares
	Late    int          `json:"late"`
}

func petSummaryOf(p *pets.Pet, me, today string) petSummary {
	v := petSummary{ID: p.ID, Name: p.Name, Species: p.Species, Breed: p.Breed, Sex: p.Sex, Birth: p.Birth, Owner: p.Owner,
		Mine: p.Owner == me, Share: p.Share, Photo: p.Photo != "", Updated: p.Updated, Next: []pets.Due{}}
	if v.Share.Users == nil {
		v.Share.Users = []string{}
	}
	if n := len(p.Weights); n > 0 {
		w := p.Weights[n-1]
		v.Weight = &w
	}
	for _, d := range pets.DueItems(p) {
		if d.Date < today {
			v.Late++
		}
		if len(v.Next) < 3 {
			v.Next = append(v.Next, d)
		}
	}
	return v
}

// petView is the whole record as the interface reads it.
type petView struct {
	*pets.Pet
	Mine    bool        `json:"mine"`
	HasPic  bool        `json:"hasPhoto"`
	Due     []pets.Due  `json:"due"`
	Current []string    `json:"currentVaccines"` // ids of the latest vaccination of each vaccine
	Members []string    `json:"members"`
	Link    *petLinkOut `json:"link,omitempty"`
}

type petLinkOut struct {
	Token   string    `json:"token,omitempty"` // owner only
	Expires time.Time `json:"expires"`
	Views   int       `json:"views"`
	Expired bool      `json:"expired"`
}

func (s *Server) petViewOf(p *pets.Pet, me string) petView {
	c := p.Clone()
	v := petView{Pet: c, Mine: p.Owner == me, HasPic: p.Photo != "", Due: nonNil(pets.DueItems(p)), Current: []string{}}
	for _, x := range pets.CurrentVaccines(p) {
		v.Current = append(v.Current, x.ID)
	}
	if l := c.Sitter.Link; l != nil {
		v.Link = &petLinkOut{Expires: l.Expires, Views: l.Views, Expired: time.Now().After(l.Expires)}
		if v.Mine {
			v.Link.Token = l.Token
		}
	}
	c.Sitter.Link = nil
	c.Photo = ""
	if c.Share.Users == nil {
		c.Share.Users = []string{}
	}
	c.Vaccines, c.Visits, c.Treatments, c.Reminders, c.Weights = nonNil(c.Vaccines), nonNil(c.Visits), nonNil(c.Treatments), nonNil(c.Reminders), nonNil(c.Weights)
	c.Food.Times = nonNil(c.Food.Times)
	s.store.Read(func(st *store.State) {
		for _, u := range st.Users {
			if !u.Disabled && p.Access(u.Username, petGroupsOf) {
				v.Members = append(v.Members, u.Username)
			}
		}
	})
	v.Members = nonNil(v.Members)
	slices.Sort(v.Members)
	return v
}

// petProfile is the profile as sent by the interface; nil parts are left as they are.
type petProfile struct {
	Name      *string       `json:"name"`
	Species   *string       `json:"species"`
	Breed     *string       `json:"breed"`
	Sex       *string       `json:"sex"`
	Birth     *string       `json:"birth"`
	Color     *string       `json:"color"`
	Chip      *string       `json:"chip"`
	Neutered  *bool         `json:"neutered"`
	Allergies *string       `json:"allergies"`
	Notes     *string       `json:"notes"`
	Vet       *pets.Contact `json:"vet"`
	Food      *pets.Food    `json:"food"`
	Sitter    *struct {
		Instructions string `json:"instructions"`
		Contacts     string `json:"contacts"`
	} `json:"sitter"`
}

func applyPetProfile(p *pets.Pet, req petProfile) error {
	var err error
	str := func(dst *string, src *string, max int, optional, multiline bool) {
		if src == nil || err != nil {
			return
		}
		*dst, err = pets.CleanText(*src, max, optional, multiline)
	}
	str(&p.Name, req.Name, pets.MaxName, false, false)
	str(&p.Breed, req.Breed, pets.MaxShort, true, false)
	str(&p.Color, req.Color, pets.MaxShort, true, false)
	str(&p.Chip, req.Chip, pets.MaxShort, true, false)
	str(&p.Allergies, req.Allergies, pets.MaxText, true, true)
	str(&p.Notes, req.Notes, pets.MaxText, true, true)
	if err != nil {
		return err
	}
	if req.Species != nil {
		if !slices.Contains(pets.Species, *req.Species) {
			return pets.Invalid("invalid kind of animal")
		}
		p.Species = *req.Species
	}
	if req.Sex != nil {
		if *req.Sex != "" && *req.Sex != "male" && *req.Sex != "female" {
			return pets.Invalid("invalid sex")
		}
		p.Sex = *req.Sex
	}
	if req.Neutered != nil {
		p.Neutered = *req.Neutered
	}
	if req.Birth != nil {
		b, err := pets.CheckDay(*req.Birth, true)
		if err != nil {
			return err
		}
		if b > petToday() {
			return pets.Invalid("the birth date is in the future")
		}
		p.Birth = b
	}
	if req.Vet != nil {
		var v pets.Contact
		str(&v.Name, &req.Vet.Name, pets.MaxShort, true, false)
		str(&v.Phone, &req.Vet.Phone, pets.MaxShort, true, false)
		str(&v.Address, &req.Vet.Address, pets.MaxText, true, true)
		if err != nil {
			return err
		}
		p.Vet = v
	}
	if req.Food != nil {
		var f pets.Food
		str(&f.What, &req.Food.What, pets.MaxShort, true, false)
		str(&f.Amount, &req.Food.Amount, pets.MaxShort, true, false)
		str(&f.Notes, &req.Food.Notes, pets.MaxText, true, true)
		if err != nil {
			return err
		}
		if len(req.Food.Times) > 12 {
			return pets.Invalid("too many meals")
		}
		for _, t := range req.Food.Times {
			if t, err = pets.CheckTime(t); err != nil {
				return err
			}
			if !slices.Contains(f.Times, t) {
				f.Times = append(f.Times, t)
			}
		}
		slices.Sort(f.Times)
		p.Food = f
	}
	if req.Sitter != nil {
		str(&p.Sitter.Instructions, &req.Sitter.Instructions, pets.MaxText, true, true)
		str(&p.Sitter.Contacts, &req.Sitter.Contacts, pets.MaxText, true, true)
	}
	return err
}

// Records of the health book, as sent by the interface (whole records).
type petVaccineReq struct {
	Name string `json:"name"`
	Date string `json:"date"`
	Next string `json:"next"`
	Vet  string `json:"vet"`
	Note string `json:"note"`
}

type petVisitReq struct {
	Date    string `json:"date"`
	Purpose string `json:"purpose"`
	Vet     string `json:"vet"`
	Notes   string `json:"notes"`
	Cost    string `json:"cost"`
}

type petTreatmentReq struct {
	Name   string      `json:"name"`
	Dose   string      `json:"dose"`
	Repeat pets.Repeat `json:"repeat"`
	Next   string      `json:"next"`
	Until  string      `json:"until"`
	Note   string      `json:"note"`
}

type petReminderReq struct {
	Text   string      `json:"text"`
	Due    string      `json:"due"`
	Repeat pets.Repeat `json:"repeat"`
}

func (q petVaccineReq) build(old *pets.Vaccine) (*pets.Vaccine, error) {
	v := &pets.Vaccine{}
	if old != nil {
		*v = *old
	}
	var err error
	if v.Name, err = pets.CleanText(q.Name, pets.MaxShort, false, false); err != nil {
		return nil, err
	}
	if v.Date, err = pets.CheckDay(q.Date, false); err != nil {
		return nil, err
	}
	if v.Next, err = pets.CheckDay(q.Next, true); err != nil {
		return nil, err
	}
	if v.Next != "" && v.Next <= v.Date {
		return nil, pets.Invalid("the booster must come after the vaccination")
	}
	if v.Vet, err = pets.CleanText(q.Vet, pets.MaxShort, true, false); err != nil {
		return nil, err
	}
	if v.Note, err = pets.CleanText(q.Note, pets.MaxText, true, true); err != nil {
		return nil, err
	}
	if old == nil || old.Next != v.Next {
		v.Reminded = ""
	}
	return v, nil
}

func (q petVisitReq) build(old *pets.Visit) (*pets.Visit, error) {
	v := &pets.Visit{}
	if old != nil {
		*v = *old
	}
	var err error
	if v.Date, err = pets.CheckDay(q.Date, false); err != nil {
		return nil, err
	}
	if v.Reason, err = pets.CleanText(q.Purpose, pets.MaxShort, false, false); err != nil {
		return nil, err
	}
	if v.Vet, err = pets.CleanText(q.Vet, pets.MaxShort, true, false); err != nil {
		return nil, err
	}
	if v.Notes, err = pets.CleanText(q.Notes, pets.MaxText, true, true); err != nil {
		return nil, err
	}
	if v.Cost, err = pets.CleanText(q.Cost, 30, true, false); err != nil {
		return nil, err
	}
	return v, nil
}

func (q petTreatmentReq) build(old *pets.Treatment) (*pets.Treatment, error) {
	t := &pets.Treatment{}
	if old != nil {
		*t = *old
	}
	var err error
	if t.Name, err = pets.CleanText(q.Name, pets.MaxShort, false, false); err != nil {
		return nil, err
	}
	if t.Dose, err = pets.CleanText(q.Dose, pets.MaxShort, true, false); err != nil {
		return nil, err
	}
	if t.Note, err = pets.CleanText(q.Note, pets.MaxText, true, true); err != nil {
		return nil, err
	}
	if t.Repeat, err = pets.CheckRepeat(q.Repeat); err != nil {
		return nil, err
	}
	if t.Next, err = pets.CheckDay(q.Next, true); err != nil {
		return nil, err
	}
	if t.Until, err = pets.CheckDay(q.Until, true); err != nil {
		return nil, err
	}
	if t.Until != "" && t.Next != "" && t.Until < t.Next {
		return nil, pets.Invalid("the last day comes before the next time")
	}
	if old == nil || old.Next != t.Next {
		t.Reminded = ""
	}
	return t, nil
}

func (q petReminderReq) build(old *pets.Reminder) (*pets.Reminder, error) {
	rm := &pets.Reminder{}
	if old != nil {
		*rm = *old
	}
	var err error
	if rm.Text, err = pets.CleanText(q.Text, pets.MaxShort, false, false); err != nil {
		return nil, err
	}
	if rm.Due, err = pets.CheckDay(q.Due, false); err != nil {
		return nil, err
	}
	if rm.Repeat, err = pets.CheckRepeat(q.Repeat); err != nil {
		return nil, err
	}
	if old == nil || old.Due != rm.Due {
		rm.Reminded, rm.Done = "", false
	}
	return rm, nil
}

// recordRoutes registers POST /api/pets/{id}/<kind>, PUT and DELETE
// /api/pets/{id}/<kind>/{rid} for one kind of record.
func recordRoutes[Q any, T any](s *Server, kind string, list func(p *pets.Pet) *[]*T, idOf func(*T) string, setID func(*T, string),
	build func(Q, *T) (*T, error)) {
	base := "/api/pets/{id}/" + kind
	s.user("POST "+base, s.petsOn(func(r *http.Request) (any, error) {
		var q Q
		if err := decode(r, &q); err != nil {
			return nil, err
		}
		var out *T
		err := s.petEdit(r, r.PathValue("id"), false, func(p *pets.Pet) error {
			l := list(p)
			if len(*l) >= pets.MaxRecords {
				return pets.Invalid("too many entries: delete old ones first")
			}
			x, err := build(q, nil)
			if err != nil {
				return err
			}
			setID(x, pets.NewID())
			*l = append(*l, x)
			out = x
			return nil
		})
		return out, err
	}))
	s.user("PUT "+base+"/{rid}", s.petsOn(func(r *http.Request) (any, error) {
		var q Q
		if err := decode(r, &q); err != nil {
			return nil, err
		}
		rid := r.PathValue("rid")
		var out *T
		err := s.petEdit(r, r.PathValue("id"), false, func(p *pets.Pet) error {
			l := list(p)
			for i, old := range *l {
				if idOf(old) == rid {
					x, err := build(q, old)
					if err != nil {
						return err
					}
					(*l)[i], out = x, x
					return nil
				}
			}
			return notFound("entry not found")
		})
		return out, err
	}))
	s.user("DELETE "+base+"/{rid}", s.petsOn(func(r *http.Request) (any, error) {
		rid := r.PathValue("rid")
		return nil, s.petEdit(r, r.PathValue("id"), false, func(p *pets.Pet) error {
			l := list(p)
			n := len(*l)
			*l = slices.DeleteFunc(*l, func(x *T) bool { return idOf(x) == rid })
			if len(*l) == n {
				return notFound("entry not found")
			}
			return nil
		})
	}))
}

// petSheet is what the pet-sitter sees through the guest link.
type petSheet struct {
	Name         string             `json:"name"`
	Species      string             `json:"species"`
	Breed        string             `json:"breed,omitempty"`
	Sex          string             `json:"sex,omitempty"`
	Birth        string             `json:"birth,omitempty"`
	Color        string             `json:"color,omitempty"`
	Chip         string             `json:"chip,omitempty"`
	Neutered     bool               `json:"neutered"`
	Allergies    string             `json:"allergies,omitempty"`
	Photo        bool               `json:"photo"`
	Food         pets.Food          `json:"food"`
	Treatments   []petSheetTreat    `json:"treatments"`
	Vaccines     []petSheetVaccine  `json:"vaccines"`
	Weight       *pets.Weight       `json:"weight,omitempty"`
	Vet          pets.Contact       `json:"vet"`
	Instructions string             `json:"instructions,omitempty"`
	Contacts     string             `json:"contacts,omitempty"`
	Owner        string             `json:"owner"`
	Expires      *time.Time         `json:"expires,omitempty"`
	Reminders    []petSheetReminder `json:"reminders"`
}

type petSheetTreat struct {
	Name   string      `json:"name"`
	Dose   string      `json:"dose,omitempty"`
	Repeat pets.Repeat `json:"repeat"`
	Next   string      `json:"next,omitempty"`
	Until  string      `json:"until,omitempty"`
	Last   string      `json:"last,omitempty"`
	Note   string      `json:"note,omitempty"`
}

type petSheetVaccine struct {
	Name string `json:"name"`
	Date string `json:"date"`
	Next string `json:"next,omitempty"`
}

type petSheetReminder struct {
	Text string `json:"text"`
	Due  string `json:"due"`
}

// sheetOf builds the sitter sheet: the profile, food, cares still running,
// current vaccines, the vet and the instructions; never the visits, the
// notes or who the pet is shared with.
func (s *Server) sheetOf(p *pets.Pet) petSheet {
	sh := petSheet{Name: p.Name, Species: p.Species, Breed: p.Breed, Sex: p.Sex, Birth: p.Birth, Color: p.Color, Chip: p.Chip,
		Neutered: p.Neutered, Allergies: p.Allergies, Photo: p.Photo != "", Food: p.Food, Vet: p.Vet,
		Instructions: p.Sitter.Instructions, Contacts: p.Sitter.Contacts, Owner: p.Owner,
		Treatments: []petSheetTreat{}, Vaccines: []petSheetVaccine{}, Reminders: []petSheetReminder{}}
	sh.Food.Times = nonNil(sh.Food.Times)
	s.store.Read(func(st *store.State) {
		if u := st.User(p.Owner); u != nil && u.FullName != "" {
			sh.Owner = u.FullName
		}
	})
	for _, t := range p.Treatments {
		if t.Next != "" && (t.Until == "" || t.Next <= t.Until) {
			sh.Treatments = append(sh.Treatments, petSheetTreat{t.Name, t.Dose, t.Repeat, t.Next, t.Until, t.Last, t.Note})
		}
	}
	for _, v := range pets.CurrentVaccines(p) {
		sh.Vaccines = append(sh.Vaccines, petSheetVaccine{v.Name, v.Date, v.Next})
	}
	limit := time.Now().AddDate(0, 0, 45).Format(pets.DateLayout)
	for _, rm := range p.Reminders {
		if !rm.Done && rm.Due <= limit {
			sh.Reminders = append(sh.Reminders, petSheetReminder{rm.Text, rm.Due})
		}
	}
	if n := len(p.Weights); n > 0 {
		w := p.Weights[n-1]
		sh.Weight = &w
	}
	if l := p.Sitter.Link; l != nil {
		e := l.Expires
		sh.Expires = &e
	}
	return sh
}

// petByToken returns a copy of the pet whose guest link is token, while
// the link is valid, the app on and the owner's account enabled.
func (s *Server) petByToken(token string) (*pets.Pet, error) {
	if len(token) < 20 || len(token) > 64 {
		return nil, errLinkGone
	}
	var out *pets.Pet
	off := false
	s.pets().Read(func(d *pets.Data) {
		off = d.Off
		for _, p := range d.Pets {
			if l := p.Sitter.Link; l != nil && pets.SameToken(l.Token, token) && time.Now().Before(l.Expires) {
				out = p.Clone()
			}
		}
	})
	if off || out == nil {
		return nil, errLinkGone
	}
	ok := false
	s.store.Read(func(st *store.State) {
		u := st.User(out.Owner)
		ok = u != nil && !u.Disabled
	})
	if !ok {
		return nil, errLinkGone
	}
	return out, nil
}

// servePetPhoto sends a pet's photo (only JPEG or PNG are ever stored).
func (s *Server) servePetPhoto(w http.ResponseWriter, name string) {
	if name == "" || filepath.Base(name) != name {
		writeErr(w, notFound("no photo"))
		return
	}
	b, err := os.ReadFile(filepath.Join(s.petPhotoDir(), name))
	if err != nil {
		writeErr(w, notFound("no photo"))
		return
	}
	ct := http.DetectContentType(b)
	if ct != "image/jpeg" && ct != "image/png" {
		writeErr(w, notFound("no photo"))
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	_, _ = w.Write(b)
}

// checkPetPhoto accepts a JPEG or PNG picture of a sensible size.
func checkPetPhoto(b []byte) (ext string, err error) {
	switch http.DetectContentType(b) {
	case "image/jpeg":
		ext = ".jpg"
	case "image/png":
		ext = ".png"
	default:
		return "", pets.Invalid("the photo must be a JPEG or PNG picture")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 8000 || cfg.Height > 8000 {
		return "", pets.Invalid("the photo must be a JPEG or PNG picture")
	}
	return ext, nil
}

func (s *Server) petsRoutes() {
	// Whether the app is on (every account: the menu hides it when off).
	s.user("GET /api/pets/settings", func(r *http.Request) (any, error) {
		return map[string]any{"enabled": !s.petsOff()}, nil
	})
	s.admin("PUT /api/pets/settings", func(r *http.Request) (any, error) {
		var req struct {
			Enabled bool `json:"enabled"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		err := s.petsUpdate(func(d *pets.Data) ([]string, error) {
			d.Off = !req.Enabled
			return nil, nil
		})
		if err == nil {
			msg := "Pets app turned off"
			if req.Enabled {
				msg = "Pets app turned on"
			}
			s.audit(r, "pets", msg)
		}
		return map[string]any{"enabled": req.Enabled}, err
	})

	s.user("GET /api/pets", s.petsOn(func(r *http.Request) (any, error) {
		me, t := userOf(r), petToday()
		out := []petSummary{}
		s.pets().Read(func(d *pets.Data) {
			for _, p := range d.Pets {
				if p.Access(me, petGroupsOf) {
					out = append(out, petSummaryOf(p, me, t))
				}
			}
		})
		slices.SortFunc(out, func(a, b petSummary) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
		return out, nil
	}))

	s.user("POST /api/pets", s.petsOn(func(r *http.Request) (any, error) {
		var req struct {
			petProfile
			Share pets.Share `json:"share"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		me := userOf(r)
		if req.Name == nil {
			return nil, badRequest("the text is empty")
		}
		if req.Species == nil {
			sp := "other"
			req.Species = &sp
		}
		now := time.Now()
		p := &pets.Pet{ID: pets.NewID(), Owner: me, Created: now}
		if err := applyPetProfile(p, req.petProfile); err != nil {
			return nil, petErr(err)
		}
		share, err := pets.CheckShare(req.Share, me, s.petAccountExists, petGroupsOf(me))
		if err != nil {
			return nil, petErr(err)
		}
		p.Share = share
		err = s.petsUpdate(func(d *pets.Data) ([]string, error) {
			n := 0
			for _, x := range d.Pets {
				if x.Owner == me {
					n++
				}
			}
			if n >= pets.MaxPetsPerOwner {
				return nil, pets.Invalid("too many pets")
			}
			d.Pets = append(d.Pets, p)
			return []string{p.ID}, nil
		})
		return map[string]string{"id": p.ID}, err
	}))

	s.user("GET /api/pets/{id}", s.petsOn(func(r *http.Request) (any, error) {
		p, err := s.petFor(r, r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		return s.petViewOf(p, userOf(r)), nil
	}))

	// Everyone who has the pet changes its profile, food and sitter
	// instructions; only the owner changes who has it.
	s.user("PUT /api/pets/{id}", s.petsOn(func(r *http.Request) (any, error) {
		var req struct {
			petProfile
			Share *pets.Share `json:"share"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		me, id := userOf(r), r.PathValue("id")
		var share pets.Share
		if req.Share != nil {
			var err error
			if share, err = pets.CheckShare(*req.Share, me, s.petAccountExists, petGroupsOf(me)); err != nil {
				return nil, petErr(err)
			}
		}
		err := s.petEdit(r, id, req.Share != nil, func(p *pets.Pet) error {
			if err := applyPetProfile(p, req.petProfile); err != nil {
				return err
			}
			if req.Share != nil {
				p.Share = share
			}
			return nil
		})
		if err == nil && req.Share != nil {
			s.audit(r, "pets", "pet "+id+" shared: "+share.Mode)
		}
		return nil, err
	}))

	s.user("DELETE /api/pets/{id}", s.petsOn(func(r *http.Request) (any, error) {
		me, id := userOf(r), r.PathValue("id")
		photo := ""
		err := s.petsUpdate(func(d *pets.Data) ([]string, error) {
			for _, p := range d.Pets {
				if p.ID != id || !p.Access(me, petGroupsOf) {
					continue
				}
				if p.Owner != me {
					return nil, &Error{Status: http.StatusForbidden, Msg: "only the owner of the pet can do this"}
				}
				photo = p.Photo
				d.Pets = slices.DeleteFunc(d.Pets, func(x *pets.Pet) bool { return x.ID == id })
				return nil, nil
			}
			return nil, notFound("pet not found")
		})
		if err == nil && photo != "" {
			_ = os.Remove(filepath.Join(s.petPhotoDir(), photo))
		}
		return nil, err
	}))

	// Photo: a JPEG or PNG (the page makes it small before sending it).
	s.user("POST /api/pets/{id}/photo", s.petsOn(func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		if _, err := s.petFor(r, id); err != nil {
			return nil, err
		}
		b, err := io.ReadAll(io.LimitReader(r.Body, pets.MaxPhotoBytes+1))
		if err != nil {
			return nil, badRequest("the photo could not be read")
		}
		if len(b) > pets.MaxPhotoBytes {
			return nil, badRequest("the photo is too big (3 MB at most)")
		}
		ext, err := checkPetPhoto(b)
		if err != nil {
			return nil, petErr(err)
		}
		if err := os.MkdirAll(s.petPhotoDir(), 0o700); err != nil {
			return nil, err
		}
		name := id + "-" + pets.NewID() + ext
		if err := os.WriteFile(filepath.Join(s.petPhotoDir(), name), b, 0o600); err != nil {
			return nil, err
		}
		old := ""
		err = s.petEdit(r, id, false, func(p *pets.Pet) error {
			old, p.Photo = p.Photo, name
			return nil
		})
		if err != nil {
			_ = os.Remove(filepath.Join(s.petPhotoDir(), name))
			return nil, err
		}
		if old != "" {
			_ = os.Remove(filepath.Join(s.petPhotoDir(), old))
		}
		return nil, nil
	}))
	s.user("DELETE /api/pets/{id}/photo", s.petsOn(func(r *http.Request) (any, error) {
		old := ""
		err := s.petEdit(r, r.PathValue("id"), false, func(p *pets.Pet) error {
			old, p.Photo = p.Photo, ""
			return nil
		})
		if err == nil && old != "" {
			_ = os.Remove(filepath.Join(s.petPhotoDir(), old))
		}
		return nil, err
	}))
	s.userRaw("GET /api/pets/{id}/photo", func(w http.ResponseWriter, r *http.Request) {
		if s.petsOff() {
			writeErr(w, errPetsOff)
			return
		}
		p, err := s.petFor(r, r.PathValue("id"))
		if err != nil {
			writeErr(w, err)
			return
		}
		s.servePetPhoto(w, p.Photo)
	})

	// The health book.
	recordRoutes(s, "vaccines", func(p *pets.Pet) *[]*pets.Vaccine { return &p.Vaccines },
		func(x *pets.Vaccine) string { return x.ID }, func(x *pets.Vaccine, id string) { x.ID = id }, petVaccineReq.build)
	recordRoutes(s, "visits", func(p *pets.Pet) *[]*pets.Visit { return &p.Visits },
		func(x *pets.Visit) string { return x.ID }, func(x *pets.Visit, id string) { x.ID = id }, petVisitReq.build)
	recordRoutes(s, "treatments", func(p *pets.Pet) *[]*pets.Treatment { return &p.Treatments },
		func(x *pets.Treatment) string { return x.ID }, func(x *pets.Treatment, id string) { x.ID = id }, petTreatmentReq.build)
	recordRoutes(s, "reminders", func(p *pets.Pet) *[]*pets.Reminder { return &p.Reminders },
		func(x *pets.Reminder) string { return x.ID }, func(x *pets.Reminder, id string) { x.ID = id }, petReminderReq.build)

	// A treatment given today: its next time moves one repetition later.
	s.user("POST /api/pets/{id}/treatments/{rid}/given", s.petsOn(func(r *http.Request) (any, error) {
		rid, me := r.PathValue("rid"), userOf(r)
		var out pets.Treatment
		err := s.petEdit(r, r.PathValue("id"), false, func(p *pets.Pet) error {
			for _, t := range p.Treatments {
				if t.ID == rid {
					pets.Given(t, me, petToday(), time.Now())
					out = *t
					return nil
				}
			}
			return notFound("entry not found")
		})
		return out, err
	}))
	s.user("POST /api/pets/{id}/reminders/{rid}/done", s.petsOn(func(r *http.Request) (any, error) {
		rid := r.PathValue("rid")
		var out pets.Reminder
		err := s.petEdit(r, r.PathValue("id"), false, func(p *pets.Pet) error {
			for _, rm := range p.Reminders {
				if rm.ID == rid {
					pets.ReminderDone(rm, petToday())
					out = *rm
					return nil
				}
			}
			return notFound("entry not found")
		})
		return out, err
	}))

	// Weighings: one per day (a second one the same day replaces it).
	s.user("POST /api/pets/{id}/weights", s.petsOn(func(r *http.Request) (any, error) {
		var req pets.Weight
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		day, err := pets.CheckDay(req.Date, false)
		if err != nil {
			return nil, petErr(err)
		}
		if day > petToday() {
			return nil, badRequest("the date is in the future")
		}
		kg, err := pets.CheckKg(req.Kg)
		if err != nil {
			return nil, petErr(err)
		}
		w := pets.Weight{Date: day, Kg: kg}
		return w, s.petEdit(r, r.PathValue("id"), false, func(p *pets.Pet) error { return pets.SetWeight(p, w) })
	}))
	s.user("DELETE /api/pets/{id}/weights/{date}", s.petsOn(func(r *http.Request) (any, error) {
		day := r.PathValue("date")
		return nil, s.petEdit(r, r.PathValue("id"), false, func(p *pets.Pet) error {
			n := len(p.Weights)
			p.Weights = slices.DeleteFunc(p.Weights, func(w pets.Weight) bool { return w.Date == day })
			if len(p.Weights) == n {
				return notFound("entry not found")
			}
			return nil
		})
	}))

	// The guest link of the sitter sheet (owner only): a new link replaces
	// the old one, which stops working.
	s.user("POST /api/pets/{id}/link", s.petsOn(func(r *http.Request) (any, error) {
		var req struct {
			Days int `json:"days"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.Days < 1 || req.Days > pets.MaxLinkDays {
			return nil, badRequest("choose between 1 and 90 days")
		}
		now := time.Now()
		l := &pets.GuestLink{Token: pets.NewToken(), Created: now, Expires: now.AddDate(0, 0, req.Days)}
		err := s.petEdit(r, r.PathValue("id"), true, func(p *pets.Pet) error {
			p.Sitter.Link = l
			return nil
		})
		if err != nil {
			return nil, err
		}
		s.audit(r, "pets", "pet-sitter link made for pet "+r.PathValue("id"))
		return petLinkOut{Token: l.Token, Expires: l.Expires}, nil
	}))
	s.user("DELETE /api/pets/{id}/link", s.petsOn(func(r *http.Request) (any, error) {
		err := s.petEdit(r, r.PathValue("id"), true, func(p *pets.Pet) error {
			p.Sitter.Link = nil
			return nil
		})
		if err == nil {
			s.audit(r, "pets", "pet-sitter link removed for pet "+r.PathValue("id"))
		}
		return nil, err
	}))
	// The sheet as the sitter sees it (for the owner's preview and printing).
	s.user("GET /api/pets/{id}/sheet", s.petsOn(func(r *http.Request) (any, error) {
		p, err := s.petFor(r, r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		return s.sheetOf(p), nil
	}))

	// What is planned for my pets in the coming days, and what is late.
	s.user("GET /api/pets/upcoming", s.petsOn(func(r *http.Request) (any, error) {
		return s.petsUpcoming(userOf(r), min(max(qInt(r, "days", 30), 1), 365)), nil
	}))

	// The people a pet can be shared with: the members of the caller's
	// groups (other names can be typed), and the caller's groups.
	s.user("GET /api/pets/people", s.petsOn(func(r *http.Request) (any, error) {
		me := userOf(r)
		mine := petGroupsOf(me)
		type person struct {
			Name     string `json:"name"`
			FullName string `json:"fullName,omitempty"`
		}
		names := map[string]bool{}
		if all, err := petAllGroups(); err == nil {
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

	// ---- Pet-sitter side (no account), rate limited per address ----
	s.public("GET /api/pet-sheet/{token}", func(r *http.Request) (any, error) {
		if !linkReads.Allow(clientIP(r), 1) {
			return nil, errLinkRate
		}
		p, err := s.petByToken(r.PathValue("token"))
		if err != nil {
			return nil, err
		}
		token := r.PathValue("token")
		_ = s.petsUpdate(func(d *pets.Data) ([]string, error) {
			for _, x := range d.Pets {
				if l := x.Sitter.Link; l != nil && pets.SameToken(l.Token, token) {
					l.Views++
				}
			}
			return nil, nil
		})
		return s.sheetOf(p), nil
	})
	s.mux.Handle("GET /api/pet-sheet/{token}/photo", linkRate(linkReads, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, err := s.petByToken(r.PathValue("token"))
		if err != nil {
			writeErr(w, err)
			return
		}
		s.servePetPhoto(w, p.Photo)
	})))
}

// petUpcoming is a planned care of one of my pets.
type petUpcoming struct {
	Pet     string   `json:"pet"`
	PetName string   `json:"petName"`
	Due     pets.Due `json:"due"`
	Late    bool     `json:"late"`
}

func (s *Server) petsUpcoming(me string, days int) []petUpcoming {
	today := petToday()
	limit := time.Now().AddDate(0, 0, days).Format(pets.DateLayout)
	out := []petUpcoming{}
	s.pets().Read(func(d *pets.Data) {
		for _, p := range d.Pets {
			if !p.Access(me, petGroupsOf) {
				continue
			}
			for _, x := range pets.DueItems(p) {
				if x.Date <= limit {
					out = append(out, petUpcoming{Pet: p.ID, PetName: p.Name, Due: x, Late: x.Date < today})
				}
			}
		}
	})
	slices.SortStableFunc(out, func(a, b petUpcoming) int { return strings.Compare(a.Due.Date, b.Due.Date) })
	return out
}

// petsForgetUser: a deleted account takes its pets (and their photos) away
// and leaves the shares of the others.
func (s *Server) petsForgetUser(name string) {
	var photos []string
	err := s.petsUpdate(func(d *pets.Data) ([]string, error) {
		photos = pets.ForgetUser(d, name)
		return nil, nil
	})
	if err != nil {
		slog.Warn("pets: deleted account not forgotten", "user", name, "err", err)
		return
	}
	for _, f := range photos {
		_ = os.Remove(filepath.Join(s.petPhotoDir(), f))
	}
}

// petsLoop sends the reminders, checked every minute.
func (s *Server) petsLoop() {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-s.loopStop:
			return
		case <-tick.C:
			s.petsRemind(time.Now())
		}
	}
}

type petReminder struct {
	to   []string
	pet  string
	name string
	due  pets.Due
}

// petsRemind sends the reminders due at now, once per due day, to every
// account that has the pet.
func (s *Server) petsRemind(now time.Time) []petReminder {
	if !s.appInstalled("pets") {
		return nil // uninstalled: its background work stops (h_appstore.go)
	}
	if s.petsOff() {
		return nil
	}
	var users []string
	s.store.Read(func(st *store.State) {
		for _, u := range st.Users {
			if !u.Disabled {
				users = append(users, u.Username)
			}
		}
	})
	var sent []petReminder
	err := s.petsUpdate(func(d *pets.Data) ([]string, error) {
		for _, p := range d.Pets {
			for _, due := range pets.RemindNow(p, now) {
				var to []string
				for _, u := range users {
					if p.Access(u, petGroupsOf) {
						to = append(to, u)
					}
				}
				sent = append(sent, petReminder{to: to, pet: p.ID, name: p.Name, due: due})
			}
		}
		if len(sent) == 0 {
			return nil, errPetNoChange
		}
		return nil, nil
	})
	if err != nil {
		return nil
	}
	for _, rm := range sent {
		for _, u := range rm.to {
			s.pushPetReminder(u, rm)
		}
	}
	return sent
}

var errPetNoChange = errors.New("no change")

// petReminderText is the notification of a reminder, in lang.
func petReminderText(lang string, rm petReminder) string {
	switch rm.due.Kind {
	case "vaccine":
		return i18n.Key(lang, "Vaccine booster {0} for {1} on {2}", rm.due.Text, rm.name, rm.due.Date)
	case "treatment":
		if rm.due.Detail != "" {
			return i18n.Key(lang, "Today for {0}: {1} ({2})", rm.name, rm.due.Text, rm.due.Detail)
		}
		return i18n.Key(lang, "Today for {0}: {1}", rm.name, rm.due.Text)
	}
	return i18n.Key(lang, "Today for {0}: {1}", rm.name, rm.due.Text)
}

// pushPetReminder pushes a reminder to every browser and phone of user
// that receives notifications, in that account's language.
func (s *Server) pushPetReminder(user string, rm petReminder) {
	var devs []store.MobileDevice
	lang := ""
	s.store.Read(func(st *store.State) {
		lang = st.MessageLang()
		if u := st.User(user); u != nil && !u.Disabled {
			if u.Lang != "" {
				lang = u.Lang
			}
			for _, d := range u.MobileDevices {
				if d.PushURL != "" {
					devs = append(devs, d)
				}
			}
		}
	})
	e := mobileEvent{Time: time.Now(), Level: "info", Subject: i18n.T(lang, "Reminder"), Message: petReminderText(lang, rm), Kind: "pets", Link: "/pets?pet=" + rm.pet}
	for _, d := range devs {
		s.bg.Add(1)
		go func() {
			defer s.bg.Done()
			if err := s.pushDevice(user, d, e); err != nil {
				slog.Info("pets: reminder not pushed", "user", user, "device", d.Name, "err", err)
			}
		}()
	}
}
