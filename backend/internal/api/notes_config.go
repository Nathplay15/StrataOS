package api

import (
	"slices"

	"strataos/internal/confbackup"
	"strataos/internal/notes"
	"strataos/internal/store"
)

// The notes in the configuration backup: in its encrypted part only (they
// are private family data), text, filing and sharing, without attachments
// or earlier versions. An import adds the notes missing here; a note that
// exists is never overwritten.

func (s *Server) notesBackup() []notes.Note {
	db, err := s.notesDB()
	if err != nil {
		return nil
	}
	return db.All()
}

// notesPlan lists the notes of a file: new ones are added, the others left.
func (s *Server) notesPlan(list []notes.Note, file *confbackup.Config) confbackup.Section {
	sec := confbackup.Section{ID: "notes", Items: []confbackup.Item{}}
	db, err := s.notesDB()
	if err != nil {
		return sec
	}
	for _, n := range list {
		name := n.Title
		if name == "" {
			name = n.ID
		}
		known := file != nil && slices.ContainsFunc(file.Users, func(u confbackup.User) bool { return u.Username == n.Owner })
		s.store.Read(func(st *store.State) { known = known || st.User(n.Owner) != nil })
		switch {
		case !known:
			sec.Items = append(sec.Items, confbackup.Item{Key: n.ID, Name: name, Action: confbackup.Skip, Detail: "Account " + n.Owner + " not found"})
		case db.Has(n.ID):
			sec.Items = append(sec.Items, confbackup.Item{Key: n.ID, Name: name, Action: confbackup.Same})
		default:
			sec.Items = append(sec.Items, confbackup.Item{Key: n.ID, Name: name, Action: confbackup.Create})
		}
	}
	return sec
}

func (im *importer) notes() {
	db, err := im.s.notesDB()
	if err != nil || im.p.secrets == nil {
		return
	}
	im.each("notes", func(it confbackup.Item) error {
		i := slices.IndexFunc(im.p.secrets.Notes, func(n notes.Note) bool { return n.ID == it.Key })
		if i < 0 {
			return nil
		}
		return db.Import(im.p.secrets.Notes[i])
	})
}
