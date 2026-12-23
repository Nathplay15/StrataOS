package api

import (
	"slices"
	"strings"

	"strataos/internal/chat"
	"strataos/internal/confbackup"
	"strataos/internal/store"
)

// The chat in the configuration backup: in its encrypted part only (it is
// private family data), the conversations and their messages, without the
// photos and files. An import adds the conversations missing here; one that
// exists is never overwritten.

func (s *Server) chatBackup() []chat.Backup {
	db, err := s.chatDB()
	if err != nil {
		return nil
	}
	return db.Export()
}

func chatBackupName(c chat.Conversation) string {
	switch c.Kind {
	case chat.Family:
		return "Family"
	case chat.Direct:
		return strings.Join(c.Members, ", ")
	}
	return c.Title
}

// chatPlan lists the conversations of a file: new ones are added, the others left.
func (s *Server) chatPlan(list []chat.Backup, file *confbackup.Config) confbackup.Section {
	sec := confbackup.Section{ID: "chat", Items: []confbackup.Item{}}
	db, err := s.chatDB()
	if err != nil {
		return sec
	}
	known := func(u string) bool {
		ok := file != nil && slices.ContainsFunc(file.Users, func(x confbackup.User) bool { return x.Username == u })
		s.store.Read(func(st *store.State) { ok = ok || st.User(u) != nil })
		return ok
	}
	for _, c := range list {
		name := chatBackupName(c.Conversation)
		missing := ""
		for _, m := range c.Members {
			if !known(m) {
				missing = m
				break
			}
		}
		switch {
		case c.Kind == chat.Direct && missing != "":
			sec.Items = append(sec.Items, confbackup.Item{Key: c.ID, Name: name, Action: confbackup.Skip, Detail: "Account " + missing + " not found"})
		case db.Has(c.ID):
			sec.Items = append(sec.Items, confbackup.Item{Key: c.ID, Name: name, Action: confbackup.Same})
		default:
			sec.Items = append(sec.Items, confbackup.Item{Key: c.ID, Name: name, Action: confbackup.Create})
		}
	}
	return sec
}

func (im *importer) chat() {
	db, err := im.s.chatDB()
	if err != nil || im.p.secrets == nil {
		return
	}
	im.each("chat", func(it confbackup.Item) error {
		i := slices.IndexFunc(im.p.secrets.Chat, func(c chat.Backup) bool { return c.ID == it.Key })
		if i < 0 {
			return nil
		}
		return db.Import(im.p.secrets.Chat[i])
	})
}
