#!/usr/bin/env bash
# SolarOS Bootable Hybrid (UEFI + BIOS) TrueNAS SCALE ISO Builder
# Remasters official TrueNAS SCALE 25.04.2.6 (Fangtooth) with:
#   - SolarOS vendor branding (/data/.vendor)
#   - Embedded static SolarOS Hub + Agent + App Catalog + Local AI Indexer (/data/solaros/)
#   - Official TrueNAS tasks_initshutdown POSTINIT hook (survives TrueNAS OS upgrades!)
#   - Zero-config first-boot local TrueNAS API key auto-bootstrap via midclt
#   - Clean hybrid BIOS + UEFI GPT/El-Torito repacking preserving TrueNAS's EFI partition & GRUB2 MBR
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
WORK_DIR="${REPO_ROOT}/build-iso"
SQUASH_DIR="${WORK_DIR}/squashfs-root"
ISO_DIR="${WORK_DIR}/iso-root"
DIST_DIR="${REPO_ROOT}/dist"
OUTPUT_ISO="${DIST_DIR}/solaros-amd64.iso"

TRUENAS_VERSION="${TRUENAS_VERSION:-25.04.2.6}"
TRUENAS_ISO_URL="${TRUENAS_ISO_URL:-https://download.sys.truenas.net/TrueNAS-SCALE-Fangtooth/${TRUENAS_VERSION}/TrueNAS-SCALE-${TRUENAS_VERSION}.iso}"
TRUENAS_ISO_SHA256="${TRUENAS_ISO_SHA256:-c766aed47ec6cd872a7c9159929280245c4f5a26a0358f5522e3245f04be54cc}"
TRUENAS_ISO="${WORK_DIR}/TrueNAS-SCALE-${TRUENAS_VERSION}.iso"

mkdir -p "${WORK_DIR}" "${DIST_DIR}"

for bin in curl xorriso unsquashfs mksquashfs python3 sha256sum dd; do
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

# 3. Inspect original TrueNAS ISO boot metadata (exact BIOS boot image + appended EFI System Partition)
echo "==> [SolarOS ISO] Extracting original TrueNAS GRUB2 MBR & EFI System Partition metadata..."
BOOT_REPORT="${WORK_DIR}/boot-report.txt"
xorriso -indev "${TRUENAS_ISO}" -report_el_torito as_mkisofs > "${BOOT_REPORT}" 2>/dev/null
cat "${BOOT_REPORT}"

dd if="${TRUENAS_ISO}" bs=512 count=1 of="${WORK_DIR}/grub2-mbr.img" status=none

BOOT_ENV="${WORK_DIR}/boot-vars.sh"
python3 - "${BOOT_REPORT}" "${TRUENAS_ISO}" "${WORK_DIR}/efi.img" "${BOOT_ENV}" <<'PYEOF'
import pathlib, re, sys

report = pathlib.Path(sys.argv[1]).read_text(encoding="utf-8")
iso_path = pathlib.Path(sys.argv[2])
efi_out = pathlib.Path(sys.argv[3])
env_out = pathlib.Path(sys.argv[4])

m_b = re.search(r"-b\s+'([^']+)'", report)
bios_img = (m_b.group(1) if m_b else "boot/grub/i386-pc/eltorito.img").lstrip("/")

m_c = re.search(r"-c\s+'([^']+)'", report)
boot_cat = (m_c.group(1) if m_c else "boot.catalog").lstrip("/")

m_part = re.search(
    r"(?:-efi-boot-part|-append_partition\s+2\s+\S+)\s+--interval:local_fs:(\d+)d-(\d+)d:",
    report,
)
if not m_part:
    raise RuntimeError(f"Could not find EFI partition sector interval in xorriso report:\n{report}")

start_sec = int(m_part.group(1))
end_sec = int(m_part.group(2))
byte_off = start_sec * 512
byte_len = (end_sec - start_sec + 1) * 512

with iso_path.open("rb") as src, efi_out.open("wb") as dst:
    src.seek(byte_off)
    remaining = byte_len
    while remaining > 0:
        chunk = src.read(min(1024 * 1024, remaining))
        if not chunk:
            raise RuntimeError("Unexpected EOF while extracting EFI partition")
        dst.write(chunk)
        remaining -= len(chunk)

env_out.write_text(
    f'BIOS_IMG="{bios_img}"\nBOOT_CAT="{boot_cat}"\n',
    encoding="utf-8",
)
print(f"Extracted EFI partition ({byte_len} bytes, sectors {start_sec}-{end_sec}), BIOS_IMG={bios_img}, BOOT_CAT={boot_cat}")
PYEOF
# shellcheck disable=SC1090
source "${BOOT_ENV}"

# 4. Extract full ISO tree (preserves /TrueNAS-SCALE.update & /.disk/info untouched)
echo "==> [SolarOS ISO] Extracting TrueNAS ISO tree..."
rm -rf "${ISO_DIR}" && mkdir -p "${ISO_DIR}"
xorriso -osirrox on -indev "${TRUENAS_ISO}" -extract / "${ISO_DIR}"
chmod -R u+w "${ISO_DIR}"

# 5. Unpack live installer squashfs (use sudo when available to preserve root ownership & device nodes)
RUN_PRIV=()
if [[ "$(id -u)" -ne 0 ]] && command -v sudo >/dev/null 2>&1; then
  RUN_PRIV=(sudo)
fi

echo "==> [SolarOS ISO] Unpacking TrueNAS live installer squashfs..."
"${RUN_PRIV[@]}" rm -rf "${SQUASH_DIR}"
"${RUN_PRIV[@]}" unsquashfs -d "${SQUASH_DIR}" "${ISO_DIR}/live/filesystem.squashfs"

# 6. Inject SolarOS runtime payload into /data/solaros/ (copied automatically into persistent /data by truenas_install!)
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

"${RUN_PRIV[@]}" chmod 0755 \
  "${SOLAR_STAGE}/bin/solar-hub" \
  "${SOLAR_STAGE}/bin/solar-agent" \
  "${SOLAR_STAGE}/solaros-boot.sh" \
  "${SOLAR_STAGE}/solaros-firstboot-worker.sh"

# 7. Patch truenas_installer inside squashfs (vendor branding + truenas_admin prompt + tasks_initshutdown SQL hook)
echo "==> [SolarOS ISO] Patching truenas_installer hooks..."
"${RUN_PRIV[@]}" python3 "${REPO_ROOT}/installer/truenas/patch-truenas-installer.py" "${SQUASH_DIR}"

# 8. Repack live/filesystem.squashfs with XZ compression & clean up unpacked squashfs to save disk space
echo "==> [SolarOS ISO] Repacking live/filesystem.squashfs (xz)..."
rm -f "${ISO_DIR}/live/filesystem.squashfs"
"${RUN_PRIV[@]}" mksquashfs "${SQUASH_DIR}" "${ISO_DIR}/live/filesystem.squashfs" -comp xz -noappend
"${RUN_PRIV[@]}" chown "$(id -u):$(id -g)" "${ISO_DIR}/live/filesystem.squashfs"
"${RUN_PRIV[@]}" rm -rf "${SQUASH_DIR}"

echo "==> [SolarOS ISO] Verifying embedded payload inside repacked squashfs..."
unsquashfs -ll "${ISO_DIR}/live/filesystem.squashfs" \
  data/.vendor \
  data/solaros/bin/solar-hub \
  data/solaros/solaros-boot.sh \
  data/solaros/solaros-firstboot-worker.sh

# 9. Brand GRUB menu entries cleanly while preserving TrueNAS SCALE kernel parameters verbatim
for cfg in "${ISO_DIR}/boot/grub/grub.cfg" "${ISO_DIR}/EFI/debian/grub.cfg"; do
  if [[ -f "${cfg}" ]]; then
    python3 - "${cfg}" "${TRUENAS_VERSION}" <<'PYEOF'
import pathlib, sys
p = pathlib.Path(sys.argv[1])
ver = sys.argv[2]
txt = p.read_text(encoding="utf-8")
txt = txt.replace("Start TrueNAS SCALE Installation", f"Start SolarOS (TrueNAS SCALE {ver}) Installation")
txt = txt.replace("Start TrueNAS Installation", f"Start SolarOS (TrueNAS SCALE {ver}) Installation")
p.write_text(txt, encoding="utf-8")
PYEOF
  fi
done

# 10. Repack clean hybrid BIOS + UEFI ISO via xorriso -as mkisofs (clean GPT + El Torito, no APM overlap!)
# Point UEFI El Torito & GPT Partition 2 at TrueNAS's already-patched EFI System Partition image.
echo "==> [SolarOS ISO] Building bootable hybrid BIOS+UEFI ISO via xorriso..."
rm -f "${OUTPUT_ISO}" "${OUTPUT_ISO}.sha256"
xorriso -as mkisofs \
  -r -J -joliet-long \
  -V "SOLAROS_AMD64" \
  --grub2-mbr --interval:local_fs:0s-15s:zero_mbrpt,zero_gpt,zero_apm:"${TRUENAS_ISO}" \
  --protective-msdos-label \
  -partition_cyl_align off \
  -partition_offset 16 \
  -append_partition 2 28732ac11ff8d211ba4b00a0c93ec93b "${WORK_DIR}/efi.img" \
  -appended_part_as_gpt \
  -c "${BOOT_CAT}" \
  -b "${BIOS_IMG}" \
    -no-emul-boot -boot-load-size 4 -boot-info-table --grub2-boot-info \
  -eltorito-alt-boot \
  -e '--interval:appended_partition_2:::' \
    -no-emul-boot \
  -o "${OUTPUT_ISO}" \
  "${ISO_DIR}"

echo "==> [SolarOS ISO] Verifying BIOS + UEFI boot layout of final ISO..."
xorriso -indev "${OUTPUT_ISO}" -report_el_torito plain -report_system_area plain

sha256sum "${OUTPUT_ISO}" > "${OUTPUT_ISO}.sha256"
ISO_BYTES="$(stat -c%s "${OUTPUT_ISO}")"
echo "==> [SolarOS ISO] SUCCESS! Built TrueNAS SCALE ${TRUENAS_VERSION}-based SolarOS ISO:"
ls -lh "${OUTPUT_ISO}" "${OUTPUT_ISO}.sha256"
echo "Exact byte size: ${ISO_BYTES} bytes"

# Clean up staging directory so CI runner disk stays healthy
rm -rf "${ISO_DIR}"
