package icons

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestIsLocal(t *testing.T) {
	for address, want := range map[string]bool{
		"127.0.0.1": true, "::1": true, "0.0.0.0": true, "10.1.2.3": true, "172.16.0.9": true, "192.168.1.1": true,
		"169.254.169.254": true, "fe80::1%en0": true, "fd00::1": true, "100.100.1.1": true, "::ffff:127.0.0.1": true,
		"8.8.8.8": false, "172.32.0.1": false, "100.128.0.1": false, "2606:4700::1111": false,
	} {
		if got := isLocal(netip.MustParseAddr(address)); got != want {
			t.Errorf("isLocal(%s) = %v, want %v", address, got, want)
		}
	}
	for host, want := range map[string]bool{
		"localhost": true, "app.localhost": true, "printer.local": true, "LOCALHOST.": true, "example.com": false, "local": false, "": false,
	} {
		if got := localName(host); got != want {
			t.Errorf("localName(%q) = %v, want %v", host, got, want)
		}
	}
}

// TestPublicPagesGetNoLocalIcon checks that a page on the internet can't
// have Bench ask a server on this Mac, by its address, by a name, or
// through a redirect, and that a page on this Mac can.
func TestPublicPagesGetNoLocalIcon(t *testing.T) {
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		if r.URL.Path == "/away" {
			http.Redirect(w, r, "/icon.png", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte("icon"))
	}))
	defer srv.Close()
	client := NewClient()
	public := forPage(context.Background(), "https://8.8.8.8/")
	for _, address := range []string{srv.URL + "/icon.png", strings.Replace(srv.URL, "127.0.0.1", "localhost", 1) + "/icon.png"} {
		if _, err := Fetch(public, client, address); !errors.Is(err, errLocal) || asked != 0 {
			t.Errorf("Fetch(%s) for a public page: %v, asked %d times; want errLocal, and nothing asked", address, err, asked)
		}
	}
	// What the dialer has looked up counts, whatever the name.
	if err := refuseLocal(public, "tcp4", "127.0.0.1:80", nil); !errors.Is(err, errLocal) {
		t.Errorf("connecting to 127.0.0.1: %v, want errLocal", err)
	}
	if err := refuseLocal(public, "tcp4", "8.8.8.8:80", nil); err != nil {
		t.Errorf("connecting to 8.8.8.8: %v", err)
	}
	local := forPage(context.Background(), srv.URL+"/page")
	if got, err := Fetch(local, client, srv.URL+"/away"); err != nil || string(got) != "icon" {
		t.Errorf("Fetch for a local page = %q, %v", got, err)
	}
}

func TestFetchDataRefusesHugeTextUnread(t *testing.T) {
	if _, err := Fetch(context.Background(), nil, "data:image/png,"+strings.Repeat("%", 4*MaxBytes+1)); !errors.Is(err, ErrTooBig) {
		t.Errorf("Fetch of a huge data: address: %v, want ErrTooBig", err)
	}
}
