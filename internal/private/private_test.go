package private

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"github.com/mathias7799/barbox-tv/internal/tv"
)

func TestAddress(t *testing.T) {
	for address, want := range map[string]bool{
		"192.168.1.20": true, "10.0.0.5": true, "172.16.9.1": true, "169.254.3.4": true, "fd00::1": true, "fe80::1": true, "::ffff:192.168.1.2": true,
		"8.8.8.8": false, "172.32.0.1": false, "192.169.1.1": false, "127.0.0.1": false, "::1": false, "0.0.0.0": false, "255.255.255.255": false,
		"100.64.0.1": false, "224.0.0.251": false, "2001:db8::1": false, "::ffff:8.8.8.8": false,
	} {
		if got := Address(netip.MustParseAddr(address)); got != want {
			t.Errorf("%s: got %v", address, got)
		}
	}
	if Address(netip.Addr{}) {
		t.Error("no address at all was let through")
	}
}

func TestRefusesOutsideBeforeConnecting(t *testing.T) {
	d := New()
	for _, address := range []string{"8.8.8.8:80", "127.0.0.1:80", "example.com:80", "localhost:80"} {
		start := time.Now()
		if _, err := d.dial(context.Background(), "tcp", address); !errors.Is(err, tv.ErrNotPrivate) {
			t.Errorf("%s: %v", address, err)
		}
		if time.Since(start) > time.Second {
			t.Errorf("%s took time, so something was looked up or tried", address)
		}
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	followed := false
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed = true }))
	defer elsewhere.Close()
	from := httptest.NewServer(http.RedirectHandler(elsewhere.URL, http.StatusFound))
	defer from.Close()

	d := Dialer{Allow: netip.Addr.IsLoopback, Timeout: time.Second}
	res, err := d.HTTP(nil).Get(from.URL)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if followed || res.StatusCode != http.StatusFound {
		t.Errorf("followed %v, status %d", followed, res.StatusCode)
	}
}

func TestIgnoresProxySettings(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	if New().HTTP(nil).Transport.(*http.Transport).Proxy != nil {
		t.Error("the client takes a proxy")
	}
}
