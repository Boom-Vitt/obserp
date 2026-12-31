//go:build desktop && darwin

package main

/*
int obserpClaimGUIInstance(void);
*/
import "C"

import (
	"fmt"
	"syscall"
)

func claimGUIInstance() (bool, error) {
	result := C.obserpClaimGUIInstance()
	if result < 0 {
		return false, fmt.Errorf("ตรวจสอบหน้าต่าง obserp ที่เปิดอยู่ไม่ได้: %w", syscall.Errno(-result))
	}
	return result == 1, nil
}
