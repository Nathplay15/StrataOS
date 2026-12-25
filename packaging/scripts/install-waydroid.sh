#!/bin/bash
# Installs the "Android apps (experimental)" component: Waydroid runs a
# LineageOS image WITHOUT Google apps in a container, shown on the TV by
# cage (a full-screen Wayland compositor) through seatd, only while it is
# used. Waydroid comes from Debian when it has it, else from the Waydroid
# project's own APT repository (signed). The Android image is downloaded
# by "waydroid init" from Waydroid's servers (VANILLA: no Google apps), and
# F-Droid is put in the queue of apps installed at the first start.
# StrataOS checks the hardware before running this (64-bit, 3 GB, binder).
set -euo pipefail
# apt-get waits for another package manager instead of failing.
. "$(dirname "$0")/apt-wait"
export DEBIAN_FRONTEND=noninteractive
arch=$(dpkg --print-architecture)
case "$arch" in
  amd64|arm64) ;;
  *) echo "Android apps need a 64-bit processor (amd64 or arm64)" >&2; exit 1 ;;
esac
apt-get update
apt-get install -y --no-install-recommends curl ca-certificates
if ! apt-cache show waydroid >/dev/null 2>&1; then
  echo ">> Waydroid is not in Debian here: adding the Waydroid repository"
  codename=$(. /etc/os-release && echo "${VERSION_CODENAME:-trixie}")
  curl -fsSL --proto '=https' --tlsv1.2 --retry 3 -o /usr/share/keyrings/waydroid.gpg https://repo.waydro.id/waydroid.gpg
  echo "deb [signed-by=/usr/share/keyrings/waydroid.gpg] https://repo.waydro.id/ $codename main" > /etc/apt/sources.list.d/waydroid.list
  apt-get update
fi
apt-get install -y --no-install-recommends waydroid cage seatd
# The kernel's binder, loaded at every start.
cat > /etc/modules-load.d/strataos-waydroid.conf <<'CONF'
# Android apps (Waydroid) on the TV: the kernel's binder.
binder_linux
CONF
cat > /etc/modprobe.d/strataos-waydroid.conf <<'CONF'
options binder_linux devices="binder,hwbinder,vndbinder"
CONF
modprobe binder_linux 2>/dev/null || true
# seatd is started by the TV runner only while Android runs.
systemctl disable --now seatd.service 2>/dev/null || true
if [ ! -e /var/lib/waydroid/images/system.img ]; then
  echo ">> downloading Android (LineageOS without Google apps), about 1 GB"
  waydroid init -s VANILLA
fi
# Android runs only while it is shown on the TV.
systemctl disable --now waydroid-container.service 2>/dev/null || true
mkdir -p /var/lib/strata/waydroid/apk-queue
chmod 700 /var/lib/strata/waydroid/apk-queue
if [ ! -e /var/lib/strata/waydroid/.fdroid-queued ]; then
  echo ">> downloading F-Droid (free apps), installed at the first start"
  if curl -fsSL --proto '=https' --tlsv1.2 --retry 3 -o /var/lib/strata/waydroid/apk-queue/fdroid.apk https://f-droid.org/F-Droid.apk; then
    touch /var/lib/strata/waydroid/.fdroid-queued
  else
    rm -f /var/lib/strata/waydroid/apk-queue/fdroid.apk
    echo "F-Droid could not be downloaded: add it later as an APK" >&2
  fi
fi
echo ">> Android apps (experimental) are installed"
