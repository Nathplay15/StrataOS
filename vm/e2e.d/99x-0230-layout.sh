# shellcheck shell=bash
# The new layout (0.23) in a real browser (vm/browser/layout-0230.cjs,
# Playwright Docker image; skipped without Docker): the phone home at 390 px
# and Photos' own tabs, dragging a desktop icon onto another (group kept on the
# NAS), the right-click menus of icons and groups, Files' copy / paste and
# properties, the Control Panel home and Security › Firewall, and the sign-in
# page with a two-factor code.
section "New layout 0.23 in a browser"

PW_IMAGE=mcr.microsoft.com/playwright:v1.65.1-noble
if command -v docker >/dev/null && { docker image inspect "$PW_IMAGE" >/dev/null 2>&1 || docker pull -q "$PW_IMAGE" >/dev/null 2>&1; }; then
  P=/srv/strata/main/Photos
  c POST /api/users -d '{"username":"e2elayadm","password":"Lay-Admin-2026","role":"admin"}' >/dev/null
  c POST /api/users -d '{"username":"e2elay2fa","password":"Lay-User-2026","role":"user"}' >/dev/null
  # Two-factor sign-in for e2elay2fa (its own session, then a code from the secret).
  J3=$(mktemp)
  curl -s -c "$J3" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B/api/login" -d '{"username":"e2elay2fa","password":"Lay-User-2026"}' >/dev/null
  SEC=$(curl -s -b "$J3" -c "$J3" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B/api/me/2fa/setup" -d '{"password":"Lay-User-2026"}' | py 'print(d["secret"])')
  check "2FA set up for the test account" "$(curl -s -b "$J3" -c "$J3" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B/api/me/2fa/enable" -d "{\"code\":\"$(python3 -I vm/totp.py "$SEC")\"}" | py 'print(len(d["recoveryCodes"]))')" "8"
  rm -f "$J3"
  # Files: a file to copy and a folder to paste into, in a folder the test user may write.
  vm "sudo rm -rf '$P/E2ELAY'; sudo mkdir -p '$P/E2ELAY/src' '$P/E2ELAY/dst' && echo hello | sudo tee '$P/E2ELAY/src/a.txt' >/dev/null && sudo chown -R --reference='$P' '$P/E2ELAY' && sudo chmod -R a+rwX '$P/E2ELAY'"
  PWM=${PW_MODULES:-}
  if [ -z "$PWM" ]; then
    mkdir -p "$TMP/pw" && docker run --rm -u "$(id -u):$(id -g)" -e HOME=/tmp -v "$TMP/pw:/pw" -w /pw "$PW_IMAGE" npm i --no-save --no-audit --no-fund playwright@1.65.1 >/dev/null 2>&1
    PWM=$TMP/pw/node_modules
  fi
  SHOTARGS=()
  [ -n "${LAY_SHOTS:-}" ] && mkdir -p "$LAY_SHOTS" && SHOTARGS=(-e LAY_SHOTS=/shots -v "$LAY_SHOTS:/shots")
  LR=$(docker run --rm --network host --ipc=host -u "$(id -u):$(id -g)" -e HOME=/tmp -e STRATA_URL="$B" \
    -e LAY_ADMIN=e2elayadm:Lay-Admin-2026 -e LAY_LOGIN="$USER_NAME:$USER_PASS" -e LAY_2FA="e2elay2fa:Lay-User-2026:$SEC" -e LAY_SHARE=Photos "${SHOTARGS[@]}" \
    -v "$PWM:/pw/node_modules:ro" -v "$PWD/vm/browser/layout-0230.cjs:/pw/layout-0230.cjs:ro" -w /pw "$PW_IMAGE" node layout-0230.cjs 2>&1)
  echo "$LR" | grep -i "error" | head -5 | sed 's/^/    /'
  val() { echo "$LR" | grep "^$1=" | head -1 | cut -d= -f2-; }
  check "phone: the home shows the NAS card" "$(val phone_home)" "1"
  check "phone: the home shows the app grid" "$(val phone_apps | py 'print(d >= 4)')" "True"
  check "phone: a button named Menu" "$(val phone_menu)" "1"
  check "phone: Photos has its own tabs" "$(val phone_tabs)" "Timeline|Browse|Albums|Settings"
  check "phone: the main bar steps aside" "$(val phone_mainbar)" "0"
  check "dragging an icon onto another makes a group" "$(val group)" "1"
  check "the group is kept on the NAS" "$(val group_saved)" "yes"
  check "right-click on a group" "$(val group_menu)" "Ungroup"
  check "ungrouped" "$(val ungroup)" "0"
  check "right-click on an icon" "$(val icon_menu)" "Open"
  check "Files: copy then paste" "$(val paste)" "yes"
  check "pasted on the NAS" "$(vm "cat '$P/E2ELAY/dst/a.txt'")" "hello"
  check "Files: properties in tabs" "$(val props)" "General|Permissions|Versions"
  check "Control Panel home in three groups" "$(val cp_home)" "3"
  check "Security › Firewall" "$(val cp_firewall)" "yes"
  check "sign-in page with a two-factor code" "$(val login_2fa)" "e2elay2fa"
  # Clean up: the test accounts, the folder, the test user's desktop.
  u PUT /api/me/desktop -d '{"groups":null,"icons":{},"uiMode":"classic"}' >/dev/null
  vm "sudo rm -rf '$P/E2ELAY'"
  c DELETE /api/users/e2elayadm >/dev/null
  c DELETE /api/users/e2elay2fa >/dev/null
else
  printf '  \033[33m- browser checks skipped: no Docker or no Playwright image\033[0m\n'
fi
