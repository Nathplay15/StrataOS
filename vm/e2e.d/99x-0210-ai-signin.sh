# shellcheck shell=bash
# 0.21: sign-in with other AI accounts. Mistral, DeepSeek, Kimi and Anthropic
# document no sign-in usable by an app on a NAS, so the API-key setup is
# made easy: the presets say so, the pasted key is cleaned, and a refusal is
# said in plain words (the provider's answer kept as the detail).

section "AI providers: API key made easy"
check "no sign-in at the four providers" "$(c GET /api/assistant/presets | py 'print(sorted(p["id"] for p in d["presets"] if p.get("noSignIn")))')" "['anthropic', 'deepseek', 'kimi', 'mistral']"
check "Mistral key page from its documentation" "$(c GET /api/assistant/presets | py 'print([p["keyUrl"] for p in d["presets"] if p["id"]=="mistral"][0])')" "https://console.mistral.ai/home?profile_dialog=api-keys"
check "no account sign-in offered" "$(c GET /api/assistant/oauth/providers)" "[]"
check "a key with spaces is refused before sending" "$(c POST /api/assistant/presets/check -d '{"preset":"deepseek","key":"sk-12345 67890 abcdef"}')" "contains spaces"
check "a cut key is refused before sending" "$(c POST /api/assistant/presets/check -d '{"preset":"kimi","key":"sk-123"}')" "too short"
check "said in the caller's language" "$(c POST /api/assistant/presets/check -H 'Accept-Language: fr' -d '{"preset":"kimi","key":"sk-123"}')" "trop courte"
check "members cannot test keys" "$(u POST /api/assistant/presets/check -d '{"preset":"kimi","key":"sk-1234567890abcdef"}' -o /dev/null -w '%{http_code}')" "403"
# A refusal by the real provider (only when the VM reaches it): a copied
# "Bearer " and quotes are removed, the 401 is explained, the answer kept.
if vm 'curl -s -o /dev/null -m 15 -w "%{http_code}" https://api.deepseek.com/models' | grep -q 401; then
  OUT=$(c POST /api/assistant/presets/check -d '{"preset":"deepseek","key":" \"Bearer wrong-key-e2e-0123456789\" "}')
  check "a wrong key is explained" "$OUT" "DeepSeek refused the key"
  check "with the provider's answer as detail" "$(echo "$OUT" | py 'print(d.get("code"), "401" in d.get("detail",""))')" "auth True"
fi
