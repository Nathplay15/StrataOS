# shellcheck shell=bash
# UX batch B (0.19.0): the interface style (desktop or simple) is kept per
# account, a backup to an unplugged USB disk does not count as a copy of the
# 3-2-1 rule (with the reason), and the global search finds the pages of this
# NAS from the names of Synology, QNAP, UGREEN and TerraMaster, in French and
# English (in a real browser: the Playwright Docker image, skipped without
# Docker; PW_MODULES: a node_modules folder with playwright 1.65.1, otherwise
# installed in the image).
section "UX B: style per account, unplugged USB backup, other NAS names"

# The style, per account, kept on the NAS.
check "style saved for the account" "$(c PUT /api/me/desktop -d '{"uiMode":"desktop"}' >/dev/null; c GET /api/me/desktop | py 'print(d.get("uiMode"))')" "desktop"
check "another account keeps its own" "$(u PUT /api/me/desktop -d '{"uiMode":"classic"}' >/dev/null; u GET /api/me/desktop | py 'print(d.get("uiMode"))'; c GET /api/me/desktop | py 'print(d.get("uiMode"))')" "classic
desktop"
J3=$TMP/j3
curl -s -c "$J3" -b "$J3" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B/api/login" -d "{\"username\":\"$USER_NAME\",\"password\":\"$USER_PASS\"}" >/dev/null
check "kept in a new session (another browser)" "$(curl -s -b "$J3" -H 'X-Strata: 1' "$B/api/me/desktop" | py 'print(d.get("uiMode"))')" "classic"
check "partial update keeps the style" "$(u PUT /api/me/desktop -d '{"accent":"#16a34a"}' >/dev/null; u GET /api/me/desktop | py 'print(d.get("uiMode"))')" "classic"
check "unknown style refused" "$(u PUT /api/me/desktop -d '{"uiMode":"fancy"}')" "unknown interface style"
u PUT /api/me/desktop -d '{"uiMode":"","accent":""}' >/dev/null
c PUT /api/me/desktop -d '{"uiMode":""}' >/dev/null

# A backup to a USB disk counts while the disk is there, not once it is unplugged.
# The 3-2-1 verdict without this disk, from the backups of other sections.
R0=$(c GET /api/system/overview | py "print(d['status']['protection'].get('ruleMet'))")
./vm/vm.sh usb-plug >/dev/null
UD=""
for _ in $(seq 1 20); do
  UD=$(c GET /api/backups/sources | py "print(([u['device'] for u in d.get('usb') or [] if u.get('blank')] or [''])[0])")
  [ -n "$UD" ] && break; sleep 2
done
check "blank USB disk found" "${UD:-none}" "/dev/"
UJ=$(c POST /api/storage/volumes -d "{\"name\":\"e2eusbb\",\"fsType\":\"ext4\",\"devices\":[\"$UD\"]}")
check "USB disk prepared for the backups" "$(job "$UJ")" "success"
UB=$(c POST /api/backups -d '{"name":"e2e-ux-usb","kind":"rsync","sources":["/srv/strata/main/Photos"],"destType":"local","destPath":"/srv/strata/e2eusbb/NAS backup","cron":"0 3 * * *","enabled":true}' | py 'print(d["id"])')
check "backup to the USB disk works" "$(job "$(c POST "/api/backups/$UB/run")")" "success"
check "it counts as a copy" "$(c GET /api/system/overview | py "p=d['status']['protection']; print(p['copies'] >= 1, [x for x in p.get('notCounting') or [] if x['name']=='e2e-ux-usb'])")" "True []"
C0=$(c GET /api/system/overview | py "print(d['status']['protection']['copies'])")
./vm/vm.sh usb-unplug >/dev/null
for _ in $(seq 1 20); do vm "mountpoint -q /srv/strata/e2eusbb" || break; sleep 2; done
check "volume of the unplugged disk not mounted" "$(vm "mountpoint -q /srv/strata/e2eusbb && echo mounted || echo gone")" "gone"
check "unplugged: not counted, with the reason" "$(c GET /api/system/overview | py "p=d['status']['protection']; print(p['copies'] == $C0 - 1, [(x['name'], x['why']) for x in p.get('notCounting') or [] if x['name']=='e2e-ux-usb'])")" "True [('e2e-ux-usb', 'disk not connected')]"
check "an unplugged backup disk is not a volume gone" "$(c GET /api/system/overview | py "print([i['key'] for i in d['status']['items'] if 'e2eusbb' in i['key']], [v.get('usb') for v in d['volumes'] if v['name']=='e2eusbb'])")" "[] [True]"
check "the 3-2-1 rule is as without it" "$(c GET /api/system/overview | py "print(d['status']['protection'].get('ruleMet'))")" "$R0"
check "status says its disk is not connected" "$(c GET /api/system/overview | py "print([i['key'] for i in d['status']['items'] if i.get('args')==['e2e-ux-usb']])")" "['The disk of the backup “{0}” is not connected']"
c DELETE "/api/backups/$UB" >/dev/null
UV=$(c GET /api/storage/volumes | py 'print(([v["id"] for v in d if v["name"]=="e2eusbb"] or [""])[0])')
[ -n "$UV" ] && c DELETE "/api/storage/volumes/$UV" >/dev/null
check "USB test volume forgotten" "$(c GET /api/storage/volumes | py 'print([v["name"] for v in d if v["name"]=="e2eusbb"])')" "[]"

# The global search, in a browser: names of other NAS open the same page here.
PW_IMAGE=mcr.microsoft.com/playwright:v1.65.1-noble
if command -v docker >/dev/null && { docker image inspect "$PW_IMAGE" >/dev/null 2>&1 || docker pull -q "$PW_IMAGE" >/dev/null 2>&1; }; then
  c POST /api/users -d '{"username":"e2esearch","password":"Search-Pass-2026","role":"admin"}' >/dev/null
  PWM=${PW_MODULES:-}
  if [ -z "$PWM" ]; then
    mkdir -p "$TMP/pw" && docker run --rm -u "$(id -u):$(id -g)" -e HOME=/tmp -v "$TMP/pw:/pw" -w /pw "$PW_IMAGE" npm i --no-save --no-audit --no-fund playwright@1.65.1 >/dev/null 2>&1
    PWM=$TMP/pw/node_modules
  fi
  search_names() {
    docker run --rm --network host --ipc=host -u "$(id -u):$(id -g)" -e HOME=/tmp -e STRATA_URL="$B" -e SEARCH_LOGIN=e2esearch:Search-Pass-2026 \
      -v "$PWM:/pw/node_modules:ro" -v "$PWD/vm/browser/search-names.cjs:/pw/search-names.cjs:ro" -w /pw "$PW_IMAGE" \
      node search-names.cjs "$@" 2>&1
  }
  SR=$(search_names "en=Hyper Backup,QuickConnect,myQNAPcloud,Container Station,UGREENlink,TNAS.online,Duple Backup,trash" \
    "fr=Centre de paquets,QuMagie,Hybrid Backup Sync,UGREENlink,TNAS.online,Download Station,corbeille,disque plein")
  while IFS='|' read -r lang name want; do
    check "search ($lang) “$name” opens $want" "$(echo "$SR" | grep -F "$lang|$name|" | head -1)" "$lang|$name|$want"
  done <<'LIST'
en|Hyper Backup|/backup
en|QuickConnect|/system/remote
en|myQNAPcloud|/system/remote
en|Container Station|/docker/containers
en|UGREENlink|/system/remote
en|TNAS.online|/system/remote
en|Duple Backup|/backup
en|trash|/files
fr|Centre de paquets|/apps
fr|QuMagie|/photos
fr|Hybrid Backup Sync|/backup
fr|UGREENlink|/system/remote
fr|TNAS.online|/system/remote
fr|Download Station|/downloads
fr|corbeille|/files
fr|disque plein|/storage/analyzer
LIST
  # 0.26.1: the page of an app not installed (App Center) is not offered
  # through these names either (administrators included), like in the menus.
  c POST /api/store/builtin/downloads/uninstall -d '{}' >/dev/null
  SR=$(search_names "en=Download Station" "fr=Download Station")
  check "search: both languages tried with Downloads not installed" "$(echo "$SR" | grep -c '^\(en\|fr\)|Download Station|')" "2"
  check "search: “Download Station” does not open Downloads while it is not installed" "$(echo "$SR" | grep -c '|/downloads$')" "0"
  check "Downloads installed again" "$(c POST /api/store/builtin/downloads/install | py 'print([x["installed"] for x in d if x["id"]=="downloads"][0])')" "True"
  c DELETE /api/users/e2esearch >/dev/null
else
  printf '  \033[33m- search in a browser skipped: no Docker or no Playwright image\033[0m\n'
fi
