# shellcheck shell=bash
# Syncthing as a package (0.21): installed first as an App Center container
# with a folder of its own, moved to the package from apt.syncthing.net
# (signing key pinned) keeping its device ID and folder (its path now on the
# NAS), the sandbox (only the shares given; read-only = send only), the web
# interface behind StrataOS on port 7447 (one-time link, API key, nobody
# else), a device added, a backup task with it, the configuration backup
# section, then uninstalled with its data. Needs Internet (the image, the
# repository) and the share Media of 002-zfs.
section "Syncthing as a package"
MEDIA=/srv/strata/tank/media
STDATA=/srv/strata/main/apps/syncthing
jobw() {
  local id st; id=$(echo "$1" | py 'print(d.get("id",""))' 2>/dev/null)
  [ -n "$id" ] || { echo "no-job: $1"; return; }
  for _ in $(seq 1 900); do
    st=$(c GET "/api/jobs/$id" | py 'print(d["status"])'); [ "$st" != running ] && break; sleep 2
  done
  c GET "/api/jobs/$id" | py 'print(d["status"], d.get("error",""))'
}
stv() { c GET /api/syncthing | py "$1"; }
# The container's REST API, with the key of its config.xml.
ckey() { vm "sudo sed -n 's:.*<apikey>\(.*\)</apikey>.*:\1:p' '$STDATA/config.xml'"; }
capi() { local k; k=$(ckey); vm "curl -s -H 'X-API-Key: $k' -H 'Content-Type: application/json' $* "; }

check "not installed, the package is available here" "$(stv 'print(d["installed"], d["supported"], d.get("container", ""))')" "False True "
check "only shared folders are offered" "$(stv 'print([s["path"] for s in d["shares"]])')" "$MEDIA"
check "not installed: no setup" "$(c POST /api/syncthing/setup)" "not installed"
check "not installed: no link to its interface" "$(c POST /api/syncthing/open)" "not installed"

# ---- First as an App Center container, with a folder of its own ----
pull_image lscr.io/linuxserver/syncthing:latest
check "Syncthing installed as an app" "$(jobw "$(c POST /api/apps/syncthing/install -d "{\"name\":\"syncthing\",\"values\":{\"WEB_PORT\":\"8384\",\"DATA_DIR\":\"$STDATA\"}}")")" "success"
for _ in $(seq 1 60); do [ -n "$(ckey)" ] && break; sleep 2; done
for _ in $(seq 1 60); do [ -n "$(capi http://127.0.0.1:8384/rest/system/status | py 'print(d["myID"])' 2>/dev/null)" ] && break; sleep 2; done
CID=$(capi http://127.0.0.1:8384/rest/system/status | py 'print(d["myID"])')
check "the container has a device ID" "$CID" "-"
vm "sudo mkdir -p '$STDATA/data/e2e' && echo hello | sudo tee '$STDATA/data/e2e/hello.txt' >/dev/null && sudo chown -R 1000:1000 '$STDATA/data'"
capi -X POST http://127.0.0.1:8384/rest/config/folders -d "'{\"id\":\"e2e-fold\",\"label\":\"E2E\",\"path\":\"/data1/e2e\",\"type\":\"sendreceive\"}'" >/dev/null
check "a folder in the container" "$(capi http://127.0.0.1:8384/rest/config/folders | py 'print([(f["id"], f["path"]) for f in d])')" "('e2e-fold', '/data1/e2e')"
check "seen as an app that can move to the package" "$(stv 'print(d.get("container"), d["canMigrate"], d["installed"])')" "syncthing True False"

# ---- Moved to the package ----
check "moved to the package" "$(jobw "$(c POST /api/syncthing/migrate)")" "success"
check "now a package, migrated from the stack, running" "$(stv 'print(d["installed"], d.get("migratedFrom"), d["running"])')" "True syncthing True"
check "the same device ID" "$(stv 'print(d.get("deviceID"))')" "$CID"
check "the folder kept, at its path on the NAS" "$(stv 'print([(f["id"], f["path"]) for f in d["folders"]])')" "('e2e-fold', '$STDATA/data/e2e')"
check "package installed" "$(vm "dpkg-query -W -f '\${db:Status-Abbrev} \${Version}' syncthing" | tr -s ' ')" "ii 2."
check "repository apt.syncthing.net, stable-v2" "$(vm "cat /etc/apt/sources.list.d/syncthing.sources")" "Components: stable-v2"
check "signed by the pinned key" "$(vm "gpg --show-keys --with-colons /etc/apt/keyrings/syncthing.gpg | grep ^fpr")" "FBA2E162F2F44657B38F0309E5665F9BD5970C47"
check "preferred to Debian's package" "$(vm "apt-cache policy syncthing | sed -n 's/ *Candidate: *//p;s/ *Candidat : *//p'")" "2."
check "the container is stopped" "$(vm "docker ps --filter label=com.docker.compose.project=syncthing -q | wc -l")" "0"
check "its own system account" "$(vm "ps -o user= -p \$(systemctl show -p MainPID --value syncthing@syncthing)")" "syncthing"
check "web interface on the loopback only" "$(vm "ss -Hltn 'sport = :8384' | awk '{print \$4}'")" "127.0.0.1:8384"

# ---- Shared folders ----
check "a non-share folder is refused" "$(c PUT /api/syncthing/folders -d '{"folders":[{"src":"/srv/strata/main/apps"}]}')" "only shared folders"
KEEP=$(stv 'import json; print(json.dumps([{"src": b["src"], "rw": b.get("rw", False)} for b in d["binds"]]))')
FOLD=$(echo "$KEEP" | python3 -c "import sys,json; l=json.load(sys.stdin); l.append({'src':'$MEDIA','rw':True}); print(json.dumps({'folders':l}))")
check "Media given, may change files" "$(jobw "$(c PUT /api/syncthing/folders -d "$FOLD")")" "success"
check "Media is a two-way Syncthing folder" "$(stv 'print([(f["label"], f["type"]) for f in d["folders"] if f["path"]=="'"$MEDIA"'"])')" "('Media', 'sendreceive')"
check "its marker made" "$(vm "sudo test -d '$MEDIA/.stfolder' && echo yes")" "yes"
DI=$(vm "cat /etc/systemd/system/syncthing@syncthing.service.d/strataos.conf")
check "sandbox: system read-only" "$DI" "ProtectSystem=strict"
check "sandbox: only the shares given" "$DI" "TemporaryFileSystem=/srv/strata:ro"
check "sandbox: Media writable" "$DI" "BindPaths=$MEDIA:$MEDIA"
check "sandbox: the moved folder" "$DI" "BindPaths=$STDATA/data/e2e:$STDATA/data/e2e"
check "sandbox: StrataOS's state hidden" "$DI" "InaccessiblePaths=-/var/lib/strata"
MI=$(vm "sudo cat /proc/\$(systemctl show -p MainPID --value syncthing@syncthing)/mountinfo")
check "the service sees Media" "$MI" " $MEDIA "
NOTGIVEN=$(c GET /api/shares | py 'print(next((s["path"] for s in d if s.get("path") and s["path"] != "'"$MEDIA"'" and not "'"$MEDIA"'".startswith(s["path"]+"/") and not s["path"].startswith("'"$MEDIA"'/")), ""))')
if [ -z "$NOTGIVEN" ]; then ok "the service does not see a share not given (none here)"
else case "$MI" in *" $NOTGIVEN "*) ko "the service does not see a share not given" "$NOTGIVEN is mounted in its namespace" ;; *) ok "the service does not see a share not given" ;; esac; fi
FOLD=$(echo "$KEEP" | python3 -c "import sys,json; l=json.load(sys.stdin); l.append({'src':'$MEDIA','rw':False}); print(json.dumps({'folders':l}))")
check "Media read-only" "$(jobw "$(c PUT /api/syncthing/folders -d "$FOLD")")" "success"
check "Media sent only" "$(stv 'print([f["type"] for f in d["folders"] if f["path"]=="'"$MEDIA"'"])')" "sendonly"
check "sandbox: Media read-only" "$(vm "cat /etc/systemd/system/syncthing@syncthing.service.d/strataos.conf")" "BindReadOnlyPaths=$MEDIA:$MEDIA"
check "the service cannot write to Media" "$(vm "sudo nsenter -t \$(systemctl show -p MainPID --value syncthing@syncthing) -m touch '$MEDIA/e2e-st' 2>&1; sudo ls '$MEDIA/e2e-st' 2>&1")" "No such file"

# ---- A device ----
DEV=MFZWI3D-BONSGYC-YLTMRWG-C43ENR5-QXGZCMT-2LMQK3E-SWA5QFS-TXMKTAT
check "a bad device ID is refused" "$(c POST /api/syncthing/devices -d '{"id":"nope","name":"x"}')" "device ID"
MID=$(stv 'print([f["id"] for f in d["folders"] if f["path"]=="'"$MEDIA"'"][0])')
c POST /api/syncthing/devices -d "{\"id\":\"$(echo "$DEV" | tr '[:upper:]' '[:lower:]')\",\"name\":\"e2e phone\",\"folders\":[\"$MID\"]}" >/dev/null
check "the device added" "$(stv 'print([(x["name"], x["id"]) for x in d["devices"]])')" "('e2e phone', '$DEV')"
check "Media shared with it" "$(stv 'print([f["devices"] for f in d["folders"] if f["path"]=="'"$MEDIA"'"])')" "[1]"

# ---- Its web interface, through StrataOS only ----
for _ in $(seq 1 20); do vm "ss -Hltn 'sport = :7447' | grep -q LISTEN" && break; sleep 3; done
LINK=$(c POST /api/syncthing/open | py 'print(d["path"])')
check "a one-time link" "$LINK" "/strataos-open?t="
check "nothing without the link" "$(vm "curl -sk -o /dev/null -w '%{http_code}' https://127.0.0.1:7447/rest/system/status")" "401"
check "the link opens it" "$(vm "rm -f /tmp/st.jar; curl -sk -c /tmp/st.jar -o /dev/null -w '%{http_code}' 'https://127.0.0.1:7447$LINK'")" "303"
check "Syncthing answers through StrataOS" "$(vm "curl -sk -b /tmp/st.jar https://127.0.0.1:7447/rest/system/status")" "$CID"
check "the link works once" "$(vm "curl -sk -o /dev/null -w '%{http_code}' 'https://127.0.0.1:7447$LINK'")" "401"
check "its interface asks no password of its own" "$(vm "curl -sk -b /tmp/st.jar https://127.0.0.1:7447/ | grep -ci syncthing")" "1"
vm "rm -f /tmp/st.jar"

# ---- Backups ----
BT=$(c POST /api/backups -d '{"name":"e2e-syncthing","kind":"rsync","sources":[],"mediaServers":["syncthing"],"destType":"local","destPath":"/srv/strata/fast/e2e-st","cron":"","enabled":true}' | py 'print(d["id"])')
check "backup with Syncthing" "$(jobw "$(c POST /api/backups/"$BT"/run)")" "success"
check "its settings at the destination" "$(vm "sudo ls /srv/strata/fast/e2e-st/mediaservers/syncthing/var_lib_syncthing")" "cert.pem"
check "running again after the backup" "$(vm "systemctl is-active syncthing@syncthing")" "active"
c DELETE "/api/backups/$BT" >/dev/null
vm "sudo rm -rf /srv/strata/fast/e2e-st"
c POST /api/config/export -d '{"secrets":true,"passphrase":"e2e-syncthing-phrase"}' > "$TMP/st-cfg.json"
check "in the configuration backup, encrypted only" "$(grep -c "$CID" "$TMP/st-cfg.json")" "0"
python3 -c "import json,sys; print(json.dumps({'document': json.load(open(sys.argv[1])), 'passphrase': 'e2e-syncthing-phrase', 'sections': []}))" "$TMP/st-cfg.json" > "$TMP/st-cfg-body.json"
check "the import plans it as the same device" "$(c POST /api/config/preview -d @"$TMP/st-cfg-body.json" | py 'print([i["action"] for s in d["sections"] if s["id"]=="syncthing" for i in s["items"]])')" "['same']"

# ---- Uninstall (its data deleted here; the synced files stay) ----
check "Syncthing uninstalled" "$(jobw "$(c POST /api/system/components/syncthing/uninstall -d '{"deleteData":true}')")" "success"
check "package, source, account and settings gone" "$(vm "dpkg-query -W -f '\${db:Status-Abbrev}' syncthing 2>/dev/null | grep -c ^ii; ls /etc/apt/sources.list.d/syncthing.sources /var/lib/syncthing 2>&1 | grep -c 'No such'; getent passwd syncthing | wc -l")" "0
2
0"
check "the synced files stay" "$(vm "sudo cat '$STDATA/data/e2e/hello.txt'")" "hello"
check "its interface port closes" "$(sleep 35; vm "ss -Hltn 'sport = :7447' | wc -l")" "0"
check "the old container removed too" "$(jobw "$(c POST /api/apps/syncthing/uninstall -d '{"deleteData":true,"removeImages":true}')")" "success"
check "nothing installed any more" "$(stv 'print(d["installed"], d.get("container", ""))')" "False "
vm "sudo rm -rf '$MEDIA/.stfolder' '$MEDIA/e2e-st'"
