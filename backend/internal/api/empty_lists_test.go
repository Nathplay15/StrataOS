package api

import (
	"encoding/json"
	"strings"
	"testing"

	"strataos/internal/guests"
	"strataos/internal/invites"
	"strataos/internal/pets"
	"strataos/internal/store"
)

// The pages read these lists without checking that they are there: an empty
// one must be sent as [], not left out, or the page breaks (the guest pass of
// a house book without contacts, until 0.27.0).
func TestEmptyListsAreSent(t *testing.T) {
	for name, c := range map[string]struct {
		v    any
		want string
	}{
		"guest pass":  {guests.GuestView{Contacts: nonNil[guests.Contact](nil)}, `"contacts":[]`},
		"invitation":  {inviteView{Invite: invites.Invite{Groups: nonNil[string](nil)}}, `"groups":[]`},
		"application": {applicationView{Application: invites.Application{Groups: nonNil[string](nil)}}, `"groups":[]`},
		"pet food":    {petSheet{Food: pets.Food{Times: nonNil[string](nil)}}, `"times":[]`},
		"iSCSI":       {iscsiView(&store.ISCSITarget{Name: "disk"}, false), `"initiators":[]`},
	} {
		b, err := json.Marshal(c.v)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), c.want) {
			t.Errorf("%s: %s is missing from %s", name, c.want, b)
		}
	}
}
