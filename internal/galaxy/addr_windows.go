package galaxy

import (
	"errors"
	"syscall"
)

// wsaeAddrInUse is Winsock's WSAEADDRINUSE; syscall.EADDRINUSE is never returned on Windows.
const wsaeAddrInUse = syscall.Errno(10048)

func addrInUse(err error) bool { return errors.Is(err, wsaeAddrInUse) }
