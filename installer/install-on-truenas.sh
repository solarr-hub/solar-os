#!/usr/bin/env bash
# SolarOS 1-Command Installer for TrueNAS SCALE (24.10+ / 25.04+)
# Deploys SolarOS Hub + Local AI Indexer directly onto a TrueNAS SCALE box without wiping pools.
set -euo pipefail

APP_DIR="/opt/solaros-deploy"
mkdir -p "${APP_DIR}"

cat <<'EOF' > "${APP_DIR}/docker-compose.yml"
services:
  solar-hub:
    image: ghcr.io/solarr-hub/solar-hub:latest
    container_name: solar-hub
    restart: unless-stopped
    network_mode: host
    volumes:
      - solaros_state:/var/lib/solaros
      - /mnt:/mnt:ro
volumes:
  solaros_state:
EOF

docker compose -f "${APP_DIR}/docker-compose.yml" pull
docker compose -f "${APP_DIR}/docker-compose.yml" up -d

LAN_IP="$(hostname -I | awk '{print $1}')"
echo ""
echo "==> SolarOS is running on TrueNAS SCALE!"
echo "    Open: http://${LAN_IP:-localhost}:7070"
echo "    Next: Click 'Connect TrueNAS' -> enter https://127.0.0.1 + your TrueNAS API Key."
