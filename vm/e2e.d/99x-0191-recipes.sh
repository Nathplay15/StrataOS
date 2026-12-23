# shellcheck shell=bash
# Recipes app (0.19.1): a recipe with ingredients, steps, tags and a photo;
# private to its owner (another account, even an administrator, gets "not
# found"), shared with an account read only then with editing; search;
# imports refused for internal addresses (the NAS never fetches them); the
# app turned off by an administrator leaves the menus (GET /api/ui appsOff);
# the recipes in the encrypted configuration backup.
section "Recipes app: recipes, sharing, photos, import checks, turned off"

RID=$(u POST /api/recipes -d '{"title":"Tarte e2e","servings":4,"prepMin":20,"cookMin":45,"ingredients":["200 g farine","3 pommes","# Pâte","100 g beurre"],"steps":["Mélanger.","Cuire 45 minutes."],"tags":["dessert","e2e"]}' | py 'print(d.get("id",""))')
check "recipe created by the user" "id length ${#RID}" "id length 16"
[ -n "$RID" ] || RID=none
check "recipe read back" "$(u GET "/api/recipes/$RID" | py 'print(d["title"], d["servings"], len(d["ingredients"]), len(d["steps"]), d["mine"], d["canEdit"])')" "Tarte e2e 4 4 2 True True"
check "empty name refused" "$(u POST /api/recipes -d '{"title":"  "}')" "the recipe needs a name"
check "bad source refused" "$(u POST /api/recipes -d '{"title":"x","source":"javascript:alert(1)"}')" "web address"

# A photo: the type comes from the content (an SVG is refused).
printf '\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89' > "$TMP/r.png"
PID=$(curl -s -b "$J2" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/octet-stream' --data-binary "@$TMP/r.png" "$B/api/recipes/$RID/photos" | py 'print(d.get("id",""))')
check "photo added" "id length ${#PID}" "id length 16"
check "SVG refused as a photo" "$(curl -s -b "$J2" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/octet-stream' --data-binary '<svg onload="alert(1)"/>' "$B/api/recipes/$RID/photos")" "not a photo"
check "photo served as an image, sandboxed" "$(curl -s -b "$J2" -H 'X-Strata: 1' -D - -o /dev/null "$B/api/recipes/$RID/photos/$PID" | tr -d '\r' | grep -iE '^(content-type|content-security-policy):' | sort | tr '\n' ' ')" "image/png"

# Private: another account and the administrator get "not found".
J4=$TMP/j4
c POST /api/users -d '{"username":"e2erecipes","password":"Recipes-Pass-2026","role":"user"}' >/dev/null
curl -s -c "$J4" -b "$J4" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B/api/login" -d '{"username":"e2erecipes","password":"Recipes-Pass-2026"}' >/dev/null
ro() { local m=$1 p=$2; shift 2; curl -s -b "$J4" -c "$J4" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
rcode() {
  local body='{}'
  [ -n "${4:-}" ] && body=$4
  curl -s -o /dev/null -w '%{http_code}' -b "$1" -X "$2" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$3" -d "$body"
}
check "other account: recipe not found" "$(rcode "$J4" GET "/api/recipes/$RID") $(rcode "$J4" PUT "/api/recipes/$RID" '{"title":"pwned"}') $(rcode "$J4" DELETE "/api/recipes/$RID") $(rcode "$J4" GET "/api/recipes/$RID/photos/$PID")" "404 404 404 404"
check "administrator: recipe not found either" "$(rcode "$J" GET "/api/recipes/$RID") $(rcode "$J" PUT "/api/recipes/$RID/share" '{"users":["admin"]}')" "404 404"
check "not in the other account's list" "$(ro GET /api/recipes | py 'print(len(d["recipes"]))')" "0"

# Shared read only, then with editing.
check "shared with the other account" "$(u PUT "/api/recipes/$RID/share" -d '{"users":["e2erecipes"]}' | py 'print(d["share"]["users"], d["share"].get("edit", False))')" "['e2erecipes'] False"
check "unknown account refused" "$(u PUT "/api/recipes/$RID/share" -d '{"users":["nobody-e2e"]}')" "unknown account"
check "the other account reads it" "$(ro GET "/api/recipes/$RID" | py 'print(d["title"], d["mine"], d["canEdit"], d["share"]["users"])')" "Tarte e2e False False []"
check "read only: change refused" "$(rcode "$J4" PUT "/api/recipes/$RID" '{"title":"x"}') $(rcode "$J4" DELETE "/api/recipes/$RID") $(rcode "$J4" PUT "/api/recipes/$RID/share" '{"users":[]}')" "403 403 403"
check "favourite of the other account" "$(ro PUT "/api/recipes/$RID/favorite" -d '{"favorite":true}' | py 'print(d["favorite"])')" "True"
u PUT "/api/recipes/$RID/share" -d '{"users":["e2erecipes"],"edit":true}' >/dev/null
check "with editing: the other account changes it" "$(ro PUT "/api/recipes/$RID" -d '{"servings":6}' | py 'print(d["servings"], d["updatedBy"])')" "6 e2erecipes"
check "a stale revision is refused" "$(rcode "$J2" PUT "/api/recipes/$RID" '{"rev":1,"servings":2}')" "409"
check "search by ingredient" "$(ro GET '/api/recipes?q=pommes' | py 'print([r["title"] for r in d["recipes"]])')" "['Tarte e2e']"
check "search by tag" "$(u GET '/api/recipes?tag=e2e' | py 'print(len(d["recipes"]), "e2e" in d["tags"])')" "1 True"

# Import: only public web pages; internal addresses never fetched.
for U in "http://127.0.0.1:7070/" "http://192.0.2.1/recette" "http://[::1]/" "file:///etc/passwd" "http://169.254.169.254/latest/meta-data/"; do
  check "import refused: $U" "$(u POST /api/recipes/import -d "{\"url\":\"$U\"}")" "public web page"
done

# Turned off by an administrator: refused and out of the menus; recipes kept.
check "a user cannot change the settings" "$(rcode "$J2" PUT /api/recipes/settings '{"off":true}')" "403"
check "turned off" "$(c PUT /api/recipes/settings -d '{"off":true}' | py 'print(d["off"], d["count"] >= 1)')" "True True"
check "refused while off" "$(rcode "$J2" GET /api/recipes)" "403"
check "out of the users' menus" "$(u GET /api/ui | py 'print("recipes" in (d.get("appsOff") or []))')" "True"
c PUT /api/recipes/settings -d '{"off":false}' >/dev/null
check "back on, recipe kept" "$(u GET "/api/recipes/$RID" | py 'print(d["title"])')" "Tarte e2e"

# In the encrypted configuration backup (never in the plain part).
EXP=$(c POST /api/config/export -d '{"secrets":true,"passphrase":"Recipes-Backup-2026"}')
check "configuration backup: not in clear" "$(echo "$EXP" | grep -c 'Tarte e2e')" "0"

# A deleted account takes its recipes with it.
c DELETE /api/users/e2erecipes >/dev/null
check "owner deletes the recipe" "$(rcode "$J2" DELETE "/api/recipes/$RID")" "200"
check "gone" "$(rcode "$J2" GET "/api/recipes/$RID")" "404"
