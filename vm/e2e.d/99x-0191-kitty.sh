# shellcheck shell=bash
# 0.19.1: the Kitty app (shared expenses). A kitty is private to its owner
# (another account, an administrator included, gets 404 on every route),
# shared read only, or joined as a participant linked to an account (who
# then adds expenses). Expenses split equally, by parts or by amounts, in
# another currency with a manual rate; the balances and the fewest
# transfers to settle; a repayment settles. Turned off, the app refuses its API.
section "Kitty app (shared expenses, balances, fewest transfers)"
J4=$(mktemp)
k4() { local m=$1 p=$2; shift 2; curl -s -b "$J4" -c "$J4" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
c POST /api/users -d '{"username":"kittybob","password":"Kitty-Bob-Pass-1","role":"user","groups":[]}' >/dev/null
k4 POST /api/login -d '{"username":"kittybob","password":"Kitty-Bob-Pass-1"}' >/dev/null

KID=$(u POST /api/kitty -d '{"name":"Vacances","currency":"EUR","members":[{"name":"Chloé"},{"name":"Bob"}]}' | py 'print(d["id"])')
check "kitty created" "${#KID}" "16"
# Participants: the owner (m1), Chloé (m2), Bob (m3).
check "the owner takes part" "$(u GET "/api/kitty/$KID" | py 'print(len(d["members"]), d["me"], d["mine"])')" "3 m1 True"
check "another account cannot read it" "$(k4 GET "/api/kitty/$KID" -o /dev/null -w '%{http_code}')" "404"
check "nor an administrator" "$(c GET "/api/kitty/$KID" -o /dev/null -w '%{http_code}')" "404"
check "nor add to it" "$(k4 POST "/api/kitty/$KID/expenses" -d '{}' -o /dev/null -w '%{http_code}')" "404"
check "nor list it" "$(k4 GET /api/kitty | py 'print(len(d["groups"]))')" "0"

# 90 € paid by the owner for the three of them.
u POST "/api/kitty/$KID/expenses" -d '{"title":"Courses","date":"2026-07-01","paidBy":"m1","amount":9000,"for":[{"member":"m1"},{"member":"m2"},{"member":"m3"}]}' >/dev/null
check "a currency without a rate is refused" "$(u POST "/api/kitty/$KID/expenses" -d '{"title":"Boat","date":"2026-07-02","paidBy":"m3","amount":10000,"currency":"USD","for":[{"member":"m3"}]}' -o /dev/null -w '%{http_code}')" "400"
u PUT "/api/kitty/$KID" -d '{"rates":{"USD":0.9}}' >/dev/null
# 100 USD (= 90 €) paid by Bob: 2 parts for him, 1 for Chloé.
check "an expense in dollars, by parts" "$(u POST "/api/kitty/$KID/expenses" -d '{"title":"Boat","date":"2026-07-02","paidBy":"m3","amount":10000,"currency":"USD","split":"shares","for":[{"member":"m3","value":2},{"member":"m2","value":1}]}' | py 'print([e["base"] for e in d["expenses"] if e["title"]=="Boat"][0])')" "9000"
# 30 € paid by Chloé: 10 for the owner, 20 for herself.
check "amounts that do not add up are refused" "$(u POST "/api/kitty/$KID/expenses" -d '{"title":"Museum","date":"2026-07-03","paidBy":"m2","amount":3000,"split":"amounts","for":[{"member":"m1","value":1000},{"member":"m2","value":1000}]}' -o /dev/null -w '%{http_code}')" "400"
u POST "/api/kitty/$KID/expenses" -d '{"title":"Museum","date":"2026-07-03","paidBy":"m2","amount":3000,"split":"amounts","for":[{"member":"m1","value":1000},{"member":"m2","value":2000}]}' >/dev/null
# Owner: paid 90, owes 30+10 → +50; Bob: paid 90, owes 30+60 → 0; Chloé: paid 30, owes 30+30+20 → -50.
check "balances" "$(u GET "/api/kitty/$KID" | py 'print(" ".join("%s:%d" % (b["member"], b["balance"]) for b in d["balances"]), d["total"])')" "m1:5000 m2:-5000 m3:0 21000"
check "one transfer settles everything" "$(u GET "/api/kitty/$KID" | py 'print(d["settle"])')" "'from': 'm2', 'to': 'm1', 'amount': 5000"

check "shared read only" "$(u PUT "/api/kitty/$KID/share" -d '{"users":["kittybob"]}' | py 'print(d["share"]["users"])')" "kittybob"
check "the other account reads it" "$(k4 GET "/api/kitty/$KID" | py 'print(d["name"], d["canEdit"])')" "Vacances False"
check "read only: no expense" "$(k4 POST "/api/kitty/$KID/expenses" -d '{"title":"x","date":"2026-07-04","paidBy":"m3","amount":100,"for":[{"member":"m3"}]}' -o /dev/null -w '%{http_code}')" "403"
check "not the owner: no sharing" "$(k4 PUT "/api/kitty/$KID/share" -d '{}' -o /dev/null -w '%{http_code}')" "403"
check "unknown account refused" "$(u PUT "/api/kitty/$KID/share" -d '{"users":["nobody-here"]}' -o /dev/null -w '%{http_code}')" "400"
u PUT "/api/kitty/$KID/share" -d '{}' >/dev/null
# Bob is linked to his account: he sees the kitty and adds expenses.
check "a participant linked to an account" "$(u PUT "/api/kitty/$KID/members/m3" -d '{"name":"Bob","user":"kittybob"}' | py 'print([m["user"] for m in d["members"] if m["id"]=="m3"][0])')" "kittybob"
check "the participant adds an expense" "$(k4 POST "/api/kitty/$KID/expenses" -d '{"title":"Glaces","date":"2026-07-04","paidBy":"m3","amount":600,"for":[{"member":"m3"},{"member":"m1"}]}' | py 'print(d["me"], d["myBalance"], d["canEdit"])')" "m3 300 True"
check "but cannot delete the kitty" "$(k4 DELETE "/api/kitty/$KID" -o /dev/null -w '%{http_code}')" "403"

# Chloé pays back what she owes; the ice creams leave the owner owing Bob 3 €.
EID=$(u POST "/api/kitty/$KID/expenses" -d '{"kind":"transfer","date":"2026-07-05","paidBy":"m2","amount":5000,"for":[{"member":"m1"}]}' | py 'print([e["id"] for e in d["expenses"] if e["kind"]=="transfer"][0])')
check "repayment recorded" "$(u GET "/api/kitty/$KID" | py 'print(d["settle"], d["total"])')" "'from': 'm1', 'to': 'm3', 'amount': 300}] 21600"
check "a repayment deleted" "$(u DELETE "/api/kitty/$KID/expenses/$EID" | py 'print(len(d["settle"]))')" "2"
check "a participant with expenses stays" "$(u DELETE "/api/kitty/$KID/members/m2" -o /dev/null -w '%{http_code}')" "400"
check "closed: read only" "$(u PUT "/api/kitty/$KID/closed" -d '{"closed":true}' | py 'print(d["closed"], d["canEdit"])')" "True False"
check "no expense while closed" "$(u POST "/api/kitty/$KID/expenses" -d '{"title":"x","date":"2026-07-04","paidBy":"m1","amount":100,"for":[{"member":"m1"}]}' -o /dev/null -w '%{http_code}')" "400"
u PUT "/api/kitty/$KID/closed" -d '{"closed":false}' >/dev/null
check "data folder readable by root only" "$(vm 'sudo stat -c %a /var/lib/strata/kitty')" "700"

check "turned off by the administrator" "$(c PUT /api/kitty/settings -d '{"off":true}' | py 'print(d["off"])')" "True"
check "the app refuses its API" "$(u GET /api/kitty -o /dev/null -w '%{http_code}')" "403"
check "listed as off in the menus" "$(u GET /api/ui | py 'print(d["appsOff"])')" "kitty"
c PUT /api/kitty/settings -d '{"off":false}' >/dev/null
check "a user cannot change the settings" "$(u PUT /api/kitty/settings -d '{"off":true}' -o /dev/null -w '%{http_code}')" "403"

# The account of a participant deleted: the kitty stays with its owner, the name kept.
c DELETE /api/users/kittybob >/dev/null
check "a deleted account leaves its name" "$(u GET "/api/kitty/$KID" | py 'print([(m["name"], m.get("user","")) for m in d["members"] if m["id"]=="m3"][0])')" "('Bob', '')"
check "deleted by its owner" "$(u DELETE "/api/kitty/$KID" -o /dev/null -w '%{http_code}')" "200"
rm -f "$J4"
