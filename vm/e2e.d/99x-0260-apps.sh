# Docker and Storage apps (0.26): the start/stop switch of a container card
# (idempotent, admin only), the PUID/PGID of the signed-in account, the data
# folder of a new compose project (checked, created, given as DATA_DIR), and
# "Locate" on a drive (bay LED with ledctl, else 30 s of reads). Pulls
# traefik/whoami (~7 MB).
section "Docker and Storage apps (0.26)"

S=e2e260
DIR=/srv/strata/main/e2e260-app
jsn() { python3 -c 'import json,sys; print(json.dumps({k: (v == "true" if v in ("true", "false") else v) for k, v in (a.split("=", 1) for a in sys.argv[1:])}))' "$@"; }
jobof() { echo "$1" | py "import json; print(json.dumps(d.get('$2') or d or {}))"; }
WEB=$'services:\n  web:\n    image: traefik/whoami:latest\n    ports:\n      - "8260:80"\n    volumes:\n      - ${DATA_DIR}:/data\n'
pull_image traefik/whoami:latest
vm "sudo rm -rf $DIR" >/dev/null

# ---- Account IDs ----
check "admin gets the IDs of the account" "$(c GET /api/docker/ids | py 'print(d["user"], d["found"], d["uid"] >= 0, d["gid"] >= 0)')" "admin True True True"
check "the IDs are those of the system account" "$(c GET /api/docker/ids | py 'print(d["uid"])')" "$(vm "id -u admin")"
check "a user cannot ask for them" "$(u GET /api/docker/ids)" "administrator rights required"

# ---- Project data folder ----
check "folder outside the volumes refused" "$(c POST /api/docker/stacks -d "$(jsn name=$S compose="$WEB" folder=/etc/e2e260)")" "inside a volume"
check "a volume root refused" "$(c POST /api/docker/stacks -d "$(jsn name=$S compose="$WEB" folder=/srv/strata/main)")" "inside a volume"
check "dot-dot refused" "$(c POST /api/docker/stacks -d "$(jsn name=$S compose="$WEB" folder=/srv/strata/main/../../etc/x)")" "inside a volume"
# shellcheck disable=SC2016 # a literal $ in the folder name
check "dollar refused" "$(c POST /api/docker/stacks -d "$(jsn name=$S compose="$WEB" folder='/srv/strata/main/$HOME')")" "not supported"
check "nothing created by the refusals" "$(vm "sudo test -e /etc/e2e260 && echo yes || echo no")" "no"
vm "sudo ln -sfn /etc /srv/strata/main/e2e260-link" >/dev/null
check "a link out of the storage refused" "$(c POST /api/docker/stacks -d "$(jsn name=$S compose="$WEB" folder=/srv/strata/main/e2e260-link/x)")" "leads out"
vm "sudo rm -f /srv/strata/main/e2e260-link" >/dev/null
R=$(c POST /api/docker/stacks -d "$(jsn name=$S compose="$WEB" folder=$DIR deploy=true)")
check "project with a data folder deployed" "$(job "$(jobof "$R" job)")" "success"
check "folder created, owned by the account" "$(vm "stat -c %U $DIR")" "admin"
check "DATA_DIR written in the .env" "$(vm "sudo grep DATA_DIR= /var/lib/strata/stacks/$S/.env")" "DATA_DIR=$DIR"
check "the container mounts it" "$(vm "sudo docker inspect -f '{{range .Mounts}}{{.Source}}{{end}}' \$(sudo docker ps -q --filter label=com.docker.compose.project=$S)")" "$DIR"
check "a user cannot create a project" "$(u POST /api/docker/stacks -d "$(jsn name=e2e260u compose="$WEB" folder=$DIR/u)")" "administrator rights required"
check "no folder made for the user" "$(vm "sudo test -e $DIR/u && echo yes || echo no")" "no"

# ---- Start/stop switch ----
ID=$(vm "sudo docker ps -q --filter label=com.docker.compose.project=$S" | head -1)
check "switch on a running container changes nothing" "$(c POST /api/docker/containers/"$ID"/power -d '{"on":true}' | py 'print(d["state"], d["changed"])')" "running False"
check "switch off stops it" "$(c POST /api/docker/containers/"$ID"/power -d '{"on":false}' | py 'print(d["state"], d["changed"])')" "exited True"
check "really stopped" "$(vm "sudo docker inspect -f '{{.State.Status}}' $ID")" "exited"
check "switch off again changes nothing" "$(c POST /api/docker/containers/"$ID"/power -d '{"on":false}' | py 'print(d["changed"])')" "False"
check "switch on starts it" "$(c POST /api/docker/containers/"$ID"/power -d '{"on":true}' | py 'print(d["state"], d["changed"])')" "running True"
vm "sudo docker pause $ID" >/dev/null
check "switch off on a paused container stops it" "$(c POST /api/docker/containers/"$ID"/power -d '{"on":false}' | py 'print(d["changed"])')" "True"
check "stopped after the pause" "$(vm "sudo docker inspect -f '{{.State.Status}}' $ID")" "exited"
check "the state must be given" "$(c POST /api/docker/containers/"$ID"/power -d '{}')" "on: true or false"
check "a user cannot use the switch" "$(u POST /api/docker/containers/"$ID"/power -d '{"on":true}')" "administrator rights required"
check "still stopped after the user's try" "$(vm "sudo docker inspect -f '{{.State.Status}}' $ID")" "exited"
check "unknown container" "$(c POST /api/docker/containers/e2e260nope/power -d '{"on":true}')" "No such container"
check "the switch is in the audit log" "$(c GET '/api/system/events?limit=100')" "Container ${ID:0:12}: stop"

# ---- Locate a drive ----
DEV=$(c GET /api/storage/disks | py 'print(next((x["path"] for x in d if not x.get("system") and x.get("transport") != "usb"), ""))')
check "unknown device refused" "$(c POST /api/storage/disks/locate -d '{"device":"/dev/e2e260","on":true}')" "disk not found"
check "a user cannot locate" "$(u POST /api/storage/disks/locate -d "{\"device\":\"$DEV\",\"on\":true}")" "administrator rights required"
check "locate a drive" "$(c POST /api/storage/disks/locate -d "{\"device\":\"$DEV\",\"on\":true}" | py 'print(d["method"] in ("led", "activity"))')" "True"
check "stop locating" "$(c POST /api/storage/disks/locate -d "{\"device\":\"$DEV\",\"on\":false}" | py 'print(d["method"] in ("led", "activity"))')" "True"

# ---- Clean up ----
check "project removed" "$(c DELETE "/api/docker/stacks/$S?volumes=1")" '"ok":true'
check "its container gone" "$(vm "sudo docker ps -aq --filter label=com.docker.compose.project=$S" | wc -l)" "0"
vm "sudo rm -rf $DIR" >/dev/null
