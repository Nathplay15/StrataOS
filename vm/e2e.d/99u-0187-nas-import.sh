# shellcheck shell=bash
# 0.18.7: the DSM/TrueNAS import of shared folders creates each share inside
# a volume. A DSM path (/volume1/...) used to be mapped to /srv/strata/<name>,
# outside every volume, so every row was refused.
section "DSM/TrueNAS import of shared folders"
CSV=$(printf 'Name,Path,Description\ne2eimp,/volume1/e2eimp,From DSM\ne2etn,/mnt/tank/e2etn,From TrueNAS\n')
body() { python3 -c 'import json,sys; print(json.dumps({"kind":"shares","csv":sys.argv[1],"dryRun":sys.argv[2]=="1","volume":sys.argv[3] or None}))' "$CSV" "$1" "${2:-}"; }
check "dry run maps the DSM paths into the first volume" "$(body 1 | c POST /api/migrate/nas/apply -d @- | py 'print(d["created"], d["errors"], [r["row"]["path"] for r in d["rows"]])')" "2 0 ['/srv/strata/main/e2eimp', '/srv/strata/main/e2etn']"
check "a folder outside the volumes refused as the volume" "$(body 1 /etc | c POST /api/migrate/nas/apply -d @-)" "choose a mounted volume"
check "import job" "$(job "$(body 0 /srv/strata/main | c POST /api/migrate/nas/apply -d @- | py 'print(json.dumps(d["job"]))')")" "success"
check "shares created inside the volume" "$(c GET /api/shares | py 'print(sorted((s["name"], s["path"]) for s in d if s["name"].startswith("e2e") and s["name"] in ("e2eimp","e2etn")))')" "[('e2eimp', '/srv/strata/main/e2eimp'), ('e2etn', '/srv/strata/main/e2etn')]"
check "their folders exist" "$(vm 'sudo test -d /srv/strata/main/e2eimp && sudo test -d /srv/strata/main/e2etn && echo yes')" "yes"
c DELETE /api/shares/e2eimp >/dev/null
c DELETE /api/shares/e2etn >/dev/null
vm "sudo rm -rf /srv/strata/main/e2eimp /srv/strata/main/e2etn"
