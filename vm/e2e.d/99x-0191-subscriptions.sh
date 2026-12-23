# shellcheck shell=bash
# Subscriptions (0.19.1): the family's subscriptions with their price and
# period, the totals per month and per year, the next renewal, private to
# their owner (another account and an administrator get "not found"), shared
# read only then with editing, cancelled (no longer counted), the CSV export,
# and the app turned off by an administrator (hidden, API refused).
section "Subscriptions: costs, renewals, sharing, export"

SJ=$TMP/js
c POST /api/users -d '{"username":"e2esubs","password":"Subs-Pass-2026","role":"user"}' >/dev/null
curl -s -c "$SJ" -b "$SJ" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B/api/login" -d '{"username":"e2esubs","password":"Subs-Pass-2026"}' >/dev/null
s3() { local m=$1 p=$2; shift 2; curl -s -b "$SJ" -c "$SJ" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }

REN=$(vm "date -d '+10 days' +%F")  # the NAS's day
SI=$(u POST /api/subscriptions -d "{\"name\":\"Streaming e2e\",\"category\":\"video\",\"price\":1399,\"currency\":\"EUR\",\"period\":\"month\",\"renewal\":\"$REN\",\"paidWith\":\"E2E-CARD-77\"}" | py 'print(d.get("id",""))')
check "subscription added" "$(printf %s "$SI" | wc -c)" "16"
check "next renewal and costs" "$(u GET "/api/subscriptions/$SI" | py 'print(d["daysToRenewal"], d["monthly"], d["yearly"], d["mine"])')" "10 1399 16788 True"
check "a subscription needs a name" "$(u POST /api/subscriptions -d '{"name":""}')" "give the subscription a name"
check "no script as its web page" "$(u POST /api/subscriptions -d '{"name":"x","url":"javascript:alert(1)"}')" "invalid web address"
YI=$(u POST /api/subscriptions -d '{"name":"Assurance e2e","category":"insurance","price":36000,"period":"year"}' | py 'print(d["id"])')
check "totals per month and per year" "$(u GET /api/subscriptions | py 't=[x for x in d["totals"] if x["currency"]=="EUR"][0]; print(t["monthly"] >= 4399, t["yearly"] >= 52788)')" "True True"

# Private: neither another account nor an administrator sees it.
check "another account: not found" "$(s3 GET "/api/subscriptions/$SI" -o /dev/null -w '%{http_code}')" "404"
check "an administrator: not found" "$(c GET "/api/subscriptions/$SI" -o /dev/null -w '%{http_code}')" "404"
check "nor in their list or export" "$(s3 GET /api/subscriptions | py 'print(len(d["items"]), len(d["totals"]))'; s3 GET /api/subscriptions/export.csv | grep -c E2E-CARD-77)" "0 0
0"

# Shared read only, then with editing.
check "shared with an account" "$(u PUT "/api/subscriptions/$SI/share" -d '{"users":["e2esubs"]}' | py 'print(d["shared"])')" "True"
check "they see it, read only" "$(s3 GET "/api/subscriptions/$SI" | py 'print(d["canEdit"], d["share"]["users"])')" "False []"
check "they cannot change it" "$(s3 PUT "/api/subscriptions/$SI" -d '{"price":1}' -o /dev/null -w '%{http_code}')" "403"
u PUT "/api/subscriptions/$SI/share" -d '{"users":["e2esubs"],"edit":true}' >/dev/null
check "with editing they change it" "$(s3 PUT "/api/subscriptions/$SI" -d '{"price":1799}' | py 'print(d["price"], d["updatedBy"])')" "1799 e2esubs"
check "but not delete it" "$(s3 DELETE "/api/subscriptions/$SI" -o /dev/null -w '%{http_code}')" "403"

# Cancelled yesterday: ended, no longer counted.
YEST=$(vm "date -d '-1 day' +%F")
check "cancelled" "$(u PUT "/api/subscriptions/$YI" -d "{\"ends\":\"$YEST\"}" | py 'print(d["active"], repr(d["nextRenewal"]))')" "False ''"

# Spreadsheet.
check "spreadsheet with the price and costs" "$(u GET /api/subscriptions/export.csv | grep E2E-CARD-77 | cut -d, -f3,4,6,7)" "17.99,EUR,17.99,215.88"

# Turned off by an administrator: out of the menus, API refused; back on.
c PUT /api/subscriptions/settings -d '{"off":true}' >/dev/null
check "app off: in appsOff" "$(u GET /api/ui | py 'print("subscriptions" in (d.get("appsOff") or []))')" "True"
check "app off: API refused" "$(u GET /api/subscriptions -o /dev/null -w '%{http_code}')" "403"
check "settings for administrators only" "$(u PUT /api/subscriptions/settings -d '{"off":false}' -o /dev/null -w '%{http_code}')" "403"
c PUT /api/subscriptions/settings -d '{"off":false}' >/dev/null
check "app on again" "$(u GET /api/subscriptions | py 'print(len(d["items"]) >= 2)')" "True"

# Clean up: the owner deletes; the account goes.
check "owner deletes" "$(u DELETE "/api/subscriptions/$SI" -o /dev/null -w '%{http_code}'; u DELETE "/api/subscriptions/$YI" -o /dev/null -w ' %{http_code}')" "200 200"
check "gone for the share too" "$(s3 GET "/api/subscriptions/$SI" -o /dev/null -w '%{http_code}')" "404"
c DELETE /api/users/e2esubs >/dev/null
