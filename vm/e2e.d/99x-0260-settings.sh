# shellcheck shell=bash
# 0.26 Control Panel settings: the addresses of the "How to use it" blocks
# (GET /api/connect, every account) carry the ports of the web interface, and
# Update & restore checks for updates when it opens (POST
# /api/system/updates/check, administrators): at most every 10 minutes, a
# check already running is joined, and the time of the last check is kept.
# Nothing is changed on the NAS (an apt-get update at most).

section "Control Panel: addresses and update check on open"
R=$(c GET /api/connect)
check "connect: web interface ports" "$(echo "$R" | py 'print(d["httpPort"], d["httpsPort"].isdigit(), bool(d["hostname"]), isinstance(d["ips"], list))')" "7070 True True True"

check "connect: readable by a plain account" "$(u GET /api/connect -o /dev/null -w '%{http_code}')" "200"
check "update check: administrators only" "$(u POST /api/system/updates/check -o /dev/null -w '%{http_code}')" "403"

# Ask until the NAS answers without starting anything: each started or
# joined check is waited for (another section may run apt meanwhile).
waitjob() { for _ in $(seq 1 90); do [ "$(c GET "/api/jobs/$1" | py 'print(d.get("status"))')" = running ] || return 0; sleep 2; done; }
answer=""
for _ in $(seq 1 10); do
  answer=$(c POST /api/system/updates/check)
  job=$(echo "$answer" | py 'print(d.get("job") or "")')
  if [ -n "$job" ]; then waitjob "$job"; continue; fi
  [ "$(echo "$answer" | py 'print(d["running"])')" = True ] && { sleep 10; continue; }
  break
done
last=$(c GET /api/system/updates/strata | py 'print(d.get("lastCheck") or "")')
if [ -n "$last" ]; then
  check "update check: last check time kept" "$last" "T"
  check "update check: not run again within 10 minutes" "$(c POST /api/system/updates/check | py 'print(d["started"], d["running"], d["job"], bool(d["lastCheck"]))')" "False False None True"
  check "update check: same time reported" "$(c POST /api/system/updates/check | py 'print(d["lastCheck"])')" "${last:0:16}"
else
  ko "update check: no last check time (apt-get update failed?)" "$answer"
fi
