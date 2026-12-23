# shellcheck shell=bash
# UX batch C (0.19.1): the getting-started list's four new steps (phone app,
# photo backup of a phone, USB copy, access from outside; skippable), the App
# Center catalog (technical notes moved to "before", licenses), and in a real
# browser (Playwright Docker image, skipped without Docker) the simple-mode
# menu in six places, its tabs, the desktop launcher, the getting-started
# list and the App Center rows.
section "UX C: six-place menu, getting started, App Center"
mb() { local t=$1 m=$2 p=$3; shift 3; curl -s -X "$m" -H "Authorization: Bearer $t" -H 'Content-Type: application/json' "$B$p" "$@"; }

# ---- Getting started: the new steps ----
c PUT /api/ui/start -d '{"hidden":false}' >/dev/null
for s in phoneApp phoneBackup usbCopy remoteAccess; do c PUT /api/ui/start -d "{\"unskip\":\"$s\"}" >/dev/null; done
check "the list has the four new steps" "$(c GET /api/ui/start | py 'print(all(k in d for k in ("phoneApp","phoneBackup","usbCopy","remoteAccess")), d["skipped"])')" "True []"
check "a core step cannot be skipped" "$(c PUT /api/ui/start -d '{"skip":"backup"}')" "unknown step"
check "an optional step is skipped" "$(c PUT /api/ui/start -d '{"skip":"usbCopy"}' | py 'print(d["skipped"])')" "['usbCopy']"
check "and taken back" "$(c PUT /api/ui/start -d '{"unskip":"usbCopy"}' | py 'print(d["skipped"])')" "[]"
check "skipping keeps the list shown" "$(c PUT /api/ui/start -d '{"skip":"remoteAccess"}' | py 'print(d["show"] or d["done"])')" "True"
c PUT /api/ui/start -d '{"unskip":"remoteAccess"}' >/dev/null

# A phone paired with the app ticks its step; a file its app sends ticks the photo backup.
PC=$(c POST /api/me/devices/pairing -d "{\"password\":\"$ADMIN_PASS\"}" | py 'print(d["code"])')
TX=$(curl -s -X POST "$B/api/mobile/pair" -d "{\"pairingCode\":\"$PC\",\"deviceName\":\"UXC e2e\",\"model\":\"Pixel 8\"}" | py 'print(d.get("token",""))')
check "phone paired" "$TX" "stdev_"
check "phone app step ticked" "$(c GET /api/ui/start | py 'print(d["phoneApp"])')" "True"
vm "sudo mkdir -p '$P/UXC' && sudo chmod 777 '$P/UXC'"
check "the app sends a photo" "$(mb "$TX" POST /api/mobile/uploads -d "{\"folder\":\"$P/UXC\",\"name\":\"IMG_UXC.jpg\",\"size\":0}" | py 'print(d.get("done"))')" "True"
check "photo backup step ticked" "$(c GET /api/ui/start | py 'print(d["phoneBackup"])')" "True"
XID=$(c GET /api/me/devices | py 'print(([x["id"] for x in d if x["name"]=="UXC e2e"] or [""])[0])')
[ -n "$XID" ] && c DELETE "/api/me/devices/$XID" >/dev/null
vm "rm -rf '$P/UXC'"
check "test phone revoked" "$(mb "$TX" GET /api/mobile/info -o /dev/null -w '%{http_code}')" "401"

# ---- App Center catalog ----
check "technical notes are a step before installing" "$(c GET /api/apps | py '
a={x["id"]:x for x in d["apps"]}
print("HTTPS" in a["actual"].get("before",""), "HTTPS" in a["actual"]["description"], "docker" in a["nodered"]["description"].lower(), bool(a["jellyfin"].get("before")))')" "True False False False"
check "licenses: Plex is proprietary, Jellyfin open source" "$(c GET /api/apps | py '
a={x["id"]:x for x in d["apps"]}
print(a["plex"].get("license"), a["jellyfin"].get("license"))')" "proprietary GPL-2.0-only"

# ---- In a browser (simple mode, French) ----
PW_IMAGE=mcr.microsoft.com/playwright:v1.65.1-noble
if command -v docker >/dev/null && { docker image inspect "$PW_IMAGE" >/dev/null 2>&1 || docker pull -q "$PW_IMAGE" >/dev/null 2>&1; }; then
  LV=$(c GET /api/ui | py 'print(d["level"])')
  c PUT /api/ui/level -d '{"level":"simple"}' >/dev/null
  c POST /api/users -d '{"username":"e2euxc","password":"Uxc-Pass-2026","role":"admin"}' >/dev/null
  PWM=${PW_MODULES:-}
  if [ -z "$PWM" ]; then
    mkdir -p "$TMP/pw" && docker run --rm -u "$(id -u):$(id -g)" -e HOME=/tmp -v "$TMP/pw:/pw" -w /pw "$PW_IMAGE" npm i --no-save --no-audit --no-fund playwright@1.65.1 >/dev/null 2>&1
    PWM=$TMP/pw/node_modules
  fi
  # UXC_SHOTS (optional): a folder of the host for screenshots.
  SHOTARGS=()
  [ -n "${UXC_SHOTS:-}" ] && mkdir -p "$UXC_SHOTS" && SHOTARGS=(-e UXC_SHOTS=/shots -v "$UXC_SHOTS:/shots")
  UR=$(docker run --rm --network host --ipc=host -u "$(id -u):$(id -g)" -e HOME=/tmp -e STRATA_URL="$B" -e UXC_LOGIN=e2euxc:Uxc-Pass-2026 "${SHOTARGS[@]}" \
    -v "$PWM:/pw/node_modules:ro" -v "$PWD/vm/browser/uxc-menu.cjs:/pw/uxc-menu.cjs:ro" -w /pw "$PW_IMAGE" node uxc-menu.cjs 2>&1)
  val() { echo "$UR" | grep "^$1=" | head -1 | cut -d= -f2-; }
  check "menu in six places" "$(val menu)" "Accueil|Fichiers et photos|Partage et utilisateurs|Sauvegarde|Applications|Réglages"
  check "space analyzer is a tab of Storage" "$(val tabs)" "Volumes|Disques|Analyseur d'espace|Doublons"
  check "desktop launcher in the same places" "$(val launcher)" "Accueil|Fichiers et photos|Partage et utilisateurs|Sauvegarde|Applications|Réglages"
  check "getting-started list shows nine steps" "$(val steps)" "9"
  check "the essentials row" "$(val essentials)" "jellyfin,immich,homeassistant,nextcloud,adguard,vaultwarden"
  check "StrataOS apps row" "$(val strata | py 'print(d >= 6)')" "True"
  check "no Docker in simple mode" "$(val docker)" "none"
  c DELETE /api/users/e2euxc >/dev/null
  c PUT /api/ui/level -d "{\"level\":\"$LV\"}" >/dev/null
else
  printf '  \033[33m- browser checks skipped: no Docker or no Playwright image\033[0m\n'
fi
