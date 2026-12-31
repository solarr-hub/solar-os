#!/usr/bin/env bash
# SolarOS Asynchronous First-Boot TrueNAS API Key Bootstrapper
# Waits for TrueNAS middlewared, mints a local API key via Unix-socket midclt,
# writes /data/solaros/truenas-bootstrap.json (0600), and prints the Command Deck URL.
set -euo pipefail

SOLAR_DIR="/data/solaros"
LOG_DIR="${SOLAR_DIR}/logs"
BOOTSTRAP_JSON="${SOLAR_DIR}/truenas-bootstrap.json"
mkdir -p "${LOG_DIR}"
exec >>"${LOG_DIR}/bootstrap.log" 2>&1

echo "[$(date -Is)] SolarOS bootstrap worker started."

# Wait up to 3 minutes for TrueNAS middlewared to finish booting.
READY=0
for i in $(seq 1 90); do
  if command -v midclt >/dev/null 2>&1; then
    if midclt call system.ready 2>/dev/null | grep -iq '^true$'; then
      READY=1
      break
    fi
  fi
  sleep 2
done

if [[ "${READY}" -ne 1 ]]; then
  echo "[$(date -Is)] WARNING: midclt system.ready did not become true within 180s; skipping auto-key mint."
else
  if [[ ! -s "${BOOTSTRAP_JSON}" ]]; then
    echo "[$(date -Is)] Minting local TrueNAS SCALE API key for SolarOS..."
    python3 - "${BOOTSTRAP_JSON}" <<'PYEOF'
import json
import os
import subprocess
import sys

out_path = sys.argv[1]

def midclt(*args):
    proc = subprocess.run(["midclt", "call", *args], capture_output=True, text=True, check=False)
    if proc.returncode != 0:
        raise RuntimeError(f"midclt {args} failed ({proc.returncode}): {proc.stderr.strip()}")
    return json.loads(proc.stdout)

users = midclt("user.query")
admin_user = None
for preferred in ("truenas_admin", "admin", "root"):
    for u in users:
        if u.get("username") == preferred and u.get("local") and u.get("roles"):
            admin_user = preferred
            break
    if admin_user:
        break

if not admin_user:
    for u in users:
        if u.get("local") and "FULL_ADMIN" in (u.get("roles") or []):
            admin_user = u["username"]
            break

if not admin_user:
    raise RuntimeError("No local TrueNAS user with admin roles found for api_key.create")

# If an earlier solaros-local key already exists without a saved file, rotate it cleanly.
existing = midclt("api_key.query", json.dumps([["name", "=", "solaros-local"]]))
for item in existing:
    try:
        midclt("api_key.delete", str(item["id"]))
    except Exception:
        pass

created = midclt("api_key.create", json.dumps({"name": "solaros-local", "username": admin_user}))
api_key = created.get("key", "")
if not api_key:
    raise RuntimeError("api_key.create succeeded but returned empty key")

payload = {
    "host": "wss://127.0.0.1/api/current",
    "api_key": api_key,
    "insecure_skip_verify": True,
}
tmp_path = out_path + ".tmp"
with open(tmp_path, "w", encoding="utf-8") as f:
    json.dump(payload, f, indent=2)
os.chmod(tmp_path, 0o600)
os.replace(tmp_path, out_path)
print(f"Minted SolarOS TrueNAS API key for user '{admin_user}' -> {out_path}")
PYEOF
  else
    echo "[$(date -Is)] Existing ${BOOTSTRAP_JSON} found; keeping existing credentials."
  fi
fi

# Print live SolarOS URL on console tty1 if available.
LAN_IP="$(hostname -I 2>/dev/null | awk '{print $1}' || true)"
if [[ -n "${LAN_IP}" ]]; then
  BANNER="SolarOS Command Deck: http://${LAN_IP}:7070  (TrueNAS UI: https://${LAN_IP})"
  echo "[$(date -Is)] ${BANNER}"
  if [[ -w /dev/tty1 ]]; then
    {
      echo ""
      echo "================================================================"
      echo "  ${BANNER}"
      echo "================================================================"
      echo ""
    } >/dev/tty1 2>/dev/null || true
  fi
fi
exit 0
