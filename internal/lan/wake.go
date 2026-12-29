package lan

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"time"
)

var errNoLink = errors.New("this computer is on no private network")

// Waker sends Wake on LAN. The tests give it links and a port of their own.
type Waker struct {
	Links func() ([]Link, error)
	Port  int
}

func NewWaker() Waker { return Waker{Links, 9} }

// magic is a Wake on LAN packet: six times FF, then the network card's address sixteen times.
func magic(mac string) ([]byte, error) {
	card, err := net.ParseMAC(mac)
	if err != nil || len(card) != 6 {
		return nil, fmt.Errorf("not a network card address: %q", mac)
	}
	return append(bytes.Repeat([]byte{0xff}, 6), bytes.Repeat(card, 16)...), nil
}

// Wake calls the network cards, three times each, on the link the TV is on. When it is on none of them, all are tried.
func (w Waker) Wake(ctx context.Context, macs []string, address netip.Addr) error {
	links, err := w.Links()
	if err != nil {
		return err
	}
	var own []Link
	for _, l := range links {
		if l.Network.Contains(address.Unmap()) {
			own = append(own, l)
		}
	}
	if len(own) == 0 {
		own = links
	}
	var packets [][]byte
	for _, mac := range macs {
		packet, err := magic(mac)
		if err != nil {
			return err
		}
		packets = append(packets, packet)
	}
	sent, last := false, errNoLink
	for _, l := range own {
		conn, err := l.socket()
		if err != nil {
			last = err
			continue
		}
		to := net.UDPAddrFromAddrPort(netip.AddrPortFrom(l.broadcast(), uint16(w.Port)))
		for round := range 3 {
			if round > 0 {
				select {
				case <-ctx.Done():
					conn.Close()
					return ctx.Err()
				case <-time.After(100 * time.Millisecond):
				}
			}
			for _, packet := range packets {
				if _, err := conn.WriteToUDP(packet, to); err != nil {
					last = err
				} else {
					sent = true
				}
			}
		}
		conn.Close()
	}
	if !sent {
		return last
	}
	return nil
}
