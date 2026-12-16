# UPS (simulation) (sourced by vm/e2e-test.sh or vm/e2e-section.sh).
section "UPS (simulation)"
check "NUT installed with the package" "$(c GET /api/ups | py 'print(d["installed"])')" "True"
check "simulation configured" "$(c PUT /api/ups -d '{"mode":"simulation","share":false,"shutdownAfter":600}')" '"ok":true'
for _ in $(seq 1 10); do c GET /api/ups | py 'print(d.get("status",{}).get("status"))' | grep -q OL && break; sleep 2; done
check "UPS on line" "$(c GET /api/ups | py 'print(d["status"]["status"])')" "OL"
c POST /api/ups/simulate -d '{"status":"OB","charge":80}' >/dev/null
for _ in $(seq 1 15); do c GET /api/system/events | grep -q "Power outage" && break; sleep 2; done
check "power outage alert" "$(c GET /api/system/events | py '[print(e["message"]) for e in d[:5]]')" "Power outage"
c POST /api/ups/simulate -d '{"status":"OL","charge":100}' >/dev/null
for _ in $(seq 1 15); do c GET /api/system/events | grep -q "Power restored" && break; sleep 2; done
check "power restored alert" "$(c GET /api/system/events | py '[print(e["message"]) for e in d[:5]]')" "Power restored"
c PUT /api/ups -d '{"mode":"off","share":false,"shutdownAfter":0}' >/dev/null
