# Docker & apps (sourced by vm/e2e-test.sh or vm/e2e-section.sh).
section "Docker & apps"
check "docker engine" "$(c GET /api/docker/info | py 'print(d["available"])')" "True"
pull_image louislam/uptime-kuma:2
check "install Uptime Kuma" "$(job "$(c POST /api/apps/uptimekuma/install -d '{"name":"uptime","values":{"DATA_DIR":"/srv/strata/main/apps/uptime-kuma"}}')")" "success"
APPUPD=$(c POST /api/schedules -d '{"name":"Apps","type":"appupdate","target":"all","cron":"0 4 * * 0","enabled":true}' | py 'print(d["id"])')
APPUPD_RUN=$(c POST /api/schedules/$APPUPD/run)
APPUPD_ST=$(job "$APPUPD_RUN")
check "app update task" "$APPUPD_ST" "success"
# On a failure, the task's own log says why (registry, compose…).
case "$APPUPD_ST" in success*) ;; *) c GET "/api/jobs/$(echo "$APPUPD_RUN" | py 'print(d.get("id",""))')" | py 'print(d.get("log","")[-1500:])' | sed 's/^/    | /' ;; esac
check "app update summary" "$(c GET /api/schedules | py '[print(s["history"][0]["message"]) for s in d if s["id"]=="'$APPUPD'"]')" "Apps checked: 1"
c DELETE /api/schedules/$APPUPD >/dev/null
check "container running" "$(c GET /api/docker/containers | py 'print([x["State"] for x in d if "uptime" in x["Names"][0]])')" "running"
check "app port reported" "$(c GET /api/apps | py 'print(d["ports"])')" "3001"
