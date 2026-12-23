# shellcheck shell=bash
# 0.19.1: Agenda & Contacts. The web app works on the CalDAV/CardDAV files:
# an event made in the web app is served to a phone over CalDAV (and the
# other way round), the family calendar is shared with every account, a
# private calendar is invisible to everyone else (administrators included,
# over the API and over CalDAV), repeated events, contacts with birthdays,
# .ics/.vcf export and import, the iPhone profile, and the admin switch.
section "Agenda & Contacts (web app on the CalDAV/CardDAV storage)"
check "phone sync turned on by an administrator" "$(c POST /api/agenda/sync/enable)" '"ok"'
check "a plain user cannot turn phone sync on" "$(u POST /api/agenda/sync/enable -o /dev/null -w '%{http_code}')" "403"
cals=$(u GET /api/agenda)
check "the user has a personal and the family calendar" "$(echo "$cals" | py 'print(" ".join(x["id"]+":"+x["kind"] for x in d["calendars"]))')" "personal:personal family:family"

# The family calendar: an event of alice is seen by the administrator.
out=$(u POST /api/agenda/calendars/family/events -d '{"event":{"title":"E2E family dinner","start":"2031-03-10T19:00:00+01:00","end":"2031-03-10T21:00:00+01:00","reminders":[60]}}')
check "event added to the family calendar" "$out" '"calendar":"family"'
FAM_ID=$(echo "$out" | py 'print(d["id"])') FAM_TAG=$(echo "$out" | py 'print(d["etag"])')
check "the administrator sees it" "$(c GET '/api/agenda/events?start=2031-03-01&end=2031-04-01' | py 'print([o["title"] for o in d])')" "E2E family dinner"
check "a stale version is refused (edited elsewhere meanwhile)" "$(u PUT "/api/agenda/calendars/family/events/$FAM_ID" -d '{"event":{"title":"x","start":"2031-03-10T19:00:00+01:00","end":"2031-03-10T20:00:00+01:00"},"etag":"0000"}' -o /dev/null -w '%{http_code}')" "409"
check "the current version is accepted" "$(u PUT "/api/agenda/calendars/family/events/$FAM_ID" -d "{\"event\":{\"title\":\"E2E family dinner\",\"start\":\"2031-03-10T19:30:00+01:00\",\"end\":\"2031-03-10T21:00:00+01:00\"},\"etag\":\"$FAM_TAG\"}")" '"etag"'

# The same file over CalDAV, as a phone sees it.
dav() { local m=$1 p=$2; shift 2; curl -s -u "$USER_NAME:$USER_PASS" -X "$m" "$B$p" "$@"; }
check "CalDAV lists the family calendar as a collection" "$(dav PROPFIND "/caldav/$USER_NAME/calendars/" -H 'Depth: 1' -H 'Content-Type: application/xml' --data '<?xml version="1.0"?><d:propfind xmlns:d="DAV:"><d:prop><d:displayname/></d:prop></d:propfind>')" "/caldav/$USER_NAME/calendars/family/"
check "the web app's event is served over CalDAV" "$(dav GET "/caldav/$USER_NAME/calendars/family/$FAM_ID")" "SUMMARY:E2E family dinner"
EV="BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//e2e//EN\r\nBEGIN:VEVENT\r\nUID:e2e-agenda-phone\r\nDTSTAMP:20310101T100000Z\r\nDTSTART:20310312T090000Z\r\nDTEND:20310312T100000Z\r\nRRULE:FREQ=WEEKLY;COUNT=3\r\nSUMMARY:E2E from the phone\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
check "a phone adds a repeated event over CalDAV" "$(printf "$EV" | dav PUT "/caldav/$USER_NAME/calendars/default/e2e-agenda-phone.ics" -H 'Content-Type: text/calendar' --data-binary @- -o /dev/null -w '%{http_code}')" "201"
occ=$(u GET '/api/agenda/events?start=2031-03-01&end=2031-04-15' | py 'print(sum(1 for o in d if o["title"]=="E2E from the phone"))')
check "the web app shows its 3 times" "$occ" "3"
first=$(u GET '/api/agenda/events?start=2031-03-01&end=2031-04-15' | py 'print([o["start"] for o in d if o["title"]=="E2E from the phone"][1])')
check "one time deleted from the web app" "$(u DELETE "/api/agenda/calendars/personal/events/e2e-agenda-phone.ics?occurrence=$(python3 -c 'import sys,urllib.parse; print(urllib.parse.quote(sys.argv[1]))' "$first")")" '"ok"'
check "the others are kept" "$(u GET '/api/agenda/events?start=2031-03-01&end=2031-04-15' | py 'print(sum(1 for o in d if o["title"]=="E2E from the phone"))')" "2"
check "the phone gets the exception (EXDATE)" "$(dav GET "/caldav/$USER_NAME/calendars/default/e2e-agenda-phone.ics")" "EXDATE"

# A private calendar: nobody else sees it, administrators included.
PRIV=$(u POST /api/agenda/calendars -d '{"name":"E2E private","color":"#22c55e"}' | py 'print(d["id"])')
SEC=$(u POST "/api/agenda/calendars/$PRIV/events" -d '{"event":{"title":"E2E secret","start":"2031-03-11T09:00:00+01:00","end":"2031-03-11T10:00:00+01:00"}}' | py 'print(d["id"])')
check "the administrator does not list it" "$(c GET /api/agenda | py 'print([x["id"] for x in d["calendars"]])' | grep -c "'$PRIV'")" "0"
check "nor sees its event in the agenda" "$(c GET '/api/agenda/events?start=2031-03-01&end=2031-04-01' | grep -c 'E2E secret')" "0"
check "nor reads it by its address" "$(c GET "/api/agenda/calendars/$PRIV/events/$SEC" -o /dev/null -w '%{http_code}')" "404"
check "nor exports it" "$(c GET "/api/agenda/calendars/$PRIV/export" -o /dev/null -w '%{http_code}')" "404"
check "nor deletes it" "$(c DELETE "/api/agenda/calendars/$PRIV" -o /dev/null -w '%{http_code}')" "404"
check "nor reaches it over CalDAV" "$(curl -s -u "$ADMIN_USER:$ADMIN_PASS" -o /dev/null -w '%{http_code}' "$B/caldav/$USER_NAME/calendars/$PRIV/$SEC")" "403"
check "the owner gets it over CalDAV" "$(dav GET "/caldav/$USER_NAME/calendars/$PRIV/$SEC")" "SUMMARY:E2E secret"
check "a calendar cannot be created over CalDAV" "$(dav MKCALENDAR "/caldav/$USER_NAME/calendars/e2e-mk/" -o /dev/null -w '%{http_code}')" "40"
check "shared with the administrator" "$(u PUT "/api/agenda/calendars/$PRIV" -d "{\"name\":\"E2E private\",\"color\":\"#22c55e\",\"users\":[\"$ADMIN_USER\"]}")" '"ok"'
check "now the administrator sees it" "$(c GET '/api/agenda/events?start=2031-03-01&end=2031-04-01' | grep -c 'E2E secret')" "1"
check "but cannot rename it" "$(c PUT "/api/agenda/calendars/$PRIV" -d '{"name":"Mine"}' -o /dev/null -w '%{http_code}')" "403"
check "the family calendar cannot be deleted" "$(c DELETE /api/agenda/calendars/family -o /dev/null -w '%{http_code}')" "400"
check "an HTML title is kept as text" "$(u POST "/api/agenda/calendars/$PRIV/events" -d '{"event":{"title":"<img src=x onerror=alert(1)>","start":"2031-03-13T09:00:00+01:00","end":"2031-03-13T10:00:00+01:00"}}' -o /dev/null -w '%{http_code}')" "200"
AGL=$(u POST "/api/agenda/calendars/$PRIV/events" -d "{\"event\":{\"title\":\"$(printf 'x%.0s' $(seq 1 300))\",\"start\":\"2031-03-13T09:00:00+01:00\",\"end\":\"2031-03-13T10:00:00+01:00\"}}" | py 'print(d.get("id",""))')
check "an oversized title is cut to 200 characters" "$(u GET "/api/agenda/calendars/$PRIV/events/$AGL" | py 'print(len(d["event"]["title"]))')" "200"

# Export and import (.ics): importing again updates instead of doubling.
u GET "/api/agenda/calendars/$PRIV/export" -D "$TMP/agh.txt" > "$TMP/ag.ics"
check "export is a calendar file" "$(head -1 "$TMP/ag.ics" | tr -d '\r'; grep -i '^content-type' "$TMP/agh.txt")" "BEGIN:VCALENDAR"
python3 -c 'import json,sys; print(json.dumps({"data": open(sys.argv[1]).read()}))' "$TMP/ag.ics" > "$TMP/agi.json"
check "imported back" "$(u POST "/api/agenda/calendars/$PRIV/import" -d @"$TMP/agi.json")" '"imported":3'
check "not doubled" "$(u GET '/api/agenda/events?start=2031-03-01&end=2031-04-01' | grep -o 'E2E secret' | wc -l)" "1"
check "a non-calendar file is refused" "$(u POST "/api/agenda/calendars/$PRIV/import" -d '{"data":"<html>hello</html>"}' -o /dev/null -w '%{http_code}')" "400"

# Contacts: birthdays in the agenda, private to the account, .vcf export.
out=$(u POST /api/agenda/contacts -d '{"contact":{"first":"Ada","last":"E2E","phones":[{"type":"cell","value":"+33 6 00 00 00 00"}],"birthday":"1990-03-14"}}')
CID=$(echo "$out" | py 'print(d["id"])')
check "contact added" "$out" '"etag"'
check "its birthday shows in the agenda with the age" "$(u GET '/api/agenda/events?start=2031-03-01&end=2031-04-01' | py 'print([(o["title"],o.get("age")) for o in d if o.get("birthday")])')" "41"
check "served over CardDAV" "$(dav GET "/carddav/$USER_NAME/addressbooks/default/$CID")" "BDAY"
check "the administrator does not see the user's contacts" "$(c GET /api/agenda/contacts | grep -c 'Ada')" "0"
check "nor changes them" "$(c PUT "/api/agenda/contacts/$CID" -d '{"contact":{"name":"x"}}' -o /dev/null -w '%{http_code}')" "404"
check "contacts export (.vcf)" "$(u GET /api/agenda/contacts/export)" "BEGIN:VCARD"

# The iPhone profile names the account and the server, never a password.
prof=$(u GET /api/agenda/sync/apple.mobileconfig)
check "iPhone profile with CalDAV and CardDAV" "$(echo "$prof" | grep -c 'com.apple.caldav.account\|com.apple.carddav.account')" "2"
check "the profile holds no password" "$(echo "$prof" | grep -ci 'Password</key>')" "0"
check "sync details" "$(u GET /api/agenda/sync | py 'print(d["user"], d["calDAV"])')" "$USER_NAME True"

# The admin switch.
check "a plain user cannot turn the app off" "$(u PUT /api/agenda/settings -d '{"enabled":false}' -o /dev/null -w '%{http_code}')" "403"
c PUT /api/agenda/settings -d '{"enabled":false}' >/dev/null
check "turned off: the app answers 403" "$(u GET '/api/agenda/events?start=2031-03-01&end=2031-04-01' -o /dev/null -w '%{http_code}')" "403"
c PUT /api/agenda/settings -d '{"enabled":true}' >/dev/null
check "turned on again" "$(u GET /api/agenda/contacts -o /dev/null -w '%{http_code}')" "200"

# Clean up (the private calendar is moved aside for 30 days).
check "private calendar deleted by its owner" "$(u DELETE "/api/agenda/calendars/$PRIV")" '"ok"'
u DELETE "/api/agenda/calendars/family/events/$FAM_ID" >/dev/null
u DELETE /api/agenda/calendars/personal/events/e2e-agenda-phone.ics >/dev/null
u DELETE "/api/agenda/contacts/$CID" >/dev/null
