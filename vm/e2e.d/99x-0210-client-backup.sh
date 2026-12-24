# shellcheck shell=bash
# Backup of the client computers (0.21): backup plans set on the NAS and
# sent to the desktop apps in the answer to their report (with the folder
# to back up to), the state each computer reports (plan applied, waiting
# for its hours, files in use or in the cloud only), "Back up now" from the
# NAS, a restore of the whole computer at a date, the files of an old
# computer sent to a new one of the same account, the dates of the history,
# and the plans in the configuration backup. The apps are played with
# desktop device tokens (the agent's side has its own Go tests).
section "Client computer backups: plans, status, back up now, whole and cross-computer restores"

CBS=/srv/strata/main/E2ECB
check "a private shared folder of the user" "$(c POST /api/shares -d "{\"name\":\"E2ECB\",\"path\":\"$CBS\",\"smb\":true,\"browseable\":true,\"permissions\":{\"$USER_NAME\":\"rw\"}}")" '"name":"E2ECB"'
cbpair() {
  local sc
  sc=$(u POST /api/me/devices/pairing -d "{\"password\":\"$USER_PASS\"}" | py 'print(d.get("short",""))')
  curl -s -X POST "$B/api/mobile/pair" -H 'Content-Type: application/json' -d "{\"pairingCode\":\"$sc\",\"deviceName\":\"$1\",\"kind\":\"desktop\",\"os\":\"Windows 11\"}" | py 'print(d.get("token",""))'
}
NT=$(cbpair e2e-cb-new)
OT=$(cbpair e2e-cb-old)
check "two computers paired" "$NT $OT" "stdev_"
dn() { local m=$1 p=$2; shift 2; curl -s -X "$m" -H "Authorization: Bearer $NT" -H 'Content-Type: application/json' "$B$p" "$@"; }
do_() { local m=$1 p=$2; shift 2; curl -s -X "$m" -H "Authorization: Bearer $OT" -H 'Content-Type: application/json' "$B$p" "$@"; }

# Plans.
check "plans are for administrators" "$(u GET /api/computers/plans)" "administrator"
check "a plan without a folder refused" "$(c PUT /api/computers/plans -d '[{"name":"x","folders":[]}]')" "choose at least one folder"
check "a folder outside the home refused" "$(c PUT /api/computers/plans -d '[{"name":"x","folders":["~/../etc"]}]')" "invalid folder"
check "an unknown account refused" "$(c PUT /api/computers/plans -d '[{"name":"x","folders":["documents"],"users":["nobody-e2e"]}]')" "unknown account"
PL="[{\"name\":\"E2E office\",\"users\":[\"$USER_NAME\"],\"folders\":[\"documents\",\"~/Projects\"],\"exclude\":[\"*.iso\"],\"everyMin\":1440,\"fromHour\":22,\"toHour\":6,\"keepDays\":90,\"keepVersions\":5,\"locked\":true},{\"name\":\"E2E everyone\",\"folders\":[\"documents\"]}]"
check "plans saved" "$(c PUT /api/computers/plans -d "$PL" | py 'print([(p["name"], len(p["rev"]) > 0) for p in d])')" "[('E2E office', True), ('E2E everyone', True)]"
PID=$(c GET /api/computers/plans | py 'print(d[0]["id"])')
PREV=$(c GET /api/computers/plans | py 'print(d[0]["rev"])')

# A new computer reports before its backup is set up: it gets its plan and
# the folder of its backup (in the user's private shared folder).
ND=$CBS/Backups/e2e-cb-new
A=$(dn POST /api/sync/backup-report -d '{"name":"e2e-cb-new","os":"Windows 11","app":"0.17.0","dest":"","folders":[],"plans":true,"restores":true,"restore":true}')
check "the plan in the answer" "$(echo "$A" | py 'p=d["plan"]; print(d["plans"], p["name"], p["locked"], p["everyMin"], p["fromHour"], p["toHour"], p["keepVersions"], p["folders"])')" "True E2E office True 1440 22 6 5 ['documents', '~/Projects']"
check "the folder to back up to" "$(echo "$A" | py 'print(d["dest"])')" "$ND"
check "not set up yet: with the other computers" "$(c GET /api/computers | py 'print([(x["name"], x.get("plan")) for x in d["other"] if x["name"]=="e2e-cb-new"])')" "('e2e-cb-new', 'E2E office')"
vm "sudo mkdir -p '$ND/Documents' '$ND/StrataOS versions/Documents/a.txt' && echo new | sudo tee '$ND/Documents/a.txt' >/dev/null && echo old | sudo tee '$ND/StrataOS versions/Documents/a.txt/20261201T100000Z a.txt' >/dev/null"
NOW=$(date -u +%Y-%m-%dT%H:%M:%SZ)
rn() { dn POST /api/sync/backup-report -d "{\"name\":\"e2e-cb-new\",\"os\":\"Windows 11\",\"app\":\"0.17.0\",\"dest\":\"$ND\",\"folders\":[\"Documents\"],\"enabled\":true,\"lastRun\":\"$NOW\",\"lastOk\":\"$NOW\",\"files\":1,\"bytes\":4,\"restore\":true,\"plans\":true,\"restores\":true,\"policy\":\"$PID\",\"rev\":\"$PREV\",\"waiting\":\"window\",\"failed\":3,\"inUse\":1,\"cloud\":2,\"everyMin\":1440,\"keepDays\":90}"; }
check "it follows the plan: no folder sent again" "$(rn | py 'print(d["dest"], d["run"])')" " False"
CL=$(c GET /api/computers)
NID=$(echo "$CL" | py 'print([x["id"] for x in d["computers"] if x["name"]=="e2e-cb-new"][0])')
check "its state on the NAS" "$(echo "$CL" | py 'x=[x for x in d["computers"] if x["name"]=="e2e-cb-new"][0]; print(x["plan"], x["applied"], x["waiting"], x["inUse"], x["cloud"], x["failed"], x["restores"], x["share"])')" "E2E office True window 1 2 3 True E2ECB"
check "the plans in the list" "$(echo "$CL" | py 'print(len(d["plans"]))')" "2"
check "a changed plan is no longer applied" "$(c PUT /api/computers/plans -d "${PL/\"keepVersions\":5/\"keepVersions\":10}" >/dev/null; c GET /api/computers | py 'print([x["applied"] if "applied" in x else False for x in d["computers"] if x["name"]=="e2e-cb-new"])')" "[False]"
c PUT /api/computers/plans -d "$PL" >/dev/null
PREV=$(c GET /api/computers/plans | py 'print(d[0]["rev"])')

# Back up now: given once, at the next report.
check "back up now asked" "$(c POST "/api/computers/$NID/run")" '"ok":true'
check "the computer gets it" "$(rn | py 'print(d["run"])')" "True"
check "only once" "$(rn | py 'print(d["run"])')" "False"

# The dates of the history, and the whole computer as it was then.
check "the dates of its history" "$(c GET "/api/computers/$NID/moments" | py 'print(d[:1])')" "2026-12-01T10:00:00Z"
check "restore everything as on a date" "$(c POST "/api/computers/$NID/restore" -d '{"path":"","at":"2026-12-01T12:00:00Z"}' | py 'print(d["status"], d["path"])')" "pending $ND"
R=$(rn | py 'r=d["restores"][0]; print(r["path"], r["at"], r.get("source","-"), r["id"])')
check "the app gets the whole computer at that date" "$R" "$ND 2026-12-01T12:00:00Z -"
check "the app answers" "$(dn POST "/api/sync/backup-restores/${R##* }" -d '{"ok":true}')" '"ok":true'

# The old computer of the same account: its files go to the new one.
OD=$CBS/Backups/e2e-cb-old
vm "sudo mkdir -p '$OD/Documents' && echo letter | sudo tee '$OD/Documents/letter.txt' >/dev/null"
check "the old computer reports (older app)" "$(do_ POST /api/sync/backup-report -d "{\"name\":\"e2e-cb-old\",\"os\":\"Windows 10\",\"app\":\"0.16.3\",\"dest\":\"$OD\",\"folders\":[\"Documents\"],\"enabled\":true,\"lastOk\":\"$NOW\",\"restore\":true}")" '"restores":[]'
OID=$(c GET /api/computers | py 'print([x["id"] for x in d["computers"] if x["name"]=="e2e-cb-old"][0])')
check "an older app: update it to follow the plan" "$(c GET /api/computers | py 'x=[x for x in d["computers"] if x["name"]=="e2e-cb-old"][0]; print(x["plan"], x.get("applied", False), x.get("plans", False))')" "E2E office False False"
check "an older app restores one file as it is now" "$(c POST "/api/computers/$OID/restore" -d '{"path":""}')" "update it to restore everything"
check "an older app cannot be asked to back up" "$(c POST "/api/computers/$OID/run")" "update it"
check "the old computer's Documents to the new one" "$(c POST "/api/computers/$NID/restore" -d "{\"path\":\"Documents\",\"from\":\"$OID\"}" | py 'print(d["status"], d["source"], d["from"])')" "pending $OD e2e-cb-old"
check "the app gets it with its source" "$(rn | py 'r=d["restores"][0]; print(r["path"], r["source"])')" "$OD/Documents $OD"
check "listed with the computer it comes from" "$(c GET /api/computers | py 'print([(r["from"], r["status"]) for r in d["restores"] if r.get("from")][:1])')" "('e2e-cb-old', 'sent')"

# Configuration backup: the plans are a section of their own.
check "plans in the configuration backup" "$(c GET /api/config/export | py 'print([p["name"] for p in d["config"].get("computerPlans", [])])')" "['E2E office', 'E2E everyone']"

# Clean up.
check "plans removed" "$(c PUT /api/computers/plans -d '[]' | py 'print(d)')" "[]"
check "no plan any more in the answer" "$(rn | py 'print(d["plan"])')" "None"
c DELETE "/api/computers/$NID" >/dev/null
c DELETE "/api/computers/$OID" >/dev/null
for n in e2e-cb-new e2e-cb-old; do
  DID=$(u GET /api/me/devices | py "print([x['id'] for x in d if x['name']=='$n'][0])")
  u DELETE "/api/me/devices/$DID" >/dev/null
done
c DELETE /api/shares/E2ECB >/dev/null
vm "sudo rm -rf '$CBS'"
