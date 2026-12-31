#!/usr/bin/env bash
# SolarOS First-Boot Provisioner (runs once on boot after unattended ISO install)
set -euo pipefail

STAMP="/var/lib/solaros/.firstboot-complete"
SOLAR_ROOT="/mnt/solar"

if [[ -f "${STAMP}" ]]; then
  exit 0
fi

echo "==> [SolarOS] Running first-boot initialization..."
mkdir -p /var/lib/solaros

# Create unified atomic hardlink storage layout
mkdir -p \
  "${SOLAR_ROOT}/data/media/movies" \
  "${SOLAR_ROOT}/data/media/tv" \
  "${SOLAR_ROOT}/data/media/music" \
  "${SOLAR_ROOT}/data/media/youtube" \
  "${SOLAR_ROOT}/data/media/rips-inbox" \
  "${SOLAR_ROOT}/data/downloads/complete" \
  "${SOLAR_ROOT}/data/downloads/incomplete" \
  "${SOLAR_ROOT}/photos" \
  "${SOLAR_ROOT}/documents" \
  "${SOLAR_ROOT}/appdata/gluetun" \
  "${SOLAR_ROOT}/appdata/jellyfin/config" \
  "${SOLAR_ROOT}/appdata/jellyfin/cache" \
  "${SOLAR_ROOT}/gameservers" \
  "${SOLAR_ROOT}/vms" \
  "${SOLAR_ROOT}/backups/seeds" \
  "${SOLAR_ROOT}/backups/buddy-vault"

chown -R 1000:1000 "${SOLAR_ROOT}" || true

# Install Docker Engine + Compose plugin cleanly if online
if ! command -v docker >/dev/null 2>&1; then
  bash /opt/solaros/installer/bootstrap.sh --role hub --root "${SOLAR_ROOT}" || true
fi

# Update console banner (/etc/issue) so Proxmox VM / monitor immediately shows the Web UI URL
LAN_IP="$(hostname -I | awk '{print $1}')"
cat <<EOF > /etc/issue

========================================================================
   ____        _             ___  ____
  / ___|  ___ | | __ _ _ __ / _ \/ ___|
  \___ \ / _ \| |/ _\` | '__| | | \___ \
   ___) | (_) | | (_| | |  | |_| |___) |
  |____/ \___/|_|\__,_|_|   \___/|____/

  SolarOS is READY!
  Command Deck:  http://${LAN_IP:-solaros.local}:7070
  Media UI:      http://${LAN_IP:-solaros.local}:7070/watch
  SSH Login:     solar / solar  (change password after first login)
========================================================================

EOF

touch "${STAMP}"
systemctl restart solar-hub.service solar-ai.service || true
echo "==> [SolarOS] First-boot setup complete."
