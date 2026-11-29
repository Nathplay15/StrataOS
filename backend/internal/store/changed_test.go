package store

import (
	"testing"
	"time"
)

func TestChanged(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ch := s.Changed()
	select {
	case <-ch:
		t.Fatal("closed before any change")
	default:
	}
	_ = s.Update(func(st *State) error { st.Settings.TrashDays = 7; return nil })
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatal("not closed by an update")
	}
	if s.Changed() == ch {
		t.Fatal("same channel after a change")
	}
}
