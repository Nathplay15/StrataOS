# Docker stacks, advanced (0.19.1): compose check with the line of the
# error, import with a deploy webhook, services and per-service actions,
# deploy options, history and rollback, down keeping or removing volumes,
# auto-update settings, docker run conversion, container edit / duplicate /
# turn into a stack, adoption of a compose project made with the CLI, copy,
# backup and restore of a stack, private registries (a local registry:2,
# no outside account). Pulls traefik/whoami and registry:2 (~20 MB).
section "Docker: stacks, advanced (0.19.1)"

vm "sudo docker pull -q traefik/whoami:latest >/dev/null; sudo docker pull -q registry:2 >/dev/null" >/dev/null
# jsn KEY=VALUE…: a JSON object of strings (values from the environment, so
# that newlines and quotes need no escaping here).
jsn() { python3 -c 'import json,sys; print(json.dumps({k: v for k, v in (a.split("=", 1) for a in sys.argv[1:])}))' "$@"; }
# jobof JSON KEY: the job under KEY of an answer, for job().
jobof() { echo "$1" | py "import json; print(json.dumps(d.get('$2') or {}))"; }
web_ok() { vm "for i in \$(seq 1 20); do curl -s -m 3 http://127.0.0.1:$1/ | grep -q Hostname && echo up && break; sleep 1; done"; }
# Any web page (the container with a health check runs nginx: whoami has no
# shell for a health command).
web_any() { vm "for i in \$(seq 1 20); do curl -sf -m 3 -o /dev/null http://127.0.0.1:$1/ && echo up && break; sleep 1; done"; }
S=e2e191
WEB=$'services:\n  web:\n    image: traefik/whoami:latest\n    ports:\n      - "8191:80"\n    volumes:\n      - e2edata:/data\nvolumes:\n  e2edata:\n'

# ---- Check before deploy ----
BAD=$'services:\n  web:\n    image: traefik/whoami\n   ports: [80]\n'
check "YAML error found with its line" "$(c POST /api/docker/stacks/validate -d "$(jsn name=$S compose="$BAD")" | py 'print(d["ok"], d["issue"]["file"], d["issue"]["line"])')" "False compose 4"
UNK=$'services:\n  web:\n    image: traefik/whoami\n    portz: ["80"]\n'
check "unknown setting refused by docker compose" "$(c POST /api/docker/stacks/validate -d "$(jsn name=$S compose="$UNK")" | py 'print(d["ok"], d["issue"]["line"])')" "False 4"
check "bad .env line found" "$(c POST /api/docker/stacks/validate -d "$(jsn name=$S compose="$WEB" env=$'A=1\nnot a variable\n')" | py 'print(d["issue"]["file"], d["issue"]["line"])')" "env 2"
check "valid file accepted" "$(c POST /api/docker/stacks/validate -d "$(jsn name=$S compose="$WEB")" | py 'print(d["ok"])')" "True"
check "invalid file not saved" "$(c POST /api/docker/stacks -d "$(jsn name=$S compose="$BAD")")" "line 4"

# ---- Import with a webhook ----
R=$(c POST /api/docker/stacks/import -d "$(python3 -c 'import json,sys; print(json.dumps({"name":sys.argv[1],"type":"file","compose":sys.argv[2],"env":"SECRET_TOKEN=abc\n","webhook":True,"deploy":True}))' $S "$WEB")")
SECRET=$(echo "$R" | py 'print(d["secret"])')
check "import gives a webhook secret once" "${#SECRET}" "48"
check "imported and deployed" "$(job "$(jobof "$R" job)")" "success"
check "stack answers" "$(web_ok 8191)" "up"
check "secret not in the stack details" "$(c GET /api/docker/stacks/$S | py 'print(d["webhook"], d["source"]["type"], "webhook" in json.dumps(d["source"]))')" "True file False"
check "import into an existing name refused" "$(c POST /api/docker/stacks/import -d "$(jsn name=$S type=file compose="$WEB")")" "already exists"
check "loopback address refused for an import" "$(job "$(jobof "$(c POST /api/docker/stacks/import -d "$(jsn name=e2e191url type=url url=http://127.0.0.1:9/c.yml)")" job)")" "fail"
check "failed import leaves no stack" "$(c GET /api/docker/stacks | py 'print(any(s["name"]=="e2e191url" for s in d))')" "False"

H=$B/api/docker/hooks/$S
check "webhook without the secret: not found" "$(curl -s -X POST "$H")" "not found"
check "webhook with a wrong secret: not found" "$(curl -s -X POST -H "X-Strata-Token: x$SECRET" "$H")" "not found"
check "webhook of an unknown stack: not found" "$(curl -s -X POST -H "X-Strata-Token: $SECRET" "$B/api/docker/hooks/nope")" "not found"
WH=$(curl -s -X POST -H "X-Strata-Token: $SECRET" "$H")
check "webhook with the secret redeploys" "$(job "$(echo "$WH" | py 'print(json.dumps({"id": d["job"]}))')")" "success"
check "webhook rate-limited" "$(curl -s -X POST -H "X-Strata-Token: $SECRET" "$H")" "too many requests"
SIG=$(printf '{"ref":"main"}' | openssl dgst -sha256 -hmac "$SECRET" | sed 's/^.* //')
sleep 11
WH=$(curl -s -X POST -H "X-Hub-Signature-256: sha256=$SIG" --data '{"ref":"main"}' "$H")
check "webhook with a GitHub signature" "$(job "$(echo "$WH" | py 'print(json.dumps({"id": d.get("job","")}))')")" "success"
check "webhook turned off" "$(c PUT /api/docker/stacks/$S/source -d '{"webhook":"off"}'; curl -s -X POST -H "X-Strata-Token: $SECRET" "$H")" "not found"

# ---- Services ----
check "service listed with its port" "$(c GET /api/docker/stacks/$S/services | py 'w=[s for s in d["services"] if s["name"]=="web"][0]; print(w["image"], [p["host"] for p in w["ports"]], len(w["containers"]))')" "traefik/whoami:latest [8191] 1"
check "service logs" "$(c GET "/api/docker/stacks/$S/logs?service=web&tail=20" | py 'print("logs" in d)')" "True"
check "bad service name refused" "$(c POST '/api/docker/stacks/'$S'/services/a%20b/restart')" "invalid service name"
check "unknown service fails" "$(job "$(c POST /api/docker/stacks/$S/services/nope/restart)")" "fail"
check "service stopped" "$(job "$(c POST /api/docker/stacks/$S/services/web/stop)")" "success"
check "service is down" "$(c GET /api/docker/stacks/$S/services | py 'print(d["services"][0]["containers"][0]["state"])')" "exited"
check "service started" "$(job "$(c POST /api/docker/stacks/$S/services/web/start)")" "success"
check "service answers again" "$(web_ok 8191)" "up"

# ---- Deploy options ----
CID=$(vm "sudo docker ps -q --filter label=com.docker.compose.project=$S" | tr -d '\r')
check "deploy with recreate" "$(job "$(c POST /api/docker/stacks/$S/deploy -d '{"recreate":true}')")" "success"
CID2=$(vm "sudo docker ps -q --filter label=com.docker.compose.project=$S" | tr -d '\r')
check "containers recreated" "$([ -n "$CID2" ] && [ "$CID2" != "$CID" ] && echo yes)" "yes"
check "unknown profile name refused" "$(c PUT /api/docker/stacks/$S/profiles -d '{"profiles":["../x"]}')" "profile"

# ---- History and rollback ----
WEB2=${WEB//8191:80/8192:80}
c PUT /api/docker/stacks/$S -d "$(jsn compose="$WEB2" env=$'SECRET_TOKEN=abc\n')" >/dev/null
HID=$(c GET /api/docker/stacks/$S/history | py 'print(d[0]["id"])')
check "previous version kept in the history" "$(c GET /api/docker/stacks/$S/history/$HID | py 'print("8191:80" in d["compose"])')" "True"
check "bad history id refused" "$(c GET /api/docker/stacks/$S/history/..%2Fx)" "not found"
check "rollback and deploy" "$(job "$(c POST /api/docker/stacks/$S/history/$HID/restore -d '{"deploy":true}')")" "success"
check "rolled-back file in use" "$(c GET /api/docker/stacks/$S | py 'print("8191:80" in d["compose"])')$(web_ok 8191)" "Trueup"
check "rolled-over version kept too" "$(c GET /api/docker/stacks/$S/history | py 'print(len(d) >= 2)')" "True"

# ---- Auto-update settings ----
check "bad schedule refused" "$(c PUT /api/docker/stacks/$S/autoupdate -d '{"enabled":true,"cron":"nope"}')" "error"
c PUT /api/docker/stacks/$S/autoupdate -d '{"enabled":true,"cron":"0 4 * * *","notifyOnly":true}' >/dev/null
check "auto-update saved" "$(c GET /api/docker/stacks/$S | py 'print(d["autoUpdate"]["cron"], d["autoUpdate"]["notifyOnly"])')" "0 4 * * * True"

# ---- Copy, backup and restore ----
vm "sudo docker exec \$(sudo docker ps -q --filter label=com.docker.compose.project=$S) true 2>/dev/null; sudo sh -c 'echo e2e-191 > /var/lib/docker/volumes/${S}_e2edata/_data/mark'" >/dev/null
check "stack copied with its data" "$(job "$(c POST /api/docker/stacks/$S/clone -d '{"name":"e2e191copy","data":true}')")" "success"
check "copy saved, not started" "$(c GET /api/docker/stacks | py 'print([s["status"] for s in d if s["name"]=="e2e191copy"])')" "['"
check "copy has its own volume with the data" "$(vm "sudo cat /var/lib/docker/volumes/e2e191copy_e2edata/_data/mark")" "e2e-191"
check "copy has no auto-update" "$(c GET /api/docker/stacks/e2e191copy | py 'print("autoUpdate" in d)')" "False"
vm "sudo mkdir -p /srv/strata/main/e2e-stackbk" >/dev/null
check "backup outside the NAS folders refused" "$(c POST /api/docker/stacks/$S/backup -d '{"path":"/etc"}')" "error"
check "stack backed up" "$(job "$(c POST /api/docker/stacks/$S/backup -d '{"path":"/srv/strata/main/e2e-stackbk"}')")" "success"
check "backup holds the manifest and the volume" "$(vm "sudo ls /srv/strata/main/e2e-stackbk/$S /srv/strata/main/e2e-stackbk/$S/volumes" | tr '\n' ' ')" "manifest.json"
check "stack runs again after the backup" "$(web_ok 8191)" "up"
check "restore under a used name refused" "$(c POST /api/docker/stacks/restore -d "{\"path\":\"/srv/strata/main/e2e-stackbk/$S\"}")" "already exists"
check "restored under a new name" "$(job "$(c POST /api/docker/stacks/restore -d "{\"path\":\"/srv/strata/main/e2e-stackbk/$S\",\"name\":\"e2e191rest\"}")")" "success"
check "restored volume has the data" "$(vm "sudo cat /var/lib/docker/volumes/e2e191rest_e2edata/_data/mark")" "e2e-191"

# ---- Down keeping or removing volumes ----
check "down keeping volumes" "$(job "$(c POST /api/docker/stacks/e2e191rest/down -d '{"volumes":false}')")" "success"
check "volume kept" "$(vm "sudo docker volume ls -q | grep -c '^e2e191rest_e2edata$'")" "1"
check "down removing volumes" "$(job "$(c POST /api/docker/stacks/e2e191rest/down -d '{"volumes":true}')")" "success"
check "volume removed" "$(vm "sudo docker volume ls -q | grep -c '^e2e191rest_e2edata$'")" "0"

# ---- docker run conversion ----
CONV=$(c POST /api/docker/convert-run -d '{"command":"docker run -d --name my-app -p 8080:80 -v /srv/strata/main:/data:ro -e TZ=Europe/Paris --restart always --device /dev/dri --cap-add NET_ADMIN --weird-flag traefik/whoami"}')
check "docker run converted" "$(echo "$CONV" | py 'print(d["compose"])')" "8080:80"
check "conversion keeps volumes, devices and capabilities" "$(echo "$CONV" | py 'c=d["compose"]; print("/srv/strata/main:/data:ro" in c, "/dev/dri" in c, "NET_ADMIN" in c, "restart: always" in c)')" "True True True True"
check "unknown flag reported" "$(echo "$CONV" | py 'print(d["warnings"])')" "weird-flag"
check "not a docker run command refused" "$(c POST /api/docker/convert-run -d '{"command":"rm -rf /"}')" "error"

# ---- Containers: more settings, edit, duplicate, turn into a stack ----
check "bad capability refused" "$(c POST /api/docker/containers -d '{"name":"e2e191c","image":"traefik/whoami","capAdd":["NET ADMIN"]}')" "capabilit"
check "bad DNS refused" "$(c POST /api/docker/containers -d '{"name":"e2e191c","image":"traefik/whoami","dns":["not-an-ip"]}')" "DNS"
check "container with more settings" "$(job "$(c POST /api/docker/containers -d '{"name":"e2e191c","image":"nginx:alpine","ports":[{"host":8193,"container":80}],"env":{"E2E":"1"},"labels":{"e2e.label":"yes"},"capAdd":["NET_ADMIN"],"hostname":"e2ehost","dns":["192.0.2.53"],"timezone":"Europe/Paris","logMaxSize":"5m","logMaxFiles":2,"healthcheck":{"test":"true","interval":5,"timeout":3,"retries":2},"start":true}')")" "success"
check "settings applied" "$(vm "sudo docker inspect -f '{{.Config.Hostname}} {{.HostConfig.CapAdd}} {{.HostConfig.Dns}} {{.HostConfig.LogConfig.Config}} {{index .Config.Labels \"e2e.label\"}}' e2e191c")" "e2ehost [NET_ADMIN] [192.0.2.53] map[max-file:2 max-size:5m] yes"
check "timezone and health check applied" "$(vm "sudo docker inspect -f '{{json .Config.Env}} {{json .Config.Healthcheck.Test}}' e2e191c")" '"TZ=Europe/Paris"'
SPEC=$(c GET /api/docker/containers/e2e191c/spec)
check "settings read back" "$(echo "$SPEC" | py 's=d["spec"]; print(s["timezone"], s["hostname"], s["logMaxSize"], s["healthcheck"]["test"], d["stack"])')" "Europe/Paris e2ehost 5m true "
EDIT=$(echo "$SPEC" | py 's=d["spec"]; s["env"]["E2E"]="2"; s["hostname"]="edited"; print(json.dumps(s))')
check "container edited" "$(job "$(c PUT /api/docker/containers/e2e191c -d "$EDIT")")" "success"
check "edit applied, other settings kept" "$(vm "sudo docker inspect -f '{{.Config.Hostname}} {{json .Config.Env}} {{.HostConfig.CapAdd}}' e2e191c")" "edited"
check "edited container answers" "$(web_any 8193)" "up"
check "no leftover container after the edit" "$(vm "sudo docker ps -a --format '{{.Names}}' | grep -c e2e191c-strata-old")" "0"
DUP=$(echo "$SPEC" | py 's=d["spec"]; s["name"]="e2e191d"; s["ports"]=[]; s["start"]=True; print(json.dumps(s))')
check "container duplicated" "$(job "$(c POST /api/docker/containers -d "$DUP")")" "success"
check "copy has the same settings" "$(vm "sudo docker inspect -f '{{.HostConfig.CapAdd}} {{index .Config.Labels \"e2e.label\"}}' e2e191d")" "[NET_ADMIN] yes"
SCID=$(vm "sudo docker ps -q --filter label=com.docker.compose.project=$S" | tr -d '\r')
check "stack container cannot be edited" "$(c PUT /api/docker/containers/$SCID -d "$EDIT")" "edit the stack"
TS=$(c POST /api/docker/containers/e2e191c/to-stack -d '{"name":"e2e191ts","deploy":true}')
check "container turned into a stack" "$(job "$(jobof "$TS" job)")" "success"
check "stack replaces the container" "$(vm "sudo docker inspect -f '{{index .Config.Labels \"com.docker.compose.project\"}}' e2e191c")" "e2e191ts"
check "stack keeps the port and settings" "$(c GET /api/docker/stacks/e2e191ts | py 'c=d["compose"]; print("8193:80" in c, "NET_ADMIN" in c, "Europe/Paris" in c)')$(web_any 8193)" "True True Trueup"

# ---- Adopt a compose project made with the command line ----
vm "sudo mkdir -p /root/e2e-adopt && printf 'services:\n  app:\n    image: traefik/whoami:latest\n    ports:\n      - \"8194:80\"\n' | sudo tee /root/e2e-adopt/compose.yaml >/dev/null && sudo docker compose --project-directory /root/e2e-adopt -f /root/e2e-adopt/compose.yaml -p e2e191adopt up -d >/dev/null 2>&1" >/dev/null
check "foreign compose project found" "$(c GET /api/docker/compose-projects | py 'print([(p["name"], p["readable"]) for p in d if p["name"]=="e2e191adopt"])')" "('e2e191adopt', True)"
check "project adopted" "$(c POST /api/docker/compose-projects/e2e191adopt/adopt)" "warnings"
check "adopted stack listed and still running" "$(c GET /api/docker/stacks | py 'print([s["status"] for s in d if s["name"]=="e2e191adopt"])')$(web_ok 8194)" "running"
check "adopted stack restarts from its own folder" "$(job "$(c POST /api/docker/stacks/e2e191adopt/restart)")$(web_ok 8194)" "success up"
check "adopted project no longer foreign" "$(c GET /api/docker/compose-projects | py 'print(any(p["name"]=="e2e191adopt" for p in d))')" "False"

# ---- Private registries (local registry:2, no outside account) ----
vm "sudo docker rm -f e2e191reg >/dev/null 2>&1; sudo docker run -d --name e2e191reg -p 127.0.0.1:5191:5000 registry:2 >/dev/null
  for i in \$(seq 1 30); do curl -s http://127.0.0.1:5191/v2/ >/dev/null && break; sleep 1; done" >/dev/null
check "registry without a password refused" "$(c POST /api/docker/registries -d '{"server":"localhost:5191","username":"e2e"}')" "password"
check "registry saved" "$(c POST /api/docker/registries -d '{"server":"localhost:5191","username":"e2e","password":"Strata-Test-2026"}'; c GET /api/docker/registries | py 'print([(r["server"], r["username"], "password" in r) for r in d])')" "('localhost:5191', 'e2e', False)"
check "same registry twice refused" "$(c POST /api/docker/registries -d '{"server":"localhost:5191","username":"x","password":"y"}')" "already saved"
check "login stored for docker, readable by root only" "$(vm "sudo stat -c %a /var/lib/strata/docker-config/config.json; sudo grep -c localhost:5191 /var/lib/strata/docker-config/config.json")" "600"
check "password not in the API answers" "$(c GET /api/docker/registries)" "e2e"
RID=$(c GET /api/docker/registries | py 'print([r["id"] for r in d if r["server"]=="localhost:5191"][0])')
check "registry edited, password kept" "$(c PUT /api/docker/registries/$RID -d '{"server":"localhost:5191","username":"e2e2","password":""}'; c GET /api/docker/registries | py 'print([r["username"] for r in d])')" "e2e2"
c DELETE /api/docker/registries/$RID >/dev/null
check "registry removed" "$(c GET /api/docker/registries)$(vm "sudo test -e /var/lib/strata/docker-config/config.json && echo kept || echo gone")" "[]gone"

# ---- Clean up ----
for st in $S e2e191copy e2e191rest e2e191ts e2e191adopt; do c DELETE "/api/docker/stacks/$st?volumes=1" >/dev/null; done
c DELETE /api/docker/containers/e2e191d >/dev/null
vm "sudo docker rm -f e2e191reg >/dev/null 2>&1; sudo rm -rf /root/e2e-adopt /srv/strata/main/e2e-stackbk" >/dev/null
check "test stacks removed" "$(c GET /api/docker/stacks | py 'print(sum(s["name"].startswith("e2e191") for s in d))')" "0"
