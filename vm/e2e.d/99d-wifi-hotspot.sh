# shellcheck shell=bash
# The Wi-Fi hotspot of the NAS used by a phone (mac80211_hwsim): the NAS runs
# it on wlan1 through the API, a "phone" (network namespace with the other
# radio) joins it with the name and password of the guest pass, gets an
# address, finds names and reaches the Internet, but neither the NAS nor the
# LAN in guest mode. Until 0.27.0 nothing checked that a client could join.
section "Wi-Fi hotspot of the NAS with a phone (mac80211_hwsim)"
if ! vm "sudo modprobe mac80211_hwsim radios=2 && ip link show wlan1" >/dev/null; then
  ok "skipped: no mac80211_hwsim in this kernel"
else
  check "access point component installed" "$(job "$(c POST /api/system/components/wifiap/install)")" "success"
  vm "sudo DEBIAN_FRONTEND=noninteractive apt-get install -y -qq udhcpc wpasupplicant iw >/dev/null 2>&1; true"
  # hotspot <security> <guest>: on trial, then confirmed; empty security: off.
  hotspot() {
    c GET /api/system/network | python3 -c '
import json, sys
c = json.load(sys.stdin)["config"]
c["ap"] = {"enabled": True, "iface": "wlan1", "ssid": "E2E Guests", "psk": "hotspot-pass-1", "security": sys.argv[1], "guest": sys.argv[2] == "guest"} if sys.argv[1] else {"enabled": False}
print(json.dumps({"config": c, "timeout": 60}))' "$1" "${2:-}" > "$TMP/ap.json"
    local r tok; r=$(c PUT /api/system/network/config -d @"$TMP/ap.json"); tok=$(echo "$r" | py 'print(d.get("token",""))')
    [ -n "$tok" ] || { echo "$r" | head -c 300; return 0; }
    for _ in $(seq 1 15); do sleep 2; [ -z "$(c POST /api/system/network/confirm -d "{\"token\":\"$tok\"}" | grep -i error)" ] && return 0; done
  }
  # phone <key_mgmt>: joins, asks an address; prints the state and the address.
  phone() {
    vm "sudo sh -s" <<PHONE
ip netns add phone 2>/dev/null
iw phy \$(iw dev wlan0 info 2>/dev/null | awk '/wiphy/{print "phy"\$2}') set netns name phone 2>/dev/null
ip -n phone link set lo up
printf 'ctrl_interface=/run/e2e-wpa\nnetwork={\n ssid="E2E Guests"\n psk="hotspot-pass-1"\n key_mgmt=%s\n ieee80211w=1\n}\n' "$1" > /run/e2e-phone.conf
[ -f /run/e2e-phone.pid ] && kill \$(cat /run/e2e-phone.pid) 2>/dev/null; sleep 1
ip netns exec phone ip addr flush dev wlan0
ip netns exec phone wpa_supplicant -B -P /run/e2e-phone.pid -i wlan0 -c /run/e2e-phone.conf >/dev/null
for i in \$(seq 1 15); do s=\$(ip netns exec phone wpa_cli -p /run/e2e-wpa -i wlan0 status | grep ^wpa_state=); [ "\$s" = wpa_state=COMPLETED ] && break; sleep 1; done
printf '#!/bin/sh\n[ "\$1" = bound ] && { ip addr add \$ip/24 dev \$interface; ip route replace default via \$router; echo "\$dns" > /run/e2e-phone.dns; }\nexit 0\n' > /var/tmp/e2e-udhcpc; chmod +x /var/tmp/e2e-udhcpc
ip netns exec phone sh -c "udhcpc -i wlan0 -n -q -t 5 -T 2 -s /var/tmp/e2e-udhcpc" >/dev/null 2>&1
echo "\$s \$(ip -n phone -4 -br addr show wlan0 | awk '{print \$3}')"
PHONE
  }
  from() { vm "sudo ip netns exec phone $1"; }
  # As with Docker, which closes forwarding: its chain, when it is not there.
  OWN=$(vm 'sudo iptables -S DOCKER-USER >/dev/null 2>&1 || { sudo iptables -N DOCKER-USER; sudo iptables -A DOCKER-USER -j RETURN; sudo iptables -I FORWARD -j DOCKER-USER; echo own; }')
  FWD=$(vm 'sudo iptables -S FORWARD | head -1'); vm "sudo iptables -P FORWARD DROP"
  hotspot auto guest
  check "hotspot running" "$(vm 'for i in $(seq 1 10); do systemctl is-active -q strata-hostapd@wlan1 && break; sleep 1; done; systemctl is-active strata-hostapd@wlan1 dnsmasq' | tr '\n' ' ')" "active active"
  check "a phone joins it and gets an address (WPA2)" "$(phone WPA-PSK)" "wpa_state=COMPLETED 10.99.0."
  check "…with WPA3 too" "$(phone SAE)" "wpa_state=COMPLETED 10.99.0."
  check "the phone finds names" "$(from "python3 -c 'import socket,struct
s=socket.socket(socket.AF_INET,socket.SOCK_DGRAM); s.settimeout(5)
s.sendto(struct.pack(\">6H\",7,256,1,0,0,0)+b\"\\x03deb\\x06debian\\x03org\\x00\\x00\\x01\\x00\\x01\",(\"10.99.0.1\",53)); print(\"answers\", struct.unpack(\">H\",s.recv(900)[6:8])[0]>0)'" 2>&1 | tail -1)" "answers True"
  check "the phone reaches the Internet, with forwarding closed by Docker" "$(from "curl -s -m 10 -o /dev/null -w %{http_code} --resolve deb.debian.org:80:\$(getent ahostsv4 deb.debian.org | awk 'NR==1{print \$1}') http://deb.debian.org/")" "200"
  check "guest mode: not the NAS" "$(from "curl -s -m 4 -o /dev/null -w %{http_code} http://10.99.0.1:7070/")" "000"
  # After a reboot the rules are gone and the hotspot is not started by systemd.
  check "not started by itself at boot" "$(vm 'systemctl is-enabled strata-hostapd@wlan1')" "disabled"
  vm "sudo systemctl stop strata-hostapd@wlan1; sudo nft delete table inet strata_ap; sudo systemctl restart strata"; wait_api
  check "StrataOS starts it again, behind its rules" "$(vm 'for i in $(seq 1 15); do systemctl is-active -q strata-hostapd@wlan1 && break; sleep 1; done; systemctl is-active strata-hostapd@wlan1; sudo nft list table inet strata_ap | grep -c "iifname \"wlan1\" drop"' | tr '\n' ' ')" "active 1"
  hotspot wpa2
  check "without guest mode, the phone opens the NAS" "$(phone WPA-PSK >/dev/null; from "curl -s -m 8 -o /dev/null -w %{http_code} http://10.99.0.1:7070/")" "200"
  hotspot ""
  check "turning it off stops everything" "$(vm 'systemctl is-active strata-hostapd@wlan1 dnsmasq; sudo nft list table inet strata_ap 2>&1 | grep -c "No such"' | tr '\n' ' ')" "inactive inactive 1"
  vm "sudo iptables $FWD"
  [ -z "$OWN" ] || vm "sudo iptables -D FORWARD -j DOCKER-USER; sudo iptables -F DOCKER-USER; sudo iptables -X DOCKER-USER"
  vm "sudo sh -c 'kill \$(cat /run/e2e-phone.pid); ip netns del phone; rm -f /run/e2e-phone.* /var/tmp/e2e-udhcpc; sleep 1; rmmod mac80211_hwsim' 2>/dev/null; true"
fi
