//go:build !darwin

package main

const (
	memoryPressureWarn     = 2
	memoryPressureCritical = 4
)

// Only macOS runs direct MLX; elsewhere the idle timeouts alone apply.
func memoryPressureLevel() int { return 0 }
