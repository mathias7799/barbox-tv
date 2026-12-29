package lan

import "syscall"

func multicastFrom(fd uintptr, address [4]byte) error {
	return syscall.SetsockoptInet4Addr(syscall.Handle(fd), syscall.IPPROTO_IP, ipMulticastIf, address)
}
