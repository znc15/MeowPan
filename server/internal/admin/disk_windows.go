//go:build windows

package admin

import (
	"syscall"
	"unsafe"
)

var (
	kernel32            = syscall.NewLazyDLL("kernel32.dll")
	getDiskFreeSpaceExW = kernel32.NewProc("GetDiskFreeSpaceExW")
)

func freeDiskBytes(path string) (int64, error) {
	p, err := findExistingPath(path)
	if err != nil {
		return 0, err
	}
	p16, err := syscall.UTF16PtrFromString(p)
	if err != nil {
		return 0, err
	}
	var freeAvailable, totalBytes, totalFree uint64
	r1, _, callErr := getDiskFreeSpaceExW.Call(
		uintptr(unsafe.Pointer(p16)),
		uintptr(unsafe.Pointer(&freeAvailable)),
		uintptr(unsafe.Pointer(&totalBytes)),
		uintptr(unsafe.Pointer(&totalFree)),
	)
	if r1 == 0 {
		if callErr != nil && callErr != syscall.Errno(0) {
			return 0, callErr
		}
		return 0, syscall.EINVAL
	}
	return int64(freeAvailable), nil
}
