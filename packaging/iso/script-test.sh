#!/bin/bash
# Fixture tests for the installer scripts (no root, no VM):
#   bash packaging/iso/script-test.sh
# Covers the ESP classification of esp-sync (a foreign ESP must never be
# emptied) and the signed-manifest verification of restore.sh. The full
# restore and dual-boot flows need a VM: bash vm/sysdisk-iso-test.sh restore.
set -uo pipefail
cd "$(dirname "$0")/../.."
fails=0
check() { # name got want
  if [ "$2" = "$3" ]; then echo "  ok $1"; else echo "  FAIL $1: got $2, want $3"; fails=$((fails + 1)); fi
}
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT

# --- esp-sync classify() -------------------------------------------------
sed -n '/^classify()/,/^}/p' packaging/scripts/esp-sync > "$T/classify.sh"
# shellcheck disable=SC1091
. "$T/classify.sh"
mkdir -p "$T/win/EFI/Microsoft/Boot" "$T/win/EFI/debian"
check "windows ESP is foreign even with debian folder" "$(classify "$T/win")" foreign
mkdir -p "$T/deb/EFI/debian" "$T/deb/EFI/BOOT"
check "debian ESP is strataos" "$(classify "$T/deb")" strataos
mkdir -p "$T/empty"
check "empty ESP is adoptable" "$(classify "$T/empty")" empty
mkdir -p "$T/marked/EFI/Microsoft"; touch "$T/marked/.strataos-esp"
check "foreign folder wins over the marker" "$(classify "$T/marked")" foreign
mkdir -p "$T/marked-deb/EFI/debian"; touch "$T/marked-deb/.strataos-esp"
check "marker with only debian is strataos" "$(classify "$T/marked-deb")" strataos
mkdir -p "$T/bootonly/EFI/BOOT"; touch "$T/bootonly/EFI/BOOT/BOOTX64.EFI"
check "boot fallback only is empty" "$(classify "$T/bootonly")" empty
mkdir -p "$T/deep/EFI/BOOT/sub"; touch "$T/deep/EFI/BOOT/sub/loader.efi"
check "deep unknown content is not empty" "$(classify "$T/deep")" foreign
mkdir -p "$T/deep2/a/b"; touch "$T/deep2/a/b/file.txt"
check "nested unknown folders are foreign" "$(classify "$T/deep2")" foreign
mkdir -p "$T/vendor/EFI/HP"
check "vendor ESP is foreign" "$(classify "$T/vendor")" foreign
mkdir -p "$T/stray"; touch "$T/stray/random.txt"
check "unknown content is foreign" "$(classify "$T/stray")" foreign

# --- restore.sh verify_sig() ---------------------------------------------
sed -n '/^field()/,/^now=/p' packaging/iso/restore.sh | head -n -1 > "$T/funcs.sh"
# shellcheck disable=SC1091
. "$T/funcs.sh"
openssl genpkey -algorithm ed25519 -out "$T/key.pem" 2>/dev/null
pub=$(openssl pkey -in "$T/key.pem" -pubout -outform DER 2>/dev/null | tail -c 32 | base64 -w0)
fp=$(printf '%s' "$pub" | base64 -d | sha256sum | cut -d' ' -f1)
mkdir -p "$T/backup"
printf '{\n  "hostname": "nas",\n  "created": "2026-12-13T10:00:00Z",\n  "signingKey": "%s",\n  "keyFingerprint": "%s"\n}\n' "$pub" "$fp" > "$T/backup/manifest.json"
openssl pkeyutl -sign -inkey "$T/key.pem" -rawin -in "$T/backup/manifest.json" | base64 -w0 > "$T/backup/manifest.sig"
check "signed manifest verifies" "$(verify_sig "$T/backup/manifest.json")" "$fp"
sed -i 's/"nas"/"evil"/' "$T/backup/manifest.json"
verify_sig "$T/backup/manifest.json" >/dev/null 2>&1
check "tampered manifest refused" "$?" "1"
rm "$T/backup/manifest.sig"
verify_sig "$T/backup/manifest.json" >/dev/null 2>&1
check "unsigned manifest refused" "$?" "1"

# --- static guards ---------------------------------------------------------
grep -q 'flock -w 120' packaging/scripts/esp-sync
check "esp-sync waits on the lock" "$?" "0"
grep -q 'no Debian loader on /boot/efi, not copying' packaging/scripts/esp-sync
check "esp-sync requires a source loader before --delete" "$?" "0"
grep -q 'strata_restore_unsigned' packaging/iso/restore.sh
check "unsigned restore needs explicit opt-in" "$?" "0"
grep -q 'usr/bin/sudo:4755' packaging/iso/restore.sh
check "sudo setuid repaired after strip" "$?" "0"
grep -q '@strata-fresh-' packaging/iso/restore.sh
check "rollback snapshot is a sibling subvolume" "$?" "0"
if grep -q 'case " $(echo "$devs"' packaging/iso/system-disk.sh packaging/iso/mirror-disks.sh; then
  check "no pattern matching on cmdline disks" "found" "absent"
else
  check "no pattern matching on cmdline disks" "absent" "absent"
fi

[ "$fails" -eq 0 ] && echo "all script checks passed" || echo "$fails check(s) failed"
[ "$fails" -eq 0 ]
