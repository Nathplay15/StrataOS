package api

import (
	"reflect"
	"testing"

	"strataos/internal/store"
)

func TestFillKey(t *testing.T) {
	if got := fillKey("{0}: failed — {1}", []string{"Backup: Photos", "The other machine does not answer"}); got != "Backup: Photos: failed — The other machine does not answer" {
		t.Fatalf("fillKey = %q", got)
	}
	if got := fillKey("{0} and {2}", []string{"a"}); got != "a and " {
		t.Fatalf("fillKey missing arg = %q", got)
	}
}

// A notification keeps its English texts and its key next to the text in
// the NAS language: the web notification centre renders it in the reader's
// language, and a job failure is never one sentence mixing two languages.
func TestNotificationKeepsKey(t *testing.T) {
	s := newTestServer(t)
	feed = &mobileFeed{}
	defer func() { feed = &mobileFeed{} }()
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin", Lang: "fr"})
		return nil
	})
	plain := "The other machine does not answer: check its address and port, that it is switched on, and that no firewall blocks the connection."
	if _, err := s.sendNotificationEx("error", "Task failed", fillKey("{0}: failed — {1}", []string{"Backup: Photos → office NAS", plain}), &notifMedia{MessageKey: "{0}: failed — {1}", Args: []string{"Backup: Photos → office NAS", plain}}); err != nil && err != errNoChannel {
		t.Fatal(err)
	}
	s.sendNotification("warning", "Disk missing", "Volume data is 93% full")
	events, _ := s.mobileFeedAll()
	if len(events) != 2 {
		t.Fatalf("%d events", len(events))
	}
	e := events[0]
	if e.SubjectEn != "Task failed" || e.MessageKey != "{0}: failed — {1}" || !reflect.DeepEqual(e.Args, []string{"Backup: Photos → office NAS", plain}) {
		t.Fatalf("key not kept: %+v", e)
	}
	// In the NAS language (French), each part on its own: no English left.
	if e.Subject != "Échec d'une tâche" || e.Message != "Sauvegarde : Photos → office NAS : échec — L'autre machine ne répond pas : vérifiez son adresse et son port, qu'elle est allumée et qu'aucun pare-feu ne bloque la connexion." {
		t.Fatalf("French texts: %q / %q", e.Subject, e.Message)
	}
	if events[1].SubjectEn != "Disk missing" || events[1].MessageEn != "Volume data is 93% full" || events[1].MessageKey != "" {
		t.Fatalf("plain notification: %+v", events[1])
	}
}

func TestRunFiles(t *testing.T) {
	f := runFiles("Snapshot edd8daec: 166 new, 2 changed, 1.5 MB added")
	if f == nil || f.New != 166 || f.Changed != 2 || f.Added != 1572864 {
		t.Fatalf("snapshot: %+v", f)
	}
	if f := runFiles("Copy of 3 folder(s) finished in 2s"); f == nil || f.Folders != 3 {
		t.Fatalf("copy: %+v", f)
	}
	if runFiles("something else") != nil {
		t.Fatal("unknown message read")
	}
}
