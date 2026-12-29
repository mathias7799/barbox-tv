package lan

import (
	"bytes"
	"context"
	"encoding/hex"
	"net"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"
)

var loopback = Link{netip.MustParseAddr("127.0.0.1"), netip.MustParsePrefix("127.0.0.0/8")}

func onLoopback() ([]Link, error) { return []Link{loopback}, nil }

func TestBroadcast(t *testing.T) {
	for network, want := range map[string]string{"192.168.1.0/24": "192.168.1.255", "10.0.0.0/8": "10.255.255.255", "172.16.4.0/22": "172.16.7.255", "192.168.1.4/31": "192.168.1.5"} {
		if got := (Link{Network: netip.MustParsePrefix(network)}).broadcast(); got.String() != want {
			t.Errorf("%s: %s", network, got)
		}
	}
}

func TestMagic(t *testing.T) {
	got, err := magic("AA-BB-CC-00-00-01")
	if err != nil || len(got) != 102 || hex.EncodeToString(got[:18]) != "ffffffffffffaabbcc000001aabbcc000001" || !bytes.Equal(got[96:], got[6:12]) {
		t.Errorf("%x, %v", got, err)
	}
	for _, bad := range []string{"", "nonsense", "00:00:5e:00:53:01:00:00"} {
		if _, err := magic(bad); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
}

func TestWake(t *testing.T) {
	listener, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	// A network of one address, so that its broadcast address is the stand-in and nothing leaves this computer.
	w := Waker{Port: listener.LocalAddr().(*net.UDPAddr).Port, Links: func() ([]Link, error) {
		return []Link{{loopback.Address, netip.MustParsePrefix("127.0.0.1/32")}}, nil
	}}
	if err := w.Wake(t.Context(), []string{"aa:bb:cc:00:00:01", "aa:bb:cc:00:00:02"}, loopback.Address); err != nil {
		t.Fatal(err)
	}
	listener.SetReadDeadline(time.Now().Add(2 * time.Second))
	seen := map[byte]int{}
	for range 6 {
		packet := make([]byte, 200)
		n, _, err := listener.ReadFromUDP(packet)
		if err != nil || n != 102 {
			t.Fatal(n, err)
		}
		seen[packet[11]]++
	}
	if seen[1] != 3 || seen[2] != 3 {
		t.Error(seen)
	}
	w.Links = func() ([]Link, error) { return nil, nil }
	if err := w.Wake(t.Context(), []string{"aa:bb:cc:00:00:01"}, loopback.Address); err == nil {
		t.Error("no network, and no error")
	}
}

const service = "_androidtvremote2._tcp.local"

// answer is what a Google TV set sends: the question again, a PTR record whose names point back, and records we skip.
func answer(instance string) []byte {
	packet := question(service)
	packet[2], packet[7], packet[11] = 0x84, 1, 1
	packet = append(packet, 0xc0, 12, 0, typePTR, 0, classIN, 0, 0, 0, 10, 0, byte(len(instance)+3), byte(len(instance)))
	packet = append(append(packet, instance...), 0xc0, 12)
	return append(packet, 0xc0, 12, 0, 16, 0x80, classIN, 0, 0, 0, 10, 0, 4, 3, 'b', 't', '=')
}

const lgAnswer = "HTTP/1.1 200 OK\r\nLOCATION: http://8.8.8.8:1900/desc.xml\r\nCACHE-CONTROL: max-age=1800\r\nEXT:\r\nSERVER: WebOS/6.0.0 UPnP/1.0\r\nST: urn:lge-com:service:webos-second-screen:1\r\nUSN: uuid:x::urn:lge-com:service:webos-second-screen:1\r\n\r\n"

func TestFind(t *testing.T) {
	// Each stand-in listens on an address of its own, 127.0.0.x, and answers what it is told to.
	stand := func(at string, answers ...[]byte) netip.AddrPort {
		conn, err := net.ListenPacket("udp4", at)
		if err != nil {
			t.Skip(err) // not every system has the whole of 127.0.0.0/8
		}
		t.Cleanup(func() { conn.Close() })
		go func() {
			for {
				packet := make([]byte, 2000)
				_, from, err := conn.ReadFrom(packet)
				if err != nil {
					return
				}
				for _, a := range answers {
					conn.WriteTo(a, from)
				}
			}
		}()
		return netip.MustParseAddrPort(conn.LocalAddr().String())
	}
	f := Finder{
		Kinds: []Kind{{Brand: "lg", Target: "urn:lge-com:service:webos-second-screen:1"}, {Brand: "googletv", MDNS: service}},
		Links: onLoopback, Allow: netip.Addr.IsLoopback, Time: 300 * time.Millisecond,
		SSDP: stand("127.0.0.21:0", []byte("garbage"), []byte(lgAnswer), []byte(lgAnswer), []byte(strings.Replace(lgAnswer, "webos-second-screen", "printer", 1))),
		MDNS: stand("127.0.0.22:0", []byte{0xc0}, answer("Stue\x1b[2J"), bytes.Repeat([]byte{0xff}, 1000)),
	}
	got, err := f.Find(t.Context())
	want := []Found{{"lg", netip.MustParseAddr("127.0.0.21"), ""}, {"googletv", netip.MustParseAddr("127.0.0.22"), "Stue[2J"}}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("%+v, %v", got, err)
	}

	// An answer from outside the private network is dropped, whatever it says.
	f.Allow = func(netip.Addr) bool { return false }
	if got, err := f.Find(t.Context()); err != nil || len(got) != 0 {
		t.Errorf("%+v, %v", got, err)
	}
	f.Links = func() ([]Link, error) { return nil, nil }
	if _, err := f.Find(t.Context()); err == nil {
		t.Error("no network, and no error")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	f.Links, f.Time = onLoopback, time.Minute
	f.Find(ctx) // comes back at once, or the test times out
}

func TestNamesThatNeverEnd(t *testing.T) {
	head := []byte{0, 0, 0x84, 0, 0, 0, 0, 1, 0, 0, 0, 0}
	for _, tail := range [][]byte{{0xc0, 12}, {0xc0, 14, 0xc0, 12}, {1, 'a', 0xc0, 12}, {0xc0}, {63, 'a'}, {0x80, 0}} {
		if _, err := offers(append(slices.Clone(head), tail...), service); err == nil {
			t.Errorf("%x was taken", tail)
		}
	}
}

func FuzzOffers(f *testing.F) {
	f.Add(answer("Stue"))
	f.Fuzz(func(t *testing.T, packet []byte) { offers(packet, service) })
}

func FuzzAnswersSearch(f *testing.F) {
	f.Add([]byte(lgAnswer))
	f.Fuzz(func(t *testing.T, packet []byte) { answersSearch(packet, "urn:lge-com:service:webos-second-screen:1") })
}
