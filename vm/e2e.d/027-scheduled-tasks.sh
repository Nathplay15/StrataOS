# Scheduled tasks (sourced by vm/e2e-test.sh or vm/e2e-section.sh).
section "Scheduled tasks"
check "recommended plan" "$(c POST /api/schedules/defaults)" '"created":'
check "recommended plan marked" "$(c GET /api/schedules | py 'print([s.get("recommended") for s in d if s["name"] == "Short SMART test"])')" "[True]"
VID=$(c GET /api/storage/volumes | py 'print([v["id"] for v in d if v["name"]=="fast"][0])')
SID=$(c POST /api/schedules -d "{\"name\":\"t\",\"type\":\"snapshot\",\"cron\":\"0 * * * *\",\"enabled\":true,\"targetKind\":\"btrfs\",\"target\":\"$VID\",\"keepCount\":2}" | py 'print(d["id"])')
for _ in 1 2 3; do job "$(c POST /api/schedules/$SID/run)" >/dev/null; sleep 1.1; done
check "btrfs retention keeps 2" "$(c GET /api/storage/volumes/$VID/btrfs | py 'print(sum(1 for s in d["subvolumes"] if s["snapshot"] and not s.get("lockedUntil")))')" "2"
for id in $(c GET /api/schedules | py 'print(" ".join(s["id"] for s in d if s["type"]!="snapshot"))'); do
  name=$(c GET /api/schedules | py "print([s['name'] for s in d if s['id']=='$id'][0])")
  check "task: $name" "$(job "$(c POST /api/schedules/$id/run)")" "success"
done
