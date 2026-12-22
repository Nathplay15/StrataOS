# shellcheck shell=bash
# 0.19.1: the Budget app. A budget is private to its owner (another
# account, an administrator included, gets 404), shared read only or with
# changes; a French bank CSV (Windows-1252, debit/credit columns, lines
# before the header) is previewed, imported, classified by the rules and
# not added twice; an import can be undone; a manual category is kept and
# remembered as a rule. Turned off, the app refuses its API.
section "Budget app (private, shared, CSV/OFX import, rules)"
J4=$(mktemp)
b4() { local m=$1 p=$2; shift 2; curl -s -b "$J4" -c "$J4" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
c POST /api/users -d '{"username":"budgetbob","password":"Budget-Bob-Pass-1","role":"user","groups":[]}' >/dev/null
b4 POST /api/login -d '{"username":"budgetbob","password":"Budget-Bob-Pass-1"}' >/dev/null

BUD=$(u POST /api/budget -d '{"name":"Maison","defaults":true,"names":{"energy":"Énergie","account":"Compte joint"}}')
BID=$(printf '%s' "$BUD" | py 'print(d["id"])')
ACC=$(printf '%s' "$BUD" | py 'print(d["accountList"][0]["id"])')
check "budget created with its account" "$(printf '%s' "$BUD" | py 'print(len(d["id"]), d["accountList"][0]["name"], d["currency"])')" "16 Compte joint EUR"
check "another account cannot read it" "$(b4 GET "/api/budget/$BID" -o /dev/null -w '%{http_code}')" "404"
check "nor an administrator" "$(c GET "/api/budget/$BID/month" -o /dev/null -w '%{http_code}')" "404"
check "nor list it" "$(b4 GET /api/budget | py 'print(len(d["budgets"]))')" "0"

# A Crédit Agricole-like statement in Windows-1252.
printf 'Compte de D\xe9p\xf4t;\n\nDate;Libell\xe9;D\xe9bit euros;Cr\xe9dit euros;\n04/12/2026;PRLV SEPA EDF CLIENTS;82,10;;\n03/12/2026;VIR SALAIRE ACME;;2 100,00;\n02/12/2026;CB INCONNU 01/12;12,00;;\n' > "$TMP/releve.csv"
DATA=$(base64 -w0 "$TMP/releve.csv")
check "preview reads the file, adds nothing" "$(u POST "/api/budget/$BID/import" -d "{\"account\":\"$ACC\",\"name\":\"releve.csv\",\"data\":\"$DATA\",\"preview\":true}" | py 'print(d["format"], d["new"], d["sample"][0]["category"], d["columns"][1])')" "csv 3 Énergie Libellé"
check "imported and classified" "$(u POST "/api/budget/$BID/import" -d "{\"account\":\"$ACC\",\"name\":\"releve.csv\",\"data\":\"$DATA\"}" | py 'print(d["import"]["added"], d["classified"])')" "3 2"
check "same file again: nothing new" "$(u POST "/api/budget/$BID/import" -d "{\"account\":\"$ACC\",\"data\":\"$DATA\"}" | py 'print(d["import"]["added"], d["import"]["skipped"])')" "0 3"
check "the month adds up" "$(u GET "/api/budget/$BID/month?m=2026-12" | py 'v=d["view"]; print(v["income"], v["expense"], v["toClassify"], len(d["history"]))')" "210000 9410 1 12"
check "balance of the account" "$(u GET "/api/budget/$BID" | py 'print(d["accountList"][0]["balance"])')" "200590"

OFX=$(printf 'OFXHEADER:100\n\n<OFX><BANKTRANLIST><STMTTRN><TRNTYPE>DEBIT<DTPOSTED>20261205<TRNAMT>-13.49<FITID>N1<NAME>NETFLIX.COM</STMTTRN></BANKTRANLIST></OFX>\n' | base64 -w0)
check "OFX statement" "$(u POST "/api/budget/$BID/import" -d "{\"account\":\"$ACC\",\"name\":\"x.ofx\",\"data\":\"$OFX\"}" | py 'print(d["import"]["format"], d["import"]["added"])')" "ofx 1"
check "OFX again: skipped by the bank's id" "$(u POST "/api/budget/$BID/import" -d "{\"account\":\"$ACC\",\"data\":\"$OFX\"}" | py 'print(d["import"]["added"])')" "0"
IMP=$(u GET "/api/budget/$BID" | py 'print(d["imports"][0]["id"])')
check "an import is undone" "$(u DELETE "/api/budget/$BID/imports/$IMP" | py 'print(d["tx"])')" "3"

TX=$(u GET "/api/budget/$BID/month?m=2026-12" | py 'print([t["id"] for t in d["view"]["tx"] if t["label"].startswith("CB INCONNU")][0])')
OTHER=$(u GET "/api/budget/$BID" | py 'print([c["id"] for c in d["categories"] if c.get("key")=="other"][0])')
check "classified and remembered as a rule" "$(u PUT "/api/budget/$BID/tx/$TX/category" -d "{\"category\":\"$OTHER\",\"remember\":\"INCONNU\"}" | py 'print(d["rules"][0]["match"])')" "INCONNU"
u POST "/api/budget/$BID/rules/apply" >/dev/null
check "a manual category stays" "$(u GET "/api/budget/$BID/month?m=2026-12" | py "print([t.get('auto', False) for t in d['view']['tx'] if t['id']=='$TX'][0])")" "False"

check "shared read only" "$(u PUT "/api/budget/$BID/share" -d '{"users":["budgetbob"]}' | py 'print(d["share"]["users"])')" "budgetbob"
check "the other account reads it" "$(b4 GET "/api/budget/$BID" | py 'print(d["name"], d["canEdit"], d["mine"])')" "Maison False False"
check "read only: no import" "$(b4 POST "/api/budget/$BID/import" -d "{\"account\":\"$ACC\",\"data\":\"$DATA\"}" -o /dev/null -w '%{http_code}')" "403"
check "read only: no share" "$(b4 PUT "/api/budget/$BID/share" -d '{"users":[]}' -o /dev/null -w '%{http_code}')" "403"
u PUT "/api/budget/$BID/share" -d '{"users":["budgetbob"],"edit":true}' >/dev/null
check "with changes: adds a transaction" "$(b4 POST "/api/budget/$BID/tx" -d "{\"account\":\"$ACC\",\"date\":\"2026-12-10\",\"amount\":-450,\"label\":\"CB BOULANGERIE\"}" | py 'print(d["tx"])')" "4"
check "but cannot delete the budget" "$(b4 DELETE "/api/budget/$BID" -o /dev/null -w '%{http_code}')" "403"
check "unknown account refused" "$(u PUT "/api/budget/$BID/share" -d '{"users":["nobody-here"]}' -o /dev/null -w '%{http_code}')" "400"
check "a text that is no statement" "$(u POST "/api/budget/$BID/import" -d "{\"account\":\"$ACC\",\"data\":\"$(printf 'bonjour' | base64 -w0)\"}" -o /dev/null -w '%{http_code}')" "400"
check "data folder readable by root only" "$(vm 'sudo stat -c %a /var/lib/strata/budget')" "700"

check "turned off by the administrator" "$(c PUT /api/budget/settings -d '{"off":true}' | py 'print(d["off"])')" "True"
check "the app refuses its API" "$(u GET /api/budget -o /dev/null -w '%{http_code}')" "403"
check "listed as off in the menus" "$(u GET /api/ui | py 'print(d["appsOff"])')" "budget"
c PUT /api/budget/settings -d '{"off":false}' >/dev/null
check "a user cannot change the settings" "$(u PUT /api/budget/settings -d '{"off":true}' -o /dev/null -w '%{http_code}')" "403"

check "deleted by its owner" "$(u DELETE "/api/budget/$BID" -o /dev/null -w '%{http_code}')" "200"
c DELETE /api/users/budgetbob >/dev/null
rm -f "$J4" "$TMP/releve.csv"
