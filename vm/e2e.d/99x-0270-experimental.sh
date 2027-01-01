# shellcheck shell=bash
# Experimental features (0.27): Android apps on the TV, macOS virtual
# machines, the ChatGPT account sign-in and Btrfs RAID 5/6 are off on a new
# NAS: their endpoints refuse with a clear message and the interface leaves
# them out (App Center, TV settings, assistant); only an administrator turns
# them on, and not off while Android apps or a ChatGPT account still run.
# In a browser (vm/browser/experimental-0270.cjs; skipped without Docker):
# hidden by default, shown with their badge after the switch. Put back off.
section "Experimental features: off by default, turned on by an administrator"

EXP="Experimental features to use it"
code() { local m=$1 p=$2; shift 2; curl -s -o /dev/null -w '%{http_code}' -b "$J" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
check "off on a new NAS" "$(c GET /api/ui | py 'print(d["experimental"])') $(c GET /api/ui/experimental | py 'print(d["enabled"], d["inUse"])')" "False False []"
check "users see it too (menus)" "$(u GET /api/ui | py 'print(d["experimental"])')" "False"
check "macOS VMs refused, with the reason" "$(c GET /api/vms/macos -w ' %{http_code}' | tr -d '\n')" "$EXP\"} 409"
check "macOS VM creation refused" "$(c POST /api/vms/macos -d '{"name":"e2e-mac"}' -w ' %{http_code}' | tr -d '\n')" "$EXP\"} 409"
check "Android apps cannot be turned on" "$(c PUT /api/system/hdmi/apps -d '{"android":true}' -w ' %{http_code}' | tr -d '\n') $(c GET /api/system/hdmi/apps | py 'print(d["android"]["enabled"])')" "409 False"
check "Android component install refused" "$(c POST /api/system/components/android/install -w ' %{http_code}' | tr -d '\n')" "$EXP\"} 409"
check "ChatGPT sign-in refused" "$(code POST /api/assistant/chatgpt/device/start -d '{}') $(code POST /api/assistant/chatgpt/start -d '{}')" "409 409"
check "no new ChatGPT provider" "$(c PUT /api/assistant/providers -d '{"providers":[{"id":"gptexp","name":"ChatGPT","kind":"chatgpt"}]}' -w ' %{http_code}' | tr -d '\n')" "$EXP\"} 409"
check "Btrfs RAID 5 volume refused before any disk is touched" "$(c POST /api/storage/volumes -d '{"name":"exp5","fsType":"btrfs","devices":["/dev/vdx","/dev/vdy"],"dataProfile":"raid5"}' -w ' %{http_code}' | tr -d '\n')" "$EXP\"} 409"
check "the message in the user's language" "$(curl -s -b "$J" -H 'X-Strata: 1' -H 'Accept-Language: fr' "$B/api/vms/macos")" "Fonctions expérimentales"
check "other features untouched" "$(code GET /api/vms/cloud-images) $(code GET /api/system/hdmi/apps)" "200 200"
check "a member cannot turn it on" "$(u PUT /api/ui/experimental -d '{"enabled":true}' -o /dev/null -w '%{http_code}')" "403"

check "turned on by an administrator" "$(c PUT /api/ui/experimental -d '{"enabled":true}' | py 'print(d["experimental"])') $(u GET /api/ui | py 'print(d["experimental"])')" "True True"
check "macOS versions offered" "$(code GET /api/vms/macos)" "200"
check "Android apps can be turned on" "$(c PUT /api/system/hdmi/apps -d '{"android":true}' >/dev/null; c GET /api/system/hdmi/apps | py 'print(d["android"]["enabled"])') $(c GET /api/ui/experimental | py 'print(d["inUse"])')" "True ['android']"
check "not turned off while Android apps run" "$(c PUT /api/ui/experimental -d '{"enabled":false}' -w ' %{http_code}' | tr -d '\n')" "turn them off first (TV and HDMI → Apps on the TV)\"} 409"
c PUT /api/system/hdmi/apps -d '{"android":false}' >/dev/null
check "turned off again" "$(c PUT /api/ui/experimental -d '{"enabled":false}' | py 'print(d["experimental"])') $(code GET /api/vms/macos)" "False 409"
check "both changes in the history" "$(c GET '/api/system/events?limit=50' | py 'print([e["message"] for e in d if "Experimental features turned" in e["message"]][:2])')" "['Experimental features turned off', 'Experimental features turned on']"

# ---- In a browser ----
PW_IMAGE=mcr.microsoft.com/playwright:v1.65.1-noble
if command -v docker >/dev/null && { docker image inspect "$PW_IMAGE" >/dev/null 2>&1 || docker pull -q "$PW_IMAGE" >/dev/null 2>&1; }; then
  c POST /api/users -d '{"username":"e2eexp","password":"Exp-Admin-2026","role":"admin"}' >/dev/null
  PWM=${PW_MODULES:-}
  if [ -z "$PWM" ]; then
    mkdir -p "$TMP/pw" && docker run --rm -u "$(id -u):$(id -g)" -e HOME=/tmp -v "$TMP/pw:/pw" -w /pw "$PW_IMAGE" npm i --no-save --no-audit --no-fund playwright@1.65.1 >/dev/null 2>&1
    PWM=$TMP/pw/node_modules
  fi
  ER=$(docker run --rm --network host --ipc=host -u "$(id -u):$(id -g)" -e HOME=/tmp -e STRATA_URL="$B" -e EXP_ADMIN=e2eexp:Exp-Admin-2026 \
    -v "$PWM:/pw/node_modules:ro" -v "$PWD/vm/browser/experimental-0270.cjs:/pw/experimental-0270.cjs:ro" -w /pw "$PW_IMAGE" node experimental-0270.cjs 2>&1)
  echo "$ER" | grep -i "error" | head -5 | sed 's/^/    /'
  val() { echo "$ER" | grep "^$1=" | head -1 | cut -d= -f2-; }
  check "browser: the Settings card, switch off" "$(val card) $(val switch)" "1 false"
  check "browser: hidden from the App Center" "$(val store) $(val store_badge)" "0 none"
  check "browser: no Android switch on the TV card" "$(val tv)" "0"
  check "browser: no ChatGPT account offered" "$(val chatgpt)" "0"
  check "browser: the switch turns them on" "$(val toggle) $(val switch_on) $(c GET /api/ui | py 'print(d["experimental"])')" "done true True"
  check "browser: in the App Center, with the badge" "$(val store_on) $(val store_badge_on)" "1 yes"
  check "browser: the Android switch on the TV card" "$(val tv_on)" "1"
  check "browser: the ChatGPT account offered" "$(val chatgpt_on)" "1"
  c DELETE /api/users/e2eexp >/dev/null
  c PUT /api/ui/experimental -d '{"enabled":false}' >/dev/null
else
  printf '  \033[33m- browser checks skipped: no Docker or no Playwright image\033[0m\n'
fi
