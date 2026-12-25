#!/bin/bash
# Installs the "TV remote and accessories" component: cec-ctl (v4l-utils),
# which reads the keys of the TV's own remote and switches the TV on or to
# standby over HDMI-CEC (kernel CEC framework, /dev/cecN), and BlueZ, which
# pairs Bluetooth remotes, gamepads and keyboards for the HDMI menu, and
# xdotool, which types the remote's keys into the apps of the TV (on the
# kiosk's own private display).
set -euo pipefail
# apt-get waits for another package manager instead of failing.
. "$(dirname "$0")/apt-wait"
export DEBIAN_FRONTEND=noninteractive
apt-get update
apt-get install -y --no-install-recommends v4l-utils bluez xdotool
# Bluetooth: the service starts with the system (it waits for an adapter).
systemctl enable --now bluetooth.service 2>/dev/null || true
echo ">> TV remote and accessories (HDMI-CEC, Bluetooth) are installed"
