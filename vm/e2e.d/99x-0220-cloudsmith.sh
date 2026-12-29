# shellcheck shell=bash
# 0.22: the backup APT source on Cloudsmith (system/aptmirror.go). Since
# 0.25 the package carries the real one (packaging/mirror: strata/strataos):
# the daemon writes the source and its pin, apt reads both repositories with
# the main one first, the switch removes and writes them again, and a
# package without the mirror leaves no file behind.
section "Updates: backup APT source (Cloudsmith)"
MC=/usr/lib/strata/apt/mirror.conf
MK=/usr/share/keyrings/strataos-mirror.gpg
MS=/etc/apt/sources.list.d/strataos_mirror.sources
MP=/etc/apt/preferences.d/strataos-mirror.pref
MURL=https://dl.cloudsmith.io/public/strata/strataos/deb/debian
check "the package's mirror is seen" "$(c GET /api/system/updates/auto | py 'm=d["mirror"]; print(m["available"], m["enabled"], m["url"])')" "True True $MURL"
check "package carries Cloudsmith's key only" "$(vm "gpg --show-keys --with-colons $MK 2>/dev/null | awk -F: '/^fpr/{print \$10; exit}'")" "029D169AEEBD5305F0F558C560D22BE0AFF8476E"
check "source of the stable channel, its own key" "$(vm "grep -E '^(URIs|Suites|Components|Signed-By):' $MS | tr '\n' ' '")" "URIs: $MURL Suites: trixie Components: main Signed-By: $MK"
check "StrataOS of the main repository first, the mirror below, nothing else" "$(vm "grep -E '^Pin' $MP | tr '\n' ' '")" 'Pin: release o=StrataOS Pin-Priority: 500 Pin: origin "dl.cloudsmith.io" Pin-Priority: 400 Pin: release o=cloudsmith/strata/strataos Pin-Priority: -1'
check "readable by apt" "$(vm "stat -c %a $MS $MP | tr '\n' ' '")" "644 644"
# The real repository: its index verifies with the packaged key and apt
# lists the mirror's versions at 400 (500 stays for the main repository).
check "Cloudsmith index fetched and verified" "$(vm "sudo apt-get update -o Dir::Etc::SourceList=$MS -o Dir::Etc::SourceParts=- -o APT::Get::List-Cleanup=0 >/dev/null 2>&1; echo \$?")" "0"
check "mirror versions listed at 400" "$(vm "apt-cache policy strataos | grep dl.cloudsmith.io | awk '{print \$1}' | sort -u | tr '\n' ' '")" "400 "
check "on is shown" "$(c GET /api/system/updates/auto | py 'm=d["mirror"]; print(m["enabled"], m["active"])')" "True True"

check "turned off (lists refreshed)" "$(job "$(c PUT /api/system/updates/mirror -d '{"enabled":false}')")" "success"
check "off: no mirror files" "$(vm "ls $MS $MP 2>/dev/null | wc -l")" "0"
check "off is shown" "$(c GET /api/system/updates/auto | py 'm=d["mirror"]; print(m["enabled"], m["active"])')" "False False"
check "turned on again (lists refreshed with Cloudsmith)" "$(job "$(c PUT /api/system/updates/mirror -d '{"enabled":true}')")" "success"
check "on again: files back" "$(vm "ls $MS $MP 2>/dev/null | wc -l")" "2"
check "switch audited" "$(c GET /api/system/events | py 'print(any(e["message"]=="Backup update source turned on" for e in d[:30]))')" "True"

# A package without the mirror any more: the files go at the next refresh.
vm "sudo cp $MC /root/e2e-mirror.conf && sudo cp $MK /root/e2e-mirror.gpg && sudo rm -f $MC $MK"
job "$(c POST /api/system/updates/refresh)" >/dev/null
check "mirror gone with the package's key" "$(vm "ls $MS $MP 2>/dev/null | wc -l")" "0"
check "nothing shown any more" "$(c GET /api/system/updates/auto | py 'print(d["mirror"]["available"])')" "False"
check "nothing to turn on" "$(c PUT /api/system/updates/mirror -d '{"enabled":true}')" "no backup update source"
# Put the package's files back for the sections after this one.
vm "sudo install -m644 /root/e2e-mirror.conf $MC && sudo install -m644 /root/e2e-mirror.gpg $MK && sudo rm -f /root/e2e-mirror.conf /root/e2e-mirror.gpg"
job "$(c POST /api/system/updates/refresh)" >/dev/null
check "mirror back with the package's files" "$(vm "ls $MS $MP 2>/dev/null | wc -l")" "2"
