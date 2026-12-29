// Package private is the only way out of the program: every connection goes to an address on a private network, straight,
// without proxy, without looking up names and without following anybody elsewhere.
package private

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"syscall"
	"time"

	"github.com/mathias7799/barbox-tv/internal/tv"
)

// Address says whether an address may be spoken to: a home or company network, or one made up without a router. Not this
// computer itself, and not the internet.
func Address(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsPrivate() || a.IsLinkLocalUnicast()
}

// Dialer connects to private addresses only. Allow is Address; the tests let in loopback instead.
type Dialer struct {
	Allow   func(netip.Addr) bool
	Timeout time.Duration
}

func New() Dialer { return Dialer{Allow: Address, Timeout: 5 * time.Second} }

func (d Dialer) Dial(ctx context.Context, address netip.Addr, port int) (net.Conn, error) {
	return d.dial(ctx, "tcp", netip.AddrPortFrom(address, uint16(port)).String())
}

func (d Dialer) dial(ctx context.Context, network, address string) (net.Conn, error) {
	// An address, never a name: a name can be made to point anywhere.
	if at, err := netip.ParseAddrPort(address); err != nil || !d.Allow(at.Addr()) {
		return nil, fmt.Errorf("%w: %s", tv.ErrNotPrivate, address)
	}
	dialer := net.Dialer{Timeout: d.Timeout, Control: func(_, real string, _ syscall.RawConn) error {
		// Asked once more about the address the system really uses.
		if at, err := netip.ParseAddrPort(real); err != nil || !d.Allow(at.Addr()) {
			return fmt.Errorf("%w: %s", tv.ErrNotPrivate, real)
		}
		return nil
	}}
	conn, err := dialer.DialContext(ctx, network, address)
	if err != nil && !errors.Is(err, tv.ErrNotPrivate) {
		return nil, fmt.Errorf("%w: %w", tv.ErrUnreachable, err)
	}
	return conn, err
}

// HTTP is a client for one connection to a TV. A redirect is an answer like any other, and never followed.
func (d Dialer) HTTP(certificate *tls.Config) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                  nil,
			DialContext:            d.dial,
			TLSClientConfig:        certificate,
			TLSHandshakeTimeout:    d.Timeout,
			ResponseHeaderTimeout:  d.Timeout,
			MaxResponseHeaderBytes: 16 << 10,
			DisableKeepAlives:      true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// TLS is for a TV's home-made certificate: nobody has signed it, so what counts is that it is the same as last time. With
// want empty (at pairing) any is accepted. The one that was seen is written to seen when that is not nil.
func TLS(want string, seen *string) *tls.Config {
	return &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, // VerifyConnection below takes its place, and is always called
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 {
				return tv.ErrCertificate
			}
			got := Fingerprint(state.PeerCertificates[0].Raw)
			if seen != nil {
				*seen = got
			}
			if want != "" && got != want {
				return tv.ErrCertificate
			}
			return nil
		},
	}
}

func Fingerprint(certificate []byte) string {
	sum := sha256.Sum256(certificate)
	return hex.EncodeToString(sum[:])
}
