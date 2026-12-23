# shellcheck shell=bash
# 0.19.1: the emergency vault. A vault is read by nobody but its owner (an
# administrator included) until a trusted person asks and the access opens
# (here at once, by the owner with her password: the waiting delay itself
# is covered by the Go tests). Passwords are refused, the vault is
# encrypted on disk, refusals and closings are honoured, the journal tells
# the owner, an account made again with the same name gets nothing, and
# the administrator's switch closes the API.
section "Emergency vault (trust, request, refusal, encryption)"
J3=$(mktemp)
e3() { local m=$1 p=$2; shift 2; curl -s -b "$J3" -c "$J3" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
emcode() { "$@" -o /dev/null -w '%{http_code}'; }
c POST /api/users -d '{"username":"embob","password":"Em-Bob-Pass-1","role":"user","groups":[]}' >/dev/null
e3 POST /api/login -d '{"username":"embob","password":"Em-Bob-Pass-1"}' >/dev/null

EID=$(u POST /api/emergency/entries -d '{"kind":"health","title":"Groupe sanguin","notes":"O negatif EMERG-MARK-7731"}' | py 'print(d["id"])')
check "entry added" "${#EID}" "16"
check "a password is refused" "$(u POST /api/emergency/entries -d '{"kind":"account","title":"Banque","notes":"mot de passe : Soleil2026"}')" "Passwords"
check "a system file is refused as document" "$(emcode u POST /api/emergency/entries -d '{"kind":"document","title":"x","path":"/etc/shadow"}')" "400"
check "encrypted on disk" "$(vm 'sudo grep -rl EMERG-MARK-7731 /var/lib/strata/emergency/ | wc -l')" "0"
check "folder readable by root only" "$(vm 'sudo stat -c %a /var/lib/strata/emergency')" "700"

check "another account cannot read it" "$(emcode e3 GET /api/emergency/shared/alice)" "404"
check "nor an administrator" "$(emcode c GET /api/emergency/shared/alice)" "404"
check "nor ask without being trusted" "$(emcode e3 POST /api/emergency/shared/alice/request)" "404"
check "nor change an entry" "$(emcode e3 PUT "/api/emergency/entries/$EID" -d '{"kind":"health","title":"x"}')" "404"

check "trusting needs the password" "$(emcode u PUT /api/emergency/trusted/embob -d '{"delayHours":48,"password":"wrong"}')" "400"
check "a delay under 12 hours is refused" "$(emcode u PUT /api/emergency/trusted/embob -d '{"delayHours":1,"password":"Alice-Pass-1"}')" "400"
check "trusted" "$(emcode u PUT /api/emergency/trusted/embob -d '{"delayHours":48,"password":"Alice-Pass-1"}')" "200"
check "offered to the trusted person" "$(e3 GET /api/emergency | py 'print([s["user"] for s in d["shared"]])')" "alice"
check "not readable before asking" "$(emcode e3 GET /api/emergency/shared/alice)" "403"

RID=$(e3 POST /api/emergency/shared/alice/request -d '{"reason":"hospital"}' | py 'print(d["id"])')
check "request made" "${#RID}" "16"
check "one request at a time" "$(emcode e3 POST /api/emergency/shared/alice/request)" "409"
check "still closed during the delay" "$(emcode e3 GET /api/emergency/shared/alice)" "403"
check "the owner sees it waiting" "$(u GET /api/emergency | py 'print(d["vault"]["requests"][0]["state"])')" "waiting"
check "only the owner answers it" "$(emcode e3 POST "/api/emergency/requests/$RID/approve" -d '{"password":"Em-Bob-Pass-1"}')" "404"
check "refused by the owner" "$(emcode u POST "/api/emergency/requests/$RID/deny")" "200"
check "no new request the same day" "$(emcode e3 POST /api/emergency/shared/alice/request)" "429"

u DELETE /api/emergency/trusted/embob >/dev/null
u PUT /api/emergency/trusted/embob -d '{"delayHours":24,"password":"Alice-Pass-1"}' >/dev/null
RID=$(e3 POST /api/emergency/shared/alice/request | py 'print(d["id"])')
check "opening now needs the password" "$(emcode u POST "/api/emergency/requests/$RID/approve" -d '{"password":"nope"}')" "400"
check "opened by the owner" "$(emcode u POST "/api/emergency/requests/$RID/approve" -d '{"password":"Alice-Pass-1"}')" "200"
check "the trusted person reads it" "$(e3 GET /api/emergency/shared/alice | py 'print(d["entries"][0]["notes"], "journal" in d)')" "EMERG-MARK-7731 False"
check "read only for them" "$(emcode e3 DELETE "/api/emergency/entries/$EID")" "404"
check "the journal tells the owner" "$(u GET /api/emergency | py 'print(d["vault"]["journal"][0]["what"], d["vault"]["journal"][0]["by"])')" "viewed embob"
check "access closed by the owner" "$(emcode u POST "/api/emergency/requests/$RID/deny")" "200"
check "closed for them" "$(emcode e3 GET /api/emergency/shared/alice)" "403"

check "in the encrypted part of the configuration backup only" "$(c POST /api/config/export -d '{}' | grep -c EMERG-MARK-7731)" "0"

check "turned off by the administrator" "$(c PUT /api/emergency/settings -d '{"off":true}' | py 'print(d["off"], d["vaults"] >= 1)')" "True True"
check "the app refuses its API" "$(emcode u GET /api/emergency)" "403"
check "listed as off in the menus" "$(u GET /api/ui | py 'print(d["appsOff"])')" "emergency"
c PUT /api/emergency/settings -d '{"off":false}' >/dev/null
check "a user cannot change the settings" "$(emcode u PUT /api/emergency/settings -d '{"off":true}')" "403"

c DELETE /api/users/embob >/dev/null
c POST /api/users -d '{"username":"embob","password":"Em-Bob-Pass-1","role":"user","groups":[]}' >/dev/null
e3 POST /api/login -d '{"username":"embob","password":"Em-Bob-Pass-1"}' >/dev/null
check "an account made again gets nothing" "$(e3 GET /api/emergency | py 'print(len(d["shared"]))')" "0"
check "nor can ask" "$(emcode e3 POST /api/emergency/shared/alice/request)" "404"
u DELETE "/api/emergency/entries/$EID" >/dev/null
c DELETE /api/users/embob >/dev/null
rm -f "$J3"
