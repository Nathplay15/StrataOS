# shellcheck shell=bash
# Guest passes app (0.19.1): the user's house book (manual Wi-Fi,
# instructions, contacts); a pass opened without any account shows only the
# sections chosen; the pass token is not a NAS credential (no other route
# accepts it); another account and an administrator cannot read or change the
# book; the administrator sees and revokes the pass; revoked and unknown
# passes answer 410; limits and sizes checked; the app turned off stops every
# pass and leaves the menus; the books are only in the encrypted backup.
section "Guest passes app: house book, pass without account, refusals, revoke, turned off"

gcode() {
  local body='{}'
  [ -n "${4:-}" ] && body=$4
  curl -s -o /dev/null -w '%{http_code}' -b "$1" -X "$2" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$3" -d "$body"
}
END=$(python3 -c 'import datetime; print((datetime.datetime.now(datetime.timezone.utc)+datetime.timedelta(hours=6)).strftime("%Y-%m-%dT%H:%M:%SZ"))')
LONG=$(python3 -c 'import datetime; print((datetime.datetime.now(datetime.timezone.utc)+datetime.timedelta(days=400)).strftime("%Y-%m-%dT%H:%M:%SZ"))')

check "house book saved" "$(u PUT "/api/guests/homes/$USER_NAME" -d '{"title":"Maison e2e","instructions":"Coucher 20 h <script>alert(1)</script>","contacts":[{"name":"Maman","phone":"+33 6 00 00 00 01"}],"wifi":{"mode":"manual","ssid":"WifiE2E","password":"motdepasse-e2e"}}' | py 'print(d["title"], d["wifi"]["ssid"], len(d["contacts"]), d["mine"])')" "Maison e2e WifiE2E 1 True"
check "a user cannot give the NAS's hotspot" "$(u PUT "/api/guests/homes/$USER_NAME" -d '{"wifi":{"mode":"hotspot"}}')" "Only an administrator"
check "a bad phone number is refused" "$(u PUT "/api/guests/homes/$USER_NAME" -d '{"contacts":[{"name":"x","phone":"javascript:alert(1)"}]}')" "phone number"
check "instructions too long are refused" "$(u PUT "/api/guests/homes/$USER_NAME" -d "{\"instructions\":\"$(head -c 8100 /dev/zero | tr '\0' 'a')\"}")" "too long"
check "a pass longer than allowed is refused" "$(u POST /api/guests/passes -d "{\"name\":\"x\",\"wifi\":true,\"expires\":\"$LONG\"}")" "days at most"

GPASS=$(u POST /api/guests/passes -d "{\"name\":\"Julie e2e\",\"wifi\":true,\"contacts\":true,\"note\":\"Merci\",\"expires\":\"$END\"}")
TOK=$(echo "$GPASS" | py 'print(d.get("token",""))')
GID=$(echo "$GPASS" | py 'print(d.get("id",""))')
check "pass given" "token length ${#TOK}" "token length 32"
[ -n "$TOK" ] || TOK=none
[ -n "$GID" ] || GID=none

# The guest: no cookie, no account.
G=$(curl -s "$B/api/g/$TOK")
check "guest page: Wi-Fi, contacts, message" "$(echo "$G" | py 'print(d["wifi"]["ssid"], d["wifi"]["password"], d["wifi"]["qr"][:11], len(d["contacts"]), d["note"])')" "WifiE2E motdepasse-e2e WIFI:T:WPA; 1 Merci"
check "guest page: nothing else" "$(echo "$G" | py 'print(sorted(k for k in d if k in ("instructions","token","owner","users","groups","visits","id","home","createdBy")))')" "[]"
check "guest page answer not cached" "$(curl -s -D - -o /dev/null "$B/api/g/$TOK" | tr -d '\r' | grep -i '^cache-control:')" "no-store"
check "guest page served by the interface" "$(curl -s -o /dev/null -w '%{http_code}' "$B/g/$TOK")" "200"
check "the token opens nothing else" "$(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $TOK" "$B/api/guests") $(curl -s -o /dev/null -w '%{http_code}' -b "strata_session=$TOK" "$B/api/me") $(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $TOK" "$B/api/files?path=/")" "401 401 401"
check "unknown and malformed passes: gone" "$(curl -s -o /dev/null -w '%{http_code}' "$B/api/g/AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA") $(curl -s -o /dev/null -w '%{http_code}' "$B/api/g/..%2F..%2Fetc") $(curl -s -o /dev/null -w '%{http_code}' "$B/api/g/${TOK}x")" "410 410 410"
check "the opening is recorded" "$(u GET /api/guests | py 'p=[x for x in d["passes"] if x["name"]=="Julie e2e"][0]; print(p["opens"]>=1, p["state"], p["manage"])')" "True active True"
check "the opening is in the log" "$(c GET '/api/system/events?limit=300' | py 'print(any(e["category"]=="guests" and "Julie e2e" in e["message"] and "opened from" in e["message"] for e in d))')" "True"

# Another account and the administrator.
J5=$TMP/j5
c POST /api/users -d '{"username":"e2eguests","password":"Guests-Pass-2026","role":"user"}' >/dev/null
curl -s -c "$J5" -b "$J5" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B/api/login" -d '{"username":"e2eguests","password":"Guests-Pass-2026"}' >/dev/null
check "other account: book and pass refused" "$(gcode "$J5" PUT "/api/guests/homes/$USER_NAME" '{"title":"pwned"}') $(gcode "$J5" PUT "/api/guests/passes/$GID" "{\"name\":\"x\",\"wifi\":true,\"expires\":\"$END\"}") $(gcode "$J5" DELETE "/api/guests/passes/$GID") $(gcode "$J5" POST "/api/guests/homes/$USER_NAME/revoke")" "404 404 404 404"
check "other account: gives no pass on it" "$(gcode "$J5" POST /api/guests/passes "{\"home\":\"$USER_NAME\",\"name\":\"x\",\"wifi\":true,\"expires\":\"$END\"}")" "404"
check "other account: sees nothing of it" "$(curl -s -b "$J5" -H 'X-Strata: 1' "$B/api/guests" | py 'print(len(d["passes"]), [h["owner"] for h in d["homes"]])')" "0 ['e2eguests']"
check "administrator: book not changeable" "$(gcode "$J" PUT "/api/guests/homes/$USER_NAME" '{"title":"pwned"}')" "404"
check "administrator: sees the pass without its address" "$(c GET '/api/guests?all=1' | py 'p=[x for x in d["passes"] if x["name"]=="Julie e2e"][0]; print(repr(p["token"]), p["manage"])')" "'' False"
check "a user cannot change the settings" "$(gcode "$J2" PUT /api/guests/settings '{"off":true}')" "403"

# Turned off: every pass stops and the app leaves the menus.
check "turned off" "$(c PUT /api/guests/settings -d '{"off":true}' | py 'print(d["off"], d["count"] >= 1)')" "True True"
check "pass stopped while off" "$(curl -s -o /dev/null -w '%{http_code}' "$B/api/g/$TOK") $(gcode "$J2" GET /api/guests)" "410 403"
check "out of the users' menus" "$(u GET /api/ui | py 'print("guests" in (d.get("appsOff") or []))')" "True"
c PUT /api/guests/settings -d '{"off":false}' >/dev/null
check "back on: the pass works again" "$(curl -s -o /dev/null -w '%{http_code}' "$B/api/g/$TOK")" "200"

# In the encrypted configuration backup only.
EXP=$(c POST /api/config/export -d '{"secrets":true,"passphrase":"Guests-Backup-2026"}')
check "configuration backup: not in clear" "$(echo "$EXP" | grep -c 'motdepasse-e2e')" "0"

# Revoked by the administrator: gone at once, not brought back by a change.
check "administrator revokes" "$(gcode "$J" DELETE "/api/guests/passes/$GID")" "200"
check "revoked pass: gone" "$(curl -s -o /dev/null -w '%{http_code}' "$B/api/g/$TOK")" "410"
check "revoked pass cannot be extended" "$(u PUT "/api/guests/passes/$GID" -d "{\"name\":\"x\",\"wifi\":true,\"expires\":\"$END\"}")" "revoked"
check "listed as revoked" "$(u GET /api/guests | py 'print([x["state"] for x in d["passes"] if x["name"]=="Julie e2e"])')" "['revoked']"

c DELETE /api/users/e2eguests >/dev/null
