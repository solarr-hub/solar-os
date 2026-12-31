#!/usr/bin/env bash
# SolarOS Bootable Hybrid (UEFI + BIOS) TrueNAS SCALE ISO Builder
# Remasters official TrueNAS SCALE 25.04.2.6 (Fangtooth) with:
#   - SolarOS vendor branding (/data/.vendor)
#   - Embedded static SolarOS Hub + Agent + App Catalog + Local AI Indexer (/data/solaros/)
#   - Official TrueNAS tasks_initshutdown POSTINIT hook (survives TrueNAS OS upgrades!)
#   - Zero-config first-boot local TrueNAS API key auto-bootstrap via midclt
#   - Bit-for-bit preserved TrueNAS hybrid BIOS + UEFI boot partitions via xorriso replay
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
WORK_DIR="${REPO_ROOT}/build-iso"
SQUASH_DIR="${WORK_DIR}/squashfs-root"
DIST_DIR="${REPO_ROOT}/dist"
OUTPUT_ISO="${DIST_DIR}/solaros-amd64.iso"

TRUENAS_VERSION="${TRUENAS_VERSION:-25.04.2.6}"
TRUENAS_ISO_URL="${TRUENAS_ISO_URL:-https://download.sys.truenas.net/TrueNAS-SCALE-Fangtooth/${TRUENAS_VERSION}/TrueNAS-SCALE-${TRUENAS_VERSION}.iso}"
TRUENAS_ISO_SHA256="${TRUENAS_ISO_SHA256:-c766aed47ec6cd872a7c9159929280245c4f5a26a0358f5522e3245f04be54cc}"
TRUENAS_ISO="${WORK_DIR}/TrueNAS-SCALE-${TRUENAS_VERSION}.iso"

mkdir -p "${WORK_DIR}" "${DIST_DIR}"

for bin in curl xorriso unsquashfs mksquashfs python3 sha256sum; do
  if ! command -v "${bin}" >/dev/null 2>&1; then
    echo "Missing required build tool: ${bin}"
    echo "Install on Debian/Ubuntu: sudo apt-get update && sudo apt-get install -y curl xorriso squashfs-tools python3"
    exit 1
  fi
done

# 1. Build static Linux amd64 SolarOS Go binaries (stripped for lean ISO footprint)
if [[ ! -f "${DIST_DIR}/solar-hub-linux-amd64" || ! -f "${DIST_DIR}/solar-agent-linux-amd64" ]]; then
  echo "==> [SolarOS ISO] Building static Linux amd64 Go binaries..."
  (cd "${REPO_ROOT}" && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "${DIST_DIR}/solar-hub-linux-amd64" ./cmd/solar-hub)
  (cd "${REPO_ROOT}" && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "${DIST_DIR}/solar-agent-linux-amd64" ./cmd/solar-agent)
fi

# 2. Download & verify official TrueNAS SCALE base ISO
if [[ ! -f "${TRUENAS_ISO}" ]]; then
  echo "==> [SolarOS ISO] Downloading official TrueNAS SCALE ${TRUENAS_VERSION} ISO..."
  curl -fL --retry 3 --retry-delay 5 -o "${TRUENAS_ISO}" "${TRUENAS_ISO_URL}"
fi

if [[ -n "${TRUENAS_ISO_SHA256}" ]]; then
  echo "==> [SolarOS ISO] Verifying TrueNAS SCALE ${TRUENAS_VERSION} SHA-256 checksum..."
  echo "${TRUENAS_ISO_SHA256}  ${TRUENAS_ISO}" | sha256sum -c -
fi

# 3. Extract live/filesystem.squashfs and GRUB configs directly from official ISO (leaving 1.5 GB TrueNAS-SCALE.update untouched!)
echo "==> [SolarOS ISO] Extracting live/filesystem.squashfs and GRUB menus from TrueNAS ISO..."
rm -f "${WORK_DIR}/orig-filesystem.squashfs" "${WORK_DIR}/new-filesystem.squashfs" "${WORK_DIR}/grub.cfg" "${WORK_DIR}/efi-grub.cfg"
xorriso -osirrox on -indev "${TRUENAS_ISO}" \
  -extract /live/filesystem.squashfs "${WORK_DIR}/orig-filesystem.squashfs" \
  -extract /boot/grub/grub.cfg "${WORK_DIR}/grub.cfg" \
  -extract /EFI/debian/grub.cfg "${WORK_DIR}/efi-grub.cfg"
chmod u+w "${WORK_DIR}/grub.cfg" "${WORK_DIR}/efi-grub.cfg"

# 4. Unpack live installer squashfs (use sudo when available to preserve root ownership & device nodes)
RUN_PRIV=()
if [[ "$(id -u)" -ne 0 ]] && command -v sudo >/dev/null 2>&1; then
  RUN_PRIV=(sudo)
fi

echo "==> [SolarOS ISO] Unpacking TrueNAS live installer squashfs..."
"${RUN_PRIV[@]}" rm -rf "${SQUASH_DIR}"
"${RUN_PRIV[@]}" unsquashfs -d "${SQUASH_DIR}" "${WORK_DIR}/orig-filesystem.squashfs"

# 5. Inject SolarOS runtime payload into /data/solaros/ (copied automatically into persistent /data by truenas_install!)
echo "==> [SolarOS ISO] Embedding SolarOS binaries, catalog, AI engine, and TrueNAS POSTINIT hooks..."
SOLAR_STAGE="${SQUASH_DIR}/data/solaros"
"${RUN_PRIV[@]}" mkdir -p "${SOLAR_STAGE}/bin" "${SOLAR_STAGE}/state" "${SOLAR_STAGE}/logs"
"${RUN_PRIV[@]}" cp "${DIST_DIR}/solar-hub-linux-amd64" "${SOLAR_STAGE}/bin/solar-hub"
"${RUN_PRIV[@]}" cp "${DIST_DIR}/solar-agent-linux-amd64" "${SOLAR_STAGE}/bin/solar-agent"
"${RUN_PRIV[@]}" cp "${REPO_ROOT}/installer/truenas/solaros-boot.sh" "${SOLAR_STAGE}/solaros-boot.sh"
"${RUN_PRIV[@]}" cp "${REPO_ROOT}/installer/truenas/solaros-firstboot-worker.sh" "${SOLAR_STAGE}/solaros-firstboot-worker.sh"
"${RUN_PRIV[@]}" cp -r "${REPO_ROOT}/catalog" "${SOLAR_STAGE}/catalog"
"${RUN_PRIV[@]}" cp -r "${REPO_ROOT}/ai-engine" "${SOLAR_STAGE}/ai-engine"
"${RUN_PRIV[@]}" cp "${REPO_ROOT}/solar-seed.example.yaml" "${SOLAR_STAGE}/solar-seed.example.yaml"

# Enforce clean LF endings and executable bits (preserved by truenas_install's chmod u=rwX)
"${RUN_PRIV[@]}" chmod 0755 \
  "${SOLAR_STAGE}/bin/solar-hub" \
  "${SOLAR_STAGE}/bin/solar-agent" \
  "${SOLAR_STAGE}/solaros-boot.sh" \
  "${SOLAR_STAGE}/solaros-firstboot-worker.sh"

# 6. Patch truenas_installer inside squashfs (vendor branding + truenas_admin prompt + tasks_initshutdown SQL hook)
echo "==> [SolarOS ISO] Patching truenas_installer hooks..."
"${RUN_PRIV[@]}" python3 "${REPO_ROOT}/installer/truenas/patch-truenas-installer.py" "${SQUASH_DIR}"

# 7. Repack live/filesystem.squashfs with XZ compression (matching upstream TrueNAS scale-build)
echo "==> [SolarOS ISO] Repacking live/filesystem.squashfs (xz)..."
"${RUN_PRIV[@]}" mksquashfs "${SQUASH_DIR}" "${WORK_DIR}/new-filesystem.squashfs" -comp xz -noappend
"${RUN_PRIV[@]}" chown "$(id -u):$(id -g)" "${WORK_DIR}/new-filesystem.squashfs"

# Verify our payload exists in the repacked squashfs
echo "==> [SolarOS ISO] Verifying embedded payload inside repacked squashfs..."
unsquashfs -ll "${WORK_DIR}/new-filesystem.squashfs" \
  data/.vendor \
  data/solaros/bin/solar-hub \
  data/solaros/solaros-boot.sh \
  data/solaros/solaros-firstboot-worker.sh

# 8. Brand GRUB menu entries cleanly while preserving TrueNAS SCALE kernel parameters verbatim
for cfg in "${WORK_DIR}/grub.cfg" "${WORK_DIR}/efi-grub.cfg"; do
  python3 - "${cfg}" "${TRUENAS_VERSION}" <<'PYEOF'
import pathlib, sys
p = pathlib.Path(sys.argv[1])
ver = sys.argv[2]
txt = p.read_text(encoding="utf-8")
txt = txt.replace("Start TrueNAS SCALE Installation", f"Start SolarOS (TrueNAS SCALE {ver}) Installation")
txt = txt.replace("Start TrueNAS Installation", f"Start SolarOS (TrueNAS SCALE {ver}) Installation")
p.write_text(txt, encoding="utf-8")
PYEOF
done

# 9. Repack hybrid BIOS + UEFI ISO using xorriso boot_image replay (preserves TrueNAS boot sectors bit-for-bit!)
echo "==> [SolarOS ISO] Building bootable hybrid BIOS+UEFI ISO via xorriso replay..."
rm -f "${OUTPUT_ISO}" "${OUTPUT_ISO}.sha256"
xorriso \
  -indev "${TRUENAS_ISO}" \
  -outdev "${OUTPUT_ISO}" \
  -boot_image any replay \
  -volid "SOLAROS_AMD64" \
  -update "${WORK_DIR}/new-filesystem.squashfs" /live/filesystem.squashfs \
  -update "${WORK_DIR}/grub.cfg" /boot/grub/grub.cfg \
  -update "${WORK_DIR}/efi-grub.cfg" /EFI/debian/grub.cfg

echo "==> [SolarOS ISO] Verifying BIOS + UEFI boot layout of final ISO..."
xorriso -indev "${OUTPUT_ISO}" -report_el_torito plain -report_system_area plain

sha256sum "${OUTPUT_ISO}" > "${OUTPUT_ISO}.sha256"
ISO_BYTES="$(stat -c%s "${OUTPUT_ISO}")"
echo "==> [SolarOS ISO] SUCCESS! Built TrueNAS SCALE ${TRUENAS_VERSION}-based SolarOS ISO:"
ls -lh "${OUTPUT_ISO}" "${OUTPUT_ISO}.sha256"
echo "Exact byte size: ${ISO_BYTES} bytes"

# Clean up unpacked rootfs so CI runner disk stays healthy
"${RUN_PRIV[@]}" rm -rf "${SQUASH_DIR}" "${WORK_DIR}/orig-filesystem.squashfs" "${WORK_DIR}/new-filesystem.squashfs"
