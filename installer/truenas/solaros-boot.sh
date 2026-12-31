#!/usr/bin/env bash
# SolarOS Post-Init Boot Launcher for TrueNAS SCALE (/data/solaros/solaros-boot.sh)
# Registered in TrueNAS tasks_initshutdown (when='postinit') during ISO installation.
#
# Important TrueNAS SCALE detail verified on live 25.04.2.6 hardware:
#   /data, /run, and /tmp are mounted `noexec`, whereas /var/lib is `rw,exec`.
#   Persistent state & binaries stay safely in /data/solaros/ (surviving OS upgrades),
#   while executables are staged to /var/lib/solaros/bin/ on every boot.
set -euo pipefail

SOLAR_DIR="/data/solaros"
RUNTIME_DIR="/var/lib/solaros"
BIN_DIR="${RUNTIME_DIR}/bin"
STATE_DIR="${SOLAR_DIR}/state"
LOG_DIR="${SOLAR_DIR}/logs"

mkdir -p "${STATE_DIR}" "${LOG_DIR}" "${BIN_DIR}"
chmod 700 "${SOLAR_DIR}" "${STATE_DIR}" "${LOG_DIR}" "${RUNTIME_DIR}" "${BIN_DIR}"

exec >>"${LOG_DIR}/boot.log" 2>&1
echo "[$(date -Is)] SolarOS POSTINIT starting..."

# Stage static Go binaries from /data (noexec) -> /var/lib/solaros/bin (exec)
for bin in solar-hub solar-agent; do
  if [[ -f "${SOLAR_DIR}/bin/${bin}" ]]; then
    cp -f "${SOLAR_DIR}/bin/${bin}" "${BIN_DIR}/${bin}"
    chmod 0700 "${BIN_DIR}/${bin}"
  fi
done

start_unit() {
  local unit="$1"
  local desc="$2"
  shift 2

  if command -v systemd-run >/dev/null 2>&1 && [[ -d /run/systemd/system ]]; then
    systemctl stop "${unit}" >/dev/null 2>&1 || true
    systemctl reset-failed "${unit}" >/dev/null 2>&1 || true
    systemd-run \
      --unit="${unit}" \
      --description="${desc}" \
      --working-directory="${RUNTIME_DIR}" \
      -p Restart=always \
      -p RestartSec=3 \
      "$@"
  else
    nohup "$@" </dev/null >>"${LOG_DIR}/${unit}.log" 2>&1 &
  fi
}

# 1. Start SolarOS Local AI Indexer (loopback-only on 127.0.0.1:7075)
if [[ -f "${SOLAR_DIR}/ai-engine/indexer/server.py" ]] && command -v python3 >/dev/null 2>&1; then
  start_unit "solar-ai-indexer" "SolarOS Local AI Indexer" \
    /usr/bin/env python3 "${SOLAR_DIR}/ai-engine/indexer/server.py" \
    --listen 127.0.0.1 \
    --port 7075 \
    --db "${STATE_DIR}/solar-ai.db"
fi

# 2. Start SolarOS Command Deck Hub (:7070) from exec-enabled /var/lib/solaros/bin
if [[ -x "${BIN_DIR}/solar-hub" ]]; then
  start_unit "solar-hub" "SolarOS Command Deck Hub" \
    "${BIN_DIR}/solar-hub" \
    --listen ":7070" \
    --db "${STATE_DIR}/solar.db" \
    --state "${STATE_DIR}/cluster-state.json" \
    --catalog "${SOLAR_DIR}/catalog/apps" \
    --media-compose "${SOLAR_DIR}/catalog/stacks/media-suite/docker-compose.yml" \
    --ai-url "http://127.0.0.1:7075" \
    --truenas-bootstrap "${SOLAR_DIR}/truenas-bootstrap.json"
fi

# 3. Launch asynchronous first-boot TrueNAS API key bootstrapper via /bin/bash (since /data is noexec)
if [[ -f "${SOLAR_DIR}/solaros-firstboot-worker.sh" ]]; then
  if command -v systemd-run >/dev/null 2>&1 && [[ -d /run/systemd/system ]]; then
    systemctl stop "solar-bootstrap" >/dev/null 2>&1 || true
    systemctl reset-failed "solar-bootstrap" >/dev/null 2>&1 || true
    systemd-run \
      --unit="solar-bootstrap" \
      --description="SolarOS TrueNAS API Key Auto-Bootstrap" \
      --working-directory="${RUNTIME_DIR}" \
      /bin/bash "${SOLAR_DIR}/solaros-firstboot-worker.sh"
  else
    nohup /bin/bash "${SOLAR_DIR}/solaros-firstboot-worker.sh" </dev/null >>"${LOG_DIR}/bootstrap.log" 2>&1 &
  fi
fi

echo "[$(date -Is)] SolarOS POSTINIT launched services cleanly."
exit 0
