package api

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"strataos/internal/sys"
)

// A failed command is answered in plain words, its raw text as detail.
func TestWriteErrPlain(t *testing.T) {
	w := httptest.NewRecorder()
	writeErrLang(w, badErr(&sys.CmdError{Cmd: "umount", Code: 32, Stderr: "umount: /srv/strata/a: target is busy."}), "fr")
	var body map[string]string
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if w.Code != 400 || body["code"] != "busy" || !strings.Contains(body["error"], "utilisé") || !strings.Contains(body["detail"], "target is busy") {
		t.Errorf("got %d %v", w.Code, body)
	}
	w = httptest.NewRecorder()
	writeErrLang(w, badRequest("invalid share name"), "en")
	body = nil
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if body["error"] != "invalid share name" || body["detail"] != "" || body["code"] != "" {
		t.Errorf("plain message changed: %v", body)
	}
}
