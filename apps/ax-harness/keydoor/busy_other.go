//go:build !windows

package keydoor

import (
	"errors"
	"syscall"
)

func busySocket(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.EAGAIN)
}
