#!/bin/bash
# Builds dist/strataos_<version>_<arch>.deb from a compiled strata binary.
set -euo pipefail
cd "$(dirname "$0")/.."
VERSION=$(cat VERSION)
ARCH=${ARCH:-amd64}
BIN=${BIN:-build/strata-linux-$ARCH}
[ -x "$BIN" ] || { echo "missing binary $BIN (run make build)"; exit 1; }

ROOT=$(mktemp -d)
trap 'rm -rf "$ROOT"' EXIT
chmod 755 "$ROOT"
install -Dm755 "$BIN" "$ROOT/usr/bin/strata"
install -Dm644 packaging/systemd/strata.service "$ROOT/usr/lib/systemd/system/strata.service"
install -Dm644 packaging/systemd/strata-console.service "$ROOT/usr/lib/systemd/system/strata-console.service"
install -Dm644 packaging/systemd/strataos-hdmi.service "$ROOT/usr/lib/systemd/system/strataos-hdmi.service"
install -Dm644 packaging/systemd/strata-hostapd@.service "$ROOT/usr/lib/systemd/system/strata-hostapd@.service"
install -Dm644 packaging/systemd/strata-portal@.service "$ROOT/usr/lib/systemd/system/strata-portal@.service"
install -Dm644 packaging/systemd/strata-dl.service "$ROOT/usr/lib/systemd/system/strata-dl.service"
# Cloud tiering service (enabled by the daemon when cloud tiering is set up).
install -Dm644 packaging/systemd/strata-tierd.service "$ROOT/usr/lib/systemd/system/strata-tierd.service"
# Persistent post-update check/rollback units: enabled before an update
# installs, so a reboot during the check window cannot lose the rollback.
install -Dm644 packaging/systemd/strata-update-check.service "$ROOT/usr/lib/systemd/system/strata-update-check.service"
install -Dm644 packaging/systemd/strata-update-check.timer "$ROOT/usr/lib/systemd/system/strata-update-check.timer"
install -Dm644 packaging/sysctl/10-strataos-console.conf "$ROOT/usr/lib/sysctl.d/10-strataos-console.conf"
# VM console sockets directory, recreated at boot (/run is a tmpfs).
install -Dm644 packaging/tmpfiles/strataos-vms.conf "$ROOT/usr/lib/tmpfiles.d/strataos-vms.conf"
# Cap of the system journal (System space, Updates page).
install -Dm644 packaging/journald/60-strataos.conf "$ROOT/usr/lib/systemd/journald.conf.d/60-strataos.conf"
install -Dm644 packaging/avahi/strata.service "$ROOT/etc/avahi/services/strata.service"
# Keeps the EFI system partitions of a mirrored system disk identical (esp-sync).
install -Dm644 packaging/apt/99strataos-esp-sync "$ROOT/etc/apt/apt.conf.d/99strataos-esp-sync"
# Package downloads tried again after a passing network failure.
install -Dm644 packaging/apt/80strataos-retries "$ROOT/etc/apt/apt.conf.d/80strataos-retries"
# Every helper script (component installers, HA and UPS hooks).
for f in packaging/scripts/*; do install -Dm755 "$f" "$ROOT/usr/lib/strata/scripts/$(basename "$f")"; done
# Raspberry Pi boot and APT files of the image, for the switch of older
# Raspberry Pi installations to the Raspberry Pi kernels (Updates page).
if [ "$ARCH" = arm64 ]; then
  for f in config.txt cmdline.txt raspberrypi.sources raspberrypi.pref raspberrypi-archive-keyring.pgp; do
    install -Dm644 "packaging/rpi/$f" "$ROOT/usr/lib/strata/rpi/$f"
  done
fi
# APT repository for StrataOS updates (see packaging/make-repo.sh).
if [ -f packaging/keys/strataos-archive.gpg ]; then
  install -Dm644 packaging/keys/strataos-archive.gpg "$ROOT/usr/share/keyrings/strataos-archive.gpg"
fi
# Backup APT source on Cloudsmith (docs/DEVELOPMENT.md): only when both
# packaging/mirror/cloudsmith.conf (URL=, FINGERPRINT=) and Cloudsmith's
# public key packaging/mirror/cloudsmith-archive.gpg are there. The key must
# be exactly the pinned one. The daemon writes the source and its pin
# (backend/internal/system/aptmirror.go); none without these files.
MIRROR_CONF=packaging/mirror/cloudsmith.conf
MIRROR_KEY=packaging/mirror/cloudsmith-archive.gpg
if [ -f "$MIRROR_CONF" ] || [ -f "$MIRROR_KEY" ]; then
  if [ ! -f "$MIRROR_CONF" ] || [ ! -f "$MIRROR_KEY" ]; then echo "backup source: $MIRROR_CONF and $MIRROR_KEY go together"; exit 1; fi
  murl=$(sed -n 's/^URL=//p' "$MIRROR_CONF" | head -1)
  mfpr=$(sed -n 's/^FINGERPRINT=//p' "$MIRROR_CONF" | head -1 | tr -d ' ' | tr '[:lower:]' '[:upper:]')
  [[ "$murl" =~ ^https://dl\.cloudsmith\.io/public/([a-z0-9][a-z0-9_-]*)/([a-z0-9][a-z0-9_-]*)/deb/debian$ ]] ||
    { echo "backup source: URL in $MIRROR_CONF must be https://dl.cloudsmith.io/public/<workspace>/<repo>/deb/debian"; exit 1; }
  morigin="cloudsmith/${BASH_REMATCH[1]}/${BASH_REMATCH[2]}"
  [[ "$mfpr" =~ ^([0-9A-F]{40}|[0-9A-F]{64})$ ]] || { echo "backup source: FINGERPRINT in $MIRROR_CONF must be the full key fingerprint"; exit 1; }
  # Every primary key of the file must be the pinned one (no extra key).
  keys=$(gpg --batch --show-keys --with-colons "$MIRROR_KEY" | awk -F: '/^pub/ {p=1; next} /^fpr/ && p {print $10; p=0}')
  [ "$keys" = "$mfpr" ] || { echo "backup source: $MIRROR_KEY holds [$keys], not the pinned key $mfpr"; exit 1; }
  # Exported again (binary, that key only) from a throwaway keyring.
  MGNUPG=$(mktemp -d)
  gpg --homedir "$MGNUPG" --batch --quiet --import "$MIRROR_KEY"
  install -d -m755 "$ROOT/usr/share/keyrings"
  gpg --homedir "$MGNUPG" --batch --export "$mfpr" > "$ROOT/usr/share/keyrings/strataos-mirror.gpg"
  rm -rf "$MGNUPG"
  chmod 644 "$ROOT/usr/share/keyrings/strataos-mirror.gpg"
  [ -s "$ROOT/usr/share/keyrings/strataos-mirror.gpg" ] || { echo "backup source: key export failed"; exit 1; }
  install -d -m755 "$ROOT/usr/lib/strata/apt"
  printf '# Backup source of StrataOS updates (written by build-deb.sh)\nURL=%s\nORIGIN=%s\n' "$murl" "$morigin" > "$ROOT/usr/lib/strata/apt/mirror.conf"
  chmod 644 "$ROOT/usr/lib/strata/apt/mirror.conf"
  echo "backup source: $murl (key $mfpr)"
fi
if [ -n "${REPO_URL:-}" ]; then
  install -d -m755 "$ROOT/etc/apt" "$ROOT/etc/apt/sources.list.d"
  cat > "$ROOT/etc/apt/sources.list.d/strataos.sources" <<SRC
# StrataOS updates
Types: deb
URIs: $REPO_URL
Suites: stable
Components: main
Signed-By: /usr/share/keyrings/strataos-archive.gpg
SRC
  chmod 644 "$ROOT/etc/apt/sources.list.d/strataos.sources"
fi
mkdir -p "$ROOT/DEBIAN"
SIZE=$(du -sk "$ROOT" | cut -f1)
sed -e "s/@VERSION@/$VERSION/" -e "s/@ARCH@/$ARCH/" -e "s/@SIZE@/$SIZE/" packaging/debian/control.in > "$ROOT/DEBIAN/control"
# Staged rollout (backend/internal/release/staged.go): the release time, and
# the security flag of a release whose notes hold the line
# "<!-- strata: security -->" (or SECURITY_RELEASE=1). A NAS outside the
# early group installs a release automatically some days after this time,
# a security fix at once.
RELEASED=$(date -u ${SOURCE_DATE_EPOCH:+-d "@$SOURCE_DATE_EPOCH"} +%Y-%m-%dT%H:%M:%SZ)
echo "Strata-Released: $RELEASED" >> "$ROOT/DEBIAN/control"
NOTES="packaging/release-notes/${VERSION//\~/-}.md"
if [ "${SECURITY_RELEASE:-}" = 1 ] || { [ -f "$NOTES" ] && grep -qx '<!-- strata: security -->' "$NOTES"; }; then
  echo "Strata-Security: yes" >> "$ROOT/DEBIAN/control"
fi
install -m755 packaging/debian/postinst packaging/debian/prerm packaging/debian/postrm "$ROOT/DEBIAN/"
printf '%s\n' /etc/avahi/services/strata.service /etc/apt/apt.conf.d/99strataos-esp-sync /etc/apt/apt.conf.d/80strataos-retries > "$ROOT/DEBIAN/conffiles"
[ -f "$ROOT/etc/apt/sources.list.d/strataos.sources" ] && echo "/etc/apt/sources.list.d/strataos.sources" >> "$ROOT/DEBIAN/conffiles"
mkdir -p dist
OUT="dist/strataos_${VERSION}_${ARCH}.deb"
dpkg-deb --root-owner-group -Zxz --build "$ROOT" "$OUT"
echo "built $OUT"
