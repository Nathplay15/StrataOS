# shellcheck shell=bash
# ux/016 batch 2: simple mode, getting started, security defaults (sourced by vm/e2e-test.sh or vm/e2e-section.sh).
# A feature in use stays in sight in simple mode: a scheduled task made by
# hand is reported, the recommended maintenance plan is not.

section "Simple mode"
check "level switch is for administrators" "$(u PUT /api/ui/level -d '{"level":"advanced"}' -o /dev/null -w '%{http_code}')" "403"
check "invalid level refused" "$(c PUT /api/ui/level -d '{"level":"expert"}')" "invalid interface level"
SIMPLE_SID=$(c POST /api/schedules -d '{"name":"e2e by hand","type":"smart","targetKind":"disks","target":"all","smartTest":"short","cron":"0 4 * * 0","enabled":false}' | py 'print(d["id"])')
check "scheduled task in use" "$(c PUT /api/ui/level -d '{"level":"simple"}' | py 'print(d["level"], "schedules" in d["inUse"])')" "simple True"
c DELETE "/api/schedules/$SIMPLE_SID" >/dev/null
check "users get no feature list" "$(u GET /api/ui | py 'print(d["level"], d["inUse"])')" "simple []"
check "advanced features shown" "$(c PUT /api/ui/level -d '{"level":"advanced"}' | py 'print(d["level"], d["inUse"])')" "advanced []"
check "level switch audited" "$(c GET '/api/system/events?limit=20' | py 'print([e["message"] for e in d if "Advanced features" in e["message"]][:2])')" "Advanced features shown"

section "Getting started"
check "steps ticked from the NAS" "$(c GET /api/ui/start | py 'print(d["storage"], d["share"], d["user"])')" "True True True"
check "list for administrators only" "$(u GET /api/ui/start -o /dev/null -w '%{http_code}')" "403"
check "list hidden" "$(c PUT /api/ui/start -d '{"hidden":true}' | py 'print(d["show"])')" "False"
check "list shown again" "$(c PUT /api/ui/start -d '{"hidden":false}' | py 'print(d["show"])')" "True"
