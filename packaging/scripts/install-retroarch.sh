#!/bin/bash
# Installs RetroArch (Debian package) for the apps row of the TV menu, with
# the free emulator cores Debian has (NES, SNES, Game Boy, GBA, Mega
# Drive): the HDMI runner starts it full screen in place of the menu, as
# the kiosk account. Games are the user's own files; a gamepad is best.
set -euo pipefail
export DEBIAN_FRONTEND=noninteractive
apt-get update
apt-get install -y --no-install-recommends retroarch libretro-nestopia libretro-snes9x libretro-gambatte libretro-mgba libretro-genesisplusgx
echo ">> RetroArch is installed: add it to the TV's apps row"
