# shellcheck shell=bash
# Media servers integrated with the NAS (0.19.1): Jellyfin as an App Center
# container set up automatically (shared folders at the same paths,
# libraries, first-run wizard), moved to the package from repo.jellyfin.org
# keeping its data, the package's sandbox (only the media share, read-only
# by default), accounts for NAS users, folders changed, a backup task with
# the media server, then uninstalled. Plex from repo.plex.tv: signing key
# pinned, sandbox, claim needed, proprietary. Needs Internet (both
# repositories, the Jellyfin image) and the share Media of 002-zfs.
section "Media servers: Jellyfin and Plex"
# Printed after the section if a check failed (vm/e2e-test.sh).
E2E_DIAG="systemctl status --no-pager -n 0 jellyfin 2>&1 | head -5; sudo journalctl -u jellyfin --no-pager -n 40; for c in \$(sudo docker ps -aq --filter label=com.docker.compose.project=jellyfin); do sudo docker logs --tail 40 \$c 2>&1; done"
MEDIA=/srv/strata/tank/media
# jobw: like job, for long installs (image pull, packages): up to 30 minutes.
jobw() {
  local id st; id=$(echo "$1" | py 'print(d.get("id",""))' 2>/dev/null)
  [ -n "$id" ] || { echo "no-job: $1"; return; }
  for _ in $(seq 1 900); do
    st=$(c GET "/api/jobs/$id" | py 'print(d["status"])'); [ "$st" != running ] && break; sleep 2
  done
  c GET "/api/jobs/$id" | py 'print(d["status"], d.get("error",""))'
}
ms() { c GET /api/mediaservers | py "m={x['id']:x for x in d}['$1']; $2"; }
jfauth='Authorization: MediaBrowser Client="e2e", Device="e2e", DeviceId="e2e-native-media", Version="1.0"'
jflogin() { vm "curl -s -m 20 -X POST http://127.0.0.1:8096/Users/AuthenticateByName -H '$jfauth' -H 'Content-Type: application/json' -d '{\"Username\":\"$1\",\"Pw\":\"$2\"}'" | py 'print("token" if d.get("AccessToken") else d)' 2>/dev/null || echo refused; }
vm "sudo mkdir -p '$MEDIA/Films' '$MEDIA/Séries'"
# Films and series only: the share may also hold the photos of 015-photos.
FS='("Films", "Séries")'

check "two media servers, Plex proprietary" "$(c GET /api/mediaservers | py 'print([(x["id"], x["license"], x["mode"]) for x in d])')" "[('jellyfin', 'GPL-2.0-only', ''), ('plex', 'proprietary', '')]"
check "the package is advised here" "$(ms jellyfin 'print(m["advice"], m["nativeSupported"])')" "{'mode': 'native', 'reason': 'native'} True"
check "the Media share is given, read-only" "$(ms jellyfin 'print([(b.get("share"), b["src"], b.get("rw", False)) for b in m["binds"]])')" "('Media', '$MEDIA', False)"
check "libraries planned from its subfolders" "$(ms jellyfin 'print(sorted((l["name"], l["kind"]) for l in m["plan"] if l["name"] in '"$FS"'))')" "[('Films', 'movies'), ('Séries', 'tvshows')]"
check "not installed: no setup" "$(c POST /api/mediaservers/jellyfin/setup)" "not installed"
check "a bad Plex claim code is refused" "$(c POST /api/mediaservers/plex/claim -d '{"code":"nope"}')" "plex.tv/claim"

# ---- Jellyfin as an App Center container, set up on install ----
pull_image jellyfin/jellyfin:latest
check "Jellyfin installed as an app" "$(jobw "$(c POST /api/apps/jellyfin/install -d "{\"name\":\"jellyfin\",\"values\":{\"CONFIG_DIR\":\"/srv/strata/main/apps/jellyfin/config\",\"MEDIA_DIR\":\"$MEDIA\"}}")")" "success"
# .get: a setup that did not finish prints its problem instead of nothing.
check "set up in its container" "$(ms jellyfin 'print(m["mode"], m.get("stack"), m["connected"], m.get("admin"), sorted(x for x in m["libraries"] if x in '"$FS"'), m.get("problem", ""))')" "container jellyfin True admin ['Films', 'Séries'] "
check "the share is at the same path in the container" "$(vm "sudo cat /var/lib/strata/stacks/jellyfin/compose.media.yaml")" "target: \"$MEDIA\""
PW=$(c GET /api/mediaservers/jellyfin/admin | py 'print(d["password"])')
check "the administrator signs in to Jellyfin" "$(jflogin admin "$PW")" "token"
check "it can move to the package" "$(ms jellyfin 'print(m["canMigrate"])')" "True"

# ---- Moved to the package from repo.jellyfin.org ----
check "moved to the package" "$(jobw "$(c POST /api/mediaservers/jellyfin/migrate)")" "success"
check "now a package, migrated from the stack" "$(ms jellyfin 'print(m["mode"], m["migratedFrom"], m["running"])')" "native jellyfin True"
check "package installed" "$(vm "dpkg-query -W -f '\${db:Status-Abbrev}' jellyfin-server")" "ii"
check "repository signed by the pinned key" "$(vm "cat /etc/apt/sources.list.d/jellyfin.sources; gpg --show-keys --with-colons /etc/apt/keyrings/jellyfin.gpg | grep -m1 ^fpr")" "4918AABC486CA052358D778D49023CD01DE21A7B"
check "repository is repo.jellyfin.org" "$(vm "cat /etc/apt/sources.list.d/jellyfin.sources")" "URIs: https://repo.jellyfin.org/debian"
check "the container is stopped" "$(vm "docker ps --filter label=com.docker.compose.project=jellyfin -q | wc -l")" "0"
# Jellyfin may still be starting after the move on a slow machine (its
# first start on the package migrates the copied database): up to 10 minutes.
for _ in $(seq 1 200); do [ "$(jflogin admin "$PW")" = token ] && break; sleep 3; done
check "the same accounts after the move" "$(jflogin admin "$PW")" "token"
check "libraries kept" "$(ms jellyfin 'print(sorted(x for x in m["libraries"] if x in '"$FS"'))')" "['Films', 'Séries']"
DI=$(vm "cat /etc/systemd/system/jellyfin.service.d/strataos.conf")
check "sandbox: system read-only" "$DI" "ProtectSystem=strict"
check "sandbox: only the shares given" "$DI" "TemporaryFileSystem=/srv/strata:ro"
check "sandbox: Media read-only" "$DI" "BindReadOnlyPaths=$MEDIA:$MEDIA"
check "sandbox: StrataOS's state hidden" "$DI" "InaccessiblePaths=-/var/lib/strata"
MI=$(vm "cat /proc/\$(systemctl show -p MainPID --value jellyfin)/mountinfo")
check "the service sees Media" "$MI" " $MEDIA "
# A share that was not given to it (Photos may be, for the photos library).
c GET /api/mediaservers > "$TMP/msbinds.json"
NOTGIVEN=$(c GET /api/shares | py 'binds=[b["src"] for x in json.load(open("'"$TMP/msbinds.json"'")) if x["id"]=="jellyfin" for b in x["binds"]]
print(next((s["path"] for s in d if s.get("path") and not any(s["path"]==b or s["path"].startswith(b+"/") or b.startswith(s["path"]+"/") for b in binds)), ""))')
if [ -z "$NOTGIVEN" ]; then ok "the service does not see a share not given (none here)"
else case "$MI" in *" $NOTGIVEN "*) ko "the service does not see a share not given" "$NOTGIVEN is mounted in its namespace" ;; *) ok "the service does not see a share not given" ;; esac; fi
check "the service cannot write to Media" "$(vm "nsenter -t \$(systemctl show -p MainPID --value jellyfin) -m touch '$MEDIA/e2e-w' 2>&1; ls '$MEDIA/e2e-w' 2>&1")" "No such file"

# ---- Accounts, folders ----
AC=$(c POST /api/mediaservers/jellyfin/accounts -d '{"users":["alice"]}')
APW=$(echo "$AC" | py 'print(d["accounts"][0].get("password",""))')
check "an account for alice" "$(echo "$AC" | py 'print(d["accounts"][0]["user"])')" "alice"
check "alice signs in to Jellyfin" "$(jflogin alice "$APW")" "token"
check "a second time she already has one" "$(c POST /api/mediaservers/jellyfin/accounts -d '{"users":["alice"]}' | py 'print(d["accounts"][0].get("existed"))')" "True"
check "unknown user refused" "$(c POST /api/mediaservers/jellyfin/accounts -d '{"users":["nobody-e2e"]}')" "unknown user"
check "a non-share folder is refused" "$(c PUT /api/mediaservers/jellyfin/folders -d '{"folders":[{"src":"/srv/strata/main/apps"}]}')" "only shared folders"
check "Media made writable" "$(jobw "$(c PUT /api/mediaservers/jellyfin/folders -d "{\"folders\":[{\"src\":\"$MEDIA\",\"rw\":true}]}")")" "success"
check "sandbox: Media writable" "$(vm "cat /etc/systemd/system/jellyfin.service.d/strataos.conf")" "BindPaths=$MEDIA:$MEDIA"
check "still running" "$(ms jellyfin 'print(m["running"])')" "True"

# ---- Backup of the media server ----
BT=$(c POST /api/backups -d '{"name":"e2e-media","kind":"rsync","sources":[],"mediaServers":["jellyfin"],"destType":"local","destPath":"/srv/strata/fast/e2e-mediasrv","cron":"","enabled":true}' | py 'print(d["id"])')
check "backup with the media server" "$(jobw "$(c POST /api/backups/$BT/run)")" "success"
check "its data at the destination" "$(vm "sudo ls /srv/strata/fast/e2e-mediasrv/mediaservers/jellyfin; sudo grep -c /var/lib/jellyfin /srv/strata/fast/e2e-mediasrv/mediaservers/jellyfin/manifest.json")" "var_lib_jellyfin"
check "running again after the backup" "$(vm "systemctl is-active jellyfin")" "active"
c DELETE "/api/backups/$BT" >/dev/null
vm "rm -rf /srv/strata/fast/e2e-mediasrv"

# ---- Plex from repo.plex.tv ----
check "Plex installed from its repository" "$(jobw "$(c POST /api/system/components/plex/install)")" "success"
check "Plex repository signed by the pinned key" "$(vm "cat /etc/apt/sources.list.d/plex.list; gpg --show-keys --with-colons /etc/apt/keyrings/plexmediaserver.v2.gpg | grep -m1 ^fpr")" "6EFFEB478A6559D75C7C4FE706C521790B9CFFDE"
check "no second Plex source" "$(vm "grep -h '^deb' /etc/apt/sources.list.d/plexmediaserver.list 2>/dev/null | wc -l")" "0"
check "Plex sandboxed, running, waiting for its claim" "$(ms plex 'print(m["mode"], m["running"], m["claimed"])')" "native True False"
check "Plex sandbox" "$(vm "cat /etc/systemd/system/plexmediaserver.service.d/strataos.conf")" "BindReadOnlyPaths=$MEDIA:$MEDIA"
check "Plex answers" "$(vm "curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:32400/identity")" "200"

# ---- Uninstall (their data deleted here) ----
check "Plex uninstalled" "$(jobw "$(c POST /api/system/components/plex/uninstall -d '{"deleteData":true}')")" "success"
check "Jellyfin uninstalled" "$(jobw "$(c POST /api/system/components/jellyfin/uninstall -d '{"deleteData":true}')")" "success"
check "packages and sources gone" "$(vm "dpkg-query -W -f '\${db:Status-Abbrev}\n' jellyfin-server plexmediaserver 2>/dev/null | grep -c ^ii; ls /etc/apt/sources.list.d/jellyfin.sources /etc/apt/sources.list.d/plex.list 2>&1 | grep -c 'No such'")" "0
2"
check "the old container removed too" "$(jobw "$(c POST /api/apps/jellyfin/uninstall -d '{"deleteData":true,"removeImages":true}')")" "success"
check "nothing installed any more" "$(c GET /api/mediaservers | py 'print([x["mode"] for x in d])')" "['', '']"
vm "rmdir '$MEDIA/Films' '$MEDIA/Séries' 2>/dev/null; rm -f '$MEDIA/e2e-w'"
