# shellcheck shell=bash
# App Center as a store (0.26): StrataOS's own apps are installed, disabled
# and uninstalled like store items. An app uninstalled keeping its data
# answers 404 "app not installed" to everyone, leaves the menus (GET /api/ui
# notInstalled) and the desktops, and finds its data when installed again;
# deleting the data asks for the password again. The core of the NAS cannot
# be uninstalled. A package app (text recognition) is uninstalled as a task,
# its Debian packages removed. The installed set is in the configuration
# backup. Everything is put back as it was at the end.
section "App Center: install, disable and uninstall apps"

jobw() {
  local id st; id=$(echo "$1" | py 'print(d.get("id",""))' 2>/dev/null)
  [ -n "$id" ] || { echo "no-job: $1"; return; }
  for _ in $(seq 1 900); do
    st=$(c GET "/api/jobs/$id" | py 'print(d["status"])'); [ "$st" != running ] && break; sleep 2
  done
  c GET "/api/jobs/$id" | py 'print(d["status"], d.get("error",""))'
}
code() { local m=$1 p=$2; shift 2; curl -s -o /dev/null -w '%{http_code}' -b "$J2" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
st() { c GET /api/store/builtin | py "m={x['id']:x for x in d}['$1']; print(m['installed'], m['enabled'])"; }
BEFORE=$(c GET /api/store/apps)

check "the store lists StrataOS's apps" "$(c GET /api/store/builtin | py 'print(len(d) >= 30, all("data" in x for x in d))')" "True True"
check "a user cannot use the store" "$(code GET /api/store/builtin)" "403"

# ---- A builtin app: uninstalled keeping its data, then installed again ----
c POST /api/store/builtin/kitty/install >/dev/null
KG=$(u POST /api/kitty -d '{"name":"Vacances e2e store","currency":"EUR"}' | py 'print(d.get("id",""))')
check "a kitty to keep" "$(printf %s "$KG" | wc -c | awk '{print ($1 > 0)}')" "1"
u PUT /api/me/desktop -d '{"icons":{"kitty":[3,4],"files":[0,0]}}' >/dev/null
check "uninstalled, data kept" "$(c POST /api/store/builtin/kitty/uninstall -d '{}' | py 'print([x["installed"] for x in d if x["id"]=="kitty"][0])')" "False"
check "its API answers 404 to a user" "$(code GET /api/kitty) $(u GET /api/kitty | py 'print(d["error"])')" "404 app not installed"
check "…and to an administrator" "$(c GET /api/kitty | py 'print(d["error"])')" "app not installed"
check "out of everyone's menus" "$(u GET /api/ui | py 'print("kitty" in d["notInstalled"], "kitty" in d["appsOff"])') $(c GET /api/ui | py 'print("kitty" in d["notInstalled"])')" "True True True"
check "its desktop icon removed" "$(u GET /api/me/desktop | py 'print(sorted((d.get("icons") or {}).keys()))')" "['files']"
check "its data kept on the NAS" "$(vm "sudo test -d /var/lib/strata/kitty && echo kept")" "kept"
check "installed again" "$(c POST /api/store/builtin/kitty/install | py 'print([x["installed"] for x in d if x["id"]=="kitty"][0])') $(code GET /api/kitty)" "True 200"
check "it finds its data" "$(u GET /api/kitty | py 'print("Vacances e2e store" in str(d))')" "True"

# ---- Disabled: kept installed, out of the users' menus, its API refused ----
check "disabled" "$(c POST /api/store/builtin/kitty/disable >/dev/null; st kitty)" "True False"
check "disabled: refused, in appsOff" "$(code GET /api/kitty) $(u GET /api/ui | py 'print("kitty" in d["appsOff"], "kitty" in d["notInstalled"])')" "403 True False"
check "its own switch follows" "$(c GET /api/kitty/settings | py 'print(d["off"])')" "True"
check "enabled again" "$(c POST /api/store/builtin/kitty/enable >/dev/null; st kitty) $(code GET /api/kitty)" "True True 200"
check "an app without a switch of its own: disabled" "$(c POST /api/store/builtin/agenda/disable >/dev/null; code GET /api/agenda/contacts; c POST /api/store/builtin/agenda/enable >/dev/null; echo " $(code GET /api/agenda/contacts)")" "403 200"

# ---- Uninstalled with its data: the password is asked again ----
check "deleting the data needs the password" "$(c POST /api/store/builtin/kitty/uninstall -d '{"deleteData":true,"password":"wrong"}' | py 'print(d["error"])')" "incorrect password"
check "still installed after a wrong password" "$(st kitty)" "True True"
check "uninstalled with its data" "$(c POST /api/store/builtin/kitty/uninstall -d "{\"deleteData\":true,\"password\":\"$ADMIN_PASS\"}" | py 'print([x["installed"] for x in d if x["id"]=="kitty"][0])')" "False"
check "its folder deleted" "$(vm "sudo test -e /var/lib/strata/kitty && echo there || echo gone")" "gone"
check "installed again, empty" "$(c POST /api/store/builtin/kitty/install >/dev/null; u GET /api/kitty | py 'print("Vacances e2e store" in str(d))')" "False"

# ---- The core of the NAS ----
check "Files cannot be uninstalled" "$(c POST /api/store/builtin/files/uninstall -d '{}' | py 'print(d["error"])')" "part of the system"
check "nor the storage" "$(c POST /api/store/builtin/storage/uninstall -d '{}' | py 'print(d["error"])')" "part of the system"

# ---- The configuration backup carries the installed set ----
check "installed set in the backup" "$(c POST /api/store/builtin/school/uninstall -d '{}' >/dev/null; c POST /api/config/export -d '{}' | py 'print(d["config"]["apps"].get("removed"))')" "['school']"

# ---- A package app: text recognition, removed as a task ----
OCR_BEFORE=$(c GET /api/system/components | py 'print(d.get("ocr"))')
[ "$OCR_BEFORE" = True ] || check "text recognition installed" "$(jobw "$(c POST /api/system/components/ocr/install)")" "success"
check "text recognition: what goes away" "$(c GET /api/system/components/ocr/uninstall | py 'print(d["installed"], len(d["packages"]) > 0)')" "True True"
check "text recognition uninstalled (task)" "$(jobw "$(c POST /api/system/components/ocr/uninstall -d '{}')")" "success"
check "its packages removed" "$(c GET /api/system/components | py 'print(d.get("ocr"))') $(vm "dpkg-query -W -f '\${db:Status-Abbrev}\n' tesseract-ocr 2>/dev/null | grep -c ^ii")" "False 0"
check "listed in the Task Center" "$(c GET /api/jobs | py 'print(any(j.get("title")=="Uninstall Text recognition (OCR)" for j in d))')" "True"
[ "$OCR_BEFORE" = True ] && check "text recognition back" "$(jobw "$(c POST /api/system/components/ocr/install)")" "success"

# ---- As it was ----
check "installed set restored" "$(c PUT /api/store/apps -d "$BEFORE" >/dev/null; c GET /api/store/apps)" "$BEFORE"
