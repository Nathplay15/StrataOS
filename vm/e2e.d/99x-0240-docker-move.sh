# shellcheck shell=bash
# Moving Docker's data to another volume (0.24): a small app (busybox httpd
# serving its own data folder under <volume>/apps/, plus a Docker volume) is
# installed, the move is checked (room, estimate, refusals), then moved to
# the Btrfs volume "fast" (or another one): Docker's folder and the app's
# folder go there, the app serves the same data, the old copy is kept until
# deleted with the password typed again. Then (0.25) everything moves back
# to the system disk: Docker's folder to /var/lib/docker, the app's folder
# to where new apps go when no volume is chosen, the drop-in that made
# Docker wait for the volume removed. The NAS is left as before this
# section for the sections after it (z2-reboot checks Docker comes back from
# its folder, wherever it is). Pulls busybox (~2 MB).
section "Docker: moving its data to another volume (0.24)"

dmjob() { # dmjob <answer>: waits for the job (a move can take a while)
  local id st; id=$(echo "$1" | py 'print(d.get("id",""))' 2>/dev/null)
  [ -n "$id" ] || { echo "no-job: $1"; return; }
  for _ in $(seq 1 1200); do
    st=$(c GET "/api/jobs/$id" | py 'print(d["status"])'); [ "$st" != running ] && break; sleep 2
  done
  c GET "/api/jobs/$id" | py 'print(d["status"], d.get("error",""))'
}
dmget() { c GET /api/docker/data | py "$1"; }
dmcode() { "$@" -o /dev/null -w '%{http_code}'; }
web240() { vm "for i in \$(seq 1 30); do curl -s -m 3 http://127.0.0.1:8240/ | grep -q e2e-240 && curl -s -m 3 http://127.0.0.1:8240/ && break; sleep 2; done"; }

check "Docker installed" "$(dmget 'print(d["installed"])')" "True"
FROMVOL=$(dmget 'print(d["appsVolume"])')
ROOT0=$(dmget 'print(d["root"])')
# The target: "fast" (Btrfs) when it is not where things already are, else
# any other volume.
TO=$(c GET /api/docker/data | py '
vs=[v["path"] for v in d["volumes"] if v["path"] not in (d["rootVolume"], d["appsVolume"])]
f=[v for v in vs if v.endswith("/fast")]
print((f or vs or [""])[0])')
if [ -z "$FROMVOL" ] || [ -z "$TO" ]; then
  ok "move: not enough volumes on this NAS (not tried)"
else
  # ---- A small app with its data folder and a Docker volume ----
  S=e2e240
  APPDIR=$FROMVOL/apps/$S
  vm "sudo docker pull -q busybox:latest >/dev/null; sudo mkdir -p '$APPDIR/www' && echo 'e2e-240-data' | sudo tee '$APPDIR/www/index.html' >/dev/null" >/dev/null
  COMPOSE=$'services:\n  web:\n    image: busybox:latest\n    command: ["httpd", "-f", "-p", "80", "-h", "/www"]\n    restart: unless-stopped\n    ports:\n      - "8240:80"\n    volumes:\n      - ${WWW}:/www\n      - e2evol:/vol\nvolumes:\n  e2evol:\n'
  R=$(c POST /api/docker/stacks/import -d "$(python3 -c 'import json,sys; print(json.dumps({"name":sys.argv[1],"type":"file","compose":sys.argv[2],"env":"WWW=\""+sys.argv[3]+"\"\n","deploy":True}))' $S "$COMPOSE" "$APPDIR/www")")
  check "app installed" "$(dmjob "$(echo "$R" | py 'print(json.dumps(d.get("job") or {}))')")" "success"
  check "app serves its data" "$(web240)" "e2e-240-data"
  vm "sudo docker exec \$(sudo docker ps -q --filter label=com.docker.compose.project=$S) sh -c 'echo e2e-240-vol > /vol/mark'" >/dev/null
  check "app folder listed" "$(dmget 'print([a["from"] for a in d["apps"]])')" "$APPDIR"

  # ---- Check before the move ----
  check "check: not a data volume refused" "$(dmcode c POST /api/docker/data/check -d '{"volume":"/etc"}')" "400"
  check "check: unknown volume refused" "$(c POST /api/docker/data/check -d '{"volume":"/srv/strata/e2e-none"}')" "choose a mounted data volume"
  P=$(c POST /api/docker/data/check -d "{\"volume\":\"$TO\"}")
  check "check: room needed and free" "$(echo "$P" | py 'print(d["need"] > d["size"] > 0, d["free"] > d["need"])')" "True True"
  check "check: estimate of the stop" "$(echo "$P" | py 'print(d["estimate"] >= 120)')" "True"
  check "check: the app stops" "$(echo "$P" | py 'print(d["stacks"])')" "$S"
  check "check: app folder planned" "$(echo "$P" | py 'print([a["to"] for a in d["apps"]])')" "$TO/apps/$S"
  check "nothing to delete yet" "$(dmcode c DELETE /api/docker/data/old-copy -d "{\"password\":\"$ADMIN_PASS\"}")" "404"
  check "no move for a non-admin" "$(dmcode u POST /api/docker/data/move -d "{\"volume\":\"$TO\"}")" "403"

  # ---- The move ----
  R=$(c POST /api/docker/data/move -d "{\"volume\":\"$TO\"}")
  check "a second move is refused meanwhile" "$(c POST /api/docker/data/move -d "{\"volume\":\"$TO\"}")" "being moved"
  check "move job" "$(dmjob "$R")" "success"
  check "Docker's folder on the volume" "$(dmget 'print(d["root"], d["rootVolume"])')" "$TO/.strata-docker $TO"
  check "Docker uses it" "$(vm "sudo docker info -f '{{.DockerRootDir}} {{.Driver}}'")" "$TO/.strata-docker overlay2"
  check "daemon.json names it" "$(vm "sudo cat /etc/docker/daemon.json")" "\"data-root\": \"$TO/.strata-docker\""
  check "docker.service waits for the volume" "$(vm "systemctl show docker.service -p RequiresMountsFor")" "$TO"
  check "new apps go there" "$(dmget 'print(d["appsVolume"])')" "$TO"
  check "app folder on the volume" "$(vm "sudo cat '$TO/apps/$S/www/index.html'")" "e2e-240-data"
  check "stack names the new folder" "$(vm "sudo cat /var/lib/strata/stacks/$S/.env")" "$TO/apps/$S/www"
  check "app serves its data again" "$(web240)" "e2e-240-data"
  check "Docker volume moved with its data" "$(vm "sudo docker exec \$(sudo docker ps -q --filter label=com.docker.compose.project=$S) cat /vol/mark")" "e2e-240-vol"
  check "Docker answers again" "$(c GET /api/docker/info | py 'print(d["available"])')" "True"
  OLD=$(dmget 'print(" ".join(c["path"] for c in d["oldCopy"]))')
  check "old Docker folder kept" "$OLD" "$ROOT0.strata-old"
  check "old app folder kept" "$OLD" "$FROMVOL/.strata-apps.old/$S"
  check "old app folder no longer in place" "$(vm "sudo ls -d '$APPDIR' 2>&1")" "No such file"
  check "moving again to the same volume refused" "$(c POST /api/docker/data/check -d "{\"volume\":\"$TO\"}")" "already on this volume"

  # ---- Deleting the old copy (password typed again) ----
  check "delete without the password refused" "$(c DELETE /api/docker/data/old-copy)" "incorrect password"
  check "delete with a wrong password refused" "$(c DELETE /api/docker/data/old-copy -d '{"password":"wrong-e2e"}')" "incorrect password"
  check "old copy still there" "$(vm "sudo ls -d $OLD 2>&1 | grep -c 'No such file'")" "0"
  check "old copy deleted" "$(dmjob "$(c DELETE /api/docker/data/old-copy -d "{\"password\":\"$ADMIN_PASS\"}")")" "success"
  for p in $OLD; do
    check "gone: $p" "$(vm "sudo ls -d '$p' 2>&1")" "No such file"
  done
  check "no old copy listed" "$(dmget 'print(len(d["oldCopy"]))')" "0"
  check "app still serves its data" "$(web240)" "e2e-240-data"

  # ---- Back to the system disk (0.25) ----
  # Docker's folder goes back to /var/lib/docker, the app's folder to where
  # new apps go when no volume is chosen ($DEF, the first data volume).
  DEF=$(dmget 'print(d.get("defaultAppsVolume") or "")')
  APPBACK=$( [ -n "$DEF" ] && echo "$DEF/apps/$S" || echo "/srv/strata/apps/$S")
  check "the system disk is offered, with its room" "$(dmget 'print(d.get("systemRoot"), d.get("systemFree", 0) > 0)')" "/var/lib/docker True"
  check "check: no move back for a non-admin" "$(dmcode u POST /api/docker/data/check -d '{"volume":"system"}')" "403"
  P=$(c POST /api/docker/data/check -d '{"volume":"system"}')
  check "check: back to the system disk" "$(echo "$P" | py 'print(d.get("system"), d["from"], d["to"])')" "True $TO/.strata-docker /var/lib/docker"
  check "check: room on the system disk" "$(echo "$P" | py 'print(d["need"] > d["size"] > 0, d["free"] > d["need"])')" "True True"
  if [ "$DEF" = "$TO" ]; then
    check "check: the app's folder stays (new apps go there)" "$(echo "$P" | py 'print(d["apps"])')" "[]"
  else
    check "check: the app's folder goes where new apps go" "$(echo "$P" | py 'print([a["to"] for a in d["apps"]])')" "$APPBACK"
  fi
  R=$(c POST /api/docker/data/move -d '{"volume":"system"}')
  check "move back job" "$(dmjob "$R")" "success"
  check "Docker's folder on the system disk" "$(dmget 'print(d["root"], repr(d["rootVolume"]))')" "/var/lib/docker ''"
  check "Docker uses it" "$(vm "sudo docker info -f '{{.DockerRootDir}} {{.Driver}}'")" "/var/lib/docker overlay2"
  check "daemon.json no longer names a folder" "$(vm "sudo cat /etc/docker/daemon.json 2>/dev/null | grep -c data-root")" "0"
  check "the drop-in is gone" "$(vm "test -e /etc/systemd/system/docker.service.d/strata-data.conf && echo present || echo absent")" "absent"
  check "docker.service waits for no volume" "$(vm "systemctl show docker.service -p RequiresMountsFor -p DropInPaths | grep -c -e '$TO' -e strata-data")" "0"
  check "new apps go where they went before" "$(dmget 'print(d["appsVolume"] == d["defaultAppsVolume"])')" "True"
  check "stack names the app's folder" "$(vm "sudo cat /var/lib/strata/stacks/$S/.env")" "$APPBACK/www"
  check "app serves its data from there" "$(web240)" "e2e-240-data"
  check "Docker volume came back with its data" "$(vm "sudo docker exec \$(sudo docker ps -q --filter label=com.docker.compose.project=$S) cat /vol/mark")" "e2e-240-vol"
  OLD=$(dmget 'print(" ".join(c["path"] for c in d["oldCopy"]))')
  check "old Docker folder kept on the volume" "$OLD" "$TO/.strata-docker.strata-old"
  check "moving back again refused" "$(c POST /api/docker/data/check -d '{"volume":"system"}')" "already on the system disk"
  check "old copy deleted (password)" "$(dmjob "$(c DELETE /api/docker/data/old-copy -d "{\"password\":\"$ADMIN_PASS\"}")")" "success"
  for p in $OLD; do
    check "gone: $p" "$(vm "sudo ls -d '$p' 2>&1")" "No such file"
  done
  check "app still serves its data" "$(web240)" "e2e-240-data"

  # ---- Clean up (Docker back on the system disk, as before this section) ----
  c DELETE "/api/docker/stacks/$S?volumes=1" >/dev/null
  vm "sudo rm -rf '$APPBACK' '$TO/apps/$S'" >/dev/null
fi
