package vms

import (
	"errors"
	"fmt"
	"strings"
)

// PCIDevice represents one PCIe function discovered in /sys/kernel/iommu_groups.
type PCIDevice struct {
	Address    string `json:"address"`     // e.g. 0000:01:00.0
	ClassCode  string `json:"class_code"`  // 0x030000=VGA, 0x040300=Audio, 0x010802=NVMe, 0x020000=NIC
	Name       string `json:"name"`
	IOMMUGroup int    `json:"iommu_group"`
	Driver     string `json:"driver,omitempty"`
}

// GPUCard groups a physical GPU with its companion HDMI/USB-C functions for human-readable 1-click UI.
type GPUCard struct {
	PrimaryAddress    string   `json:"primary_address"`
	CompanionAddrs    []string `json:"companion_addresses,omitempty"`
	Label             string   `json:"label"`
	IOMMUGroup        int      `json:"iommu_group"`
	SafeForPassthrough bool    `json:"safe_for_passthrough"`
	BlockReason       string   `json:"block_reason,omitempty"`
	CurrentMode       string   `json:"current_mode"` // shared-containers | dedicated-vm
}

// VMTemplate represents either a curated 1-click OS profile or a custom bring-your-own ISO VM.
type VMTemplate struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Category      string `json:"category"` // gaming | desktop | server | appliance
	ProvisionType string `json:"provision_type"` // cloud-image | unattended-iso | custom-iso
	RequireUEFI   bool   `json:"require_uefi"`
	RequireTPM    bool   `json:"require_tpm"`
	DefaultCPUs   int    `json:"default_cpus"`
	DefaultRAMMB  int    `json:"default_ram_mb"`
	DefaultDiskGB int    `json:"default_disk_gb"`
	Description   string `json:"description"`
}

var (
	ErrIOMMUDisabled     = errors.New("IOMMU (Intel VT-d / AMD-Vi) is not enabled in BIOS")
	ErrHostNoSpareGPU    = errors.New("passing this GPU would leave the host with no GPU; enable explicit headless override or keep an iGPU")
	ErrUnsafeIOMMUGroup  = errors.New("GPU shares an IOMMU group with critical host storage or networking hardware")
)

// CuratedVMTemplates returns SolarOS's 1-click VM catalog (plus users can upload/paste ANY ISO URL).
func CuratedVMTemplates() []VMTemplate {
	return []VMTemplate{
		{ID: "bazzite", Name: "Bazzite (Gaming + Sunshine/Moonlight)", Category: "gaming", ProvisionType: "unattended-iso", RequireUEFI: true, DefaultCPUs: 6, DefaultRAMMB: 16384, DefaultDiskGB: 120, Description: "SteamOS-like Fedora Atomic gaming VM pre-tuned for 1-click GPU passthrough & Moonlight streaming."},
		{ID: "cachyos", Name: "CachyOS (Arch + CachyOS Kernel)", Category: "desktop", ProvisionType: "unattended-iso", RequireUEFI: true, DefaultCPUs: 4, DefaultRAMMB: 8192, DefaultDiskGB: 64, Description: "Performance-tuned Arch desktop running linux-cachyos."},
		{ID: "fedora", Name: "Fedora Workstation", Category: "desktop", ProvisionType: "cloud-image", RequireUEFI: true, DefaultCPUs: 4, DefaultRAMMB: 8192, DefaultDiskGB: 50, Description: "Clean Fedora desktop ready in ~60 seconds with QEMU guest tools."},
		{ID: "linux-mint", Name: "Linux Mint (Cinnamon)", Category: "desktop", ProvisionType: "unattended-iso", RequireUEFI: true, DefaultCPUs: 4, DefaultRAMMB: 4096, DefaultDiskGB: 40, Description: "Beginner-friendly Windows-like Linux desktop accessible in your browser."},
		{ID: "ubuntu", Name: "Ubuntu 24.04 LTS", Category: "server", ProvisionType: "cloud-image", RequireUEFI: true, DefaultCPUs: 2, DefaultRAMMB: 4096, DefaultDiskGB: 32, Description: "Instant cloud-init Ubuntu VM for dev and testing."},
		{ID: "windows11", Name: "Windows 11 Pro (Auto VirtIO + TPM 2.0)", Category: "desktop", ProvisionType: "unattended-iso", RequireUEFI: true, RequireTPM: true, DefaultCPUs: 6, DefaultRAMMB: 16384, DefaultDiskGB: 100, Description: "Slipstreamed VirtIO storage/network drivers + virtual TPM 2.0 + RDP/Sunshine ready."},
		{ID: "haos", Name: "Home Assistant OS", Category: "appliance", ProvisionType: "cloud-image", RequireUEFI: true, DefaultCPUs: 2, DefaultRAMMB: 4096, DefaultDiskGB: 32, Description: "Full supervised Home Assistant appliance with 1-click USB Zigbee/Z-Wave passthrough."},
		{ID: "custom-iso", Name: "Custom ISO (Any OS)", Category: "custom", ProvisionType: "custom-iso", RequireUEFI: true, DefaultCPUs: 4, DefaultRAMMB: 8192, DefaultDiskGB: 64, Description: "Boot any Linux, BSD, or Windows ISO URL with automatic VirtIO & UEFI/TPM 2.0 detection."},
	}
}

// DetectCustomISOProfile infers safe UEFI, TPM 2.0, and default resources from ANY user-provided ISO filename or URL.
func DetectCustomISOProfile(isoNameOrURL string) VMTemplate {
	lower := strings.ToLower(isoNameOrURL)
	isWin := strings.Contains(lower, "win11") || strings.Contains(lower, "windows")
	tpl := VMTemplate{
		ID:            "custom-iso",
		Name:          "Custom ISO VM",
		Category:      "desktop",
		ProvisionType: "custom-iso",
		RequireUEFI:   true,
		RequireTPM:    isWin,
		DefaultCPUs:   4,
		DefaultRAMMB:  8192,
		DefaultDiskGB: 64,
		Description:   "Boot any uploaded or URL-fetched OS ISO directly inside the browser console.",
	}
	if isWin {
		tpl.DefaultRAMMB = 12288
		tpl.DefaultDiskGB = 80
	}
	return tpl
}

// EvaluateGPUCards implements SolarOS's 4-point IOMMU safety guardrail, grouping GPUs with companion HDMI Audio
// and blocking unsafe passthrough when storage HBAs or primary NICs share the same IOMMU group.
func EvaluateGPUCards(iommuEnabled bool, allowHeadless bool, devices []PCIDevice) ([]GPUCard, error) {
	if !iommuEnabled {
		return nil, ErrIOMMUDisabled
	}

	byGroup := map[int][]PCIDevice{}
	gpuCount := 0
	for _, d := range devices {
		byGroup[d.IOMMUGroup] = append(byGroup[d.IOMMUGroup], d)
		if isGPUClass(d.ClassCode) {
			gpuCount++
		}
	}

	var cards []GPUCard
	for _, d := range devices {
		if !isGPUClass(d.ClassCode) {
			continue
		}
		card := GPUCard{
			PrimaryAddress:     d.Address,
			Label:              d.Name,
			IOMMUGroup:         d.IOMMUGroup,
			SafeForPassthrough: true,
			CurrentMode:        "shared-containers",
		}
		if d.Driver == "vfio-pci" {
			card.CurrentMode = "dedicated-vm"
		}

		if gpuCount < 2 && !allowHeadless {
			card.SafeForPassthrough = false
			card.BlockReason = ErrHostNoSpareGPU.Error()
		}

		for _, peer := range byGroup[d.IOMMUGroup] {
			if peer.Address == d.Address {
				continue
			}
			if isAllowedGPUSibling(peer.ClassCode) {
				card.CompanionAddrs = append(card.CompanionAddrs, peer.Address)
			} else if isCriticalHostClass(peer.ClassCode) {
				card.SafeForPassthrough = false
				card.BlockReason = fmt.Sprintf("%s (group %d also contains %s %s)", ErrUnsafeIOMMUGroup.Error(), d.IOMMUGroup, peer.Address, peer.Name)
			}
		}
		cards = append(cards, card)
	}
	return cards, nil
}

// BuildDynamicVFIOBindScript returns exact sysfs commands to dynamically switch a GPU + companion audio
// from host driver (nvidia/amdgpu) -> vfio-pci without editing GRUB or rebooting.
func BuildDynamicVFIOBindScript(card GPUCard) ([]string, error) {
	if !card.SafeForPassthrough {
		return nil, fmt.Errorf("refusing unsafe passthrough for %s: %s", card.PrimaryAddress, card.BlockReason)
	}
	addrs := append([]string{card.PrimaryAddress}, card.CompanionAddrs...)
	var cmds []string
	for _, addr := range addrs {
		cmds = append(cmds,
			fmt.Sprintf("if [ -e /sys/bus/pci/devices/%s/driver/unbind ]; then echo %s > /sys/bus/pci/devices/%s/driver/unbind; fi", addr, addr, addr),
			fmt.Sprintf("echo vfio-pci > /sys/bus/pci/devices/%s/driver_override", addr),
			fmt.Sprintf("echo %s > /sys/bus/pci/drivers_probe", addr),
		)
	}
	return cmds, nil
}

// BuildDynamicHostReclaimScript returns sysfs commands to hand the GPU cleanly back to Ollama/Jellyfin when the VM shuts down.
func BuildDynamicHostReclaimScript(card GPUCard) []string {
	addrs := append([]string{card.PrimaryAddress}, card.CompanionAddrs...)
	var cmds []string
	for _, addr := range addrs {
		cmds = append(cmds,
			fmt.Sprintf("if [ -e /sys/bus/pci/devices/%s/driver/unbind ]; then echo %s > /sys/bus/pci/devices/%s/driver/unbind; fi", addr, addr, addr),
			fmt.Sprintf("echo '' > /sys/bus/pci/devices/%s/driver_override", addr),
			fmt.Sprintf("echo %s > /sys/bus/pci/drivers_probe", addr),
		)
	}
	return cmds
}

func isGPUClass(code string) bool {
	c := strings.ToLower(strings.TrimSpace(code))
	return strings.HasPrefix(c, "0x0300") || strings.HasPrefix(c, "0x0302")
}

func isAllowedGPUSibling(code string) bool {
	c := strings.ToLower(strings.TrimSpace(code))
	// Audio (0403), USB host (0c03), Serial/Type-C UCSI (0c80), PCI bridge (0604)
	return strings.HasPrefix(c, "0x0403") || strings.HasPrefix(c, "0x0c03") || strings.HasPrefix(c, "0x0c80") || strings.HasPrefix(c, "0x0604")
}

func isCriticalHostClass(code string) bool {
	c := strings.ToLower(strings.TrimSpace(code))
	// Mass storage / NVMe / SAS HBA (01xx) or Network controller (02xx)
	return strings.HasPrefix(c, "0x01") || strings.HasPrefix(c, "0x02")
}
