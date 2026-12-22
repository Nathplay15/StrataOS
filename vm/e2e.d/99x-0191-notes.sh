# shellcheck shell=bash
# 0.19.1: the Notes app. A note is private to its owner (another account,
# an administrator included, gets 404 on every route), shared read only or
# with editing, saved with a revision (a stale save is refused), keeps
# earlier versions, takes attachments (served without running HTML) and is
# exported as Markdown. Turned off, the app refuses its API.
section "Notes app (private, shared, versions, attachments)"
J3=$(mktemp)
n3() { local m=$1 p=$2; shift 2; curl -s -b "$J3" -c "$J3" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
c POST /api/users -d '{"username":"notesbob","password":"Notes-Bob-Pass-1","role":"user","groups":[]}' >/dev/null
n3 POST /api/login -d '{"username":"notesbob","password":"Notes-Bob-Pass-1"}' >/dev/null

NID=$(u POST /api/notes -d '{"title":"Courses","body":"- [ ] lait\n- [x] pain","tags":["maison"]}' | py 'print(d["id"])')
check "note created" "${#NID}" "16"
check "tasks counted" "$(u GET "/api/notes/$NID" | py 'print(d["tasks"], d["tasksDone"], d["mine"])')" "2 1 True"
check "another account cannot read it" "$(n3 GET "/api/notes/$NID" -o /dev/null -w '%{http_code}')" "404"
check "nor an administrator" "$(c GET "/api/notes/$NID" -o /dev/null -w '%{http_code}')" "404"
check "nor change it" "$(n3 PUT "/api/notes/$NID" -d '{"body":"x"}' -o /dev/null -w '%{http_code}')" "404"
check "nor list it" "$(n3 GET /api/notes | py 'print(len(d["notes"]))')" "0"
check "nor export it" "$(n3 GET "/api/notes/$NID/export.md" -o /dev/null -w '%{http_code}')" "404"

check "shared read only" "$(u PUT "/api/notes/$NID/share" -d '{"users":["notesbob"]}' | py 'print(d["share"]["users"])')" "notesbob"
check "the other account reads it" "$(n3 GET "/api/notes/$NID" | py 'print(d["title"], d["canEdit"])')" "Courses False"
check "read only: no change" "$(n3 PUT "/api/notes/$NID" -d '{"body":"x"}' -o /dev/null -w '%{http_code}')" "403"
check "unknown account refused" "$(u PUT "/api/notes/$NID/share" -d '{"users":["nobody-here"]}' -o /dev/null -w '%{http_code}')" "400"
u PUT "/api/notes/$NID/share" -d '{"users":["notesbob"],"edit":true}' >/dev/null
REV=$(n3 GET "/api/notes/$NID" | py 'print(d["rev"])')
check "shared with editing: saved" "$(n3 PUT "/api/notes/$NID" -d "{\"rev\":$REV,\"body\":\"- [x] lait\"}" | py 'print(d["updatedBy"])')" "notesbob"
check "a stale save is refused" "$(u PUT "/api/notes/$NID" -d "{\"rev\":$REV,\"body\":\"old\"}" -o /dev/null -w '%{http_code}')" "409"
check "earlier version kept" "$(u GET "/api/notes/$NID/versions" | py 'print(len(d), d[0]["body"])')" "1 - [ ] lait"
check "search ignores case and accents" "$(u GET '/api/notes?q=LAIT' | py 'print(len(d["notes"]))')" "1"

printf '<html><script>alert(1)</script>' > "$TMP/notes.html"
FID=$(curl -s -b "$J2" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/octet-stream' --data-binary @"$TMP/notes.html" "$B/api/notes/$NID/files?name=page.html" | py 'print(d["id"])')
check "attachment stored" "${#FID}" "16"
check "HTML attachment is downloaded, never shown" "$(curl -s -b "$J2" -D - -o /dev/null "$B/api/notes/$NID/files/$FID" | tr -d '\r' | grep -iE '^(content-type|content-disposition):' | tr '\n' ' ')" "application/octet-stream"
check "export as Markdown" "$(u GET "/api/notes/$NID/export.md" | head -1)" "# Courses"

u PUT "/api/notes/$NID/share" -d '{}' >/dev/null
check "made private again" "$(n3 GET "/api/notes/$NID/files/$FID" -o /dev/null -w '%{http_code}')" "404"
check "data folder readable by root only" "$(vm 'sudo stat -c %a /var/lib/strata/notes')" "700"

check "turned off by the administrator" "$(c PUT /api/notes/settings -d '{"off":true}' | py 'print(d["off"])')" "True"
check "the app refuses its API" "$(u GET /api/notes -o /dev/null -w '%{http_code}')" "403"
check "listed as off in the menus" "$(u GET /api/ui | py 'print(d["appsOff"])')" "notes"
c PUT /api/notes/settings -d '{"off":false}' >/dev/null
check "a user cannot change the settings" "$(u PUT /api/notes/settings -d '{"off":true}' -o /dev/null -w '%{http_code}')" "403"

check "deleted by its owner" "$(u DELETE "/api/notes/$NID" -o /dev/null -w '%{http_code}')" "200"
c DELETE /api/users/notesbob >/dev/null
rm -f "$J3" "$TMP/notes.html"
