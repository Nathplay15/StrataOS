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
# A refresh of the package lists leaves the backup source out (files removed
# until the next refresh) when it offers the installed version number with
# other files: the case of a test build that carries the number of a
# published release (see CONFLICT below). An earlier section may have done
# such a refresh: the daemon writes the files again at start.
if [ "$(vm "ls $MS $MP 2>/dev/null | wc -l")" != 2 ]; then vm "sudo systemctl restart strata"; sleep 2; wait_api; fi
check "the package's mirror is seen" "$(c GET /api/system/updates/auto | py 'm=d["mirror"]; print(m["available"], m["enabled"], m["url"])')" "True True $MURL"
check "package carries Cloudsmith's key only" "$(vm "gpg --show-keys --with-colons $MK 2>/dev/null | awk -F: '/^fpr/{print \$10; exit}'")" "029D169AEEBD5305F0F558C560D22BE0AFF8476E"
check "source of the stable channel, its own key" "$(vm "grep -E '^(URIs|Suites|Components|Signed-By):' $MS | tr '\n' ' '")" "URIs: $MURL Suites: trixie Components: main Signed-By: $MK"
check "StrataOS of the main repository first, the mirror below, nothing else" "$(vm "grep -E '^Pin' $MP | tr '\n' ' '")" 'Pin: release o=StrataOS Pin-Priority: 500 Pin: origin "dl.cloudsmith.io" Pin-Priority: 400 Pin: release o=cloudsmith/strata/strataos Pin-Priority: -1'
check "readable by apt" "$(vm "stat -c %a $MS $MP | tr '\n' ' '")" "644 644"
# The real repository: its index verifies with the packaged key and apt
# lists the mirror's versions at 400 (500 stays for the main repository).
check "Cloudsmith index fetched and verified" "$(vm "sudo apt-get update -o Dir::Etc::SourceList=$MS -o Dir::Etc::SourceParts=- -o APT::Get::List-Cleanup=0 >/dev/null 2>&1; echo \$?")" "0"
# apt-cache policy: a version line "<version> <priority>" (the pin of the
# version: 400), then its sources with the priority of their package file
# (-1 for the mirror: nothing else from it).
POLICY=$(vm "apt-cache policy strataos")
check "mirror versions listed at 400" "$(echo "$POLICY" | awk '/^ +(\*\*\* )?[0-9][^ ]* -?[0-9]+$/ {p=$NF} /dl\.cloudsmith\.io/ {print p}' | sort -u | tr '\n' ' ')" "400 "
check "…and nothing else from it" "$(echo "$POLICY" | grep dl.cloudsmith.io | awk '{print $1}' | sort -u | tr '\n' ' ')" "-1 "
# CONFLICT: the installed version number is also on Cloudsmith (a test build
# with the number of a published release: other files). Every refresh then
# leaves the backup source out, with a warning, as designed.
IV=$(vm "dpkg-query -W -f '\${Version}' strataos")
CONFLICT=$(echo "$POLICY" | awk '/^ +(\*\*\* )?[0-9][^ ]* -?[0-9]+$/ {v=$(NF-1)} /dl\.cloudsmith\.io/ {print v}' | grep -qxF "$IV" && echo yes || echo no)
# mirror_after_refresh <label>: the files after a refresh of the lists.
mirror_after_refresh() {
  if [ "$CONFLICT" = yes ]; then
    check "$1 (installed $IV is also on Cloudsmith with other files: left out)" "$(vm "ls $MS $MP 2>/dev/null | wc -l") $(c GET /api/system/events | py 'print(any("offers StrataOS '"$IV"' with other files" in e["message"] for e in d[:30]))')" "0 True"
  else
    check "$1" "$(vm "ls $MS $MP 2>/dev/null | wc -l")" "2"
  fi
}
check "on is shown" "$(c GET /api/system/updates/auto | py 'm=d["mirror"]; print(m["enabled"], m["active"])')" "True True"

check "turned off (lists refreshed)" "$(job "$(c PUT /api/system/updates/mirror -d '{"enabled":false}')")" "success"
check "off: no mirror files" "$(vm "ls $MS $MP 2>/dev/null | wc -l")" "0"
check "off is shown" "$(c GET /api/system/updates/auto | py 'm=d["mirror"]; print(m["enabled"], m["active"])')" "False False"
check "turned on again (lists refreshed with Cloudsmith)" "$(job "$(c PUT /api/system/updates/mirror -d '{"enabled":true}')")" "success"
mirror_after_refresh "on again: files back"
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
mirror_after_refresh "mirror back with the package's files"
