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

# --- restore.sh add_cand(): the stick's backup is a candidate like the others
sed -n '/^add_cand()/,/^}/p' packaging/iso/restore.sh > "$T/addcand.sh"
log() { :; }
# shellcheck disable=SC1091
. "$T/addcand.sh"
cands=""
mkdir -p "$T/stick/strataos-system-backup/rescue-stick"
cp "$T/backup/manifest.json" "$T/stick/strataos-system-backup/rescue-stick/manifest.json"
sed -i 's/"evil"/"nas"/' "$T/stick/strataos-system-backup/rescue-stick/manifest.json"
openssl pkeyutl -sign -inkey "$T/key.pem" -rawin -in "$T/stick/strataos-system-backup/rescue-stick/manifest.json" | base64 -w0 > "$T/stick/strataos-system-backup/rescue-stick/manifest.sig"
add_cand "$T/stick/strataos-system-backup/rescue-stick/manifest.json" rescue-stick
check "stick backup is a signed candidate" "$(printf '%s' "$cands" | awk -F'\t' '{print $3, $5, $7}')" "nas yes rescue-stick"
ln -s "$T/stick/strataos-system-backup/rescue-stick/manifest.json" "$T/link.json"
add_cand "$T/link.json" rescue-stick
check "symlinked manifest is not a candidate" "$(printf '%s' "$cands" | grep -c .)" "1"

# --- static guards ---------------------------------------------------------
grep -q 'strata_restore_stick=no' packaging/iso/restore.sh
check "the stick's backup can be ignored" "$?" "0"
grep -q 'packaging/iso/rescue.templates' packaging/iso/build-iso.sh
check "rescue templates are on the image" "$?" "0"
grep -q '^Type: password' packaging/iso/rescue.templates
check "the stick passphrase is a password question" "$?" "0"
grep -q 'rm -f /target/root/strata-restore.sh "$passfile"' packaging/iso/restore.sh
check "the passphrase file is removed" "$?" "0"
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

# --- update-check (OTA rollback) -------------------------------------------
# Stubs record their calls; APT_FAIL=1 makes apt fail, APT_LOCK=1 makes
# it fail on the dpkg lock, INSTALLED is what dpkg-query reports.
mkdir -p "$T/bin"
cat > "$T/bin/apt-get" <<'STUB'
#!/bin/sh
echo "apt-get $*" >> "$CALLS"
if [ "${APT_LOCK:-0}" = "1" ]; then
  echo "E: Could not get lock /var/lib/dpkg/lock-frontend. It is held by process 1234 (apt-get)" >&2
  exit 100
fi
[ "${APT_FAIL:-0}" = "1" ] && exit 100
exit 0
STUB
cat > "$T/bin/systemctl" <<'STUB'
#!/bin/sh
echo "systemctl $*" >> "$CALLS"
exit 0
STUB
cat > "$T/bin/dpkg-query" <<'STUB'
#!/bin/sh
echo "${INSTALLED:-0.18.6}"
STUB
printf '#!/bin/sh\nexit 0\n' > "$T/bin/logger"
chmod +x "$T/bin/"*
export CALLS="$T/calls"
run_update_check() { # extra env assignments as arguments
  env STRATA_UPDATE_CHECK_FILE="$T/update-check.env" \
    STRATA_APT_GET="$T/bin/apt-get" STRATA_SYSTEMCTL="$T/bin/systemctl" \
    STRATA_DPKG_QUERY="$T/bin/dpkg-query" PATH="$T/bin:$PATH" \
    STRATA_NOW=1700000000 "$@" bash packaging/scripts/update-check
}
marker() { printf '%s\n' "$@" > "$T/update-check.env"; : > "$CALLS"; }

# Before the deadline the new version keeps its window: no rollback.
marker "FROM=0.18.5" "TO=0.18.6" "SERVICES=smbd" "DEADLINE=1700000600"
run_update_check; check "update-check waits for the deadline" "$? $(grep -c apt-get "$CALLS")" "0 0"

# Past the deadline, apt success marks ROLLEDBACK (only after apt),
# disables the persistent timer and restarts strata AFTER the flag: the
# daemon postinst started saw no ROLLEDBACK and reported nothing, the
# restarted one reports the rollback and disarms.
marker "FROM=0.18.5" "TO=0.18.6" "SERVICES=smbd" "DEADLINE=1699999900"
run_update_check
check "rollback succeeds, marks after apt, restarts strata" "$? $(grep -c '^ROLLEDBACK=1' "$T/update-check.env") $(grep -c 'strataos=0.18.5' "$CALLS") $(grep -c 'disable --now strata-update-check.timer' "$CALLS") $(grep -c 'restart strata' "$CALLS")" "0 1 1 1 1"

# An apt failure must NOT mark ROLLEDBACK nor disable the timer: the next
# timer run retries, and can then succeed.
marker "FROM=0.18.5" "TO=0.18.6" "SERVICES=" "DEADLINE=1699999900"
run_update_check APT_FAIL=1; rc=$?
check "apt failure leaves the rollback retryable" "$rc $(grep -c '^ROLLEDBACK=' "$T/update-check.env") $(grep -c '^ATTEMPTS=1' "$T/update-check.env") $(grep -c 'disable --now' "$CALLS")" "1 0 1 0"
: > "$CALLS"
run_update_check; rc=$?
check "rollback retry succeeds" "$rc $(grep -c '^ROLLEDBACK=1' "$T/update-check.env") $(grep -c '^ATTEMPTS=2' "$T/update-check.env") $(grep -c '^ROLLBACKFAILED=' "$T/update-check.env") $(grep -c 'restart strata' "$CALLS")" "0 1 1 0 1"

# The dpkg lock held by another package operation (the update itself
# still installing past its deadline) is not a failed attempt: nothing
# is recorded, the timer stays armed, and the retry can succeed.
marker "FROM=0.18.5" "TO=0.18.6" "SERVICES=" "DEADLINE=1699999900"
run_update_check APT_LOCK=1; rc=$?
check "dpkg lock defers the rollback without burning an attempt" "$rc $(grep -c '^ATTEMPTS=' "$T/update-check.env") $(grep -c '^ROLLEDBACK=' "$T/update-check.env") $(grep -c 'disable --now' "$CALLS")" "0 0 0 0"
: > "$CALLS"
run_update_check; rc=$?
check "rollback after the lock succeeds" "$rc $(grep -c '^ROLLEDBACK=1' "$T/update-check.env") $(grep -c '^ATTEMPTS=1' "$T/update-check.env") $(grep -c 'restart strata' "$CALLS")" "0 1 1 1"

# Attempts are bounded: exhausted, the failure is recorded for the daemon
# to report, the timer is disabled and strata restarted; no further apt.
marker "FROM=0.18.5" "TO=0.18.6" "SERVICES=" "DEADLINE=1699999900"
run_update_check APT_FAIL=1 STRATA_ROLLBACK_MAX_ATTEMPTS=2
run_update_check APT_FAIL=1 STRATA_ROLLBACK_MAX_ATTEMPTS=2; rc=$?
check "rollback attempts exhausted" "$rc $(grep -c '^ROLLEDBACK=1' "$T/update-check.env") $(grep -c '^ROLLBACKFAILED=1' "$T/update-check.env") $(grep -c 'disable --now strata-update-check.timer' "$CALLS") $(grep -c 'restart strata' "$CALLS")" "1 1 1 1 1"
: > "$CALLS"
run_update_check APT_FAIL=1
check "exhausted rollback does not retry apt" "$? $(grep -c apt-get "$CALLS")" "0 0"

# Legacy marker: ROLLEDBACK was written before apt, then power was cut.
# The installed package decides: still the new version -> retry apt;
# already the old one -> done, no apt, but strata is restarted so the
# daemon reports the rollback the power cut interrupted.
marker "FROM=0.18.5" "TO=0.18.6" "SERVICES=" "ROLLEDBACK=1"
run_update_check INSTALLED=0.18.6
check "legacy marker, new version installed: apt retries" "$? $(grep -c 'strataos=0.18.5' "$CALLS")" "0 1"
marker "FROM=0.18.5" "TO=0.18.6" "SERVICES=" "ROLLEDBACK=1"
run_update_check INSTALLED=0.18.5
check "legacy marker, old version installed: done, strata restarted" "$? $(grep -c apt-get "$CALLS") $(grep -c 'restart strata' "$CALLS")" "0 0 1"

# No marker: nothing to do, and the timer disables itself.
rm -f "$T/update-check.env"; : > "$CALLS"
run_update_check
check "no marker disables the timer" "$? $(grep -c 'disable --now strata-update-check.timer' "$CALLS")" "0 1"

# The timer unit is persistent and boot-proof, shipped in the package, and
# postinst arms it when a marker is present.
grep -q '^OnBootSec=' packaging/systemd/strata-update-check.timer
check "update-check timer re-checks after boot" "$?" "0"
grep -q '^OnUnitActiveSec=' packaging/systemd/strata-update-check.timer
check "update-check timer repeats (retry)" "$?" "0"
grep -q 'WantedBy=timers.target' packaging/systemd/strata-update-check.timer
check "update-check timer is enable-able" "$?" "0"
grep -q 'strata-update-check.timer' packaging/build-deb.sh
check "update-check units shipped in the package" "$?" "0"
grep -q 'enable strata-update-check.timer' packaging/debian/postinst
check "postinst arms the timer when a marker exists" "$?" "0"
grep -q 'DEADLINE=$(( $(date +%s) + 600 ))' packaging/debian/postinst
check "postinst re-arms the deadline at the end of the install" "$?" "0"

[ "$fails" -eq 0 ] && echo "all script checks passed" || echo "$fails check(s) failed"
[ "$fails" -eq 0 ]
