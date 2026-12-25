# shellcheck shell=bash
# 0.22: the backup APT source on Cloudsmith (system/aptmirror.go). Test
# builds carry no mirror (packaging/mirror is empty): nothing is written and
# the switch is refused. Then a package built with one is imitated
# (mirror.conf, and the archive key standing in for Cloudsmith's): the
# daemon writes the source and its pin, follows the switch, and removes
# them again. The update checks started by the switch may fail here (no
# such Cloudsmith repository): only the files and the API are checked.
section "Updates: backup APT source (Cloudsmith)"
MC=/usr/lib/strata/apt/mirror.conf
MK=/usr/share/keyrings/strataos-mirror.gpg
MS=/etc/apt/sources.list.d/strataos_mirror.sources
MP=/etc/apt/preferences.d/strataos-mirror.pref
check "no backup source in a test build" "$(c GET /api/system/updates/auto | py 'print(d["mirror"]["available"])')" "False"
check "no mirror files written" "$(vm "ls $MS $MP 2>/dev/null | wc -l")" "0"
check "nothing to turn on" "$(c PUT /api/system/updates/mirror -d '{"enabled":true}')" "no backup update source"

vm "sudo mkdir -p /usr/lib/strata/apt && printf 'URL=https://dl.cloudsmith.io/public/e2e-strataos/e2e/deb/debian\nORIGIN=cloudsmith/e2e-strataos/e2e\n' | sudo tee $MC >/dev/null && sudo cp /usr/share/keyrings/strataos-archive.gpg $MK"
check "the package's mirror is seen" "$(c GET /api/system/updates/auto | py 'm=d["mirror"]; print(m["available"], m["enabled"], m["url"])')" "True True https://dl.cloudsmith.io/public/e2e-strataos/e2e/deb/debian"
check "turned off (lists refreshed)" "$(job "$(c PUT /api/system/updates/mirror -d '{"enabled":false}')")" "success"
check "off: no mirror files" "$(vm "ls $MS $MP 2>/dev/null | wc -l")" "0"
check "off is shown" "$(c GET /api/system/updates/auto | py 'm=d["mirror"]; print(m["enabled"], m["active"])')" "False False"
job "$(c PUT /api/system/updates/mirror -d '{"enabled":true}')" >/dev/null
check "on: source of the stable channel, its own key" "$(vm "grep -E '^(URIs|Suites|Components|Signed-By):' $MS | tr '\n' ' '")" "URIs: https://dl.cloudsmith.io/public/e2e-strataos/e2e/deb/debian Suites: trixie Components: main Signed-By: $MK"
check "on: StrataOS of the main repository first, the mirror below, nothing else" "$(vm "grep -E '^Pin' $MP | tr '\n' ' '")" 'Pin: release o=StrataOS Pin-Priority: 500 Pin: origin "dl.cloudsmith.io" Pin-Priority: 400 Pin: release o=cloudsmith/e2e-strataos/e2e Pin-Priority: -1'
check "readable by apt" "$(vm "stat -c %a $MS $MP | tr '\n' ' '")" "644 644"
check "on is shown" "$(c GET /api/system/updates/auto | py 'm=d["mirror"]; print(m["enabled"], m["active"])')" "True True"
check "switch audited" "$(c GET /api/system/events | py 'print(any(e["message"]=="Backup update source turned on" for e in d[:30]))')" "True"

# A package without the mirror any more: the files go at the next refresh.
vm "sudo rm -f $MC $MK"
job "$(c POST /api/system/updates/refresh)" >/dev/null
check "mirror gone with the package's key" "$(vm "ls $MS $MP 2>/dev/null | wc -l")" "0"
check "nothing shown any more" "$(c GET /api/system/updates/auto | py 'print(d["mirror"]["available"])')" "False"
