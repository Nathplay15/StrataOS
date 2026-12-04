package main

import (
	"bytes"
	"log"
	"testing"
)

func TestOneLineLog(t *testing.T) {
	var buf bytes.Buffer
	l := log.New(oneLine{&buf}, "", 0)
	l.Printf("files on demand: keep %s: %v", "a\n2026/12/04 forged entry\r", "err")
	l.Printf("plain %s", "entry")
	want := "files on demand: keep a\\n2026/12/04 forged entry\\r: err\nplain entry\n"
	if buf.String() != want {
		t.Fatalf("got %q, want %q", buf.String(), want)
	}
}
