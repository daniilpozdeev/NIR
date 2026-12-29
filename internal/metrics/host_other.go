//go:build !windows

package metrics

import (
	"os"
	"strconv"
	"strings"
)

func HostInfo() (string, uint64, string) {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return "", 0, ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "MemTotal:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				kb, _ := strconv.ParseUint(fields[1], 10, 64)
				return "", kb * 1024, ""
			}
		}
	}
	return "", 0, ""
}
