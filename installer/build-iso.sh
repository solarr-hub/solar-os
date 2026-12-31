#!/usr/bin/env bash
# SolarOS Bootable Hybrid (UEFI + BIOS) Unattended Debian ISO Builder
# Builds a real bootable solaros-amd64.iso ready for Proxmox VMs or bare-metal USB flashing!
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
WORK_DIR="${REPO_ROOT}/build-iso"
ISO_DIR="${WORK_DIR}/iso-root"
INITRD_DIR="${WORK_DIR}/initrd"
DIST_DIR="${REPO_ROOT}/dist"
OUTPUT_ISO="${DIST_DIR}/solaros-amd64.iso"

mkdir -p "${WORK_DIR}" "${ISO_DIR}" "${INITRD_DIR}" "${DIST_DIR}"

for bin in curl xorriso cpio gzip bsdtar; do
  if ! command -v "${bin}" >/dev/null 2>&1; then
    echo "Missing required build tool: ${bin}"
    echo "Install on Debian/Ubuntu: sudo apt-get update && sudo apt-get install -y curl xorriso cpio gzip libarchive-tools"
    exit 1
  fi
done

if [[ ! -f "${DIST_DIR}/solar-hub-linux-amd64" || ! -f "${DIST_DIR}/solar-agent-linux-amd64" ]]; then
  echo "==> [SolarOS ISO] Building static Linux amd64 Go binaries..."
  (cd "${REPO_ROOT}" && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o "${DIST_DIR}/solar-hub-linux-amd64" ./cmd/solar-hub)
  (cd "${REPO_ROOT}" && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o "${DIST_DIR}/solar-agent-linux-amd64" ./cmd/solar-agent)
fi

DEBIAN_BASE_URL="https://cdimage.debian.org/debian-cd/current/amd64/iso-cd/"
DEBIAN_ISO="${WORK_DIR}/debian-netinst.iso"

if [[ ! -f "${DEBIAN_ISO}" ]]; then
  echo "==> [SolarOS ISO] Discovering latest official Debian amd64 netinst ISO..."
  ISO_NAME="$(curl -fsSL "${DEBIAN_BASE_URL}" | grep -oE 'debian-[0-9]+\.[0-9]+\.[0-9]+-amd64-netinst\.iso' | head -n 1)"
  if [[ -z "${ISO_NAME}" ]]; then
    echo "Failed to resolve latest Debian netinst ISO filename from ${DEBIAN_BASE_URL}"
    exit 1
  fi
  echo "==> [SolarOS ISO] Downloading ${ISO_NAME}..."
  curl -fL --retry 3 -o "${DEBIAN_ISO}" "${DEBIAN_BASE_URL}${ISO_NAME}"
fi

echo "==> [SolarOS ISO] Extracting original Debian ISO..."
rm -rf "${ISO_DIR}" && mkdir -p "${ISO_DIR}"
bsdtar -C "${ISO_DIR}" -xf "${DEBIAN_ISO}"
chmod -R u+w "${ISO_DIR}"

echo "==> [SolarOS ISO] Injecting SolarOS preseed.cfg directly into initrd.gz..."
INITRD_PATH="${ISO_DIR}/install.amd/initrd.gz"
rm -rf "${INITRD_DIR}" && mkdir -p "${INITRD_DIR}"
cp "${REPO_ROOT}/installer/preseed.cfg" "${INITRD_DIR}/preseed.cfg"
gunzip -f "${INITRD_PATH}"
(cd "${INITRD_DIR}" && echo "preseed.cfg" | cpio -H newc -o -A -F "${ISO_DIR}/install.amd/initrd")
gzip -f "${ISO_DIR}/install.amd/initrd"

echo "==> [SolarOS ISO] Embedding SolarOS binaries, catalog, AI engine & systemd services..."
PAYLOAD="${ISO_DIR}/solaros"
mkdir -p "${PAYLOAD}/bin" "${PAYLOAD}/installer/systemd"
cp "${DIST_DIR}/solar-hub-linux-amd64" "${PAYLOAD}/bin/solar-hub"
cp "${DIST_DIR}/solar-agent-linux-amd64" "${PAYLOAD}/bin/solar-agent"
cp "${REPO_ROOT}/installer/bootstrap.sh" "${PAYLOAD}/installer/bootstrap.sh"
cp "${REPO_ROOT}/installer/firstboot.sh" "${PAYLOAD}/installer/firstboot.sh"
cp "${REPO_ROOT}/installer/systemd/"*.service "${PAYLOAD}/installer/systemd/"
cp -r "${REPO_ROOT}/catalog" "${PAYLOAD}/catalog"
cp -r "${REPO_ROOT}/ai-engine" "${PAYLOAD}/ai-engine"
cp "${REPO_ROOT}/solar-seed.example.yaml" "${PAYLOAD}/solar-seed.example.yaml"

echo "==> [SolarOS ISO] Configuring unattended UEFI GRUB & Legacy BIOS ISOLINUX boot menus..."
cat <<'EOF' > "${ISO_DIR}/boot/grub/grub.cfg"
set default="0"
set timeout=3

menuentry "SolarOS Automated Installer (Unattended Debian + ZFS + Docker + Command Deck)" {
    set background_color=black
    linux    /install.amd/vmlinuz vga=788 auto=true priority=critical preseed/file=/preseed.cfg --- quiet
    initrd   /install.amd/initrd.gz
}

menuentry "SolarOS Expert / Manual Debian Installer" {
    set background_color=black
    linux    /install.amd/vmlinuz vga=788 ---
    initrd   /install.amd/initrd.gz
}
EOF

if [[ -f "${ISO_DIR}/isolinux/isolinux.cfg" ]]; then
  cat <<'EOF' > "${ISO_DIR}/isolinux/isolinux.cfg"
DEFAULT solaros
TIMEOUT 30
PROMPT 0

LABEL solaros
  MENU LABEL SolarOS Automated Installer
  KERNEL /install.amd/vmlinuz
  APPEND vga=788 initrd=/install.amd/initrd.gz auto=true priority=critical preseed/file=/preseed.cfg --- quiet
EOF
fi

echo "==> [SolarOS ISO] Regenerating md5sum.txt..."
(cd "${ISO_DIR}" && find -follow -type f ! -name md5sum.txt -print0 | xargs -0 md5sum > md5sum.txt 2>/dev/null || true)

echo "==> [SolarOS ISO] Extracting original hybrid MBR & repacking hybrid UEFI+BIOS ISO via xorriso..."
MBR_IMG="${WORK_DIR}/isohdpfx.bin"
dd if="${DEBIAN_ISO}" bs=1 count=432 of="${MBR_IMG}" status=none

xorriso -as mkisofs \
  -r -V "SOLAROS_AMD64" \
  -o "${OUTPUT_ISO}" \
  -J -joliet-long -cache-inodes \
  -isohybrid-mbr "${MBR_IMG}" \
  -b isolinux/isolinux.bin \
  -c isolinux/boot.cat \
  -boot-load-size 4 -boot-info-table -no-emul-boot \
  -eltorito-alt-boot \
  -e boot/grub/efi.img \
  -no-emul-boot -isohybrid-gpt-basdat \
  "${ISO_DIR}"

sha256sum "${OUTPUT_ISO}" > "${OUTPUT_ISO}.sha256"
echo "==> [SolarOS ISO] SUCCESS! Built bootable ISO: ${OUTPUT_ISO}"
ls -lh "${OUTPUT_ISO}" "${OUTPUT_ISO}.sha256"
