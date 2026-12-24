#!/bin/bash
# Builds dist/strataos-<version>-<arch>.iso (ARCH=amd64 or arm64): the Debian 13
# netinst image with an automated "Install StrataOS" entry (amd64: BIOS and
# UEFI; arm64: UEFI). xorriso runs in a Debian container, so nothing needs to
# be installed on the build machine but Docker.
# The installed system defaults to English, a US keyboard and UTC; set for
# example ISO_LOCALE=fr_FR.UTF-8 ISO_KEYMAP=fr ISO_TIMEZONE=Europe/Paris to
# change them (the web interface has its own language setting).
set -euo pipefail
cd "$(dirname "$0")/../.."
VERSION=$(cat VERSION)
ARCH=${ARCH:-amd64}
LOCALE=${ISO_LOCALE:-en_US.UTF-8}
KEYMAP=${ISO_KEYMAP:-us}
TIMEZONE=${ISO_TIMEZONE:-Etc/UTC}
LANGUAGE=${LOCALE%%_*}
COUNTRY=${LOCALE#*_}; COUNTRY=${COUNTRY%%.*}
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
sed -e "s|@ROOT_HASH@|$ROOT_HASH|" -e "s|@LANGUAGE@|$LANGUAGE|" -e "s|@COUNTRY@|$COUNTRY|" -e "s|@LOCALE@|$LOCALE|" \
  -e "s|@KEYMAP@|$KEYMAP|" -e "s|@TIMEZONE@|$TIMEZONE|" packaging/iso/preseed.cfg > "$STAGE/strata/preseed.cfg"
# Test images only: PARTITIONING=lvm installs the system on LVM (ext4), with
# free space left in the volume group, like a "guided LVM" Debian install.
if [ "${PARTITIONING:-}" = lvm ]; then
  sed -i -e 's|^d-i partman-auto/method string .*|d-i partman-auto/method string lvm|' \
    -e 's|^d-i partman/default_filesystem string .*|d-i partman/default_filesystem string ext4\nd-i partman-auto-lvm/guided_size string 60%|' "$STAGE/strata/preseed.cfg"
  OUT=dist/strataos-${VERSION}-${ARCH}-lvm-test.iso
fi
# arm64 machines often install on a serial console, where only English can be
# shown: another installer language would be refused and asked, stopping the
# automatic installation.
if [ "$ARCH" = arm64 ]; then
  sed -i -e 's|^d-i debian-installer/language string .*|d-i debian-installer/language string en|' "$STAGE/strata/preseed.cfg"
  LANGUAGE=en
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
args="auto=true priority=critical language=$LANGUAGE country=$COUNTRY locale=$LOCALE keymap=$KEYMAP ${ISO_TEST_BOOTARGS:-}"
# Menu timer: test images keep the short auto-start; a release image waits
# for the operator to pick an entry (booting it by mistake wipes nothing).
if [ "$TEST" = 1 ]; then T_GRUB=5; T_ISO=100; else T_GRUB=-1; T_ISO=0; fi
# Boot menu in the language of the installation. GRUB (UEFI) shows UTF-8; the
# BIOS menu (isolinux) only ASCII: accents dropped there, English for Chinese.
V=$VERSION
# At most about 40 characters: the GRUB menu cuts longer labels.
L_INSTALL="Install StrataOS $V" L_MIRROR="StrataOS - system mirrored on two disks"
L_DATA="StrataOS - system on the data disks" L_RESTORE="Restore a StrataOS system backup"
L_AUTO="Installing StrataOS in # second{,s}... (press a key to choose)"
case "$LANGUAGE" in
  fr) L_INSTALL="Installer StrataOS $V" L_MIRROR="StrataOS - système en miroir (2 disques)"
      L_DATA="StrataOS - système sur disques de données" L_RESTORE="Restaurer une sauvegarde de StrataOS"
      L_AUTO="Installation de StrataOS dans # seconde{,s}... (une touche pour choisir)" ;;
  de) L_INSTALL="StrataOS $V installieren" L_MIRROR="StrataOS - System gespiegelt (2 Platten)"
      L_DATA="StrataOS - System auf den Datenplatten" L_RESTORE="StrataOS-Systemsicherung wiederherstellen"
      L_AUTO="StrataOS wird in # Sekunde{,n} installiert... (Taste drücken zum Auswählen)" ;;
  es) L_INSTALL="Instalar StrataOS $V" L_MIRROR="StrataOS - sistema en espejo (2 discos)"
      L_DATA="StrataOS - sistema en los discos de datos" L_RESTORE="Restaurar una copia del sistema StrataOS"
      L_AUTO="Instalando StrataOS en # segundo{,s}... (pulse una tecla para elegir)" ;;
  it) L_INSTALL="Installa StrataOS $V" L_MIRROR="StrataOS - sistema in mirror (2 dischi)"
      L_DATA="StrataOS - sistema sui dischi dati" L_RESTORE="Ripristina un backup di StrataOS"
      L_AUTO="Installazione di StrataOS tra # secondo{,i}... (premi un tasto per scegliere)" ;;
  nl) L_INSTALL="StrataOS $V installeren" L_MIRROR="StrataOS - systeem gespiegeld (2 schijven)"
      L_DATA="StrataOS - systeem op de gegevensschijven" L_RESTORE="Systeemback-up van StrataOS terugzetten"
      L_AUTO="StrataOS wordt over # seconde{,n} geïnstalleerd... (druk op een toets om te kiezen)" ;;
  pt) L_INSTALL="Instalar StrataOS $V" L_MIRROR="StrataOS - sistema espelhado (2 discos)"
      L_DATA="StrataOS - sistema nos discos de dados" L_RESTORE="Restaurar um backup do StrataOS"
      L_AUTO="Instalando StrataOS em # segundo{,s}... (pressione uma tecla para escolher)" ;;
  zh) L_INSTALL="安装 StrataOS $V" L_MIRROR="StrataOS - 系统镜像到两块磁盘"
      L_DATA="StrataOS - 系统位于数据盘" L_RESTORE="恢复 StrataOS 系统备份" ;;
esac
# ASCII for isolinux: transliterated, or the English label when nothing is left.
ascii() { local a; a=$(printf '%s' "$1" | LC_ALL=C.UTF-8 iconv -f UTF-8 -t ASCII//TRANSLIT 2>/dev/null) || a=""; case "$a" in *\?*|"") printf '%s' "$2" ;; *) printf '%s' "$a" ;; esac; }
A_AUTO=$(ascii "$L_AUTO" "Installing StrataOS in # second{,s}... (press a key to choose)")
{
  echo "install|$L_INSTALL|$(ascii "$L_INSTALL" "Install StrataOS $V")|preseed/file=/cdrom/strata/preseed.cfg $args"
  echo "mirror|$L_MIRROR|$(ascii "$L_MIRROR" "StrataOS - system mirrored on two disks")|preseed/file=/cdrom/strata/preseed-mirror.cfg $args"
  echo "datadisks|$L_DATA|$(ascii "$L_DATA" "StrataOS - system on the data disks")|preseed/file=/cdrom/strata/preseed-datadisks.cfg $args"
  echo "restore|$L_RESTORE|$(ascii "$L_RESTORE" "Restore a StrataOS system backup")|preseed/file=/cdrom/strata/preseed-restore.cfg $args"
} > "$STAGE/entries"
grep -q "preseed-restore.cfg" "$STAGE/entries" && ! cut -d"|" -f3 "$STAGE/entries" | LC_ALL=C grep -q "[^ -~]" # isolinux labels are ASCII
DEFAULT=${ISO_TEST_DEFAULT:-install}
grep -q "^$DEFAULT|" "$STAGE/entries" || { echo "unknown ISO_TEST_DEFAULT $DEFAULT"; exit 1; }

docker run --rm -v "$PWD:/w" -v "$STAGE:/stage" -w /w -e VERSION="$VERSION" -e SRC="$SRC" -e OUT="$OUT" -e ARCH="$ARCH" -e KDIR="$KDIR" -e DEFAULT="$DEFAULT" -e A_AUTO="$A_AUTO" \
  -e T_GRUB="$T_GRUB" -e T_ISO="$T_ISO" \
  -e HOST_UID="$(id -u)" -e HOST_GID="$(id -g)" debian:trixie bash -euo pipefail ${ISO_DEBUG:+-x} -c '
  apt-get update -qq >/dev/null && apt-get install -y -qq xorriso >/dev/null
  BOOT=$(grep "^$DEFAULT|" /stage/entries | cut -d"|" -f4)
  x() { xorriso -osirrox on -indev "$SRC" -extract "$1" "/stage/$2" 2>/dev/null; chmod u+w "/stage/$2"; }
  x /boot/grub/grub.cfg grub.cfg
  maps=()
  if [ "$ARCH" = amd64 ]; then
  x /isolinux/menu.cfg menu.cfg
  x /isolinux/gtk.cfg gtk.cfg
  x /isolinux/spkgtk.cfg spkgtk.cfg

  # BIOS (isolinux): our entry first and the only default. Debian arms a 30 s timer
  # that starts the speech-synthesis installer: make it start StrataOS after 10 s.
  sed -i "/^default installgui/d; /menu default/d" /stage/gtk.cfg
  sed -i "s/^timeout 300/timeout ${T_ISO}/; s|^ontimeout .*|ontimeout /install.amd/vmlinuz vga=788 initrd=/install.amd/initrd.gz ${BOOT} --- quiet loglevel=3|; s/^menu autoboot .*/menu autoboot ${A_AUTO}/" /stage/spkgtk.cfg
  sed -i "s/^include gtk.cfg/include strata.cfg\ninclude gtk.cfg/; s/Debian GNU\/Linux installer menu/StrataOS ${VERSION} (Debian 13)/" /stage/menu.cfg
  : > /stage/strata.cfg
  while IFS="|" read -r id _ label args; do
    printf "label strata-%s\n\tmenu label %s\n" "$id" "$label" >> /stage/strata.cfg
    [ "$id" = "$DEFAULT" ] && printf "\tmenu default\n" >> /stage/strata.cfg
    printf "\tkernel /install.amd/vmlinuz\n\tappend vga=788 initrd=/install.amd/initrd.gz %s --- quiet loglevel=3\n" "$args" >> /stage/strata.cfg
  done < /stage/entries
  maps=(-map /stage/menu.cfg /isolinux/menu.cfg -map /stage/strata.cfg /isolinux/strata.cfg -map /stage/gtk.cfg /isolinux/gtk.cfg -map /stage/spkgtk.cfg /isolinux/spkgtk.cfg)
  fi

  # UEFI (GRUB): same entries, the default one first, $T_GRUB s on test
  # images, waiting for a keypress on a release image.
  entry="set default=0\nset timeout=${T_GRUB}"
  while IFS="|" read -r id label _ args; do
    e="menuentry \"$label\" {\n    set background_color=black\n    linux    /${KDIR}/vmlinuz vga=788 $args --- quiet loglevel=3\n    initrd   /${KDIR}/initrd.gz\n}"
    if [ "$id" = "$DEFAULT" ]; then entry="$entry\n$e"; else rest="${rest:-}\n$e"; fi
  done < /stage/entries
  entry="$entry${rest:-}"
  awk -v e="$entry" "!done && /^menuentry/ {gsub(/\\\\n/, \"\n\", e); print e; done=1} {print}" /stage/grub.cfg > /stage/grub.new
  grep -q "strata/preseed.cfg" /stage/grub.new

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
