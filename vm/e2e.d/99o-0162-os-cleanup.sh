# shellcheck shell=bash
# 0.16.2: space on the system disk. Fake packages built in the VM stand for
# what updates leave behind: two old kernels of the running flavour
# (linux-image-6.0.0-90/91-<flavour>, nothing in /boot), an unused library
# and a "ZFS" package, all marked as installed automatically. The System
# space card (GET /api/system/space) lists them, "Free up space" removes the
# old kernels and the library, never the running kernel, the real kernels or
# the protected package. Then a real system update from a local repository
# (the Debian sources set aside for it) cleans up after itself: the package
# cache is empty and a new unused package is gone.
section "System space: cleanup of the system disk"
SP=/var/tmp/strata-e2e-space
REL=$(vm "uname -r" | tr -d '\r\n')
FL=${REL#*-}
OLDK="linux-image-6.0.0-90-$FL linux-image-6.0.0-91-$FL"
mkpkg() { # name version [size in KiB]
  vm "d=\$(mktemp -d); mkdir -p \$d/DEBIAN \$d/usr/share/strata-e2e/$1; head -c $((${3:-64} * 1024)) /dev/urandom > \$d/usr/share/strata-e2e/$1/blob; printf 'Package: $1\nVersion: $2\nArchitecture: all\nMaintainer: e2e <e2e@strata.test>\nInstalled-Size: ${3:-64}\nDescription: e2e test package\n' > \$d/DEBIAN/control; sudo mkdir -p $SP; sudo dpkg-deb --root-owner-group -b \$d $SP/$1_$2_all.deb >/dev/null; rm -rf \$d"
}
vm "sudo rm -rf $SP"
for k in $OLDK; do v=${k#linux-image-}; mkpkg "$k" "${v%-"$FL"}" 2048; done
mkpkg strata-e2e-unused 1.0 512
mkpkg zfs-e2e-helper 1.0 64
vm "sudo dpkg -i $SP/*.deb >/dev/null && sudo apt-mark auto $OLDK strata-e2e-unused zfs-e2e-helper >/dev/null"
REAL=$(vm "dpkg-query -W -f '\${Package} \${db:Status-Abbrev}\n' 'linux-image-[0-9]*' | awk '\$2 ~ /^ii/ {print \$1}' | grep -v -e '-6.0.0-9[01]-' | sort | tr '\n' ' '")
check "running kernel $REL among the installed ones" "$REAL" "linux-image-$REL"

PLAN=$(c GET /api/system/space)
# apt itself keeps the running kernel, the newest and the one before: with a
# single real kernel the 91 stays too.
LISTED=$(echo "$PLAN" | py 'print(" ".join(sorted(k["name"] for k in d["kernels"] if k["name"].startswith("linux-image-6.0.0-"))))')
check "the card lists the oldest kernel" "$LISTED" "linux-image-6.0.0-90-$FL"
check "only the fake kernels among the images" "$(echo "$PLAN" | py 'print([k["name"] for k in d["kernels"] if k["name"].startswith("linux-image-") and not k["name"].startswith("linux-image-6.0.0-")])')" "[]"
check "never the running kernel" "$(echo "$PLAN" | py "print(any(k['name']=='linux-image-$REL' for k in d['kernels']))")" "False"
check "the unused package, with its size" "$(echo "$PLAN" | py 'print([(p["name"], p["size"]) for p in d["packages"] if p["name"]=="strata-e2e-unused"])')" "[('strata-e2e-unused', 524288)]"
check "the protected package stays, and why" "$(echo "$PLAN" | py 'print(any(p["name"]=="zfs-e2e-helper" for p in d["packages"]), [k for k in d["kept"] if k.startswith("zfs-e2e-helper")])')" "False ['zfs-e2e-helper: ZFS']"
check "nothing refused" "$(echo "$PLAN" | py 'print(d["refused"])')" "[]"
check "free space of /, /var and the boot partition" "$(echo "$PLAN" | py 'print([m["path"] for m in d["mounts"]], all(m["size"] > 0 and m["free"] > 0 for m in d["mounts"]))')" "['/', '/var', '/boot'] True"
check "logs, cache and total" "$(echo "$PLAN" | py 'print(d["journalCap"] in (100<<20, 200<<20), d["logsTotal"] > 0, d["total"] >= 4*1024*1024 + 512*1024)')" "True True True"
check "members cannot see it" "$(u GET /api/system/space -o /dev/null -w '%{http_code}')" "403"
check "members cannot run it" "$(u POST /api/system/space/clean -d '{"packages":[]}' -o /dev/null -w '%{http_code}')" "403"
NAMES=$(echo "$PLAN" | py 'import json; print(json.dumps([p["name"] for p in d["kernels"] + d["packages"]]))')
check "another list than the one shown is refused" "$(job "$(c POST /api/system/space/clean -d '{"packages":["strata-e2e-unused"]}')")" "failed the list of packages to remove changed"
check "invalid package name refused" "$(c POST /api/system/space/clean -d '{"packages":["a;b"]}')" "invalid package name"
vm "sudo touch /var/cache/apt/archives/strata-e2e-cache_1.0_all.deb"
CJ=$(c POST /api/system/space/clean -d "{\"packages\":$NAMES}")
check "Free up space runs as a job" "$(job "$CJ")" "success"
check "old kernels and the unused package removed" "$(vm "for p in $LISTED strata-e2e-unused; do dpkg-query -W -f '\${db:Status-Abbrev}' \$p 2>/dev/null | grep -q '^ii' && echo \$p; done; echo end")" "end"
check "the running kernel and the real kernels stay" "$(vm "dpkg-query -W -f '\${Package} \${db:Status-Abbrev}\n' 'linux-image-[0-9]*' | awk '\$2 ~ /^ii/ {print \$1}' | sort | tr '\n' ' '")" "$REAL"
check "the protected package stays" "$(vm "dpkg-query -W -f '\${db:Status-Abbrev}' zfs-e2e-helper")" "ii"
check "the package cache is empty" "$(vm "ls /var/cache/apt/archives/*.deb 2>/dev/null | wc -l")" "0"
check "the result is kept" "$(c GET /api/system/space | py 'l = d["last"]; r = l["removed"]; print(l["reason"], l["freed"] > 0, all(p in r for p in "'"$LISTED"' strata-e2e-unused".split()), "zfs-e2e-helper" in r)')" "manual True True False"
check "the job log names them" "$(c GET "/api/jobs/$(echo "$CJ" | py 'print(d["id"])')" | py 'print(d["title"]); print(d["log"])' | grep -c "^Removing .*linux-image-6.0.0-90-$FL.*strata-e2e-unused")" "1"
check "the start is audited" "$(c GET /api/system/events | py 'print(any(e["message"]=="Cleanup of the system disk started" for e in d[:20]))')" "True"
check "the journal is capped by the package" "$(vm "grep -h SystemMaxUse /usr/lib/systemd/journald.conf.d/60-strataos.conf")" "SystemMaxUse=200M"

# A real system update, from a local repository alone: it cleans up after itself.
check "cleanup after updates turned on" "$(c PUT /api/system/space -d '{"cleanupAfterUpdates":true}')" '"ok":true'
check "setting shown" "$(c GET /api/system/space | py 'print(d["cleanupAfterUpdates"])')" "True"
mkpkg strata-e2e-upd 1.0
mkpkg strata-e2e-upd 2.0
mkpkg strata-e2e-unused2 1.0
vm "sudo dpkg -i $SP/strata-e2e-upd_1.0_all.deb $SP/strata-e2e-unused2_1.0_all.deb >/dev/null && sudo apt-mark auto strata-e2e-unused2 >/dev/null"
vm "command -v apt-ftparchive >/dev/null || sudo apt-get install -y -qq apt-utils >/dev/null 2>&1"
vm "sudo mkdir -p $SP/repo && sudo cp $SP/strata-e2e-upd_2.0_all.deb $SP/repo/ && cd $SP/repo && apt-ftparchive packages . | sudo tee Packages >/dev/null"
vm "sudo mkdir -p $SP/sources && sudo sh -c 'mv /etc/apt/sources.list.d/* $SP/sources/ 2>/dev/null; test -f /etc/apt/sources.list && mv /etc/apt/sources.list $SP/sources/sources.list.main'; echo 'deb [trusted=yes] file:$SP/repo ./' | sudo tee /etc/apt/sources.list.d/strata-e2e-space.list >/dev/null"
check "lists read from the local repository alone" "$(job "$(c POST /api/system/updates/refresh)")" "success"
vm "sudo touch /var/cache/apt/archives/strata-e2e-cache_1.0_all.deb"
UJ=$(c POST /api/system/updates/upgrade)
check "system update" "$(job "$UJ")" "success"
check "the package was updated" "$(vm "dpkg-query -W -f '\${Version}' strata-e2e-upd")" "2.0"
check "the update cleaned up after itself" "$(c GET "/api/jobs/$(echo "$UJ" | py 'print(d["id"])')" | py 'print(d["log"])')" "Cleaning up the system disk after the update"
check "the package cache is empty after the update" "$(vm "ls /var/cache/apt/archives/*.deb 2>/dev/null | wc -l")" "0"
check "the new unused package is gone" "$(vm "dpkg-query -W -f '\${db:Status-Abbrev}' strata-e2e-unused2 2>/dev/null | grep -c '^ii'")" "0"
check "the kernels are untouched" "$(vm "dpkg-query -W -f '\${Package} \${db:Status-Abbrev}\n' 'linux-image-[0-9]*' | awk '\$2 ~ /^ii/ {print \$1}' | sort | tr '\n' ' '")" "$REAL"
check "after an update: recorded" "$(c GET /api/system/space | py 'print(d["last"]["reason"], "strata-e2e-unused2" in d["last"].get("removed", []))')" "update True"

# Clean up: the test packages, the Debian sources back, the setting as the suite had it.
vm "sudo dpkg --purge strata-e2e-upd zfs-e2e-helper $OLDK >/dev/null 2>&1; sudo rm -f /etc/apt/sources.list.d/strata-e2e-space.list; sudo sh -c 'test -f $SP/sources/sources.list.main && mv $SP/sources/sources.list.main /etc/apt/sources.list; mv $SP/sources/* /etc/apt/sources.list.d/ 2>/dev/null'; sudo rm -rf $SP"
check "lists refreshed with the Debian sources" "$(job "$(c POST /api/system/updates/refresh)")" "success"
c PUT /api/system/space -d '{"cleanupAfterUpdates":false}' >/dev/null
