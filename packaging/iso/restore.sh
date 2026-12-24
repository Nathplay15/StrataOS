#!/bin/sh
# "Restore a StrataOS system backup" (late_command of preseed-restore.cfg, in
# the installer): once the regular installation is done, a system backup
# found on the other disks (a folder strataos-system-backup/ made by
# Storage → Disks → System disk → Back up the system) replaces the freshly
# installed system. The new disk keeps its own partitions and file system
# (fstab, boot loader); everything else comes from the backup.
# A failure leaves the fresh installation in place (see
# /var/log/strataos-restore.log on the installed system).
#
# Which backup, and trusting it: a backup is data from a disk anyone may
# have written to, so the newest folder does NOT win silently any more.
# Backups made by current StrataOS carry a signed manifest (manifest.sig,
# Ed25519, key fingerprint in the manifest and in the backup job log): the
# signature is verified, and among signed backups of one signing key the
# newest (not future-dated) is restored. Anything else needs an explicit
# operator decision on the kernel command line:
#   strata_restore=<folder name|hostname|sha256 prefix>
#       restore that backup instead of the newest signed one;
#   strata_restore_fingerprint=<hex>
#       only accept a backup signed by that key (compare with the
#       fingerprint shown when the backup was made);
#   strata_restore_unsigned=yes
#       allow a legacy backup without a signature (with strata_restore=);
#   strata_restore_no_snapshot=yes
#       proceed even if the rollback snapshot of the fresh system fails;
#   strata_restore_stick=no
#       ignore the system backup carried by the rescue stick.
# A rescue stick made by the NAS may carry the newest system backup itself,
# encrypted after the installer image (the image is unchanged). When it
# does, the passphrase chosen when the stick was made is asked; the backup
# is decrypted on the new disk by `strata rescue-open` (every block is
# authenticated) and becomes one more candidate ("rescue-stick"), checked
# like the others (signature, checksum). An empty passphrase skips it.
# Every candidate found is logged with its identity (host, date, version,
# device, checksum, fingerprint) and the restored one is named in
# /etc/issue, so the choice is never invisible.
sel="" pin="" unsigned=no nosnap=no usestick=yes
for w in $(cat /proc/cmdline); do
  case "$w" in
    strata_restore=*) sel=${w#*=} ;;
    strata_restore_fingerprint=*) pin=${w#*=} ;;
    strata_restore_unsigned=yes) unsigned=yes ;;
    strata_restore_no_snapshot=yes) nosnap=yes ;;
    strata_restore_stick=no) usestick=no ;;
  esac
done
# Values are embedded in the generated script: a strict charset only.
case "$sel" in *[!A-Za-z0-9._-]*) sel="" ;; esac
case "$pin" in *[!0-9a-fA-F]*) pin="" ;; esac
# The installation medium, and whether it carries a system backup.
media=$(sed -n 's|^\(/dev/[^ ]*\) /cdrom .*|\1|p' /proc/mounts | head -1)
case "$media" in /dev/*) ;; *) media="" ;; esac
case "$media" in *[!A-Za-z0-9/_-]*) media="" ;; esac
stick=no
passfile=/target/root/.strata-rescue-pass
if [ "$usestick" = yes ] && [ -n "$media" ] && in-target /usr/bin/strata rescue-open probe "$media" >/dev/null 2>&1; then
  . /usr/share/debconf/confmodule
  debconf-loadtemplate strata /cdrom/strata/rescue.templates
  tries=0
  while [ "$tries" -lt 3 ]; do
    tries=$((tries + 1))
    db_input critical strata/rescue-passphrase || true
    db_go || break
    db_get strata/rescue-passphrase
    [ -n "$RET" ] || break
    (umask 077; printf '%s\n' "$RET" > "$passfile")
    if in-target /usr/bin/strata rescue-open check "$media" /root/.strata-rescue-pass >/dev/null 2>&1; then
      stick=yes; break
    fi
    rm -f "$passfile"
    db_set strata/rescue-passphrase ""
    db_fset strata/rescue-passphrase seen false
    db_input critical strata/rescue-wrong || true
    db_go || true
  done
  db_set strata/rescue-passphrase ""
fi
{
  echo '#!/bin/bash'
  echo "SEL='$sel' PIN='$pin' UNSIGNED='$unsigned' NOSNAP='$nosnap' STICK='$stick' MEDIA='$media'"
  cat <<'SCRIPT'
set -uo pipefail
# in-target sends the output of commands to the installer's syslog: log here.
exec >> /var/log/strataos-restore.log 2>&1
log() { echo "strata-restore: $*"; }
# issue_texts <lang>: the lines added to /etc/issue, in the language of the
# installation (English for Chinese: the Linux console cannot draw it).
issue_texts() {
  case "$1" in
    fr) M_FAIL="StrataOS : la sauvegarde du système n'a PAS pu être restaurée (%s)."
        M_FRESH="C'est une installation neuve ; voir /var/log/strataos-restore.log."
        M_DONE="StrataOS : sauvegarde du système de %s (%s, clé de signature %s) restaurée."
        M_SNAP="Instantané pour revenir à l'installation neuve : %s (voir /root/strata-restore-rollback.txt)." ;;
    es) M_FAIL="StrataOS: la copia del sistema NO se pudo restaurar (%s)."
        M_FRESH="Es una instalación nueva; vea /var/log/strataos-restore.log."
        M_DONE="StrataOS: copia del sistema de %s (%s, clave de firma %s) restaurada."
        M_SNAP="Instantánea para volver a la instalación nueva: %s (vea /root/strata-restore-rollback.txt)." ;;
    de) M_FAIL="StrataOS: Die Systemsicherung konnte NICHT wiederhergestellt werden (%s)."
        M_FRESH="Dies ist eine frische Installation; siehe /var/log/strataos-restore.log."
        M_DONE="StrataOS: Systemsicherung von %s (%s, Signaturschlüssel %s) wiederhergestellt."
        M_SNAP="Snapshot zum Zurückkehren zur frischen Installation: %s (siehe /root/strata-restore-rollback.txt)." ;;
    it) M_FAIL="StrataOS: il backup di sistema NON è stato ripristinato (%s)."
        M_FRESH="Questa è una nuova installazione; vedi /var/log/strataos-restore.log."
        M_DONE="StrataOS: backup di sistema di %s (%s, chiave di firma %s) ripristinato."
        M_SNAP="Snapshot per tornare alla nuova installazione: %s (vedi /root/strata-restore-rollback.txt)." ;;
    pt) M_FAIL="StrataOS: o backup do sistema NÃO pôde ser restaurado (%s)."
        M_FRESH="Esta é uma instalação nova; veja /var/log/strataos-restore.log."
        M_DONE="StrataOS: backup do sistema de %s (%s, chave de assinatura %s) restaurado."
        M_SNAP="Snapshot para voltar à instalação nova: %s (veja /root/strata-restore-rollback.txt)." ;;
    nl) M_FAIL="StrataOS: de systeemback-up kon NIET worden teruggezet (%s)."
        M_FRESH="Dit is een nieuwe installatie; zie /var/log/strataos-restore.log."
        M_DONE="StrataOS: systeemback-up van %s (%s, ondertekeningssleutel %s) teruggezet."
        M_SNAP="Snapshot om terug te gaan naar de nieuwe installatie: %s (zie /root/strata-restore-rollback.txt)." ;;
    *)  M_FAIL="StrataOS: the system backup could NOT be restored (%s)."
        M_FRESH="This is a fresh installation; see /var/log/strataos-restore.log."
        M_DONE="StrataOS: system backup of %s (%s, signing key %s) restored."
        M_SNAP="Rollback snapshot of the fresh system: %s (see /root/strata-restore-rollback.txt)." ;;
  esac
}
issue_texts "$(sed -nE 's/^LANG="?([a-z]{2}).*/\1/p' /etc/default/locale 2>/dev/null | head -1)"
fail() { log "FAILED: $*"; printf "\n  $M_FAIL\n  $M_FRESH\n\n" "$*" >> /etc/issue; exit 1; }
M=/mnt/strata-restore
mkdir -p "$M"
# Data disks, read-only: md arrays and LVM volume groups.
mdadm --assemble --scan --readonly >/dev/null 2>&1 || true
vgchange -ay --config 'global {metadata_read_only=1}' >/dev/null 2>&1 || true
udevadm settle 2>/dev/null || true
sysdisk=$(lsblk -nrpo PKNAME "$(findmnt -n -o SOURCE / | sed 's/\[.*//')" | head -1)
# Manifest fields: one anchored "key": "value" per line (the writer emits
# indented JSON); values are then validated by charset, never trusted raw.
field() { sed -n "s/^[[:space:]]*\"$2\": *\"\\([^\"]*\\)\".*/\\1/p" "$1" | head -1; }
# verify_sig <manifest>: Ed25519 signature (manifest.sig, base64) over the
# exact bytes of manifest.json, against the public key it carries; the
# fingerprint must be the SHA-256 of that key. Prints the fingerprint.
verify_sig() {
  local man=$1 dir pub fp sig der
  dir=$(dirname "$man")
  [ -f "$dir/manifest.sig" ] && [ ! -L "$dir/manifest.sig" ] || return 1
  pub=$(field "$man" signingKey); fp=$(field "$man" keyFingerprint)
  [ -n "$pub" ] && [ "${#fp}" -eq 64 ] || return 1
  case "$fp" in *[!0-9a-f]*) return 1 ;; esac
  [ "$(printf '%s' "$pub" | base64 -d 2>/dev/null | sha256sum | cut -d' ' -f1)" = "$fp" ] || return 1
  sig=$(mktemp) der=$(mktemp)
  # Raw Ed25519 public key -> SubjectPublicKeyInfo DER for openssl.
  { printf '\x30\x2a\x30\x05\x06\x03\x2b\x65\x70\x03\x21\x00'; printf '%s' "$pub" | base64 -d 2>/dev/null; } > "$der"
  base64 -d "$dir/manifest.sig" > "$sig" 2>/dev/null
  if openssl pkeyutl -verify -pubin -keyform DER -inkey "$der" -rawin -in "$man" -sigfile "$sig" >/dev/null 2>&1; then
    rm -f "$sig" "$der"; echo "$fp"; return 0
  fi
  rm -f "$sig" "$der"; return 1
}
now=$(date +%s)
cands="" n=0 mounted=""
# add_cand <manifest> <device>: one candidate, with its identity logged.
add_cand() {
  local man=$1 dev=$2 created host ver sum fp signed
  [ -f "$man" ] && [ ! -L "$man" ] || return 0
  created=$(field "$man" created); host=$(field "$man" hostname)
  ver=$(field "$man" version); sum=$(field "$man" sha256)
  case "$created" in *[!0-9TZ:.-]*|"") created="" ;; esac
  case "$host" in *[!A-Za-z0-9._-]*) host="?" ;; esac
  fp=$(verify_sig "$man") && signed=yes || { signed=no; fp=$(field "$man" keyFingerprint); }
  log "candidate: host=$host created=$created version=$ver device=$dev path=$man sha256=$sum signed=$signed fingerprint=${fp:-none}"
  # Tab-separated record; paths with tabs/newlines are not supported
  # (the backup writer never makes them).
  cands="$cands$created	$man	$host	$sum	$signed	$fp	$dev
"
}
while read -r dev fs; do
  case "$fs" in ext2|ext3|ext4|xfs|btrfs|vfat|exfat) ;; *) continue ;; esac
  # Never the disk just installed.
  skip=0
  for p in $(lsblk -nrpso PATH "$dev" 2>/dev/null); do [ "$p" = "$sysdisk" ] && skip=1; done
  [ "$skip" = 0 ] || continue
  findmnt -n "$dev" >/dev/null 2>&1 && continue
  n=$((n + 1)); mkdir -p "$M/$n"
  mount -o ro "$dev" "$M/$n" 2>/dev/null || { rmdir "$M/$n"; continue; }
  mounted="$mounted $M/$n"
  # -print0: backup paths may contain spaces.
  while IFS= read -r -d '' man; do
    add_cand "$man" "$dev"
  done < <(find "$M/$n" -maxdepth 5 -path '*/strataos-system-backup/*/manifest.json' -print0 2>/dev/null)
done < <(lsblk -nrpo PATH,FSTYPE)
R=/var/tmp/strata-rescue
cleanup() { for d in $mounted; do umount "$d" 2>/dev/null; done; rm -rf "$R" /root/.strata-rescue-pass; }
trap cleanup EXIT
# The system backup carried by the rescue stick (passphrase checked by the
# installer): decrypted onto the new disk, then a candidate like the others.
if [ "$STICK" = yes ] && [ -f /root/.strata-rescue-pass ]; then
  rm -rf "$R"; mkdir -p "$R/strataos-system-backup/rescue-stick"; chmod 700 "$R"
  log "decrypting the system backup carried by the rescue stick ($MEDIA)"
  if /usr/bin/strata rescue-open extract "$MEDIA" /root/.strata-rescue-pass "$R/strataos-system-backup/rescue-stick"; then
    add_cand "$R/strataos-system-backup/rescue-stick/manifest.json" rescue-stick
  else
    log "the system backup of the rescue stick could not be read (see above): the data disks only"
  fi
  rm -f /root/.strata-rescue-pass
fi
[ -n "$cands" ] || fail "no system backup found on the connected disks"
# Selection. Explicit strata_restore= wins; otherwise only signed,
# non-future backups of a single signing key are eligible, newest first.
best="" bestdate="" besthost="" bestfp=""
future=$((now + 86400))
keys=$(printf '%s' "$cands" | awk -F'\t' '$5 == "yes" {print $6}' | sort -u | wc -l)
while IFS=$'\t' read -r created man host sum signed fp dev; do
  [ -n "$man" ] || continue
  dir=$(dirname "$man"); base=$(basename "$dir")
  if [ -n "$PIN" ] && [ "$fp" != "$PIN" ]; then continue; fi
  if [ -n "$SEL" ]; then
    case "$base" in "$SEL") ;; *) [ "$host" = "$SEL" ] || case "$sum" in "$SEL"*) ;; *) continue ;; esac ;; esac
    if [ "$signed" != yes ] && [ "$UNSIGNED" != yes ]; then
      fail "the selected backup ($host, $created) is not signed; add strata_restore_unsigned=yes to accept a legacy backup explicitly"
    fi
    best=$man bestdate=$created besthost=$host bestfp=$fp; break
  fi
  [ "$signed" = yes ] || continue
  epoch=$(date -d "$created" +%s 2>/dev/null || echo 0)
  if [ "$epoch" -gt "$future" ]; then
    log "ignoring future-dated backup $man ($created): select it explicitly with strata_restore=$base if it is really yours"
    continue
  fi
  if [ -z "$best" ] || [[ "$created" > "$bestdate" ]]; then best=$man bestdate=$created besthost=$host bestfp=$fp; fi
done <<< "$cands"
if [ -z "$SEL" ] && [ "$keys" -gt 1 ] && [ -z "$PIN" ]; then
  fail "signed backups from $keys different signing keys were found; choose one with strata_restore_fingerprint= or strata_restore= (identities in /var/log/strataos-restore.log)"
fi
[ -n "$best" ] || fail "no signed system backup could be selected (see the candidate list in /var/log/strataos-restore.log; legacy backups need strata_restore= and strata_restore_unsigned=yes)"
dir=$(dirname "$best")
log "restoring host=$besthost created=$bestdate fingerprint=${bestfp:-none} from $dir"
arch=$(field "$best" arch)
[ "$arch" = "$(dpkg --print-architecture)" ] || fail "the backup is for $arch"
# The archive name comes from the manifest: a file name only, never a path
# (no "../"), and the checksum a 64-hex string.
archname=$(field "$best" archive)
case "$archname" in ""|*/*|*..*|*" "*|*"	"*) fail "invalid archive name in the manifest" ;; esac
archive="$dir/$archname"
[ -f "$archive" ] && [ ! -L "$archive" ] || fail "archive missing or a symbolic link"
sum=$(field "$best" sha256)
[ "${#sum}" -eq 64 ] || fail "invalid checksum in the manifest"
case "$sum" in *[!0-9a-fA-F]*) fail "invalid checksum in the manifest" ;; esac
log "checking $archive"
[ "$(sha256sum "$archive" | cut -d' ' -f1)" = "$sum" ] || fail "the archive is damaged (checksum)"
S=/.strata-restore
rm -rf "$S"; mkdir -p "$S"
case "$archive" in *.zst) comp=--zstd ;; *) comp=--gzip ;; esac
# Refuse archive members that would land outside the extraction folder
# (absolute paths, ".." components) before extracting anything.
if tar -t $comp -f "$archive" 2>/dev/null | grep -qE '^(/|\.\./|.*/\.\./|.*/\.\.$)'; then
  fail "the archive holds paths outside the system tree"
fi
log "extracting"
tar -x $comp -f "$archive" --numeric-owner --acls --xattrs --xattrs-include='*' --no-overwrite-dir -C "$S" || fail "extraction failed"
# The decrypted copy of the stick's backup is no longer needed: room for the copy.
rm -rf "$R"
[ -f "$S/etc/fstab" ] && [ -d "$S/usr/bin" ] || fail "the archive holds no system"
# A backup is data from another machine. Neutralise what must not come back
# verbatim, then repair the legitimate system bits:
#  - device nodes and fifos outside /dev are dropped;
#  - file capabilities are stripped (a forged cap_setuid binary is root);
#  - setuid/setgid is stripped everywhere, then restored only for the
#    known Debian system helpers, root-owned, with their packaged modes
#    (stripping sudo/su/passwd/mount for good would lock the admin out).
find "$S" -xdev \( -type b -o -type c -o -type p \) ! -path "$S/dev/*" -delete 2>/dev/null || true
if command -v setfattr >/dev/null; then
  getfattr -R -m '^security\.capability$' --absolute-names "$S" 2>/dev/null \
    | sed -n 's/^# file: //p' | while read -r f; do setfattr -x security.capability "$f" 2>/dev/null || true; done
fi
find "$S" -xdev -type f \( -perm -4000 -o -perm -2000 \) -exec chmod ug-s {} + 2>/dev/null || true
for spec in \
  usr/bin/sudo:4755 usr/bin/su:4755 usr/bin/passwd:4755 usr/bin/chsh:4755 \
  usr/bin/chfn:4755 usr/bin/newgrp:4755 usr/bin/gpasswd:4755 \
  usr/bin/mount:4755 usr/bin/umount:4755 usr/bin/fusermount3:4755 \
  usr/bin/crontab:2755 usr/bin/wall:2755 usr/bin/write:2755 \
  usr/bin/expiry:4755 usr/bin/ssh-agent:2755 \
  usr/lib/openssh/ssh-keysign:4711 usr/lib/dbus-1.0/dbus-daemon-launch-helper:4754 \
  usr/lib/polkit-1/polkit-agent-helper-1:4755; do
  f="$S/${spec%:*}"
  if [ -f "$f" ] && [ ! -L "$f" ] && [ "$(stat -c %u "$f")" = 0 ]; then chmod "${spec##*:}" "$f"; fi
done
# unix_chkpwd is setgid shadow (mode 2755, group shadow) in Debian.
if [ -f "$S/usr/sbin/unix_chkpwd" ] && [ "$(stat -c %u "$S/usr/sbin/unix_chkpwd")" = 0 ]; then
  chgrp shadow "$S/usr/sbin/unix_chkpwd" 2>/dev/null || true; chmod 2755 "$S/usr/sbin/unix_chkpwd"
fi
log "setuid/setgid stripped except known system helpers; capabilities stripped"
# Credential files keep their packaged protection whatever the archive says.
for spec in etc/shadow:640 etc/gshadow:640 etc/sudoers:440; do
  f="$S/${spec%:*}"; [ -f "$f" ] && chmod "${spec##*:}" "$f"
done
chmod 600 "$S"/etc/ssh/ssh_host_*_key 2>/dev/null || true
find "$S/home" "$S/root" -maxdepth 3 -name authorized_keys -exec chmod 600 {} + 2>/dev/null || true
find "$S/home" "$S/root" -maxdepth 2 -type d -name .ssh -exec chmod 700 {} + 2>/dev/null || true
# fstab: the new disk's own lines (/, /boot, /boot/efi, settings subvolume,
# swap), the backup's other lines (data volumes).
cp /etc/fstab /root/fstab.fresh
{
  awk '!/^[[:space:]]*#/ && NF >= 3 && ($2 == "/" || $2 == "/boot" || $2 == "/boot/efi" || $2 == "/var/lib/strata" || $3 == "swap")' /root/fstab.fresh
  awk '/^[[:space:]]*#/ || NF < 3 {print; next} !($2 == "/" || $2 == "/boot" || $2 == "/boot/efi" || $2 == "/var/lib/strata" || $3 == "swap")' "$S/etc/fstab"
} > /root/fstab.restored
# The settings subvolume of the new system (@strata, made by the package's
# postinst) must receive the backup's settings, not the folder under it.
if awk '!/^[[:space:]]*#/ && $2 == "/var/lib/strata"' /etc/fstab | grep -q . && ! mountpoint -q /var/lib/strata; then
  mount /var/lib/strata || fail "the settings subvolume could not be mounted"
fi
# Rollback point: on a btrfs system, snapshot the fresh installation first
# (root and settings subvolumes), as siblings under the top level — a
# snapshot nested inside the snapshotted subvolume breaks the rsync below
# and cannot replace its parent. Failure aborts the restore unless the
# operator explicitly accepted it (strata_restore_no_snapshot=yes): a
# half-restored system with no way back is worse than a fresh install.
snap=""
if [ -d /sys/fs/btrfs ] && findmnt -n -o FSTYPE / | grep -qx btrfs; then
  top=/mnt/strata-top; mkdir -p "$top"
  rootdev=$(findmnt -n -o SOURCE / | sed 's/\[.*//')
  subvol=$(findmnt -n -o OPTIONS / | tr ',' '\n' | sed -n 's/^subvol=//p' | head -1)
  stamp=$(date +%Y%m%d-%H%M%S)
  if mount -t btrfs -o subvolid=5 "$rootdev" "$top" 2>/dev/null; then
    ok=1
    btrfs subvolume snapshot "$top$subvol" "$top/@strata-fresh-$stamp" >/dev/null 2>&1 || ok=0
    if [ -d "$top/@strata" ]; then
      btrfs subvolume snapshot "$top/@strata" "$top/@strata-fresh-settings-$stamp" >/dev/null 2>&1 || ok=0
    fi
    umount "$top"
    [ "$ok" = 1 ] && snap="@strata-fresh-$stamp"
  fi
  if [ -n "$snap" ]; then
    log "rollback point: $snap (and @strata-fresh-settings-$stamp if present)"
    cat > /root/strata-restore-rollback.txt <<EOF
StrataOS restore rollback point: $snap
To roll back, boot a rescue system, mount the system device with
subvolid=5, rename @rootfs aside, rename $snap to @rootfs (same for
@strata-fresh-settings-$stamp -> @strata), then reboot. Delete the
snapshots with "btrfs subvolume delete" once the restored system is
confirmed good: they hold a full copy of the fresh installation.
EOF
  elif [ "$NOSNAP" = yes ]; then
    log "warning: no rollback snapshot could be made (accepted by strata_restore_no_snapshot=yes)"
  else
    fail "no rollback snapshot of the fresh system could be made; add strata_restore_no_snapshot=yes to restore without one"
  fi
fi
log "copying the backup onto the new system"
rsync -aHAX --numeric-ids --delete --exclude=/.strata-restore --exclude=/proc --exclude=/sys --exclude=/dev --exclude=/run \
  --exclude=/tmp --exclude=/boot/efi --exclude=/mnt/strata-restore --exclude=/mnt/strata-top --exclude=/etc/fstab --exclude=/root/fstab.fresh --exclude=/root/fstab.restored \
  --exclude=/root/strata-restore.sh --exclude=/root/strata-restore-rollback.txt --exclude=/var/tmp/strata-rescue --exclude=/var/log/strataos-restore.log \
  --exclude='/.strata-fresh-*' "$S/" / || fail "copy failed"
cp /root/fstab.restored /etc/fstab
rm -f /etc/default/grub.d/strataos-sysdisk-test.cfg
# Arrays: those of this machine now (data arrays), not the old system's.
if [ -f /etc/mdadm/mdadm.conf ]; then
  grep -v -E '^(ARRAY|HOMEHOST)|^# Arrays managed by StrataOS' /etc/mdadm/mdadm.conf > /root/mdadm.conf.new
  { echo "HOMEHOST <ignore>"; cat /root/mdadm.conf.new; echo; echo "# Arrays managed by StrataOS"; mdadm --detail --scan | sed 's/ spares=[0-9]*//'; } > /etc/mdadm/mdadm.conf
  rm -f /root/mdadm.conf.new
fi
log "boot loader and initramfs"
update-initramfs -u -k all || fail "initramfs"
if [ -d /sys/firmware/efi ]; then
  t=x86_64-efi; [ "$(dpkg --print-architecture)" = arm64 ] && t=arm64-efi
  grub-install --target=$t --efi-directory=/boot/efi --bootloader-id=debian --force-extra-removable || fail "grub-install"
else
  grub-install --target=i386-pc "$sysdisk" || fail "grub-install"
fi
update-grub || fail "update-grub"
rm -rf "$S"
sync
printf "\n  $M_DONE\n" "$besthost" "$bestdate" "${bestfp:-unsigned}" >> /etc/issue
[ -n "$snap" ] && printf "  $M_SNAP\n" "$snap" >> /etc/issue
printf '\n' >> /etc/issue
log "done"
SCRIPT
} > /target/root/strata-restore.sh
in-target bash /root/strata-restore.sh || true
rm -f /target/root/strata-restore.sh "$passfile"
exit 0
