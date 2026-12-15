//go:build !windows

package storage

import (
	"os"
	"syscall"
)

func instanceDatabaseLinkCount(file *os.File) (uint64, error) {
	var information syscall.Stat_t
	if err := syscall.Fstat(int(file.Fd()), &information); err != nil {
		return 0, err
	}
	return uint64(information.Nlink), nil
}
