# shellcheck shell=bash
# 0.19.1: network parental control, on real forwarded traffic. Two network
# namespaces stand for a child's device (pkid, behind veth pk-host) and a
# site on the Internet (pweb, behind pw-host); the NAS routes between them,
# as it does for the clients of its WiFi hotspot. Checked: a pause cuts the
# child's traffic and nothing else (the NAS itself still answers the
# paused device: an administrator can never be locked out), resume, a time
# slot and its extra time, the DNS of a filtered device sent to the family
# resolver (counter of the NAT rule), the table loaded again by the NAS
# when something removed it, the router and the NAS refused as devices,
# administrators only, and off = no table at all. The rollback of a failed
# load is covered by the Go tests (parental TestApplierRollsBack, api
# TestParentalRulesApplied).
section "Parental control (pause, time slots, filter, never the NAS itself)"
PK_MAC=a8:5e:45:e2:e0:01
pk() { vm "sudo ip netns exec pkid $*"; }
pkping() { if pk ping -c 2 -W 1 10.97.2.2 >/dev/null; then echo up; else echo down; fi; }
pkwait() { local s; for _ in $(seq 1 10); do s=$(pkping); [ "$s" = "$1" ] && break; sleep 1; done; echo "$s"; }
pkcfg() { printf '{"enabled":%s,"devices":[{"mac":"%s","name":"Tablette e2e","child":"Léa","filter":"%s","rules":%s}]}' "$1" "$PK_MAC" "$2" "$3"; }
PK_FWD=$(vm "cat /proc/sys/net/ipv4/ip_forward")
vm "sudo sh -e -c '
  ip netns add pkid; ip netns add pweb
  ip link add pk-host type veth peer name pk-kid; ip link set pk-kid netns pkid
  ip link add pw-host type veth peer name pw-web; ip link set pw-web netns pweb
  ip addr add 10.97.1.1/24 dev pk-host; ip link set pk-host up
  ip addr add 10.97.2.1/24 dev pw-host; ip link set pw-host up
  ip netns exec pkid ip link set pk-kid address $PK_MAC
  ip netns exec pkid ip addr add 10.97.1.2/24 dev pk-kid; ip netns exec pkid ip link set pk-kid up; ip netns exec pkid ip link set lo up
  ip netns exec pkid ip route add default via 10.97.1.1
  ip netns exec pweb ip addr add 10.97.2.2/24 dev pw-web; ip netns exec pweb ip link set pw-web up
  ip netns exec pweb ip route add default via 10.97.2.1
  sysctl -qw net.ipv4.ip_forward=1
  # Another firewall (Docker sets FORWARD to drop) must not hide the test:
  # the parental chain runs before it (priority filter - 10).
  if command -v iptables >/dev/null; then
    iptables -I FORWARD 1 -i pk-host -j ACCEPT; iptables -I FORWARD 1 -o pk-host -j ACCEPT
  fi
'" >/dev/null
check "the child's device reaches the site before any rule" "$(pkwait up)" "up"

check "a user cannot see the parental control" "$(u GET /api/parental -o /dev/null -w '%{http_code}')" "403"
check "nor pause a device" "$(u POST /api/parental/pause -d "{\"mac\":\"$PK_MAC\"}" -o /dev/null -w '%{http_code}')" "403"

NAS_MAC=$(vm "cat /sys/class/net/\$(ip route show default | awk '{print \$5; exit}')/address")
check "the NAS itself is refused as a device" "$(c PUT /api/parental -d "{\"enabled\":true,\"devices\":[{\"mac\":\"$NAS_MAC\",\"name\":\"x\",\"rules\":[]}]}" | py 'print(d.get("error",""))')" "the NAS itself"
R_MAC=$(c GET /api/parental | py 'print(next((m for m, w in d["protected"].items() if w == "the router"), ""))')
if [ -n "$R_MAC" ]; then
  check "the router is refused as a device" "$(c PUT /api/parental -d "{\"enabled\":true,\"devices\":[{\"mac\":\"$R_MAC\",\"name\":\"x\",\"rules\":[]}]}" | py 'print(d.get("error",""))')" "the router"
else
  ok "skipped: no router seen by the NAS"
fi
check "a broadcast address is refused" "$(c PUT /api/parental -d '{"enabled":true,"devices":[{"mac":"ff:ff:ff:ff:ff:ff","name":"x","rules":[]}]}' -o /dev/null -w '%{http_code}')" "400"

check "device saved (no slot, no filter: nothing to enforce)" "$(c PUT /api/parental -d "$(pkcfg true '' '[]')" | py 'print(len(d["config"]["devices"]), d["applied"])')" "1 True"
check "…so no table" "$(vm "sudo nft list table inet strata_parental >/dev/null 2>&1 && echo present || echo absent")" "absent"
check "the device is in the clients list, not on the hotspot" "$(c GET /api/parental | py 'c=[x for x in d["clients"] if x["mac"]=="'"$PK_MAC"'"]; print(c[0]["viaNas"], "10.97.1.2" in c[0]["ips"]) if c else print("not seen")')" "False True"

check "paused for 10 minutes" "$(c POST /api/parental/pause -d "{\"child\":\"Léa\",\"minutes\":10}" | py 'print(d["status"][0]["blocked"], d["status"][0]["reason"])')" "True paused"
check "the paused device no longer reaches the site" "$(pkwait down)" "down"
check "the NAS itself still answers the paused device" "$(code=$(pk curl -s -o /dev/null -w '%{http_code}' --max-time 5 http://10.97.1.1:7070/); [ "${code:-000}" != 000 ] && echo "answers ($code)" || echo "no answer")" "answers"
check "the table has no input or output chain" "$(vm "sudo nft list table inet strata_parental" | grep -cE 'hook (input|output)')" "0"
check "the drop rule counted the packets" "$(vm "sudo nft list chain inet strata_parental forward" | grep '@paused' | grep -oE 'packets [1-9][0-9]*' | head -1 | cut -c1-7)" "packets"
vm "sudo nft delete table inet strata_parental"
check "removed by someone else: loaded again by the NAS" "$(for _ in $(seq 1 45); do vm "sudo nft list table inet strata_parental >/dev/null 2>&1" && { echo back; break; }; sleep 1; done)" "back"
check "resumed" "$(c POST /api/parental/resume -d "{\"mac\":\"$PK_MAC\"}" | py 'print(d["status"][0]["blocked"])')" "False"
check "the device reaches the site again" "$(pkwait up)" "up"

ALLDAY='[{"days":[0,1,2,3,4,5,6],"from":"00:00","to":"12:00"},{"days":[0,1,2,3,4,5,6],"from":"12:00","to":"00:00"}]'
check "time slot running now" "$(c PUT /api/parental -d "$(pkcfg true family "$ALLDAY")" | py 'print(d["status"][0]["reason"])')" "schedule"
check "no Internet during the slot" "$(pkwait down)" "down"
check "+30 minutes of extra time" "$(c POST /api/parental/bonus -d "{\"mac\":\"$PK_MAC\",\"minutes\":30}" | py 'print(d["status"][0]["blocked"], bool(d["status"][0].get("bonus")))')" "False True"
check "Internet during the extra time" "$(pkwait up)" "up"
c POST /api/parental/bonus -d "{\"mac\":\"$PK_MAC\",\"minutes\":0}" >/dev/null
check "extra time ended: cut again" "$(pkwait down)" "down"

c PUT /api/parental -d "$(pkcfg true family '[]')" >/dev/null
pk bash -c "'echo x > /dev/udp/10.97.2.2/53'" >/dev/null 2>&1 || true
check "the DNS of a filtered device goes to the family resolver" "$(vm "sudo nft list chain inet strata_parental dns" | grep 'dnat ip to 1.1.1.3' | grep -oE 'packets [1-9]' | cut -c1-7)" "packets"
check "DNS over TLS refused for a filtered device" "$(vm "sudo nft list chain inet strata_parental forward" | grep -c 'th dport 853')" "1"

check "turned off: nothing lost" "$(c PUT /api/parental/settings -d '{"off":true}' >/dev/null; c GET /api/parental | py 'print(d["config"]["enabled"], len(d["config"]["devices"]))')" "False 1"
check "…and no table" "$(vm "sudo nft list table inet strata_parental >/dev/null 2>&1 && echo present || echo absent")" "absent"
check "a pause is refused while off" "$(c POST /api/parental/pause -d "{\"mac\":\"$PK_MAC\"}" -o /dev/null -w '%{http_code}')" "400"

c PUT /api/parental/settings -d '{"off":false}' >/dev/null
c PUT /api/parental -d '{"enabled":false,"devices":[]}' >/dev/null
vm "sudo sh -c '
  ip netns del pkid; ip netns del pweb; ip link del pk-host 2>/dev/null; ip link del pw-host 2>/dev/null
  if command -v iptables >/dev/null; then iptables -D FORWARD -i pk-host -j ACCEPT; iptables -D FORWARD -o pk-host -j ACCEPT; fi
  sysctl -qw net.ipv4.ip_forward=$PK_FWD
' 2>/dev/null; true" >/dev/null
