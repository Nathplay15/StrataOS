# Network (trial + automatic rollback) (sourced by vm/e2e-test.sh or vm/e2e-section.sh).
section "Network (trial + automatic rollback)"
IFACE=$(c GET /api/system/network | py 'print([i["name"] for i in d["status"]["interfaces"] if i["kind"]=="physical"][0])')
netapply() { c PUT /api/system/network/config -d "{\"config\":$1,\"timeout\":${2:-90}}" | py 'print(d.get("token") or d)'; }
netconfirm() { for _ in $(seq 1 30); do r=$(curl -s -m 4 -o /dev/null -w "%{http_code}" -X POST -H 'Content-Type: application/json' $B/api/system/network/confirm -d "{\"token\":\"$1\"}"); [ "$r" = 200 ] && { echo confirmed; return; }; sleep 2; done; echo "not confirmed ($r)"; }
check "early confirmation refused" "$(T=$(netapply "{\"interfaces\":[{\"name\":\"$IFACE\",\"mode\":\"static\",\"addresses\":[\"10.0.2.15/24\"],\"gateway\":\"10.0.2.2\",\"dns\":[\"10.0.2.3\"]}],\"bonds\":[],\"vlans\":[{\"parent\":\"$IFACE\",\"id\":20,\"mode\":\"static\",\"addresses\":[\"192.168.20.2/24\"]}]}"); curl -s -X POST -H 'Content-Type: application/json' $B/api/system/network/confirm -d "{\"token\":\"$T\"}"; echo; echo "$T" > "$TMP/tok")" "still being applied"
check "static address + VLAN confirmed" "$(netconfirm "$(cat "$TMP/tok")")" "confirmed"
check "VLAN interface up" "$(vm "ip -br addr show $IFACE.20")" "192.168.20.2/24"
T=$(netapply "{\"interfaces\":[{\"name\":\"$IFACE\",\"mode\":\"static\",\"addresses\":[\"10.9.9.9/24\"],\"gateway\":\"10.9.9.1\"}],\"bonds\":[],\"vlans\":[]}" 30)
# The cut is seen within the 30-second trial (before the rollback).
for _ in $(seq 1 20); do [ "$(curl -s -m 2 -o /dev/null -w '%{http_code}' $B/api/setup)" = 000 ] && break; sleep 1; done
check "wrong address cuts access" "$(curl -s -m 3 -o /dev/null -w '%{http_code}' $B/api/setup)" "000"
for _ in $(seq 1 60); do [ "$(curl -s -m 3 -o /dev/null -w '%{http_code}' $B/api/setup)" = 200 ] && break; sleep 3; done
check "rolled back automatically" "$(curl -s -m 3 -o /dev/null -w '%{http_code}' $B/api/setup)" "200"
check "previous config kept" "$(c GET /api/system/network | py 'print(d["config"]["vlans"][0]["id"], d["pending"])')" "20 None"
check "back to DHCP" "$(netconfirm "$(netapply "{\"interfaces\":[{\"name\":\"$IFACE\",\"mode\":\"dhcp\"}],\"bonds\":[],\"vlans\":[]}")")" "confirmed"
