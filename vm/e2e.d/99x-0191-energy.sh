# shellcheck shell=bash
# 0.19.1 "quiet and frugal": spin-down per volume (with its warnings),
# scheduled sleep, what the apps need to wake the NAS, the energy report;
# then the staged rollout of StrataOS updates, with a local signed APT
# repository of fake "strataos" packages (never installed) whose control
# files carry Strata-Released / Strata-Security, and automatic updates run
# as simulations through the test hook (like 93-updates).
section "Energy: per volume, sleep, wake info, report"
OFF='"schedule":{"enabled":false,"days":[]},"rules":[]'
E=$(c GET /api/energy)
check "volumes and sleep reported" "$(echo "$E" | py 'print(isinstance(d["volumes"], list), d["sleep"] in (True, False))')" "True True"
check "invalid volume refused" "$(c PUT /api/energy -d '{"spindownMin":20,'"$OFF"',"volumes":{"lvm:x":10}}')" "invalid volume"
check "invalid per-volume delay refused" "$(c PUT /api/energy -d '{"spindownMin":20,'"$OFF"',"volumes":{"vol:x":999}}')" "invalid spin-down delay"
check "invalid currency refused" "$(c PUT /api/energy -d '{"spindownMin":20,'"$OFF"',"currency":"EUROS"}')" "invalid currency"
check "negative price refused" "$(c PUT /api/energy -d '{"spindownMin":20,'"$OFF"',"price":-1}')" "invalid price or power"
# A volume with hard disks (the VM's disks may report as rotating): its own
# delay is kept, the warnings follow its kind.
KEY=$(echo "$E" | py 'v=d["volumes"]; print(v[0]["key"] if v else "")')
if [ -n "$KEY" ]; then
  check "own delay saved" "$(c PUT /api/energy -d '{"spindownMin":20,'"$OFF"',"volumes":{"'"$KEY"'":10}}' >/dev/null; c GET /api/energy | py 'v=[x for x in d["volumes"] if x["key"]=="'"$KEY"'"][0]; print(v.get("min"), "shortWear" in v["warnings"], d["config"]["volumes"])')" "10 True {'$KEY': 10}"
  check "zfs pool warned" "$(c GET /api/energy | py 'print(all("zfs" in v["warnings"] for v in d["volumes"] if v["kind"]=="zfs"))')" "True"
else
  check "no volume on hard disks in this VM" "$(echo "$E" | py 'print(d["volumes"])')" "[]"
fi
# Scheduled sleep: saved when the machine can sleep, refused otherwise (never run here).
S='{"spindownMin":0,"schedule":{"enabled":false,"days":[]},"rules":[{"id":"nap","enabled":true,"action":"sleep","days":[0,1,2,3,4,5,6],"time":"02:15"}]}'
if [ "$(echo "$E" | py 'print(d["sleep"])')" = True ]; then
  check "sleep rule saved and planned" "$(c PUT /api/energy -d "$S" >/dev/null; c GET /api/energy | py 'print(d["nextAction"]["action"], d["nextAction"]["time"][11:16])')" "sleep 02:15"
else
  check "sleep refused when the machine cannot sleep" "$(c PUT /api/energy -d "$S")" "cannot sleep"
fi
check "unknown action still refused" "$(c PUT /api/energy -d '{"spindownMin":0,'"$OFF"',"rules":[{"id":"x","enabled":true,"action":"hibernate","days":[1],"time":"01:00"}]}')" "unknown power action"
# What the apps keep to wake the NAS: any signed-in user (and device) reads it.
check "wake info for a user" "$(u GET /api/energy/wakeinfo | py 'print(isinstance(d["cards"], list), d["port"], bool(d["hostname"]))')" "True 9 True"
CARDS=$(c GET /api/energy | py 'print(",".join(n["name"] for n in d["nics"] if n["supported"]))')
if [ -n "$CARDS" ]; then
  IF=${CARDS%%,*}
  c PUT /api/energy -d '{"spindownMin":0,'"$OFF"',"wol":["'"$IF"'"]}' >/dev/null
  check "wake info lists the card with its broadcast" "$(u GET /api/energy/wakeinfo | py 'c=d["cards"][0]; print(c["iface"], len(c["mac"]), len(c["broadcasts"]) > 0)')" "$IF 17 True"
else
  check "no card with Wake-on-LAN: nothing to wake" "$(u GET /api/energy/wakeinfo | py 'print(d["cards"])')" "[]"
fi
# Energy report: the typical power entered when nothing measures it.
c PUT /api/energy -d '{"spindownMin":0,'"$OFF"',"price":0.25,"currency":"€","typicalWatts":20}' >/dev/null
R=$(c GET /api/energy/report)
check "report of 12 months, this one so far" "$(echo "$R" | py 'import datetime; r=d["report"]; print(len(d["months"]), r["month"] == datetime.date.today().strftime("%Y-%m"), r["source"] in ("measured", "typical"), d["price"], d["currency"])')" "12 True True 0.25 €"
check "cost is energy × price" "$(echo "$R" | py 'r=d["report"]; print(abs(r["cost"] - round(r["kwh"] * 0.25, 2)) < 0.011, r["kwh"] >= 0)')" "True True"
check "typical power used without a measurement" "$(echo "$R" | py 'r=d["report"]; print(r["watts"] == 20 if r["source"] == "typical" else r["watts"] > 0)')" "True"
check "invalid month refused" "$(c GET '/api/energy/report?month=2026-13')" "invalid month"
check "report is for administrators" "$(u GET /api/energy/report)" "administrator rights required"
PREV=$(date -d "$(date +%Y-%m-15) -1 month" +%Y-%m)
check "nothing counted before the NAS was set up" "$(c GET "/api/energy/report?month=$PREV" | py 'r=d["report"]; print(r["month"], r["days"], r["kwh"])')" "$PREV 0 0"
c PUT /api/energy -d '{"spindownMin":0,'"$OFF"'}' >/dev/null
check "settings back to none" "$(c GET /api/energy | py 'c=d["config"]; print(c.get("volumes"), c.get("price"), c.get("wol"), d["config"]["rules"])')" "None None None []"

section "Updates: staged rollout"
R=/var/tmp/strata-e2e-staged
SRC=/etc/apt/sources.list.d/strataos.sources
vm "sudo test -f $SRC && sudo cp $SRC /var/tmp/strataos.sources.staged-orig; sudo rm -rf $R; sudo mkdir -p $R/packaging $R/dist"
vm "command -v apt-ftparchive >/dev/null && command -v gpg >/dev/null || sudo apt-get install -y -qq apt-utils gnupg >/dev/null 2>&1"
vm "echo $(base64 -w0 packaging/make-repo.sh) | base64 -d | sudo tee $R/packaging/make-repo.sh >/dev/null; sudo chmod 755 $R/packaging/make-repo.sh"
fake() { # version, days since its release, security (yes or "")
  local extra
  extra="Strata-Released: $(date -u -d "-$2 days" +%Y-%m-%dT%H:%M:%SZ)\n"
  [ -n "${3:-}" ] && extra="${extra}Strata-Security: yes\n"
  vm "d=\$(mktemp -d); mkdir \$d/DEBIAN; printf 'Package: strataos\nVersion: $1\nArchitecture: all\nMaintainer: e2e <e2e@strata.test>\nDescription: e2e test package\n$extra' > \$d/DEBIAN/control; sudo dpkg-deb --root-owner-group -b \$d $R/dist/strataos_$1_all.deb >/dev/null; rm -rf \$d"
}
fake 97.0.0 10
fake 98.0.0 2
check "repository with two dated releases" "$(vm "sudo $R/packaging/make-repo.sh 2>&1 | tail -1")" "stable 2 package(s)"
check "release metadata in the index" "$(vm "grep -c '^Strata-Released:' $R/dist/apt/dists/stable/main/binary-amd64/Packages")" "2"
vm "printf 'Types: deb\nURIs: file:$R/dist/apt\nSuites: stable\nComponents: main\nSigned-By: $R/packaging/keys/strataos-archive.gpg\n' | sudo tee $SRC >/dev/null"
check "lists refreshed" "$(job "$(c POST /api/system/updates/refresh)")" "success"
staged_run() {
  local before st=""
  before=$(c GET /api/system/updates/auto | py 'print(d.get("last", {}).get("started", ""))')
  vm "sudo mkdir -p /run/strata && echo dry-run | sudo tee /run/strata/auto-update-test >/dev/null"
  for _ in $(seq 1 100); do
    st=$(c GET /api/system/updates/auto | py 'l = d.get("last", {}); print(l.get("status", "") if l.get("started", "") != "'"$before"'" else "")')
    case "$st" in success | failed | skipped) break ;; esac
    sleep 3
  done
  echo "$st"
}
DAY=$(( ($(vm "date +%w" | tr -dc 0-9) + 3) % 7 ))
check "waiting time over 60 days refused" "$(c PUT /api/system/updates/auto -d '{"strata":"install","days":['"$DAY"'],"hour":4,"waitDays":99}')" "invalid waiting time"
check "StrataOS installed automatically, default wait" "$(c PUT /api/system/updates/auto -d '{"strata":"install","days":['"$DAY"'],"hour":4}')" '"ok":true'
check "rollout shown: the older release goes in, the newer waits" "$(c GET /api/system/updates/auto | py 'r=d["rollout"]; print(d["early"], d["waitDays"], r["next"], r["held"], len(r["offers"]))')" "False 7 97.0.0 98.0.0 2"
check "automatic run (simulation)" "$(staged_run)" "success"
check "the release older than 7 days is installed, the new one held" "$(c GET /api/system/updates/auto | py 'l=d["last"]; print(l.get("strataTo"), l.get("held"), bool(l.get("heldUntil")))')" "97.0.0 98.0.0 True"
LAST=$(c GET /api/system/updates/auto | py 'print(d["last"]["job"])')
LOG=$(c GET "/api/jobs/$LAST" | py 'print(d["log"])')
check "that exact version simulated" "$LOG" "install --only-upgrade strataos=97.0.0"
check "the wait is in the job log" "$LOG" "StrataOS 98.0.0 waits for the staged rollout"

check "early group joined" "$(c PUT /api/system/updates/auto -d '{"strata":"install","days":['"$DAY"'],"hour":4,"early":true}')" '"ok":true'
check "early: the newest at once" "$(staged_run; c GET /api/system/updates/auto | py 'l=d["last"]; print(l.get("strataTo"), l.get("held"))')" "98.0.0 None"
check "shorter wait (1 day)" "$(c PUT /api/system/updates/auto -d '{"strata":"install","days":['"$DAY"'],"hour":4,"waitDays":1}' >/dev/null; c GET /api/system/updates/auto | py 'r=d["rollout"]; print(d["early"], d["waitDays"], r["next"], r.get("held"))')" "False 1 98.0.0 None"

# A security release published today does not wait.
fake 99.0.0 0 yes
vm "sudo $R/packaging/make-repo.sh >/dev/null 2>&1"
check "lists refreshed with the security release" "$(job "$(c POST /api/system/updates/refresh)")" "success"
c PUT /api/system/updates/auto -d '{"strata":"install","days":['"$DAY"'],"hour":4}' >/dev/null
check "security release flagged" "$(c GET /api/system/updates/auto | py 'r=d["rollout"]; print([o["version"] for o in r["offers"] if o.get("security")], r["next"])')" "['99.0.0'] 99.0.0"
check "security release installed at once" "$(staged_run; c GET /api/system/updates/auto | py 'l=d["last"]; print(l.get("strataTo"), l.get("held"))')" "99.0.0 None"
check "nothing installed for real" "$(vm "dpkg-query -W -f '\${Version}' strataos" | grep -c '^9[789]')" "0"

c PUT /api/system/updates/auto -d '{}' >/dev/null
vm "sudo rm -f $SRC; sudo test -f /var/tmp/strataos.sources.staged-orig && sudo mv /var/tmp/strataos.sources.staged-orig $SRC; sudo rm -rf $R /var/cache/strata-apt-security"
check "lists refreshed after the cleanup" "$(job "$(c POST /api/system/updates/refresh)")" "success"
check "no rollout left" "$(c GET /api/system/updates/auto | py 'print("rollout" in d, repr(d["strata"]))')" "False ''"
