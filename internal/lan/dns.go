package lan

import (
	"encoding/binary"
	"errors"
	"strings"
)

// The little of DNS that mDNS needs: one question, and reading names and records out of an answer.

const (
	typePTR = 12
	classIN = 1
)

var errDNS = errors.New("not a DNS message")

// question asks for everybody who offers the service. It is sent from a port of its own, so the answer comes back to us
// alone (RFC 6762, 6.7).
func question(service string) []byte {
	packet := []byte{0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0}
	for _, label := range strings.Split(service, ".") {
		packet = append(packet, byte(len(label)))
		packet = append(packet, label...)
	}
	return append(packet, 0, 0, typePTR, 0, classIN)
}

// name reads a name at a place and says where the next thing begins. Pointers only go backwards, so it always ends.
func name(packet []byte, at int) (labels []string, next int, err error) {
	next = -1
	for limit, total := at, 0; ; {
		if at >= len(packet) {
			return nil, 0, errDNS
		}
		length := int(packet[at])
		switch {
		case length == 0:
			if next < 0 {
				next = at + 1
			}
			return labels, next, nil
		case length&0xc0 == 0xc0:
			if at+1 >= len(packet) {
				return nil, 0, errDNS
			}
			to := (length&0x3f)<<8 | int(packet[at+1])
			if next < 0 {
				next = at + 2
			}
			if to >= limit {
				return nil, 0, errDNS
			}
			at, limit = to, to
		case length&0xc0 != 0:
			return nil, 0, errDNS
		default:
			if at+1+length > len(packet) {
				return nil, 0, errDNS
			}
			if total += length + 1; total > 255 {
				return nil, 0, errDNS
			}
			labels = append(labels, string(packet[at+1:at+1+length]))
			at += 1 + length
		}
	}
}

// offers reads the names of those who offer the service out of an answer. For "Stue._androidtvremote2._tcp.local" it is
// "Stue".
func offers(packet []byte, service string) ([]string, error) {
	if len(packet) < 12 || packet[2]&0x80 == 0 {
		return nil, errDNS
	}
	count := func(i int) int { return int(binary.BigEndian.Uint16(packet[4+2*i:])) }
	at := 12
	for range count(0) {
		_, next, err := name(packet, at)
		if err != nil {
			return nil, err
		}
		at = next + 4
	}
	var found []string
	for range count(1) + count(2) + count(3) {
		owner, next, err := name(packet, at)
		if err != nil {
			return nil, err
		}
		if next+10 > len(packet) {
			return nil, errDNS
		}
		kind := binary.BigEndian.Uint16(packet[next:])
		length := int(binary.BigEndian.Uint16(packet[next+8:]))
		data := next + 10
		if at = data + length; at > len(packet) {
			return nil, errDNS
		}
		if kind != typePTR || !strings.EqualFold(strings.Join(owner, "."), service) {
			continue
		}
		instance, _, err := name(packet, data)
		if err != nil {
			return nil, err
		}
		if len(instance) > 1 && strings.EqualFold(strings.Join(instance[1:], "."), service) {
			found = append(found, instance[0])
		}
	}
	return found, nil
}
