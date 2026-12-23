# shellcheck shell=bash
# 0.19.1: the Parcels app. A pasted number is cleaned and its carrier
# recognised; a parcel is private to its owner (another account, an
# administrator included, gets 404), shared read only, given a status by
# hand with a link to the carrier's page, archived and deleted. The checks
# with the carriers are turned off for the whole section (no request leaves
# the test VM): the Chronopost fetcher, the backoff and the delivery
# notifications are covered by the Go tests (parcels and api TestParcels*).
section "Parcels app (carrier detection, private, shared, manual status, archive)"
J5=$(mktemp)
p5() { local m=$1 p=$2; shift 2; curl -s -b "$J5" -c "$J5" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
c PUT /api/parcels/settings -d '{"off":false,"noFetch":true}' >/dev/null
c POST /api/users -d '{"username":"parcelbob","password":"Parcel-Bob-Pass-1","role":"user","groups":[]}' >/dev/null
p5 POST /api/login -d '{"username":"parcelbob","password":"Parcel-Bob-Pass-1"}' >/dev/null

check "number cleaned, carrier recognised" "$(u GET '/api/parcels/detect?number=xs%201234-5678.5fr' | py 'print(d["number"], d["carriers"][0])')" "XS123456785FR chronopost"
check "Colissimo recognised" "$(u GET '/api/parcels/detect?number=6A12345678901' | py 'print(d["carriers"][0])')" "laposte"
check "not a number" "$(u POST /api/parcels -d '{"number":"<b>x</b>"}' -o /dev/null -w '%{http_code}')" "400"
check "a tracking page must be https" "$(u POST /api/parcels -d '{"number":"ABC123456","carrier":"other","link":"javascript:alert(1)"}' -o /dev/null -w '%{http_code}')" "400"

PID=$(u POST /api/parcels -d '{"number":"6A 1234 5678 901","label":"Livre <i>","carrier":"laposte"}' | py 'print(d["id"])')
check "parcel added" "${#PID}" "16"
check "link to the carrier's page, not checked by the NAS" "$(u GET "/api/parcels/$PID" | py 'print(d["link"], d["auto"], d["status"], d["label"])')" "https://www.laposte.fr/outils/suivre-vos-envois?code=6A12345678901 False unknown Livre <i>"
check "the same number twice is refused" "$(u POST /api/parcels -d '{"number":"6A12345678901"}' -o /dev/null -w '%{http_code}')" "409"
check "checks off: a Chronopost parcel is not asked either" "$(u POST /api/parcels -d '{"number":"XS123456785FR","label":"Cadeau"}' | py 'print(d["carrier"], d["auto"])')" "chronopost False"
check "another account cannot read it" "$(p5 GET "/api/parcels/$PID" -o /dev/null -w '%{http_code}')" "404"
check "nor an administrator" "$(c GET "/api/parcels/$PID" -o /dev/null -w '%{http_code}')" "404"
check "nor change its status" "$(p5 PUT "/api/parcels/$PID/status" -d '{"status":"delivered"}' -o /dev/null -w '%{http_code}')" "404"
check "nor list it" "$(p5 GET /api/parcels | py 'print(len(d["parcels"]))')" "0"

check "unknown account refused" "$(u PUT "/api/parcels/$PID" -d '{"number":"6A12345678901","carrier":"laposte","label":"Livre","share":{"users":["nobody-here"]}}' -o /dev/null -w '%{http_code}')" "400"
check "shared read only" "$(u PUT "/api/parcels/$PID" -d '{"number":"6A12345678901","carrier":"laposte","label":"Livre","share":{"users":["parcelbob"]}}' | py 'print(d["share"]["users"])')" "parcelbob"
check "the other account follows it" "$(p5 GET /api/parcels | py 'print(len(d["parcels"]), d["parcels"][0]["mine"], "share" in d["parcels"][0])')" "1 False False"
check "read only: no status change" "$(p5 PUT "/api/parcels/$PID/status" -d '{"status":"delivered"}' -o /dev/null -w '%{http_code}')" "403"
check "read only: no delete" "$(p5 DELETE "/api/parcels/$PID" -o /dev/null -w '%{http_code}')" "403"

check "status set by hand" "$(u PUT "/api/parcels/$PID/status" -d '{"status":"pickup","note":"Bureau de poste"}' | py 'print(d["status"], d["manual"], d["note"])')" "pickup True Bureau de poste"
check "unknown status refused" "$(u PUT "/api/parcels/$PID/status" -d '{"status":"lost"}' -o /dev/null -w '%{http_code}')" "400"
check "the other account sees the new status" "$(p5 GET "/api/parcels/$PID" | py 'print(d["status"])')" "pickup"
check "no automatic check for La Poste" "$(u POST "/api/parcels/$PID/refresh" -d '{}' -o /dev/null -w '%{http_code}')" "400"
check "delivered" "$(u PUT "/api/parcels/$PID/status" -d '{"status":"delivered"}' | py 'print(d["status"], "delivered" in d)')" "delivered True"
check "archived" "$(u PUT "/api/parcels/$PID" -d '{"number":"6A12345678901","carrier":"laposte","label":"Livre","archived":true}' | py 'print(d["archived"])')" "True"
check "in the archived list only" "$(u GET '/api/parcels?archived=1' | py 'print(len(d["parcels"]), d["archived"])')" "1 1"
check "data folder readable by root only" "$(vm 'sudo stat -c %a /var/lib/strata/parcels')" "700"

check "turned off by the administrator" "$(c PUT /api/parcels/settings -d '{"off":true,"noFetch":true}' | py 'print(d["off"])')" "True"
check "the app refuses its API" "$(u GET /api/parcels -o /dev/null -w '%{http_code}')" "403"
check "listed as off in the menus" "$(u GET /api/ui | py 'print("parcels" in d["appsOff"])')" "True"
c PUT /api/parcels/settings -d '{"off":false,"noFetch":true}' >/dev/null
check "a user cannot change the settings" "$(u PUT /api/parcels/settings -d '{"off":true}' -o /dev/null -w '%{http_code}')" "403"

for id in $(u GET /api/parcels | py 'print(" ".join(p["id"] for p in d["parcels"] if p["mine"]))') "$PID"; do
  u DELETE "/api/parcels/$id" >/dev/null
done
check "deleted by its owner" "$(u GET "/api/parcels/$PID" -o /dev/null -w '%{http_code}')" "404"
c PUT /api/parcels/settings -d '{"off":false,"noFetch":false}' >/dev/null
c DELETE /api/users/parcelbob >/dev/null
rm -f "$J5"
