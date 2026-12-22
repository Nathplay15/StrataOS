# shellcheck shell=bash
# 0.19.1: the Loans app. A loan is private to the account that recorded it
# (another account, an administrator included, gets 404 on every route),
# shared read only or with editing, saved with a revision (a stale save is
# refused), marked returned into the history and back. Its photo is
# re-encoded by the NAS (an SVG is refused, the photo is served as a JPEG).
# Turned off, the app refuses its API. The reminders (hourly pass) are
# covered by the Go tests (api TestLoansReminderAndBackup).
section "Loans app (private, shared, photo, returned, history)"
J4=$(mktemp)
l4() { local m=$1 p=$2; shift 2; curl -s -b "$J4" -c "$J4" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
c POST /api/users -d '{"username":"loansbob","password":"Loans-Bob-Pass-1","role":"user","groups":[]}' >/dev/null
l4 POST /api/login -d '{"username":"loansbob","password":"Loans-Bob-Pass-1"}' >/dev/null

LTODAY=$(u GET /api/loans | py 'print(d["today"])')
LDUE=$(python3 -c "import datetime; print(datetime.date.fromisoformat('$LTODAY') + datetime.timedelta(days=10))")
LID=$(u POST /api/loans -d "{\"dir\":\"lent\",\"what\":\"Le Petit Prince\",\"kind\":\"book\",\"person\":\"Élise\",\"due\":\"$LDUE\",\"remindDays\":3}" | py 'print(d["id"])')
check "loan recorded" "${#LID}" "16"
check "days left and owner" "$(u GET "/api/loans/$LID" | py 'print(d["daysLeft"], d["mine"], d["since"] == "'"$LTODAY"'")')" "10 True True"
check "a loan cannot start in the future" "$(u POST /api/loans -d '{"dir":"lent","what":"x","person":"y","since":"2999-01-01"}' -o /dev/null -w '%{http_code}')" "400"
check "money is not a direction" "$(u POST /api/loans -d '{"dir":"money","what":"x","person":"y"}' -o /dev/null -w '%{http_code}')" "400"
check "another account cannot read it" "$(l4 GET "/api/loans/$LID" -o /dev/null -w '%{http_code}')" "404"
check "nor an administrator" "$(c GET "/api/loans/$LID" -o /dev/null -w '%{http_code}')" "404"
check "nor mark it returned" "$(l4 POST "/api/loans/$LID/return" -d '{}' -o /dev/null -w '%{http_code}')" "404"
check "nor list it" "$(l4 GET /api/loans | py 'print(len(d["loans"]))')" "0"

echo '/9j/2wCEABALDA4MChAODQ4SERATGCgaGBYWGDEjJR0oOjM9PDkzODdASFxOQERXRTc4UG1RV19iZ2hnPk1xeXBkeFxlZ2MBERISGBUYLxoaL2NCOEJjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY//AABEIAAwAEAMBIgACEQEDEQH/xAGiAAABBQEBAQEBAQAAAAAAAAAAAQIDBAUGBwgJCgsQAAIBAwMCBAMFBQQEAAABfQECAwAEEQUSITFBBhNRYQcicRQygZGhCCNCscEVUtHwJDNicoIJChYXGBkaJSYnKCkqNDU2Nzg5OkNERUZHSElKU1RVVldYWVpjZGVmZ2hpanN0dXZ3eHl6g4SFhoeIiYqSk5SVlpeYmZqio6Slpqeoqaqys7S1tre4ubrCw8TFxsfIycrS09TV1tfY2drh4uPk5ebn6Onq8fLz9PX29/j5+gEAAwEBAQEBAQEBAQAAAAAAAAECAwQFBgcICQoLEQACAQIEBAMEBwUEBAABAncAAQIDEQQFITEGEkFRB2FxEyIygQgUQpGhscEJIzNS8BVictEKFiQ04SXxFxgZGiYnKCkqNTY3ODk6Q0RFRkdISUpTVFVWV1hZWmNkZWZnaGlqc3R1dnd4eXqCg4SFhoeIiYqSk5SVlpeYmZqio6Slpqeoqaqys7S1tre4ubrCw8TFxsfIycrS09TV1tfY2dri4+Tl5ufo6ery8/T19vf4+fr/2gAMAwEAAhEDEQA/AM6BOlaUCdKqwAcVpQAcVrVy6JOAnsf/2Q==' | base64 -d > "$TMP/loan.jpg"
printf '<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>' > "$TMP/loan.svg"
check "an SVG is not a photo" "$(curl -s -b "$J2" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/octet-stream' --data-binary @"$TMP/loan.svg" -o /dev/null -w '%{http_code}' "$B/api/loans/$LID/photo")" "400"
check "photo stored" "$(curl -s -b "$J2" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/octet-stream' --data-binary @"$TMP/loan.jpg" "$B/api/loans/$LID/photo" | py 'print(len(d["photo"]) > 0)')" "True"
check "photo served as a JPEG" "$(curl -s -b "$J2" -D - -o /dev/null "$B/api/loans/$LID/photo?thumb=1" | tr -d '\r' | grep -i '^content-type:' | tr '\n' ' ')" "image/jpeg"
check "another account cannot see the photo" "$(l4 GET "/api/loans/$LID/photo" -o /dev/null -w '%{http_code}')" "404"

check "shared read only" "$(u PUT "/api/loans/$LID/share" -d '{"users":["loansbob"]}' | py 'print(d["share"]["users"])')" "loansbob"
check "the other account sees it" "$(l4 GET "/api/loans/$LID" | py 'print(d["what"], d["canEdit"])')" "Le Petit Prince False"
check "read only: cannot mark it returned" "$(l4 POST "/api/loans/$LID/return" -d '{}' -o /dev/null -w '%{http_code}')" "403"
check "unknown account refused" "$(u PUT "/api/loans/$LID/share" -d '{"users":["nobody-here"]}' -o /dev/null -w '%{http_code}')" "400"
u PUT "/api/loans/$LID/share" -d '{"users":["loansbob"],"edit":true}' >/dev/null
REV=$(u GET "/api/loans/$LID" | py 'print(d["rev"])')
check "shared with editing: saved" "$(l4 PUT "/api/loans/$LID" -d "{\"rev\":$REV,\"dir\":\"lent\",\"what\":\"Le Petit Prince\",\"kind\":\"book\",\"person\":\"Élise D.\",\"since\":\"$LTODAY\",\"due\":\"$LDUE\",\"remindDays\":0}" | py 'print(d["updatedBy"])')" "loansbob"
check "a stale save is refused" "$(u PUT "/api/loans/$LID" -d "{\"rev\":$REV,\"dir\":\"lent\",\"what\":\"x\",\"person\":\"y\"}" -o /dev/null -w '%{http_code}')" "409"
check "search ignores case and accents" "$(u GET '/api/loans?q=ELISE' | py 'print(len(d["loans"]))')" "1"
check "the other account cannot delete it" "$(l4 DELETE "/api/loans/$LID" -o /dev/null -w '%{http_code}')" "403"

check "marked returned" "$(l4 POST "/api/loans/$LID/return" -d '{"note":"comme neuf"}' | py 'print(d["returned"] == "'"$LTODAY"'", d["daysLeft"])')" "True None"
check "back in the current loans" "$(u POST "/api/loans/$LID/reopen" -d '{}' | py 'print(repr(d["returned"]))')" "''"
u POST "/api/loans/$LID/return" -d '{}' >/dev/null
check "names suggested" "$(u GET /api/loans | py 'print(d["people"])')" "Élise D."
check "data folder readable by root only" "$(vm 'sudo stat -c %a /var/lib/strata/loans')" "700"

check "turned off by the administrator" "$(c PUT /api/loans/settings -d '{"off":true}' | py 'print(d["off"])')" "True"
check "the app refuses its API" "$(u GET /api/loans -o /dev/null -w '%{http_code}')" "403"
check "listed as off in the menus" "$(u GET /api/ui | py 'print(d["appsOff"])')" "loans"
c PUT /api/loans/settings -d '{"off":false}' >/dev/null
check "a user cannot change the settings" "$(u PUT /api/loans/settings -d '{"off":true}' -o /dev/null -w '%{http_code}')" "403"

check "deleted by its owner" "$(u DELETE "/api/loans/$LID" -o /dev/null -w '%{http_code}')" "200"
c DELETE /api/users/loansbob >/dev/null
rm -f "$J4" "$TMP/loan.jpg" "$TMP/loan.svg"
