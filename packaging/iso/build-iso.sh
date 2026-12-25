#!/bin/bash
# Builds dist/strataos-<version>-<arch>.iso (ARCH=amd64 or arm64): the Debian 13
# netinst image with an automated "Install StrataOS" entry (amd64: BIOS and
# UEFI; arm64: UEFI). xorriso runs in a Debian container, so nothing needs to
# be installed on the build machine but Docker.
# The boot menu asks the language first (the 8 languages of the web
# interface, see boot-menu.sh), English proposed; the installation, the
# installed system and the first web setup follow it. ISO_LOCALE (one of
# those languages, e.g. fr_FR.UTF-8) proposes another language first,
# ISO_KEYMAP and ISO_TIMEZONE change the keyboard of that language (one of
# the installer's keymaps, e.g. ch(fr), be, fr(latin9): see boot-menu.sh) and
# the time zone (default UTC), e.g. ISO_LOCALE=fr_FR.UTF-8 ISO_KEYMAP=be
# ISO_TIMEZONE=Europe/Paris.
set -euo pipefail
cd "$(dirname "$0")/../.."
VERSION=$(cat VERSION)
ARCH=${ARCH:-amd64}
TIMEZONE=${ISO_TIMEZONE:-Etc/UTC}
DEFAULT_LANG=en
if [ -n "${ISO_LOCALE:-}" ]; then
  DEFAULT_LANG=${ISO_LOCALE%%_*}
  case "$DEFAULT_LANG" in en|fr|es|de|it|pt|nl|zh) ;; *) echo "ISO_LOCALE must be in one of the languages of StrataOS (en fr es de it pt nl zh)"; exit 1 ;; esac
fi
case "${ISO_LOCALE:-}${ISO_KEYMAP:-}" in *[!A-Za-z0-9_.@\(\)-]*) echo "invalid ISO_LOCALE or ISO_KEYMAP"; exit 1 ;; esac
SRC=${SRC_ISO:-$(ls vm/images/debian-13.*-"$ARCH"-netinst.iso 2>/dev/null | sort -V | tail -1)}
DEB=dist/strataos_${VERSION}_${ARCH}.deb
OUT=dist/strataos-${VERSION}-${ARCH}.iso
case "$ARCH" in
  amd64) KDIR=install.amd ;;
  arm64) KDIR=install.a64 ;;
  *) echo "unsupported architecture $ARCH"; exit 1 ;;
esac
[ -n "$SRC" ] && [ -f "$SRC" ] || { echo "missing the Debian 13 $ARCH netinst ISO in vm/images (or SRC_ISO), see vm/README.md"; exit 1; }
[ -f "$DEB" ] || { echo "missing $DEB (run make deb)"; exit 1; }

STAGE=$(mktemp -d)
trap 'rm -rf "$STAGE"' EXIT
mkdir -p "$STAGE/strata"
cp packaging/iso/install.sh packaging/iso/mirror-disks.sh packaging/iso/mirror.templates packaging/iso/system-disk.sh packaging/iso/system-disk.templates packaging/iso/restore.sh packaging/iso/rescue.templates "$DEB" "$STAGE/strata/"
# Random root password, never stored: only its hash goes in the preseed.
ROOT_HASH=$(head -c 32 /dev/urandom | base64 | openssl passwd -6 -stdin)
sed -e "s|@ROOT_HASH@|$ROOT_HASH|" -e "s|@TIMEZONE@|$TIMEZONE|" packaging/iso/preseed.cfg > "$STAGE/strata/preseed.cfg"
# Test images only: PARTITIONING=lvm installs the system on LVM (ext4), with
# free space left in the volume group, like a "guided LVM" Debian install.
if [ "${PARTITIONING:-}" = lvm ]; then
  sed -i -e 's|^d-i partman-auto/method string .*|d-i partman-auto/method string lvm|' \
    -e 's|^d-i partman/default_filesystem string .*|d-i partman/default_filesystem string ext4\nd-i partman-auto-lvm/guided_size string 60%|' "$STAGE/strata/preseed.cfg"
  OUT=dist/strataos-${VERSION}-${ARCH}-lvm-test.iso
fi
# "System on two disks (mirror)": mdadm RAID 1 on two disks chosen at the
# start of the partitioning (mirror-disks.sh); "Restore a system backup":
# the regular installation, then the backup is put back (restore.sh).
sed -e '/^d-i partman-auto\/method /d; /^d-i partman-auto\/choose_recipe /d; /^d-i partman\/early_command /d' \
  -e 's|^### Partitioning: .*|### Partitioning: RAID 1 on the two disks chosen by mirror-disks.sh (EFI or BIOS\n### boot partition, swap and system on each disk).|' \
  -e 's|^d-i partman-efi/non_efi_system boolean true|&\nd-i partman/early_command string sh /cdrom/strata/mirror-disks.sh\nd-i partman-partitioning/default_label string gpt\nd-i partman-md/confirm boolean true\nd-i partman-md/confirm_nooverwrite boolean true\nd-i partman-auto-raid/recipe_confirm boolean true\nd-i mdadm/boot_degraded boolean true|' \
  "$STAGE/strata/preseed.cfg" > "$STAGE/strata/preseed-mirror.cfg"
# "System on the data disks": the same, on two disks or more, a 20 GB system
# part on each and the rest left for data (install.sh makes the partition).
sed -e 's|mirror-disks.sh$|mirror-disks.sh datadisks\nd-i partman-basicfilesystems/no_mount_point boolean false\nd-i partman-basicfilesystems/no_filesystem boolean false|' -e 's|in-target bash /root/strataos/install.sh|touch /target/root/strataos/datadisks; &|' \
  -e 's|^### Partitioning: RAID 1 on the two disks chosen by mirror-disks.sh|### Partitioning: RAID 1 on the data disks chosen by mirror-disks.sh datadisks|' \
  "$STAGE/strata/preseed-mirror.cfg" > "$STAGE/strata/preseed-datadisks.cfg"
sed -e 's|in-target bash /root/strataos/install.sh|&; sh /cdrom/strata/restore.sh|' "$STAGE/strata/preseed.cfg" > "$STAGE/strata/preseed-restore.cfg"
grep -q mirror-disks.sh "$STAGE/strata/preseed-mirror.cfg" && grep -q restore.sh "$STAGE/strata/preseed-restore.cfg" && grep -q 'mirror-disks.sh datadisks' "$STAGE/strata/preseed-datadisks.cfg" && grep -q 'touch /target/root/strataos/datadisks' "$STAGE/strata/preseed-datadisks.cfg"
# Test images only: ISO_TEST_SSH_KEY lets the test scripts in as root with
# that public key; ISO_TEST_DEFAULT=mirror|datadisks|restore starts that entry by
# default; ISO_TEST_BOOTARGS are added to the kernel command line (e.g.
# strata_mirror_disks=sda,sdb answers the question of the mirror entry).
# A test image NEVER carries the release name (an ISO with a root SSH key or
# test boot args that looks like a release would be distributed by mistake),
# and a release image never starts by itself: the menu waits for a keypress.
TEST=0
if [ -n "${ISO_TEST_SSH_KEY:-}" ] || [ -n "${ISO_TEST_BOOTARGS:-}" ] || [ -n "${ISO_TEST_DEFAULT:-}" ]; then
  TEST=1
  case "$OUT" in *-test.iso) ;; *) OUT=${OUT%.iso}-test.iso ;; esac
fi
if [ -n "${ISO_TEST_SSH_KEY:-}" ]; then
  # One public key line only, and only "<type> <base64>": the comment is
  # dropped, so nothing from the file (quotes, |, &, ;) can reach the
  # preseed line or the sed replacement. All key types are accepted,
  # including ecdsa and FIDO (sk-) keys.
  key=$(awk '$1 ~ /^(ssh|ecdsa|sk-ssh|sk-ecdsa)-[a-z0-9@.-]+$/ && $2 ~ /^[A-Za-z0-9+\/=]+$/ {print $1, $2; exit}' "$ISO_TEST_SSH_KEY" 2>/dev/null || true)
  [ -n "$key" ] || { echo "ISO_TEST_SSH_KEY holds no valid public key line"; exit 1; }
  for f in "$STAGE"/strata/preseed*.cfg; do
    sed -i "s|in-target bash /root/strataos/install.sh|mkdir -p /target/root/.ssh; echo '$key' > /target/root/.ssh/authorized_keys; &|" "$f"
  done
fi
# Menu timer: test images keep the short auto-start; a release image waits
# for the operator to pick an entry (booting it by mistake wipes nothing).
if [ "$TEST" = 1 ]; then T_GRUB=5; T_ISO=100; else T_GRUB=-1; T_ISO=0; fi
DEFAULT=${ISO_TEST_DEFAULT:-install}
case "$DEFAULT" in install|mirror|datadisks|restore) ;; *) echo "unknown ISO_TEST_DEFAULT $DEFAULT"; exit 1 ;; esac

docker run --rm -v "$PWD:/w" -v "$STAGE:/stage" -w /w -e VERSION="$VERSION" -e SRC="$SRC" -e OUT="$OUT" -e ARCH="$ARCH" -e KDIR="$KDIR" -e DEFAULT="$DEFAULT" \
  -e T_GRUB="$T_GRUB" -e T_ISO="$T_ISO" -e DEFAULT_LANG="$DEFAULT_LANG" -e EXTRA_ARGS="${ISO_TEST_BOOTARGS:-}" \
  -e LOCALE_OVERRIDE="${ISO_LOCALE:-}" -e KEYMAP_OVERRIDE="${ISO_KEYMAP:-}" \
  -e HOST_UID="$(id -u)" -e HOST_GID="$(id -g)" debian:trixie bash -euo pipefail ${ISO_DEBUG:+-x} -c '
  apt-get update -qq >/dev/null && apt-get install -y -qq xorriso >/dev/null
  x() { xorriso -osirrox on -indev "$SRC" -extract "$1" "/stage/$2" 2>/dev/null; chmod u+w "/stage/$2"; }
  x /boot/grub/grub.cfg grub.cfg
  maps=()
  if [ "$ARCH" = amd64 ]; then
    x /isolinux/menu.cfg menu.cfg
    x /isolinux/gtk.cfg gtk.cfg
    x /isolinux/spkgtk.cfg spkgtk.cfg
    maps=(-map /stage/menu.cfg /isolinux/menu.cfg -map /stage/strata.cfg /isolinux/strata.cfg -map /stage/gtk.cfg /isolinux/gtk.cfg -map /stage/spkgtk.cfg /isolinux/spkgtk.cfg)
  fi
  # The language first, then the StrataOS entries in that language.
  bash packaging/iso/boot-menu.sh /stage

  rm -f "$OUT"
  xorriso -indev "$SRC" -outdev "$OUT" \
    -map /stage/strata /strata \
    "${maps[@]}" \
    -map /stage/grub.new /boot/grub/grub.cfg \
    -volid "STRATAOS" \
    -boot_image any replay 2>&1 | grep -E "^xorriso : (UPDATE|NOTE).*(Writing|written)|FAILURE|SORRY" || true
  chown "$HOST_UID:$HOST_GID" "$OUT"
'
ls -lh "$OUT"
