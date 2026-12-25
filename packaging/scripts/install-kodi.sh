#!/bin/bash
# Installs Kodi (Debian package) for the apps row of the TV menu: the HDMI
# runner starts it full screen in place of the menu, as the kiosk account,
# and shows the menu again when Kodi quits.
set -euo pipefail
# apt-get waits for another package manager instead of failing.
. "$(dirname "$0")/apt-wait"
export DEBIAN_FRONTEND=noninteractive
apt-get update
apt-get install -y --no-install-recommends kodi
echo ">> Kodi is installed: add it to the TV's apps row"
