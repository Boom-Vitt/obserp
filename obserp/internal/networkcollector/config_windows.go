//go:build windows

package networkcollector

import (
	"os"

	"golang.org/x/sys/windows"
)

func openPrivateConfig(name string) (*os.File, error) {
	ptr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, errConfig
	}
	attrs, err := windows.GetFileAttributes(ptr)
	if err != nil || attrs&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		return nil, errConfig
	}
	handle, err := windows.CreateFile(
		ptr,
		windows.GENERIC_READ,
		windows.FILE_SHARE_READ,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		return nil, errConfig
	}
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(handle, &info) != nil ||
		info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		_ = windows.CloseHandle(handle)
		return nil, errConfig
	}
	return os.NewFile(uintptr(handle), "collector-config"), nil
}
