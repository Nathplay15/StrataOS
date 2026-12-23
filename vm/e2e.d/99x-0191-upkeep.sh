# shellcheck shell=bash
# 0.19.1: the Upkeep app (house and car logbook). An asset is private to its
# owner (another account, an administrator included, gets 404 on every
# route), shared read only or with editing; its reminders are due by months
# or kilometres (the "Coming up" list), its history keeps costs, mileage and
# invoices (served without running HTML), and exports as CSV without
# formulas. Turned off, the app refuses its API.
section "Upkeep app (private, shared, reminders, mileage, invoices)"
J4=$(mktemp)
k4() { local m=$1 p=$2; shift 2; curl -s -b "$J4" -c "$J4" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
c POST /api/users -d '{"username":"upkeepbob","password":"Upkeep-Bob-Pass-1","role":"user","groups":[]}' >/dev/null
k4 POST /api/login -d '{"username":"upkeepbob","password":"Upkeep-Bob-Pass-1"}' >/dev/null

AID=$(u POST /api/upkeep/assets -d '{"kind":"car","name":"Clio","plate":"AB-123-CD"}' | py 'print(d["id"])')
check "asset created" "${#AID}" "16"
LAST=$(date -d '-1 year +10 days' +%F)
TID=$(u POST "/api/upkeep/assets/$AID/tasks" -d "{\"title\":\"Contrôle technique\",\"months\":12,\"lastDate\":\"$LAST\"}" | py 'print(d["tasks"][0]["id"])')
check "reminder added" "${#TID}" "16"
check "due soon in the coming-up list" "$(u GET /api/upkeep | py 'print([(x["title"], x["status"]) for x in d["due"]])')" "('Contrôle technique', 'soon')"
# Done a month ago at 50,000 km: soon only because of the mileage.
u POST "/api/upkeep/assets/$AID/tasks" -d "{\"title\":\"Vidange\",\"months\":12,\"km\":15000,\"lastDate\":\"$(date -d '-1 month' +%F)\",\"lastKm\":50000}" >/dev/null
u POST "/api/upkeep/assets/$AID/readings" -d "{\"date\":\"$(date -d '-1 month' +%F)\",\"km\":50000}" >/dev/null
check "due soon by mileage (800 km left)" "$(u POST "/api/upkeep/assets/$AID/readings" -d "{\"date\":\"$(date +%F)\",\"km\":64200}" | py 'print([t["due"]["status"] for t in d["tasks"] if t["title"]=="Vidange"][0], d["mileage"]["km"])')" "soon 64200"
EID=$(u POST "/api/upkeep/assets/$AID/events" -d "{\"date\":\"$(date +%F)\",\"task\":\"$TID\",\"cost\":7800,\"provider\":\"Garage\"}" | py 'print(d["events"][0]["id"])')
check "done: the reminder counts from the entry" "$(u GET "/api/upkeep/assets/$AID" | py 'print([t["due"]["status"] for t in d["tasks"] if t["id"]=="'"$TID"'"][0], d["costs"]["thisYear"])')" "ok 7800"

check "another account cannot read it" "$(k4 GET "/api/upkeep/assets/$AID" -o /dev/null -w '%{http_code}')" "404"
check "nor an administrator" "$(c GET "/api/upkeep/assets/$AID" -o /dev/null -w '%{http_code}')" "404"
check "nor add to it" "$(k4 POST "/api/upkeep/assets/$AID/events" -d '{"date":"2026-01-01","title":"x"}' -o /dev/null -w '%{http_code}')" "404"
check "nor list it" "$(k4 GET /api/upkeep | py 'print(len(d["assets"]))')" "0"
check "nor export it" "$(k4 GET "/api/upkeep/assets/$AID/export.csv" -o /dev/null -w '%{http_code}')" "404"

check "shared read only" "$(u PUT "/api/upkeep/assets/$AID/share" -d '{"users":["upkeepbob"]}' | py 'print(d["share"]["users"])')" "upkeepbob"
check "the other account reads it" "$(k4 GET "/api/upkeep/assets/$AID" | py 'print(d["name"], d["canEdit"])')" "Clio False"
check "read only: no change" "$(k4 POST "/api/upkeep/assets/$AID/readings" -d '{"date":"2026-02-01","km":51000}' -o /dev/null -w '%{http_code}')" "403"
check "unknown account refused" "$(u PUT "/api/upkeep/assets/$AID/share" -d '{"users":["nobody-here"]}' -o /dev/null -w '%{http_code}')" "400"
u PUT "/api/upkeep/assets/$AID/share" -d '{"users":["upkeepbob"],"edit":true}' >/dev/null
check "shared with editing: adds a mileage" "$(k4 POST "/api/upkeep/assets/$AID/readings" -d "{\"date\":\"$(date -d '-10 days' +%F)\",\"km\":60000}" | py 'print(len(d["readings"]))')" "3"
check "but cannot delete it" "$(k4 DELETE "/api/upkeep/assets/$AID" -o /dev/null -w '%{http_code}')" "403"

printf '<html><script>alert(1)</script>' > "$TMP/upkeep.html"
FID=$(curl -s -b "$J2" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/octet-stream' --data-binary @"$TMP/upkeep.html" "$B/api/upkeep/assets/$AID/files?name=page.html&event=$EID" | py 'print(d["id"])')
check "invoice stored" "${#FID}" "16"
check "HTML file is downloaded, never shown" "$(curl -s -b "$J2" -D - -o /dev/null "$B/api/upkeep/assets/$AID/files/$FID" | tr -d '\r' | grep -iE '^(content-type|content-disposition):' | tr '\n' ' ')" "application/octet-stream"
u POST "/api/upkeep/assets/$AID/events" -d '{"date":"2026-02-01","title":"=HYPERLINK(\"x\")"}' >/dev/null
check "CSV export without formulas" "$(u GET "/api/upkeep/assets/$AID/export.csv?lang=fr" | grep -c "'=HYPERLINK")" "1"

u PUT "/api/upkeep/assets/$AID/share" -d '{}' >/dev/null
check "made private again" "$(k4 GET "/api/upkeep/assets/$AID/files/$FID" -o /dev/null -w '%{http_code}')" "404"
check "data folder readable by root only" "$(vm 'sudo stat -c %a /var/lib/strata/upkeep')" "700"

check "turned off by the administrator" "$(c PUT /api/upkeep/settings -d '{"off":true}' | py 'print(d["off"])')" "True"
check "the app refuses its API" "$(u GET /api/upkeep -o /dev/null -w '%{http_code}')" "403"
check "listed as off in the menus" "$(u GET /api/ui | py 'print(d["appsOff"])')" "upkeep"
c PUT /api/upkeep/settings -d '{"off":false}' >/dev/null
check "a user cannot change the settings" "$(u PUT /api/upkeep/settings -d '{"off":true}' -o /dev/null -w '%{http_code}')" "403"

check "deleted by its owner" "$(u DELETE "/api/upkeep/assets/$AID" -o /dev/null -w '%{http_code}')" "200"
c DELETE /api/users/upkeepbob >/dev/null
rm -f "$J4" "$TMP/upkeep.html"
