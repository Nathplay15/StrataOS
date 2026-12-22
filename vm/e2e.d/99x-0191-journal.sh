# shellcheck shell=bash
# 0.19.1: the Journal app ("Journal et souvenirs"). An entry is private to its
# author (another account, an administrator included, gets 404), shared read
# only with people or groups; its photos are paths of Photos that the author
# can read, served to the readers through the entry only. Uses the photos of
# 015-photos (main/Photos/holidays, and tank/media closed to the user).
section "Journal app (private, shared, photos, on this day, places)"
J4=$(mktemp)
j4() { local m=$1 p=$2; shift 2; curl -s -b "$J4" -c "$J4" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
c POST /api/users -d '{"username":"journalbob","password":"Journal-Bob-Pass-1","role":"user","groups":[]}' >/dev/null
j4 POST /api/login -d '{"username":"journalbob","password":"Journal-Bob-Pass-1"}' >/dev/null
PH=/srv/strata/main/Photos/holidays/img2.jpg
DAY=$(date -d '1 year ago' +%F)

check "a photo the author cannot read is refused" "$(u POST /api/journal/entries -d "{\"title\":\"x\",\"day\":\"$DAY\",\"photos\":[\"/srv/strata/tank/media/photos/secret.png\"]}" -o /dev/null -w '%{http_code}')" "404"
check "an empty memory is refused" "$(u POST /api/journal/entries -d "{\"day\":\"$DAY\"}" -o /dev/null -w '%{http_code}')" "400"
JID=$(u POST /api/journal/entries -d "{\"title\":\"Plage\",\"text\":\"<b>Belle</b> journée\",\"day\":\"$DAY\",\"place\":{\"name\":\"Biarritz\",\"geo\":true,\"lat\":43.48,\"lon\":-1.56},\"photos\":[\"$PH\"]}" | py 'print(d["id"])')
check "memory created" "${#JID}" "16"
check "its photo is shown" "$(u GET "/api/journal/entries/$JID" | py 'print(d["photoCount"], d["mine"], d["text"])')" "1 True <b>Belle</b> journée"
check "another account cannot read it" "$(j4 GET "/api/journal/entries/$JID" -o /dev/null -w '%{http_code}')" "404"
check "nor an administrator" "$(c GET "/api/journal/entries/$JID" -o /dev/null -w '%{http_code}')" "404"
check "nor its photo" "$(j4 GET "/api/journal/entries/$JID/photo?path=$PH" -o /dev/null -w '%{http_code}')" "404"
check "nor list it" "$(j4 GET /api/journal/entries | py 'print(len(d["entries"]))')" "0"

check "unknown account refused" "$(u PUT "/api/journal/entries/$JID/share" -d '{"users":["nobody-here"]}' -o /dev/null -w '%{http_code}')" "400"
check "shared with an account" "$(u PUT "/api/journal/entries/$JID/share" -d '{"users":["journalbob"]}' | py 'print(d["share"]["users"])')" "journalbob"
check "the reader sees it, not its sharing" "$(j4 GET "/api/journal/entries/$JID" | py 'print(d["title"], d["mine"], d.get("share"))')" "Plage False None"
check "the reader gets its photo" "$(j4 GET "/api/journal/entries/$JID/photo?path=$PH" -o /dev/null -w '%{http_code} %{content_type}')" "200 image/jpeg"
check "but no other photo through it" "$(j4 GET "/api/journal/entries/$JID/photo?path=/srv/strata/main/Photos/holidays/img1.jpg" -o /dev/null -w '%{http_code}')" "404"
check "read only: no change" "$(j4 PUT "/api/journal/entries/$JID" -d "{\"title\":\"x\",\"day\":\"$DAY\"}" -o /dev/null -w '%{http_code}')" "403"
check "read only: no delete" "$(j4 DELETE "/api/journal/entries/$JID" -o /dev/null -w '%{http_code}')" "403"
check "search ignores case and accents" "$(u GET '/api/journal/entries?q=JOURNEE' | py 'print(len(d["entries"]))')" "1"
check "one year ago today" "$(u GET /api/journal/onthisday | py 'print([e["yearsAgo"] for e in d["entries"]])')" "[1]"
check "offline town search" "$(u GET '/api/journal/places?q=biarr' | py 'print(d[0]["city"], d[0]["country"])')" "Biarritz FR"
check "town of a position" "$(u GET '/api/journal/places?lat=48.85&lon=2.35' | py 'print(d[0]["country"])')" "FR"
check "the book gets whole entries" "$(u GET "/api/journal/entries?full=1&who=mine&from=$DAY&to=$DAY" | py 'print(len(d["entries"]), d["entries"][0].get("cut", False))')" "1 False"

u PUT "/api/journal/entries/$JID/share" -d '{}' >/dev/null
check "made private again" "$(j4 GET "/api/journal/entries/$JID/photo?path=$PH" -o /dev/null -w '%{http_code}')" "404"
check "data folder readable by root only" "$(vm 'sudo stat -c %a /var/lib/strata/journal')" "700"

check "turned off by the administrator" "$(c PUT /api/journal/settings -d '{"off":true}' | py 'print(d["off"])')" "True"
check "the app refuses its API" "$(u GET /api/journal/entries -o /dev/null -w '%{http_code}')" "403"
check "listed as off in the menus" "$(u GET /api/ui | py 'print(d["appsOff"])')" "journal"
c PUT /api/journal/settings -d '{"off":false}' >/dev/null
check "a user cannot change the settings" "$(u PUT /api/journal/settings -d '{"off":true}' -o /dev/null -w '%{http_code}')" "403"

check "deleted by its author" "$(u DELETE "/api/journal/entries/$JID" -o /dev/null -w '%{http_code}')" "200"
check "photo kept in Photos" "$(u GET /api/photos | py "print(any(i['path']=='$PH' for i in d['items']))")" "True"
c DELETE /api/users/journalbob >/dev/null
rm -f "$J4"
