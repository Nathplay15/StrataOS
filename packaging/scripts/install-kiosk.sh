#!/bin/bash
# Installs the "HDMI kiosk" component: the kiosk browser (chromium) the
# full-screen menu of the HDMI output runs in, and Xorg, because the menu
# runs on a private display (:61) of its own, under the unprivileged
# strata-kiosk account. The modesetting driver Xorg uses is part of
# xserver-xorg-core since Xorg 21 (the separate package is gone from
# Debian 13). xauth/x11-xserver-utils are the usual X clients, fonts keep
# the menu readable on a TV. Without them a TV plugged into the NAS shows
# the console screen (address, QR code, health), not the menu.
set -euo pipefail
# apt-get waits for another package manager instead of failing.
. "$(dirname "$0")/apt-wait"
export DEBIAN_FRONTEND=noninteractive
apt-get update
apt-get install -y --no-install-recommends chromium xserver-xorg xauth x11-xserver-utils fonts-dejavu-core fonts-liberation
echo ">> HDMI kiosk (chromium, Xorg) is installed: enable the HDMI output in Settings and choose the account the TV shows"
