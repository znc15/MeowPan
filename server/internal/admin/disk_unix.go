//go:build !windows

package admin

import "syscall"

func freeDiskBytes(path string) (int64, error) {
	p, err := findExistingPath(path)
	if err != nil {
		return 0, err
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(p, &st); err != nil {
		return 0, err
	}
	return int64(st.Bavail) * int64(st.Bsize), nil
}
