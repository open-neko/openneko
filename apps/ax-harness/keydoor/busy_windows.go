package keydoor

import (
	"errors"

	"golang.org/x/sys/windows"
)

func busySocket(err error) bool {
	return errors.Is(err, windows.WSAECONNREFUSED) || errors.Is(err, windows.WSAEWOULDBLOCK)
}
