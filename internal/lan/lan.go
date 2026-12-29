// Package lan does the two things that go to everybody on the bar's network: asking which TVs are there, and Wake on LAN.
// Nothing listens: answers come back to the socket that asked, which is closed again after a few seconds.
package lan

import (
	"net"
	"net/netip"
	"syscall"

	"github.com/mathias7799/barbox-tv/internal/private"
)

// Link is one of this computer's own network addresses.
type Link struct {
	Address netip.Addr
	Network netip.Prefix
}

// Links are the private IPv4 networks this computer is on now.
func Links() ([]Link, error) {
	cards, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var links []Link
	for _, card := range cards {
		if card.Flags&net.FlagUp == 0 || card.Flags&net.FlagLoopback != 0 || card.Flags&net.FlagMulticast == 0 {
			continue
		}
		addresses, err := card.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addresses {
			network, err := netip.ParsePrefix(a.String())
			if err != nil || !network.Addr().Unmap().Is4() || !private.Address(network.Addr()) {
				continue
			}
			links = append(links, Link{network.Addr().Unmap(), network.Masked()})
		}
	}
	return links, nil
}

// broadcast is the address that reaches everybody on the link, such as 192.168.1.255.
func (l Link) broadcast() netip.Addr {
	a := l.Network.Addr().Unmap().As4()
	for bit := l.Network.Bits(); bit < 32; bit++ {
		a[bit/8] |= 0x80 >> (bit % 8)
	}
	return netip.AddrFrom4(a)
}

// socket sends from one link and gets the answers to that. Without the option a computer with two networks, such as cable
// and Wi-Fi, would ask on one of them only.
func (l Link) socket() (*net.UDPConn, error) {
	conn, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(l.Address, 0)))
	if err != nil {
		return nil, err
	}
	raw, err := conn.SyscallConn()
	if err == nil {
		var optErr error
		err = raw.Control(func(fd uintptr) { optErr = multicastFrom(fd, l.Address.As4()) })
		if err == nil {
			err = optErr
		}
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

const ipMulticastIf = syscall.IP_MULTICAST_IF
