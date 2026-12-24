# shellcheck shell=bash
# Installer languages, 0.22: the language chosen in the ISO's boot menu
# becomes the system locale, and GET /api/setup hands it to the first web
# setup (never once the setup is done, never for English). The boot menu
# and the installer questions themselves are checked by
# packaging/iso/script-test.sh and the ISO tests (vm/sysdisk-iso-test.sh).
section "Installer languages 0.22: install language handed to the first setup"
check "setup done: no install language handed out" "$(c GET /api/setup | py 'print(d["needed"], "lang" in d)')" "False False"
LOC=$(vm "cat /etc/default/locale 2>/dev/null" | sed -nE 's/^LANG="?([a-z]{2}).*/\1/p' | head -1)
check "the system locale is one of the interface languages or English" "$(case "${LOC:-en}" in en|fr|es|de|it|pt|nl|zh) echo ok ;; *) echo "${LOC}" ;; esac)" "ok"
