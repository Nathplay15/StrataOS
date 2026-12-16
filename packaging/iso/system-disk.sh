#!/bin/sh
# The system disk of the regular installation (partman/early_command of
# preseed.cfg and preseed-restore.cfg). Without it, a machine with several
# disks gets Debian's own screens: the partitioning method (guided, LVM,
# encrypted LVM, manual) then the disk as "SCSI1 (0,0,0) (sda)".
#
# One disk: it is taken without a question. Several: one StrataOS question
# (system-disk.templates, in the installer's language) lists each disk with
# its size, kind (SSD or HDD), model and serial number, the smallest SSD
# chosen in advance (else the smallest disk), and says the other disks are
# kept. The answer is preseeded for partman-auto (whole disk, regular).
. /usr/share/debconf/confmodule
set -u
log() { logger -t strata-sysdisk "$*"; }
# Abort the installation: neutralise every preseeded partitioning answer
# first, so that if partman tolerates the early_command failure it cannot
# continue with a rejected or stale disk marked seen.
abort() {
  log "aborting: $*"
  db_set partman-auto/disk "" 2>/dev/null || true
  db_fset partman-auto/disk seen false 2>/dev/null || true
  db_set grub-installer/bootdev "" 2>/dev/null || true
  db_fset grub-installer/bootdev seen false 2>/dev/null || true
  db_fset partman-auto/method seen false 2>/dev/null || true
  db_set partman/confirm false 2>/dev/null || true
  db_set partman/confirm_nooverwrite false 2>/dev/null || true
  exit 10
}

debconf-loadtemplate strata /cdrom/strata/system-disk.templates

# Disks, without the installation medium (a USB stick shows up as a disk),
# as in mirror-disks.sh.
media=$(sed -n 's|^\(/dev/[^ ]*\) /cdrom .*|\1|p' /proc/mounts | head -1)
media=${media#/dev/}
devs="" choices="" best="" bestkey=""
for d in $(list-devices disk); do
  n=${d#/dev/}
  case "$media" in "$n"|"$n"[0-9]*|"$n"p[0-9]*) continue ;; esac
  sectors=$(cat "/sys/block/$n/size" 2>/dev/null || echo 0)
  size=$((sectors / 2097152))
  [ "$size" -ge 8 ] || continue
  props=$(udevadm info -q property -n "$d" 2>/dev/null)
  # udev has the whole model (sysfs cuts ATA models at 16 characters).
  model=$(echo "$props" | sed -n 's/^ID_MODEL=//p' | head -1 | tr '_' ' ')
  [ -n "$model" ] || model=$(cat "/sys/block/$n/device/model" 2>/dev/null)
  model=$(echo "$model" | sed 's/ *$//; s/,/ /g')
  serial=$(echo "$props" | sed -n 's/^ID_SERIAL_SHORT=//p' | head -1 | sed 's/,/ /g')
  [ -n "$serial" ] || serial=$(cat "/sys/block/$n/device/serial" 2>/dev/null | sed 's/^ *//; s/ *$//; s/,/ /g')
  kind=HDD
  [ "$(cat "/sys/block/$n/queue/rotational" 2>/dev/null)" = 0 ] && kind=SSD
  devs="${devs:+$devs, }$d"
  choices="${choices:+$choices, }$n - $size GB $kind${model:+ - $model}${serial:+ - S/N $serial}"
  # Smallest SSD first, else the smallest disk: SSDs sort before HDDs.
  hdd=1
  [ "$kind" = SSD ] && hdd=0
  key=$((hdd * 1000000000000000 + sectors))
  if [ -z "$bestkey" ] || [ "$key" -lt "$bestkey" ]; then best=$d bestkey=$key; fi
done
log "disks: $devs (proposed: $best)"
[ -n "$devs" ] || exit 0 # partman says there is no disk

chosen=""
# Test images only: the disk can be given on the kernel command line (either
# hook) — but it is validated like a typed one (a candidate disk, >= 8 GB,
# not the media): a bogus value aborts the installation instead of wiping the
# wrong disk.
for w in $(cat /proc/cmdline); do
  case "$w" in
    strata_system_disk=*) chosen=/dev/${w#*=} ;;
    partman-auto/disk=*) chosen=${w#*=} ;;
  esac
done
[ -n "$chosen" ] && chosen=/dev/${chosen#/dev/}
if [ -n "$chosen" ]; then
  # Exact string comparison against the candidates: the chosen value must
  # never be used as a shell pattern ("strata_system_disk=*" would match).
  ok=0
  for d in $(echo "$devs" | tr ',' ' '); do [ "$d" = "$chosen" ] && ok=1; done
  [ "$ok" = 1 ] || abort "cmdline disk $chosen is not a candidate disk ($devs)"
fi
# A single candidate disk is NOT taken without asking: booting the ISO by
# mistake must not erase the only disk. The operator confirms (the disk is
# listed with its model and serial).
if [ -z "$chosen" ]; then
  db_subst strata/system-disk DEVS "$devs"
  db_subst strata/system-disk CHOICES "$choices"
  db_set strata/system-disk "$best"
  db_fset strata/system-disk seen false
  db_input critical strata/system-disk || true
  db_go || abort "the operator did not confirm a system disk"
  db_get strata/system-disk
  chosen=$RET
fi
log "system disk: $chosen"

db_set partman-auto/disk "$chosen"
db_fset partman-auto/disk seen true
# GRUB goes on that disk too ("default" is the first disk, maybe a data
# disk: no partition table there, or its boot sector overwritten).
db_set grub-installer/bootdev "$chosen"
db_fset grub-installer/bootdev seen true
# The method was preseeded (regular): no "Partitioning method" screen.
db_fset partman-auto/method seen true
exit 0
