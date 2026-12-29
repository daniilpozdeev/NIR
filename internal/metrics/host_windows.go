//go:build windows

package metrics

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

type memoryStatus struct {
	Length                   uint32
	MemoryLoad               uint32
	TotalPhysical            uint64
	AvailablePhysical        uint64
	TotalPageFile            uint64
	AvailablePageFile        uint64
	TotalVirtual             uint64
	AvailableVirtual         uint64
	AvailableExtendedVirtual uint64
}

func HostInfo() (string, uint64, string) {
	status := memoryStatus{Length: uint32(unsafe.Sizeof(memoryStatus{}))}
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx")
	result, _, _ := proc.Call(uintptr(unsafe.Pointer(&status)))
	if result == 0 {
		status.TotalPhysical = 0
	}
	version, _ := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"), "/c", "ver").Output()
	return os.Getenv("PROCESSOR_IDENTIFIER"), status.TotalPhysical, strings.TrimSpace(string(version))
}
