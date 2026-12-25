#!/bin/bash
# Installs the "Apps from Flathub (Flatpak)" component: Flatpak, to run
# GUI apps from Flathub on the TV plugged into the NAS (Kodi, VLC,
# Moonlight, Steam Link…), and PulseAudio, the sound server those apps
# play through (the TV runner starts it only while one of them runs, as
# the kiosk account). dbus-run-session gives each app a session bus.
# StrataOS then adds the Flathub remote itself, with Flathub's signing key
# shipped in the package and its fingerprint checked: every app and
# update is verified against that key by Flatpak.
set -euo pipefail
# apt-get waits for another package manager instead of failing.
. "$(dirname "$0")/apt-wait"
export DEBIAN_FRONTEND=noninteractive
arch=$(dpkg --print-architecture)
case "$arch" in
  amd64|arm64) ;;
  *) echo "Flathub has apps for 64-bit processors only (amd64 or arm64)" >&2; exit 1 ;;
esac
apt-get update
apt-get install -y --no-install-recommends flatpak pulseaudio dbus-bin ca-certificates
# PulseAudio runs only while a Flathub app is on the TV: no user service.
systemctl --global disable pulseaudio.service pulseaudio.socket 2>/dev/null || true
echo ">> Flatpak is installed: StrataOS now adds Flathub (signature checked)"
