//go:build !darwin

package datafactory

// Direct MLX runs only on macOS; elsewhere no load is refused here.
func availableMemoryBytes() (uint64, bool) { return 0, false }
