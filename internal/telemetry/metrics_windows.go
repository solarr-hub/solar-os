//go:build windows

package telemetry

import (
	"syscall"
	"unsafe"
)

var (
	kernel32               = syscall.NewLazyDLL("kernel32.dll")
	procGlobalMemoryStatus = kernel32.NewProc("GlobalMemoryStatusEx")
	procGetSystemTimes     = kernel32.NewProc("GetSystemTimes")
	procGetTickCount64     = kernel32.NewProc("GetTickCount64")

	prevIdle   uint64
	prevKernel uint64
	prevUser   uint64
	hasPrevCPU bool
)

type memoryStatusEx struct {
	dwLength                uint32
	dwMemoryLoad            uint32
	ullTotalPhys            uint64
	ullAvailPhys            uint64
	ullTotalPageFile        uint64
	ullAvailPageFile        uint64
	ullTotalVirtual         uint64
	ullAvailVirtual         uint64
	ullAvailExtendedVirtual uint64
}

func filetimeToUint64(ft syscall.Filetime) uint64 {
	return uint64(ft.HighDateTime)<<32 | uint64(ft.LowDateTime)
}

func collectOSSample() Sample {
	var s Sample

	var mem memoryStatusEx
	mem.dwLength = uint32(unsafe.Sizeof(mem))
	if r, _, _ := procGlobalMemoryStatus.Call(uintptr(unsafe.Pointer(&mem))); r != 0 {
		s.MemTotalMB = mem.ullTotalPhys / (1024 * 1024)
		usedBytes := mem.ullTotalPhys - mem.ullAvailPhys
		s.MemUsedMB = usedBytes / (1024 * 1024)
	}

	var idle, kernel, user syscall.Filetime
	if r, _, _ := procGetSystemTimes.Call(
		uintptr(unsafe.Pointer(&idle)),
		uintptr(unsafe.Pointer(&kernel)),
		uintptr(unsafe.Pointer(&user)),
	); r != 0 {
		idleNow := filetimeToUint64(idle)
		kernelNow := filetimeToUint64(kernel)
		userNow := filetimeToUint64(user)
		if hasPrevCPU {
			dIdle := idleNow - prevIdle
			dKernel := kernelNow - prevKernel
			dUser := userNow - prevUser
			dTotal := dKernel + dUser
			if dTotal > 0 {
				busy := dTotal - dIdle
				pct := (float64(busy) / float64(dTotal)) * 100.0
				if pct < 0 {
					pct = 0
				}
				if pct > 100 {
					pct = 100
				}
				s.CPUPercent = pct
			}
		}
		prevIdle, prevKernel, prevUser, hasPrevCPU = idleNow, kernelNow, userNow, true
	}

	return s
}

func readHostUptimeSeconds() uint64 {
	r, _, _ := procGetTickCount64.Call()
	return uint64(r) / 1000
}
