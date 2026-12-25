#!/bin/bash
# Installs RetroArch (Debian package) for the apps row of the TV menu, with
# the free emulator cores Debian has (NES, SNES, Game Boy, GBA): the HDMI
# runner starts it full screen in place of the menu, as
# the kiosk account. Games are the user's own files; a gamepad is best.
set -euo pipefail
# apt-get waits for another package manager instead of failing.
. "$(dirname "$0")/apt-wait"
export DEBIAN_FRONTEND=noninteractive
apt-get update
apt-get install -y --no-install-recommends retroarch libretro-nestopia libretro-bsnes-mercury-performance libretro-gambatte libretro-mgba
echo ">> RetroArch is installed: add it to the TV's apps row"
