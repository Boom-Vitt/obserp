package datafactory

import "golang.org/x/sys/unix"

// kern.memorystatus_level is the percentage of memory macOS counts as available (what
// memory_pressure prints as "System-wide memory free percentage").
func availableMemoryBytes() (uint64, bool) {
	level, err := unix.SysctlUint32("kern.memorystatus_level")
	total, err2 := unix.SysctlUint64("hw.memsize")
	if err != nil || err2 != nil || level == 0 || level > 100 {
		return 0, false
	}
	return total / 100 * uint64(level), true
}
