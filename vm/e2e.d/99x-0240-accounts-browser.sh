# shellcheck shell=bash
# 0.24 Accounts in a real browser (vm/browser/accounts-0240.cjs, Playwright
# Docker image; skipped without Docker): a password change asked by an
# administrator, from the sign-in page through "Choose a new password" (a weak
# one refused by the hints) to the interface; then the invitation page on a
# phone, which makes an account that signs in.
section "Accounts 0.24 in a browser"

PW_IMAGE=mcr.microsoft.com/playwright:v1.65.1-noble
if command -v docker >/dev/null && { docker image inspect "$PW_IMAGE" >/dev/null 2>&1 || docker pull -q "$PW_IMAGE" >/dev/null 2>&1; }; then
  check "account with a change asked" "$(c POST /api/users -d '{"username":"e2ebrpw","password":"Browser-Old-Pass-1","role":"user","mustChange":true}' -o /dev/null -w '%{http_code}')" "200"
  R=$(c POST /api/accounts/invites -d "{\"days\":1,\"uses\":1,\"approval\":false,\"password\":\"$ADMIN_PASS\"}")
  TOKB=$(echo "$R" | py 'print(d["token"])') IDB=$(echo "$R" | py 'print(d["invite"]["id"])')
  PWM=${PW_MODULES:-}
  if [ -z "$PWM" ]; then
    mkdir -p "$TMP/pw" && docker run --rm -u "$(id -u):$(id -g)" -e HOME=/tmp -v "$TMP/pw:/pw" -w /pw "$PW_IMAGE" npm i --no-save --no-audit --no-fund playwright@1.65.1 >/dev/null 2>&1
    PWM=$TMP/pw/node_modules
  fi
  SHOTARGS=()
  [ -n "${ACC_SHOTS:-}" ] && mkdir -p "$ACC_SHOTS" && SHOTARGS=(-e ACC_SHOTS=/shots -v "$ACC_SHOTS:/shots")
  AR=$(docker run --rm --network host --ipc=host -u "$(id -u):$(id -g)" -e HOME=/tmp -e STRATA_URL="$B" \
    -e ACC_FORCE=e2ebrpw:Browser-Old-Pass-1:Browser-New-Pass-2026 -e ACC_INVITE="$TOKB:e2ebrinv:Browser-Inv-Pass-2026" "${SHOTARGS[@]}" \
    -v "$PWM:/pw/node_modules:ro" -v "$PWD/vm/browser/accounts-0240.cjs:/pw/accounts-0240.cjs:ro" -w /pw "$PW_IMAGE" node accounts-0240.cjs 2>&1)
  echo "$AR" | grep -iE "error|^gate_note=" | head -5 | sed 's/^/    /'
  val() { echo "$AR" | grep "^$1=" | head -1 | cut -d= -f2-; }
  check "sign-in leads to the password change" "$(val gate)" "required"
  check "nothing else answers meanwhile" "$(val gate_blocked)" "403"
  check "weak new password: button disabled" "$(val weak_disabled)" "true"
  check "weak new password: rules marked" "$(val weak_rules | py 'print(d >= 1)')" "True"
  check "password changed in the browser" "$(val changed)" "yes"
  check "the interface opens, nothing asked any more" "$(val me)" "e2ebrpw:none"
  check "new password works over SMB" "$(vm "smbclient -L //localhost -U 'e2ebrpw%Browser-New-Pass-2026' 2>&1 | grep -q IPC && echo signed-in")" "signed-in"
  check "invitation page on a phone" "$(val inv_form)" "1"
  check "account made from the invitation page" "$(val inv_done)" "yes"
  check "invited account signs in" "$(val inv_me)" "200:e2ebrinv"
  # Clean up.
  c DELETE "/api/accounts/invites/$IDB" >/dev/null
  c DELETE /api/users/e2ebrpw >/dev/null
  c DELETE /api/users/e2ebrinv >/dev/null
else
  printf '  \033[33m- browser checks skipped: no Docker or no Playwright image\033[0m\n'
fi
