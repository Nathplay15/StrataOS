package sys

import "testing"

func TestOneLine(t *testing.T) {
	in := "disk\r\n2026-12-04 error: forged\tentry\x1b[31m x\u0085"
	got := OneLine(in)
	if got != "disk  2026-12-04 error: forged entry [31m x " {
		t.Fatalf("OneLine = %q", got)
	}
	if OneLine("Café ünïcode") != "Café ünïcode" {
		t.Fatal("OneLine changed printable text")
	}
}
