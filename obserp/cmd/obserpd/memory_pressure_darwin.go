package main

import "golang.org/x/sys/unix"

// macOS kern.memorystatus_vm_pressure_level: 1 normal, 2 warning, 4 critical.
const (
	memoryPressureWarn     = 2
	memoryPressureCritical = 4
)

func memoryPressureLevel() int {
	level, err := unix.SysctlUint32("kern.memorystatus_vm_pressure_level")
	if err != nil {
		return 0
	}
	return int(level)
}
