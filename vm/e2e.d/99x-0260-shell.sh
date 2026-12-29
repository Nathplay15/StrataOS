# shellcheck shell=bash
# The desktop shell of 0.26 in a real browser (vm/browser/shell-0260.cjs,
# Playwright Docker image; skipped without Docker): the open windows inside
# the left pill of the top bar, the full-screen apps hiding the top bar, the
# widget edit mode (gallery, "−" badges, n/limit, Done), the bell's "See all",
# the Task Center tabs and the search overlay (chips, help results,
# highlighted words). The widget list keeps its format (API checks first).
section "Desktop shell 0.26: widgets edit mode, top bar, notifications, tasks, search"

check "every widget id still accepted" "$(u PUT /api/me/desktop -d '{"widgets":["start","device","status","resources","storage","apps","network","docker","vms","ups","backups","temps","notifications","activity","photos"],"widgetOpts":{"network":{"size":"l"}}}'; u GET /api/me/desktop | py 'print(len(d["widgets"]), d["widgetOpts"])')" "15 {'network': {'size': 'l'}}"
check "unknown widget still refused" "$(u PUT /api/me/desktop -d '{"widgets":["gallery"]}')" "unknown widget"
u PUT /api/me/desktop -d '{"widgets":null,"widgetOpts":{}}' >/dev/null

PW_IMAGE=mcr.microsoft.com/playwright:v1.65.1-noble
if command -v docker >/dev/null && { docker image inspect "$PW_IMAGE" >/dev/null 2>&1 || docker pull -q "$PW_IMAGE" >/dev/null 2>&1; }; then
  c POST /api/users -d '{"username":"e2eshell","password":"Shell-Admin-2026","role":"admin"}' >/dev/null
  PWM=${PW_MODULES:-}
  if [ -z "$PWM" ]; then
    mkdir -p "$TMP/pw" && docker run --rm -u "$(id -u):$(id -g)" -e HOME=/tmp -v "$TMP/pw:/pw" -w /pw "$PW_IMAGE" npm i --no-save --no-audit --no-fund playwright@1.65.1 >/dev/null 2>&1
    PWM=$TMP/pw/node_modules
  fi
  SHOTARGS=()
  [ -n "${SHELL_SHOTS:-}" ] && mkdir -p "$SHELL_SHOTS" && SHOTARGS=(-e SHELL_SHOTS=/shots -v "$SHELL_SHOTS:/shots")
  SR=$(docker run --rm --network host --ipc=host -u "$(id -u):$(id -g)" -e HOME=/tmp -e STRATA_URL="$B" \
    -e SHELL_ADMIN=e2eshell:Shell-Admin-2026 "${SHOTARGS[@]}" \
    -v "$PWM:/pw/node_modules:ro" -v "$PWD/vm/browser/shell-0260.cjs:/pw/shell-0260.cjs:ro" -w /pw "$PW_IMAGE" node shell-0260.cjs 2>&1)
  echo "$SR" | grep -i "error" | head -5 | sed 's/^/    /'
  val() { echo "$SR" | grep "^$1=" | head -1 | cut -d= -f2-; }
  check "top bar: the apps button comes first" "$(val pill_first)" "Main menu"
  check "top bar: open windows are icons inside the pill" "$(val pill_windows)" "1:Files:icon"
  check "apps: the top bar is hidden" "$(val launch_bar)" "hidden"
  check "apps: Esc closes them" "$(val launch_esc)" "0"
  check "widgets: edit mode from the desktop menu" "$(val edit_open)" "yes"
  check "widgets: count and limit" "$(val edit_count)" "(2/15)"
  check "widgets: added from the gallery" "$(val edit_add)" "device,status,network"
  check "widgets: removed with −" "$(val edit_remove)" "device,status"
  check "widgets: Done leaves the edit mode" "$(val edit_done)" "0"
  check "notifications: See all opens the full list" "$(val notif_all)" "yes"
  check "tasks: three tabs" "$(val tasks_tabs)" "Uploads|Files|Other"
  check "tasks: empty picture" "$(val tasks_empty)" "1"
  check "search: category chips" "$(val search_chips)" "All results|Files|Apps|Settings|Help|System"
  check "search: help articles found" "$(val search_help)" "yes"
  check "search: words highlighted" "$(val search_mark)" "yes"
  check "search: the Help chip shows help only" "$(val search_only_help)" "help"
  c DELETE /api/users/e2eshell >/dev/null
else
  printf '  \033[33m- browser checks skipped: no Docker or no Playwright image\033[0m\n'
fi
