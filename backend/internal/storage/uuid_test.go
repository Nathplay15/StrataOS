package storage

import (
	"reflect"
	"testing"
)

func TestParseUUIDList(t *testing.T) {
	out := "/dev/sda \n/dev/sdb1 1111-aa\n/dev/sdc 2222\n/dev/sdd 2222\n/dev/mapper/vg-data\\x20x 3333\n"
	got := parseUUIDList(out)
	want := map[string][]string{"1111-aa": {"/dev/sdb1"}, "2222": {"/dev/sdc", "/dev/sdd"}, "3333": {"/dev/mapper/vg-data x"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}
