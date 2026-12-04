# shellcheck shell=bash
# API contracts on a NAS with data: every GET route the web interface reads
# (frontend/scripts/api-contracts.mjs), as the administrator and as alice,
# checked against the type the page reads it with (vm/api-contracts.py): a
# required field missing, a list sent as null or a wrong type fails here,
# not in a page (the 0.15.1 media page crash). The fresh-NAS walk is in
# e2e-test.sh, right after the setup. Routes with a parameter are asked
# through the samples below, taken from what the suite created.
section "API contracts (NAS with data)"
P=/srv/strata/main/Photos
FILE=$(c GET "/api/files?path=$P" | py 'print([e["path"] for e in d.get("entries", d if isinstance(d, list) else []) if not e.get("dir") and not e.get("isDir")][0])' 2>/dev/null)
first() { c GET "$1" | py "x = d if isinstance(d, list) else d.get('$2', []); print(x[0]['$3'] if x else '')" 2>/dev/null; }
VOL=$(c GET /api/storage/volumes | py 'print([v["id"] for v in d if v["name"]=="fast"][0])' 2>/dev/null)
DISK=$(c GET /api/storage/disks | py 'print([x["path"] for x in d if x["serial"]=="STRATA-HDD-1"][0])' 2>/dev/null)
JOB=$(first /api/jobs "" id)
SCHED=$(c GET /api/schedules | py 'print([s["id"] for s in d if s.get("type")=="snapshot"][0])' 2>/dev/null)
STACK=$(first /api/docker/stacks "" name)
CONT=$(c GET /api/docker/containers | py 'print(d[0]["Id"] if d else "")' 2>/dev/null)
VMN=$(c GET /api/vms | py 'v = d.get("vms", d) if isinstance(d, dict) else d; print(v[0]["name"] if v else "")' 2>/dev/null)
LXC=$(first /api/lxc "" name)
PEER=$(c GET /api/vpn | py 'p = (d.get("config") or {}).get("peers") or []; print(p[0]["id"] if p else "")' 2>/dev/null)
SAMPLES=(
  "/api/files?path=$P" "/api/files/info?path=$P" "/api/files/properties?path=$P"
  "/api/files/snapshots?path=$P" "/api/files/versions?path=$P" "/api/files/recycle?share=Photos"
  "/api/users/$USER_NAME/quotas" "/api/me/activity?limit=50" "/api/system/events?limit=200"
  "/api/system/logs?unit=strata&lines=50" "/api/schedules/preview?cron=0+3+*+*+*"
  "/api/storagetools/analyzer?path=/srv/strata/main" "/api/restore/sources?path=$P"
  "/api/storage/trends/history?name=main" "/api/photos?offset=0&limit=50" "/api/photos/people"
  "/api/photos/search?q=plage"
)
[ -n "$FILE" ] && SAMPLES+=("/api/files/info?path=$FILE" "/api/files/properties?path=$FILE" "/api/files/versions?path=$FILE" "/api/files/hash?path=$FILE" "/api/files/tail?path=$FILE&bytes=200" "/api/files/content?path=$FILE")
[ -n "$VOL" ] && SAMPLES+=("/api/storage/volumes/$VOL/btrfs")
[ -n "$DISK" ] && SAMPLES+=("/api/storage/disks/smart?device=$DISK" "/api/storage/disks/history?device=$DISK")
[ -n "$JOB" ] && SAMPLES+=("/api/jobs/$JOB")
[ -n "$SCHED" ] && SAMPLES+=("/api/schedules/$SCHED/snapshots")
[ -n "$STACK" ] && SAMPLES+=("/api/docker/stacks/$STACK" "/api/docker/stacks/$STACK/logs?tail=50")
[ -n "$CONT" ] && SAMPLES+=("/api/docker/containers/$CONT")
[ -n "$VMN" ] && SAMPLES+=("/api/vms/$VMN/snapshots" "/api/vms/$VMN/console-log")
[ -n "$LXC" ] && SAMPLES+=("/api/lxc/$LXC" "/api/lxc/$LXC/snapshots")
[ -n "$PEER" ] && SAMPLES+=("/api/vpn/peers/$PEER/config")
contracts "with data, administrator" "$J" 150 "${SAMPLES[@]}"
contracts "with data, plain user" "$J2" 40 "${SAMPLES[@]}"
