package lan

import (
	"bufio"
	"bytes"
	"context"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mathias7799/barbox-tv/internal/private"
	"github.com/mathias7799/barbox-tv/internal/tv"
)

// Found is a TV that answered. Name is its own word for itself and may be empty.
type Found struct {
	Brand   string
	Address netip.Addr
	Name    string
}

// Kind is how one brand is found: by SSDP or by mDNS. A new brand is one more of them.
type Kind struct {
	Brand  string
	Target string // SSDP
	MDNS   string // a service, such as "_androidtvremote2._tcp.local"
}

// Finder asks and listens for a few seconds. The tests give it links and addresses of their own.
type Finder struct {
	Kinds      []Kind
	Links      func() ([]Link, error)
	Allow      func(netip.Addr) bool
	SSDP, MDNS netip.AddrPort
	Time       time.Duration
}

func NewFinder(kinds []Kind) Finder {
	return Finder{
		Kinds: kinds, Links: Links, Allow: private.Address,
		SSDP: netip.MustParseAddrPort("239.255.255.250:1900"), MDNS: netip.MustParseAddrPort("224.0.0.251:5353"),
		Time: 4 * time.Second,
	}
}

const maxFound = 100

// Find asks on every link. An error means that nothing could be asked at all.
func (f Finder) Find(ctx context.Context) ([]Found, error) {
	links, err := f.Links()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, f.Time)
	defer cancel()
	var (
		mu    sync.Mutex
		wait  sync.WaitGroup
		found []Found
		asked bool
		last  = errNoLink
	)
	for _, link := range links {
		wait.Go(func() {
			err := f.ask(ctx, link, func(hit Found) {
				mu.Lock()
				defer mu.Unlock()
				i := slices.IndexFunc(found, func(old Found) bool { return old.Brand == hit.Brand && old.Address == hit.Address })
				if i < 0 && len(found) < maxFound {
					found = append(found, hit)
				} else if i >= 0 && found[i].Name == "" {
					found[i].Name = hit.Name
				}
			})
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				last = err
			} else {
				asked = true
			}
		})
	}
	wait.Wait()
	if !asked {
		return nil, last
	}
	slices.SortFunc(found, func(a, b Found) int { return a.Address.Compare(b.Address) })
	return found, nil
}

func (f Finder) ask(ctx context.Context, link Link, hit func(Found)) error {
	conn, err := link.socket()
	if err != nil {
		return err
	}
	defer conn.Close()
	send := func() (err error) {
		for _, kind := range f.Kinds {
			if kind.Target != "" {
				_, err = conn.WriteToUDPAddrPort(search(kind.Target), f.SSDP)
			}
			if kind.MDNS != "" {
				_, err = conn.WriteToUDPAddrPort(question(kind.MDNS), f.MDNS)
			}
		}
		return err
	}
	if err := send(); err != nil {
		return err
	}
	// Asked again after a second: a packet to everybody is easily lost on Wi-Fi.
	again := time.AfterFunc(min(time.Second, f.Time/2), func() { send() })
	defer again.Stop()
	stop := context.AfterFunc(ctx, func() { conn.SetReadDeadline(time.Unix(1, 0)) })
	defer stop()

	packet := make([]byte, 9000)
	for {
		n, from, err := conn.ReadFromUDPAddrPort(packet)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			// Windows tells here that an earlier packet was not wanted. That is no reason to stop listening.
			if network, ok := err.(net.Error); ok && network.Timeout() {
				return nil
			}
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(10 * time.Millisecond):
			}
			continue
		}
		// Who answers is who is there. What an answer says about other addresses is not believed.
		address := from.Addr().Unmap()
		if f.Allow(address) {
			for _, h := range f.read(packet[:n]) {
				h.Address = address
				hit(h)
			}
		}
	}
}

func (f Finder) read(packet []byte) []Found {
	var found []Found
	for _, kind := range f.Kinds {
		if kind.Target != "" {
			if answersSearch(packet, kind.Target) {
				found = append(found, Found{Brand: kind.Brand})
			}
		}
		if kind.MDNS != "" {
			names, _ := offers(packet, kind.MDNS)
			for _, name := range names {
				found = append(found, Found{Brand: kind.Brand, Name: tv.Clean(name)})
			}
		}
	}
	return found
}

func search(target string) []byte {
	return []byte("M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: \"ssdp:discover\"\r\nMX: 2\r\nST: " + target + "\r\n\r\n")
}

// answersSearch reads the head of an SSDP answer. The page it points to is not fetched.
func answersSearch(packet []byte, target string) bool {
	res, err := http.ReadResponse(bufio.NewReader(bytes.NewReader(packet)), nil)
	if err != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode == http.StatusOK && strings.EqualFold(strings.TrimSpace(res.Header.Get("ST")), target)
}
