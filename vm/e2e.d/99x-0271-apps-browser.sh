# shellcheck shell=bash
# The family apps used for real in a browser (vm/browser/apps-0271.cjs,
# Playwright Docker image; skipped without Docker): each one keeps what was
# typed after a fresh load (Notes froze on the first text until 0.27.0), and
# the links for other people open on a phone without an account.
section "Family apps in a browser (0.27.1)"

PW_IMAGE=mcr.microsoft.com/playwright:v1.65.1-noble
POOL=$(c GET /api/shares | py 'print(next((s["path"].rsplit("/",1)[0] for s in d if s["path"].startswith("/srv/strata/")), ""))')
if command -v docker >/dev/null && { docker image inspect "$PW_IMAGE" >/dev/null 2>&1 || docker pull -q "$PW_IMAGE" >/dev/null 2>&1; }; then
  check "account for the apps" "$(c POST /api/users -d '{"username":"e2eapps","password":"Apps-Pass-2026","role":"user"}' -o /dev/null -w '%{http_code}')" "200"
  c POST /api/shares -d "{\"name\":\"E2EApps\",\"path\":\"$POOL/E2EApps\",\"smb\":true,\"browseable\":true,\"permissions\":{\"e2eapps\":\"rw\"}}" >/dev/null
  PWM=${PW_MODULES:-}
  if [ -z "$PWM" ]; then
    mkdir -p "$TMP/pw" && docker run --rm -u "$(id -u):$(id -g)" -e HOME=/tmp -v "$TMP/pw:/pw" -w /pw "$PW_IMAGE" npm i --no-save --no-audit --no-fund playwright@1.65.1 >/dev/null 2>&1
    PWM=$TMP/pw/node_modules
  fi
  SHOTARGS=()
  [ -n "${APPS_SHOTS:-}" ] && mkdir -p "$APPS_SHOTS" && SHOTARGS=(-e APPS_SHOTS=/shots -v "$APPS_SHOTS:/shots")
  AR=$(docker run --rm --network host --ipc=host -u "$(id -u):$(id -g)" -e HOME=/tmp -e STRATA_URL="$B" -e APPS_ONLY="${APPS_ONLY:-}" \
    -e APPS_USER=e2eapps:Apps-Pass-2026 -e APPS_SHARE=E2EApps "${SHOTARGS[@]}" \
    -v "$PWM:/pw/node_modules:ro" -v "$PWD/vm/browser/apps-0271.cjs:/pw/apps-0271.cjs:ro" -w /pw "$PW_IMAGE" node apps-0271.cjs 2>&1)
  echo "$AR" | grep -iE "error" | cut -c1-500 | sed 's/^/    /'
  val() { echo "$AR" | grep "^$1=" | head -1 | cut -d= -f2-; }
  for a in notes lists budget meals chat parcels library upkeep garden warranty pets emergency papers files guests; do
    check "$a: typed, saved, still there" "$(val $a)" "kept"
  done
  check "guest pass: Wi-Fi code and page code" "$(val pass_codes)" "2"
  check "guest pass: says it opens at home only" "$(val pass_notice)" "home"
  check "the notes answer at once afterwards" "$(c GET /api/notes -m 5 -o /dev/null -w '%{http_code}')" "200"
  # Clean up.
  c DELETE /api/shares/E2EApps >/dev/null
  c DELETE /api/users/e2eapps >/dev/null
else
  printf '  \033[33m- browser checks skipped: no Docker or no Playwright image\033[0m\n'
fi
