package bundle

import "golang.org/x/sys/windows"

func freeDiskGB(path string) float64 {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0
	}
	var available, total, free uint64
	if windows.GetDiskFreeSpaceEx(p, &available, &total, &free) != nil {
		return 0
	}
	return float64(available) / gib
}
