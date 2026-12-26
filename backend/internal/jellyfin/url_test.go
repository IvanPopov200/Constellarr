package jellyfin

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"
)

func TestCheckCredentialURL(t *testing.T) {
	allowed := []string{
		"https://jellyfin.example.com",
		"HTTPS://JELLYFIN.EXAMPLE.COM:8920/jellyfin",
		"https://8.8.8.8:8920",
		"https://[2001:db8::1]:8920",
		"http://127.0.0.1:8096",
		"http://127.255.255.254:8096",
		"http://10.0.0.1:8096",
		"http://10.255.255.254:8096",
		"http://172.16.0.1:8096",
		"http://172.31.255.254:8096",
		"http://192.168.0.1:8096",
		"http://192.168.255.254:8096",
		"http://100.64.0.1:8096",
		"http://100.127.255.254:8096",
		"http://[::1]:8096",
		"http://[fc00::1]:8096",
		"http://[fd12:3456:789a::1]:8096",
		"http://[fe80::1]:8096",
		"http://[febf::1]:8096",
		"http://[fe80::1%25eth0]:8096",
		"http://[::ffff:127.0.0.1]:8096",
		"http://[::ffff:10.0.0.5]:8096",
		"http://[::ffff:172.16.5.4]:8096",
		"http://[::ffff:192.168.1.50]:8096",
		"http://[::ffff:100.64.0.5]:8096",
		"http://[::ffff:c0a8:0132]:8096",
		"http://localhost:8096",
		"http://LOCALHOST.:8096",
		"http://sub.localhost:8096",
		"http://jellyfin.local:8096",
		"http://JELLYFIN.LOCAL.:8096",
		"http://media.home.local:8096",
		"http://jellyfin.tail1234.ts.net:8096",
		"http://JELLYFIN.TAIL1234.TS.NET.:8096",
		"http://jellyfin:8096",
		"http://media-box:8096",
		"http://jellyfin_server:8096",
		"http://nas:8096/jellyfin",
	}
	for _, raw := range allowed {
		if err := CheckCredentialURL(raw); err != nil {
			t.Errorf("CheckCredentialURL(%q) = %v, want nil", raw, err)
		}
	}

	cleartext := []string{
		"http://jellyfin.example.com",
		"http://jellyfin.example.com:8096",
		"HTTP://JELLYFIN.EXAMPLE.COM:8096",
		"http://8.8.8.8:8096",
		"http://1.1.1.1:8096",
		"http://0.0.0.0:8096",
		"http://169.254.169.254:8096",
		"http://172.15.255.255:8096",
		"http://172.32.0.1:8096",
		"http://100.63.255.255:8096",
		"http://100.128.0.1:8096",
		"http://192.167.1.1:8096",
		"http://[2001:db8::1]:8096",
		"http://[::]:8096",
		"http://[fe00::1]:8096",
		"http://[fec0::1]:8096",
		"http://[fbff::1]:8096",
		"http://[2001:db8::1%25eth0]:8096",
		"http://[::ffff:8.8.8.8]:8096",
		"http://[::ffff:172.32.0.1]:8096",
		"http://[::ffff:100.128.0.1]:8096",
		"http://[::ffff:0808:0808]:8096",
		"http://localhost.example.com:8096",
		"http://jellyfin.local.example.com:8096",
		"http://jellyfin.ts.net.example.com:8096",
		"http://ts.net:8096",
		"http://evilts.net:8096",
		"http://.local:8096",
		"http://.ts.net:8096",
		"http://a..local:8096",
		"http://jellyfin.:8096",
		"http://127.0.0.1.:8096",
		"http://134744072:8096",
		"http://0x08080808:8096",
		"http://010020030040:8096",
		"http://127.1:8096",
		"http://010.010.010.010:8096",
	}
	for _, raw := range cleartext {
		err := CheckCredentialURL(raw)
		if !errors.Is(err, ErrCleartext) {
			t.Errorf("CheckCredentialURL(%q) = %v, want ErrCleartext", raw, err)
		}
	}

	unusable := []string{
		"",
		"   ",
		"not-a-url",
		"://missing-scheme",
		"http://",
		"http://:8096",
		"ftp://127.0.0.1:8096",
		"javascript:alert(1)",
	}
	for _, raw := range unusable {
		err := CheckCredentialURL(raw)
		if err == nil || errors.Is(err, ErrCleartext) {
			t.Errorf("CheckCredentialURL(%q) = %v, want non-cleartext error", raw, err)
		}
	}
}

func TestTransportRefusesLocalHostnameResolvingToPublicIP(t *testing.T) {
	cases := []struct {
		name string
		url  string
		ips  []netip.Addr
	}{
		{"single-label IPv4", "http://jellyfin:8096/System/Info", []netip.Addr{netip.MustParseAddr("203.0.113.10")}},
		{"single-label IPv4-mapped IPv6", "http://jellyfin:8096/System/Info", []netip.Addr{netip.MustParseAddr("::ffff:203.0.113.10")}},
		{"dot-local public IPv6", "http://jellyfin.local:8096/System/Info", []netip.Addr{netip.MustParseAddr("2001:db8::10")}},
		{"tailscale suffix public IP", "http://jellyfin.tail1234.ts.net:8096/System/Info", []netip.Addr{netip.MustParseAddr("198.51.100.7")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var dialCalls atomic.Int32
			client := &http.Client{
				Transport: &Transport{
					Base: &http.Transport{},
					LookupIP: func(context.Context, string, string) ([]netip.Addr, error) {
						return tc.ips, nil
					},
					Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
						dialCalls.Add(1)
						return nil, errors.New("unexpected dial")
					},
				},
			}
			req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, tc.url, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", `MediaBrowser Token="secret-token"`)
			resp, err := client.Do(req)
			if resp != nil {
				resp.Body.Close()
			}
			if !errors.Is(err, ErrCleartext) {
				t.Fatalf("Do(%s) err = %v, want ErrCleartext", tc.url, err)
			}
			if got := dialCalls.Load(); got != 0 {
				t.Fatalf("public resolved IP must never be dialed, got %d dial(s)", got)
			}
		})
	}
}

func TestTransportDialsVerifiedPrivateIPsOnly(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	var dialed []string
	baseDialer := &net.Dialer{}
	client := &http.Client{
		Transport: &Transport{
			Base: &http.Transport{},
			LookupIP: func(context.Context, string, string) ([]netip.Addr, error) {
				// Return a public IP first and loopback second; only the verified private IP may be dialed.
				return []netip.Addr{netip.MustParseAddr("203.0.113.10"), netip.MustParseAddr("127.0.0.1")}, nil
			},
			Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
				dialed = append(dialed, addr)
				return baseDialer.DialContext(ctx, network, addr)
			},
		},
	}
	resp, err := client.Get("http://jellyfin:" + port + "/System/Info")
	if err != nil {
		t.Fatalf("GET private resolved single-label host: %v", err)
	}
	resp.Body.Close()
	if hits.Load() != 1 || len(dialed) != 1 || dialed[0] != "127.0.0.1:"+port {
		t.Fatalf("hits=%d dialed=%v, want 1 hit to 127.0.0.1:%s", hits.Load(), dialed, port)
	}
}

func TestCheckRedirectRefusesPublicHTTPAndDowngrades(t *testing.T) {
	var plainHits atomic.Int32
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		plainHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer plain.Close()

	// Private HTTP redirecting to a public HTTP host must fail with ErrCleartext.
	pubRedirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://jellyfin.example.com:8096/System/Info", http.StatusFound)
	}))
	defer pubRedirect.Close()
	client := NewClient(pubRedirect.Client(), nil)
	resp, err := client.Get(pubRedirect.URL + "/System/Info")
	if resp != nil {
		resp.Body.Close()
	}
	if !errors.Is(err, ErrCleartext) {
		t.Fatalf("redirect to public HTTP err = %v, want ErrCleartext", err)
	}

	// HTTPS redirecting to plain HTTP (even on loopback) must fail with ErrCleartext.
	downgrade := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL+"/System/Info", http.StatusFound)
	}))
	defer downgrade.Close()
	tlsClient := NewClient(downgrade.Client(), nil)
	resp, err = tlsClient.Get(downgrade.URL + "/System/Info")
	if resp != nil {
		resp.Body.Close()
	}
	if !errors.Is(err, ErrCleartext) {
		t.Fatalf("HTTPS downgrade redirect err = %v, want ErrCleartext", err)
	}
	if plainHits.Load() != 0 {
		t.Fatalf("downgraded plain HTTP server received %d request(s)", plainHits.Load())
	}
}

type stubRoundTripper func(*http.Request) (*http.Response, error)

func (f stubRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTransportRefusesCustomRoundTripperOnPlainHTTP(t *testing.T) {
	var hits atomic.Int32
	client := &http.Client{
		Transport: &Transport{
			Base: stubRoundTripper(func(*http.Request) (*http.Response, error) {
				hits.Add(1)
				return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
			}),
		},
	}
	for _, target := range []string{"http://127.0.0.1:8096/System/Info", "http://jellyfin:8096/System/Info"} {
		resp, err := client.Get(target)
		if resp != nil {
			resp.Body.Close()
		}
		if !errors.Is(err, ErrCleartext) {
			t.Fatalf("custom RoundTripper GET %s = %v; want ErrCleartext", target, err)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("custom RoundTripper received %d plain HTTP call(s), want 0", hits.Load())
	}
	resp, err := client.Get("https://jellyfin.example.com:8920/System/Info")
	if err != nil {
		t.Fatalf("custom RoundTripper HTTPS GET: %v", err)
	}
	resp.Body.Close()
	if hits.Load() != 1 {
		t.Fatalf("custom RoundTripper HTTPS hits = %d, want 1", hits.Load())
	}
}
