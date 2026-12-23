# shellcheck shell=bash
# Meal planning (0.19.1): a plan is private to its owner (another account,
# an administrator included, gets 404 on every route), shared with a group
# whose members add and move meals; a meal is a recipe of the Recipes app
# (read with the caller's rights: someone who cannot read it sees only its
# title and gets none of its ingredients) or a free text; the week's
# ingredients feed the shopping list (the page adds them to the Lists app);
# a week is copied onto the next one; turned off, the app refuses its API.
section "Meal planning (private, shared, recipes, shopping ingredients)"

c POST /api/users -d '{"username":"e2emealm","password":"Meals-Pass-2026","role":"user"}' >/dev/null
c POST /api/users -d '{"username":"e2emealo","password":"Meals-Pass-2026","role":"user"}' >/dev/null
c POST /api/groups -d "{\"name\":\"e2emealfam\",\"members\":[\"$USER_NAME\",\"e2emealm\"]}" >/dev/null
JMM=$TMP/jmm JMO=$TMP/jmo
for who in "e2emealm:$JMM" "e2emealo:$JMO"; do
  curl -s -c "${who#*:}" -b "${who#*:}" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B/api/login" -d "{\"username\":\"${who%%:*}\",\"password\":\"Meals-Pass-2026\"}" >/dev/null
done
mm() { local me=$1 p=$2; shift 2; curl -s -b "$JMM" -c "$JMM" -X "$me" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
mo() { local me=$1 p=$2; shift 2; curl -s -b "$JMO" -c "$JMO" -X "$me" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }

MON=$(date -d "-$(( ($(date +%u) - 1) )) days" +%F)
TUE=$(date -d "$MON +1 day" +%F)
NEXT=$(date -d "$MON +7 days" +%F)

RID=$(u POST /api/recipes -d '{"title":"Gratin e2e","servings":4,"ingredients":["1 kg pommes de terre","50 cl crème","sel"]}' | py 'print(d["id"])')
check "recipe created" "${#RID}" "16"
PID=$(u POST /api/meals -d '{"name":"Repas e2e","servings":6}' | py 'print(d["id"])')
check "meal plan created" "${#PID}" "16"
check "a recipe as a meal: its title, the plan's servings" "$(u POST "/api/meals/$PID/meals" -d "{\"day\":\"$MON\",\"slot\":\"dinner\",\"recipe\":\"$RID\"}" | py 'print(d["title"], d["servings"], d["recipeOk"])')" "Gratin e2e 6 True"
MID=$(u POST "/api/meals/$PID/meals" -d "{\"day\":\"$MON\",\"slot\":\"lunch\",\"title\":\"Restes <b>x</b>\"}" | py 'print(d["id"])')
check "a free text as a meal" "${#MID}" "16"
check "the week, in order" "$(u GET "/api/meals/$PID?from=$MON" | py 'print([(m["slot"], m["title"]) for m in d["meals"]])')" "[('lunch', 'Restes <b>x</b>'), ('dinner', 'Gratin e2e')]"
check "bad servings refused" "$(u POST "/api/meals/$PID/meals" -d "{\"day\":\"$MON\",\"slot\":\"lunch\",\"title\":\"x\",\"servings\":500}" -o /dev/null -w '%{http_code}')" "400"

check "private: another account does not list it" "$(mo GET /api/meals | py 'print(len(d["plans"]))')" "0"
check "private: nor read it" "$(mo GET "/api/meals/$PID" -o /dev/null -w '%{http_code}')" "404"
check "private: nor an administrator" "$(c GET "/api/meals/$PID" -o /dev/null -w '%{http_code}')" "404"
check "private: nor add to it" "$(mo POST "/api/meals/$PID/meals" -d "{\"day\":\"$MON\",\"slot\":\"lunch\",\"title\":\"x\"}" -o /dev/null -w '%{http_code}')" "404"
check "private: nor read its ingredients" "$(mo GET "/api/meals/$PID/ingredients?from=$MON" -o /dev/null -w '%{http_code}')" "404"

check "a group alice is not in is refused" "$(u PUT "/api/meals/$PID" -d '{"share":{"mode":"group","group":"admins-nope"}}' -o /dev/null -w '%{http_code}')" "400"
u PUT "/api/meals/$PID" -d '{"share":{"mode":"group","group":"e2emealfam"}}' >/dev/null
check "shared with the group: the member sees it" "$(mm GET /api/meals | py 'print([p["name"] for p in d["plans"]])')" "Repas e2e"
check "outside the group: still nothing" "$(mo GET "/api/meals/$PID" -o /dev/null -w '%{http_code}')" "404"
check "the member moves a meal (drag and drop)" "$(mm PUT "/api/meals/$PID/meals/$MID" -d "{\"day\":\"$TUE\",\"slot\":\"dinner\"}" | py 'print(d["day"], d["slot"])')" "$TUE dinner"
check "the member cannot delete the plan" "$(mm DELETE "/api/meals/$PID" -o /dev/null -w '%{http_code}')" "403"
check "recipe not shared: only its title" "$(mm GET "/api/meals/$PID?from=$MON" | py 'print([(m["title"], m["recipeOk"]) for m in d["meals"] if m.get("recipe")])')" "[('Gratin e2e', False)]"
check "recipe not shared: no ingredients" "$(mm GET "/api/meals/$PID/ingredients?from=$MON" | py 'print(len(d["meals"]), sorted(o["why"] for o in d["others"]))')" "0 ['hidden', 'text']"
check "the owner gets the ingredients" "$(u GET "/api/meals/$PID/ingredients?from=$MON" | py 'm=d["meals"][0]; print(m["servings"], m["recipeServings"], len(m["ingredients"]))')" "6 4 3"
check "the member cannot plan a recipe not shared with them" "$(mm POST "/api/meals/$PID/meals" -d "{\"day\":\"$MON\",\"slot\":\"lunch\",\"recipe\":\"$RID\"}" -o /dev/null -w '%{http_code}')" "400"

check "copy the week onto the next one" "$(u POST "/api/meals/$PID/copy" -d "{\"from\":\"$MON\",\"to\":\"$NEXT\",\"days\":7}" | py 'print(d["copied"])')" "2"
check "copied once only" "$(u POST "/api/meals/$PID/copy" -d "{\"from\":\"$MON\",\"to\":\"$NEXT\",\"days\":7}" | py 'print(d["copied"])')" "0"
check "the next week is emptied" "$(mm POST "/api/meals/$PID/clear?from=$NEXT&days=7" | py 'print(d["removed"])')" "2"

check "data kept on the system disk, root only" "$(vm "sudo stat -c %a /var/lib/strata/meals/meals.json")" "600"

check "turned off by the administrator" "$(c PUT /api/meals/settings -d '{"off":true}' | py 'print(d["off"])')" "True"
check "the app refuses its API" "$(u GET /api/meals -o /dev/null -w '%{http_code}')" "403"
check "listed as off in the menus" "$(u GET /api/ui | py 'print("meals" in d["appsOff"])')" "True"
c PUT /api/meals/settings -d '{"off":false}' >/dev/null
check "on again: nothing lost" "$(u GET /api/meals | py 'print([p["name"] for p in d["plans"]])')" "Repas e2e"
check "a user cannot change the settings" "$(u PUT /api/meals/settings -d '{"off":true}' -o /dev/null -w '%{http_code}')" "403"

# Cleanup.
check "deleted by its owner" "$(u DELETE "/api/meals/$PID" -o /dev/null -w '%{http_code}')" "200"
u DELETE "/api/recipes/$RID" >/dev/null
c DELETE /api/groups/e2emealfam >/dev/null
c DELETE /api/users/e2emealm >/dev/null
c DELETE /api/users/e2emealo >/dev/null
rm -f "$JMM" "$JMO"
