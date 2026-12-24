# shellcheck shell=bash
# 0.16: AI providers in one click (the presets table and the key test) and
# the number on the icon of the installed web app (problems counted).

section "AI providers in one click"
check "nine presets" "$(c GET /api/assistant/presets | py 'print(sorted(p["id"] for p in d["presets"]))')" "['anthropic', 'deepseek', 'gemini', 'groq', 'kimi', 'mistral', 'ollama', 'openai', 'openrouter']"
check "cloud presets on https with a key page" "$(c GET /api/assistant/presets | py 'print(all(p["url"].startswith("https://") and p["keyUrl"].startswith("https://") for p in d["presets"] if p["needsKey"]))')" "True"
check "Claude spoken to natively" "$(c GET /api/assistant/presets | py 'print([p["url"] for p in d["presets"] if p.get("native")=="anthropic"])')" "https://api.anthropic.com/v1"
check "a key is required" "$(c POST /api/assistant/presets/check -d '{"preset":"mistral","key":""}')" "paste the API key"
check "unknown preset refused" "$(c POST /api/assistant/presets/check -d '{"preset":"nope","key":"x"}' -o /dev/null -w '%{http_code}')" "400"
check "local preset tested without a key" "$(c POST /api/assistant/presets/check -d '{"preset":"ollama"}')" "assistant endpoint"
check "members cannot use the presets" "$(u GET /api/assistant/presets -o /dev/null -w '%{http_code}')" "403"
# A wrong key is reported by the provider (only when the VM reaches it).
if vm 'curl -s -o /dev/null -m 15 -w "%{http_code}" https://api.mistral.ai/v1/models' | grep -q 401; then
  check "a wrong key is refused by the provider" "$(c POST /api/assistant/presets/check -d '{"preset":"mistral","key":"wrong-key-e2e-0123456789"}')" "Mistral refused the key"
fi

section "App icon badge"
check "badge state" "$(c GET /api/me/badge | py 'print(type(d["count"]).__name__, d["enabled"], d["count"] == len(d["problems"]))')" "int True True"
BASE=$(c GET /api/me/badge | py 'print(d["count"])')
BID=$(c POST /api/backups -d '{"name":"e2e badge","kind":"rsync","sources":["/srv/strata/main/Photos"],"destType":"ssh","host":"127.0.0.1","port":1,"user":"nobody","destPath":"/tmp/e2e-badge","cron":"","enabled":true}' | py 'print(d.get("id",""))')
check "failing backup run" "$(job "$(c POST "/api/backups/$BID/run")")" "failed"
check "a failed backup counts" "$(c GET /api/me/badge | py "print(d['count'] == $BASE + 1, any(p['message'].startswith('e2e badge') for p in d['problems']))")" "True True"
check "badge turned off" "$(c PUT /api/me/badge -d '{"enabled":false}' >/dev/null; c GET /api/me/badge | py 'print(d["enabled"], d["count"])')" "False 0"
c PUT /api/me/badge -d '{"enabled":true}' >/dev/null
check "members get no number" "$(u GET /api/me/badge | py 'print(d["count"], d["problems"])')" "0 []"
[ -n "$BID" ] && c DELETE "/api/backups/$BID" >/dev/null
