# shellcheck shell=bash
# 0.16.1: pairing a computer with a 6-digit code (the desktop app found the
# NAS on the network and the user types the code shown by the web
# interface), and the badge read with a device token (the app's tray).

section "Pairing with a 6-digit code"
pc() { curl -s -X POST "$B/api/mobile/pair" -H 'Content-Type: application/json' -d "$1"; }
PR=$(c POST /api/me/devices/pairing -d "{\"password\":\"$ADMIN_PASS\"}")
SC=$(echo "$PR" | py 'print(d.get("short",""))')
check "a short code of six digits" "$(echo "$PR" | py 'import re; print(bool(re.fullmatch(r"[0-9]{6}", d["short"])), bool(d["code"]))')" "True True"
check "the short code lives a few minutes" "$(echo "$PR" | py 'import datetime as t; e=t.datetime.fromisoformat(d["shortExpires"].replace("Z","+00:00")); n=t.datetime.now(t.timezone.utc); print(60*4 < (e-n).total_seconds() <= 60*5+5)')" "True"
TS=$(pc "{\"pairingCode\":\"${SC:0:3} ${SC:3}\",\"deviceName\":\"e2e laptop\",\"kind\":\"desktop\",\"os\":\"Linux\"}" | py 'print(d.get("token",""))')
check "paired with the short code (typed with a space)" "$TS" "stdev_"
check "short code single-use" "$(pc "{\"pairingCode\":\"$SC\"}")" "invalid or expired pairing code"
check "paired as a computer" "$(curl -s -H "Authorization: Bearer $TS" "$B/api/mobile/info" | py 'print(d["device"]["kind"], d["user"]["username"])')" "desktop admin"
check "the device reads the badge" "$(curl -s -H "Authorization: Bearer $TS" "$B/api/me/badge" | py 'print(type(d["count"]).__name__, d["enabled"])')" "int True"
check "the device still cannot create pairing codes" "$(curl -s -o /dev/null -w '%{http_code}' -X POST -H "Authorization: Bearer $TS" "$B/api/me/devices/pairing")" "403"

# Guessing: wrong codes from many addresses cancel every live short code
# (sent through the VM's loopback with X-Forwarded-For, documentation addresses).
SC2=$(u POST /api/me/devices/pairing -d "{\"password\":\"$USER_PASS\"}" | py 'print(d["short"])')
n=0
for i in $(seq 0 40); do
  g=$(printf '%06d' $((i * 7919)))
  [ "$g" = "$SC2" ] && continue
  vm "curl -s -o /dev/null -X POST -H 'X-Forwarded-For: 198.51.100.$((i + 10))' -H 'Content-Type: application/json' -d '{\"pairingCode\":\"$g\"}' http://127.0.0.1:7070/api/mobile/pair"
  n=$((n + 1))
  [ "$n" -ge 10 ] && break
done
check "after ten wrong codes the right one no longer works" "$(pc "{\"pairingCode\":\"$SC2\"}")" "invalid or expired pairing code"
SC3=$(u POST /api/me/devices/pairing -d "{\"password\":\"$USER_PASS\"}" | py 'print(d["short"])')
TU=$(pc "{\"pairingCode\":\"$SC3\",\"deviceName\":\"e2e laptop 2\",\"kind\":\"desktop\"}" | py 'print(d.get("token",""))')
check "a new code works again" "$TU" "stdev_"
check "members' devices get no badge number" "$(curl -s -H "Authorization: Bearer $TU" "$B/api/me/badge" | py 'print(d["count"])')" "0"

# Clean up: the two computers.
curl -s -X DELETE -H "Authorization: Bearer $TS" "$B/api/mobile/device" >/dev/null
curl -s -X DELETE -H "Authorization: Bearer $TU" "$B/api/mobile/device" >/dev/null
