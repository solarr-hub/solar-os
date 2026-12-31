package vms

import (
	"errors"
	"strings"
	"testing"
)

func TestGPUPassthroughGuardrailsAndDynamicVFIO(t *testing.T) {
	// IOMMU disabled -> must fail clearly
	if _, err := EvaluateGPUCards(false, false, nil); !errors.Is(err, ErrIOMMUDisabled) {
		t.Fatalf("expected ErrIOMMUDisabled, got %v", err)
	}

	// Host with Intel iGPU (group 1) + isolated RTX 4080 + HDMI Audio (group 12) + unsafe GPU sharing group with NVMe (group 15)
	cards, err := EvaluateGPUCards(true, false, []PCIDevice{
		{Address: "0000:00:02.0", ClassCode: "0x030000", Name: "Intel UHD Graphics", IOMMUGroup: 1, Driver: "i915"},
		{Address: "0000:01:00.0", ClassCode: "0x030000", Name: "NVIDIA GeForce RTX 4080", IOMMUGroup: 12, Driver: "nvidia"},
		{Address: "0000:01:00.1", ClassCode: "0x040300", Name: "NVIDIA HDMI Audio", IOMMUGroup: 12, Driver: "snd_hda_intel"},
		{Address: "0000:05:00.0", ClassCode: "0x030000", Name: "AMD RX 6600", IOMMUGroup: 15, Driver: "amdgpu"},
		{Address: "0000:05:00.2", ClassCode: "0x010802", Name: "Samsung NVMe Storage", IOMMUGroup: 15, Driver: "nvme"},
	})
	if err != nil {
		t.Fatalf("EvaluateGPUCards failed: %v", err)
	}

	var rtx, rx *GPUCard
	for i := range cards {
		switch cards[i].PrimaryAddress {
		case "0000:01:00.0":
			rtx = &cards[i]
		case "0000:05:00.0":
			rx = &cards[i]
		}
	}
	if rtx == nil || !rtx.SafeForPassthrough || len(rtx.CompanionAddrs) != 1 || rtx.CompanionAddrs[0] != "0000:01:00.1" {
		t.Fatalf("expected isolated RTX 4080 with HDMI audio companion, got %+v", rtx)
	}
	if rx == nil || rx.SafeForPassthrough || !strings.Contains(rx.BlockReason, "NVMe") {
		t.Fatalf("expected RX 6600 sharing IOMMU group with NVMe to be blocked, got %+v", rx)
	}

	bindCmds, err := BuildDynamicVFIOBindScript(*rtx)
	if err != nil || len(bindCmds) != 6 {
		t.Fatalf("expected 6 sysfs bind commands (GPU + Audio), got %v (%d)", err, len(bindCmds))
	}
	if _, err := BuildDynamicVFIOBindScript(*rx); err == nil {
		t.Fatalf("must refuse generating bind script for unsafe GPU")
	}

	// Custom Windows ISO auto-enables UEFI + TPM 2.0
	win := DetectCustomISOProfile("https://example.com/Win11_24H2_English_x64.iso")
	if !win.RequireUEFI || !win.RequireTPM {
		t.Fatalf("expected Windows 11 custom ISO to auto-enable UEFI + TPM 2.0: %+v", win)
	}
}
