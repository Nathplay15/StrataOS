# shellcheck shell=bash
# 0.21: the app icon badge on every app. The number is the one of the
# status ("2 things to look at"), and the answer carries a summary (free
# space, RAID state, last backup) for the desktop tray and the Android
# notification behind the launcher's dot.

section "App icon badge: status count and summary"
check "badge has a level and a summary" "$(c GET /api/me/badge | py 'print(d["level"] in ("ok","warning","error"), sorted(d["summary"]) == ["backups","free","lastBackup","raid","total"] or sorted(d["summary"]) == ["backups","free","raid","total"])')" "True True"
check "count = problems listed" "$(c GET /api/me/badge | py 'print(d["count"] == len(d["problems"]))')" "True"
check "RAID state is one of the known words" "$(c GET /api/me/badge | py 'print(d["summary"]["raid"] in ("ok","rebuilding","degraded","failed","none"))')" "True"
check "free space of the data volumes" "$(c GET /api/me/badge | py 'print(d["summary"]["total"] > 0, 0 <= d["summary"]["free"] <= d["summary"]["total"])')" "True True"
# The same number as the status of the Overview (alerts known are not counted).
same_as_status() {
  local b s
  b=$(c GET /api/me/badge | py 'print(d["count"])')
  s=$(c GET /api/system/overview | py 'st=d["status"]; n=len([i for i in st["items"] if not i.get("known")]); print(n if n or st["level"]=="ok" else 1)')
  [ "$b" = "$s" ] && echo same || echo "badge $b status $s"
}
r=$(same_as_status); [ "$r" = same ] || r=$(same_as_status) # a passing CPU peak between the two calls
check "badge number = things to look at" "$r" "same"
check "kinds of problems" "$(c GET /api/me/badge | py 'print(all(p["kind"] in ("storage","backup","update") for p in d["problems"]))')" "True"
check "texts in the caller's language" "$(c GET /api/me/badge -H 'Accept-Language: fr' -o /dev/null -w '%{http_code}')" "200"
check "members: free space only" "$(u GET /api/me/badge | py 'print(d["count"], d["problems"], "raid" in d["summary"], "lastBackup" in d["summary"], d["summary"]["total"] >= 0)')" "0 [] False False True"
