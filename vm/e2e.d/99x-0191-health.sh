# shellcheck shell=bash
# Health record (0.19.1): the family health booklet. A child's record with
# an allergy, a vaccine and a scan, private to the parent who made it
# (another account and an administrator get "not found" on every route),
# shown to the other parent as a manager, the child's own account read
# only, the record given to the grown-up child, and the app turned off by an
# administrator (hidden from the menus, API refused).
section "Health record: private records, managers, scans"

HJ=$TMP/jh
c POST /api/users -d '{"username":"e2ehealth","password":"Health-Pass-2026","role":"user"}' >/dev/null
curl -s -c "$HJ" -b "$HJ" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B/api/login" -d '{"username":"e2ehealth","password":"Health-Pass-2026"}' >/dev/null
h3() { local m=$1 p=$2; shift 2; curl -s -b "$HJ" -c "$HJ" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
# Raw upload as alice (u's cookie jar) or as the other account.
hup() { curl -s -b "$J2" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/octet-stream' --data-binary "@$2" "$B$1"; }
hup3() { curl -s -b "$HJ" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/octet-stream' --data-binary "@$2" "$B$1"; }

HR=$(u POST /api/healthbook -d '{"name":"Léa e2e","birth":"2019-05-04","bloodType":"a+"}' | py 'print(d.get("id",""))')
check "record created" "$(printf %s "$HR" | wc -c)" "16"
check "private to its owner" "$(u GET "/api/healthbook/$HR" | py 'print(d["mine"], d["shared"], d["bloodType"])')" "True False A+"
check "a record needs a name" "$(u POST /api/healthbook -d '{"name":" "}')" "give the name of the person"
HA=$(u POST "/api/healthbook/$HR/entries" -d '{"kind":"allergy","title":"Arachides","severity":"severe"}' | py 'print(d.get("id",""))')
check "allergy added" "$(printf %s "$HA" | wc -c)" "16"
DUE=$(vm "date -d '+10 days' +%F")  # the NAS's day
HV=$(u POST "/api/healthbook/$HR/entries" -d "{\"kind\":\"vaccine\",\"title\":\"ROR e2e\",\"date\":\"2020-06-01\",\"due\":\"$DUE\",\"lot\":\"E2E-LOT-77\"}" | py 'print(d.get("id",""))')
check "vaccine with its next booster" "$(u GET "/api/healthbook/$HR" | py 'print([e["due"] for e in d["entries"] if e["kind"]=="vaccine"][0])')" "$DUE"
check "an appointment needs a day" "$(u POST "/api/healthbook/$HR/entries" -d '{"kind":"appointment","title":"Pédiatre"}')" "give the day of the appointment"
check "unknown kind refused" "$(u POST "/api/healthbook/$HR/entries" -d '{"kind":"surgery","title":"x"}' -o /dev/null -w '%{http_code}')" "400"
printf '%%PDF-1.4\n%%%%EOF\n' >"$TMP/h.pdf"
printf '<html><script>alert(1)</script>' >"$TMP/h.html"
HF=$(hup "/api/healthbook/$HR/files?entry=$HV&name=carnet.pdf" "$TMP/h.pdf" | py 'print(d.get("id",""))')
check "scan attached to the vaccine" "$(u GET "/api/healthbook/$HR" | py 'print([(f["entry"], f["type"]) for f in d["files"]][0] == ("'"$HV"'", "application/pdf"))')" "True"
check "the scan opens, never cached" "$(u GET "/api/healthbook/$HR/files/$HF" -D - -o /dev/null | tr -d '\r' | grep -iE '^(content-type|cache-control)' | sort | tr '\n' ' ')" "Cache-Control: private, no-store Content-Type: application/pdf"
HH=$(hup "/api/healthbook/$HR/files?name=x.html" "$TMP/h.html" | py 'print(d.get("id",""))')
check "an HTML file is only downloaded" "$(u GET "/api/healthbook/$HR/files/$HH" -D - -o /dev/null | tr -d '\r' | grep -iE '^content-(type|disposition)' | sort | tr '\n' ' ')" "Content-Disposition: attachment"

# Private: neither another account nor an administrator sees or touches it.
for who in h3 c; do
  check "$who: record not found" "$($who GET "/api/healthbook/$HR" -o /dev/null -w '%{http_code}')" "404"
  check "$who: scan not found" "$($who GET "/api/healthbook/$HR/files/$HF" -o /dev/null -w '%{http_code}')" "404"
  check "$who: cannot add an entry" "$($who POST "/api/healthbook/$HR/entries" -d '{"kind":"vaccine","title":"x"}' -o /dev/null -w '%{http_code}')" "404"
  check "$who: cannot change an entry" "$($who PUT "/api/healthbook/$HR/entries/$HA" -d '{"title":"x"}' -o /dev/null -w '%{http_code}')" "404"
  check "$who: cannot share it" "$($who PUT "/api/healthbook/$HR/access" -d '{"readers":["admin"]}' -o /dev/null -w '%{http_code}')" "404"
  check "$who: cannot take it" "$($who POST "/api/healthbook/$HR/transfer" -d '{"to":"admin"}' -o /dev/null -w '%{http_code}')" "404"
  check "$who: cannot delete it" "$($who DELETE "/api/healthbook/$HR" -o /dev/null -w '%{http_code}')" "404"
  check "$who: not in their list" "$($who GET /api/healthbook | py 'print(sum(1 for r in d["records"] if r["id"]=="'"$HR"'"))')" "0"
done
check "the administrator's settings count, never name" "$(c GET /api/healthbook/settings | grep -c 'Léa e2e')" "0"

# The other parent manages it; the child's own account reads it.
check "unknown account refused" "$(u PUT "/api/healthbook/$HR/access" -d '{"managers":["nobody-e2e"]}' -o /dev/null -w '%{http_code}')" "400"
check "shown to the other parent as a manager" "$(u PUT "/api/healthbook/$HR/access" -d '{"managers":["e2ehealth"]}' | py 'print(d["shared"], d["access"]["managers"])')" "True ['e2ehealth']"
check "the manager adds an entry" "$(h3 POST "/api/healthbook/$HR/entries" -d '{"kind":"checkup","title":"Yeux e2e","due":"2031-01-01"}' | py 'print(d["updatedBy"])')" "e2ehealth"
check "and a scan" "$(hup3 "/api/healthbook/$HR/files?entry=$HV&name=p2.pdf" "$TMP/h.pdf" | py 'print(d["by"])')" "e2ehealth"
check "but cannot change who sees it" "$(h3 PUT "/api/healthbook/$HR/access" -d '{"readers":["admin"]}' -o /dev/null -w '%{http_code}')" "403"
check "nor delete it" "$(h3 DELETE "/api/healthbook/$HR" -o /dev/null -w '%{http_code}')" "403"
check "the administrator still sees nothing" "$(c GET "/api/healthbook/$HR" -o /dev/null -w '%{http_code}')" "404"
u PUT "/api/healthbook/$HR/access" -d '{"account":"e2ehealth"}' >/dev/null
check "the person's own account reads it" "$(h3 GET "/api/healthbook/$HR" | py 'print(d["self"], d["canEdit"], d["access"]["managers"])')" "True False []"
check "read only" "$(h3 PUT "/api/healthbook/$HR/entries/$HA" -d '{"severity":"mild"}' -o /dev/null -w '%{http_code}')" "403"

# Given to the grown-up child, the parent stays a manager.
check "record given" "$(u POST "/api/healthbook/$HR/transfer" -d '{"to":"e2ehealth","keep":true}' | py 'print(d["owner"], d["mine"], d["canEdit"])')" "e2ehealth False True"
check "the former owner can no longer delete it" "$(u DELETE "/api/healthbook/$HR" -o /dev/null -w '%{http_code}')" "403"

# Turned off by an administrator: out of the menus, API refused; back on.
c PUT /api/healthbook/settings -d '{"off":true}' >/dev/null
check "app off: in appsOff" "$(u GET /api/ui | py 'print("health" in (d.get("appsOff") or []))')" "True"
check "app off: API refused" "$(u GET /api/healthbook -o /dev/null -w '%{http_code}')" "403"
check "settings for administrators only" "$(u PUT /api/healthbook/settings -d '{"off":false}' -o /dev/null -w '%{http_code}')" "403"
c PUT /api/healthbook/settings -d '{"off":false}' >/dev/null
check "app on again" "$(u GET /api/healthbook | py 'print(len(d["records"]) >= 1)')" "True"

# Clean up: the new owner deletes; the account goes.
check "owner deletes the record" "$(h3 DELETE "/api/healthbook/$HR" -o /dev/null -w '%{http_code}')" "200"
check "gone for the manager too" "$(u GET "/api/healthbook/$HR" -o /dev/null -w '%{http_code}')" "404"
c DELETE /api/users/e2ehealth >/dev/null
