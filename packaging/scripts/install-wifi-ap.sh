#!/bin/bash
# Installs the "WiFi access point" component: hostapd, which runs the NAS as a
# hotspot on one of its wireless links (the access point is configured in
# Network -> WiFi, applied on trial like every network change), and dnsmasq,
# which serves DHCP and DNS on the hotspot's own subnet. The captive portal
# (Network -> WiFi -> access point) is served by strata-portal@.service.
set -euo pipefail
# apt-get waits for another package manager instead of failing.
. "$(dirname "$0")/apt-wait"
export DEBIAN_FRONTEND=noninteractive
apt-get update
apt-get install -y --no-install-recommends hostapd dnsmasq
echo ">> WiFi access point (hostapd, dnsmasq) is installed: set it up in Network -> WiFi"
