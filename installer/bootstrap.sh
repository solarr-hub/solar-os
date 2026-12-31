#!/usr/bin/env bash
# SolarOS Phase 0 Ã¢â‚¬â€ Pure Debian Bootstrapper (Hub or Worker Node)
# Safe, idempotent setup for Debian 12/13 VMs, laptops, AI PCs, and servers.
set -euo pipefail

ROLE="hub"
SOLAR_ROOT="/mnt/solar"
SOLAR_UID=1000
SOLAR_GID=1000

while [[ $# -gt 0 ]]; do
  case "$1" in
    --role)
      ROLE="${2:-hub}"
      shift 2
      ;;
    --root)
      SOLAR_ROOT="${2:-/mnt/solar}"
      shift 2
      ;;
    *)
      echo "Unknown flag: $1"
      echo "Usage: sudo bash installer/bootstrap.sh [--role hub|worker] [--root /mnt/solar]"
      exit 1
      ;;
  esac
done

if [[ "${EUID}" -ne 0 ]]; then
  echo "Please run as root (e.g., sudo bash installer/bootstrap.sh --role ${ROLE})"
  exit 1
fi

echo "==> [SolarOS] Bootstrapping Debian node (role=${ROLE}, root=${SOLAR_ROOT})"

apt-get update -y
apt-get install -y --no-install-recommends \
  ca-certificates \
  curl \
  gnupg \
  jq \
  pciutils \
  smartmontools \
  lm-sensors \
  avahi-daemon

# Install Docker Engine + Compose plugin from official Docker Debian repo if missing.
if ! command -v docker >/dev/null 2>&1; then
  echo "==> [SolarOS] Installing Docker Engine + Compose plugin..."
  install -m 0755 -d /etc/apt/keyrings
  curl -fsSL https://download.docker.com/linux/debian/gpg | gpg --dearmor -o /etc/apt/keyrings/docker.gpg
  chmod a+r /etc/apt/keyrings/docker.gpg
  # shellcheck disable=SC1091
  source /etc/os-release
  echo \
    "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.gpg] https://download.docker.com/linux/debian ${VERSION_CODENAME} stable" \
    > /etc/apt/sources.list.d/docker.list
  apt-get update -y
  apt-get install -y docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
  systemctl enable --now docker
fi

if [[ "${ROLE}" == "hub" ]]; then
  echo "==> [SolarOS] Creating unified atomic hardlink directory tree at ${SOLAR_ROOT}..."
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

  chown -R "${SOLAR_UID}:${SOLAR_GID}" "${SOLAR_ROOT}"
  echo "==> [SolarOS] Unified storage layout ready (owner ${SOLAR_UID}:${SOLAR_GID})."
fi

echo "==> [SolarOS] Bootstrap complete!"
echo "Next steps:"
if [[ "${ROLE}" == "hub" ]]; then
  echo "  1. Run: solar-hub --listen :7070"
  echo "  2. Open: http://$(hostname -I | awk '{print $1}'):7070"
else
  echo "  1. Run: solar-agent --hub http://<HUB_IP>:7070 --token <PAIRING_TOKEN> --role compute"
fi
