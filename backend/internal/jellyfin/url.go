package jellyfin

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
)

const CleartextCode = "jellyfin_cleartext"

var ErrCleartext = errors.New("Jellyfin URL uses unencrypted HTTP on a public address; configure HTTPS in Settings → Connections")

var privatePrefixes = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"),
}

// CheckCredentialURL allows HTTPS anywhere and plain HTTP only on private addresses and single-label local hostnames.
func CheckCredentialURL(raw string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || parsed.Hostname() == "" {
		return errors.New("Jellyfin URL is not usable")
	}
	switch strings.ToLower(parsed.Scheme) {
	case "https":
		return nil
	case "http":
		if isPrivateHost(parsed.Hostname()) {
			return nil
		}
		return ErrCleartext
	default:
		return errors.New("Jellyfin URL is not usable")
	}
}

// Transport enforces CheckCredentialURL and private-IP dialing on plain HTTP Jellyfin requests.
type Transport struct {
	Base     http.RoundTripper
	LookupIP func(ctx context.Context, network, host string) ([]netip.Addr, error)
	Dial     func(ctx context.Context, network, addr string) (net.Conn, error)

	mu            sync.Mutex
	cachedBase    http.RoundTripper
	cachedPrivate *http.Transport
}

// NewClient copies base and enforces Jellyfin credential URL, private-IP dial, and redirect checks.
func NewClient(base *http.Client, checkRedirect func(*http.Request, []*http.Request) error) *http.Client {
	var client http.Client
	if base != nil {
		client = *base
	}
	client.Transport = &Transport{Base: client.Transport}
	client.CheckRedirect = CheckRedirect(checkRedirect)
	return &client
}

// CheckRedirect refuses redirects to public plain HTTP and HTTPS downgrades before delegating to next.
func CheckRedirect(next func(*http.Request, []*http.Request) error) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if err := CheckCredentialURL(req.URL.String()); err != nil {
			return err
		}
		if len(via) > 0 && strings.EqualFold(via[len(via)-1].URL.Scheme, "https") && !strings.EqualFold(req.URL.Scheme, "https") {
			return ErrCleartext
		}
		if next != nil {
			return next(req, via)
		}
		return nil
	}
}

func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := CheckCredentialURL(req.URL.String()); err != nil {
		return nil, err
	}
	base := t.Base
	if base == nil {
		base = http.DefaultTransport
	}
	if strings.EqualFold(req.URL.Scheme, "https") {
		return base.RoundTrip(req)
	}
	if tr, ok := base.(*http.Transport); ok {
		return t.privateTransport(tr).RoundTrip(req)
	}
	if err := t.verifyPrivateHost(req.Context(), req.URL.Hostname()); err != nil {
		return nil, err
	}
	return base.RoundTrip(req)
}

func (t *Transport) verifyPrivateHost(ctx context.Context, host string) error {
	if ip, err := netip.ParseAddr(host); err == nil {
		if !isPrivateAddr(ip) {
			return ErrCleartext
		}
		return nil
	}
	lookup := t.LookupIP
	if lookup == nil {
		lookup = net.DefaultResolver.LookupNetIP
	}
	ips, err := lookup(ctx, "ip", host)
	if err != nil {
		return err
	}
	if len(ips) == 0 {
		return ErrCleartext
	}
	// A custom RoundTripper dials on its own, so every resolved address must stay private.
	for _, ip := range ips {
		if !isPrivateAddr(ip) {
			return ErrCleartext
		}
	}
	return nil
}

func (t *Transport) privateTransport(base *http.Transport) *http.Transport {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cachedBase == base && t.cachedPrivate != nil {
		return t.cachedPrivate
	}
	dial := t.Dial
	if dial == nil {
		dial = base.DialContext
	}
	if dial == nil {
		dial = (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	}
	cloned := base.Clone()
	// Plain HTTP Jellyfin traffic must never route through an HTTP proxy that bypasses destination IP checks.
	cloned.Proxy = nil
	cloned.Dial = nil
	cloned.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return t.dialPrivate(ctx, network, addr, dial)
	}
	t.cachedBase = base
	t.cachedPrivate = cloned
	return cloned
}

func (t *Transport) dialPrivate(ctx context.Context, network, addr string, dial func(context.Context, string, string) (net.Conn, error)) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, ErrCleartext
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if !isPrivateAddr(ip) {
			return nil, ErrCleartext
		}
		return dial(ctx, network, addr)
	}
	lookup := t.LookupIP
	if lookup == nil {
		lookup = net.DefaultResolver.LookupNetIP
	}
	ipNet := "ip"
	switch network {
	case "tcp4":
		ipNet = "ip4"
	case "tcp6":
		ipNet = "ip6"
	}
	ips, err := lookup(ctx, ipNet, host)
	if err != nil {
		return nil, err
	}
	var allowed []netip.Addr
	for _, ip := range ips {
		if isPrivateAddr(ip) {
			allowed = append(allowed, ip)
		}
	}
	if len(allowed) == 0 {
		return nil, ErrCleartext
	}
	var lastErr error
	for _, ip := range allowed {
		conn, err := dial(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

func isPrivateAddr(addr netip.Addr) bool {
	// Zones only apply to link-local IPv6; clear before prefix matching and unmap IPv4-mapped IPv6.
	addr = addr.WithZone("")
	if addr.Is4In6() {
		addr = addr.Unmap()
	}
	for _, prefix := range privatePrefixes {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

func isPrivateHost(rawHost string) bool {
	rawHost = strings.ToLower(strings.TrimSpace(rawHost))
	if rawHost == "" {
		return false
	}
	if addr, err := netip.ParseAddr(rawHost); err == nil {
		return isPrivateAddr(addr)
	}
	if !strings.Contains(rawHost, ".") {
		return isSingleLabelHost(rawHost)
	}
	host := strings.TrimSuffix(rawHost, ".")
	if host == "localhost" {
		return true
	}
	return hasValidSuffix(host, ".local") || hasValidSuffix(host, ".ts.net") || hasValidSuffix(host, ".localhost")
}

// isSingleLabelHost allows local/Docker service names like "jellyfin" while rejecting integer/hex IP forms like 134744072 or 0x08080808.
func isSingleLabelHost(label string) bool {
	if !validLabel(label, true) {
		return false
	}
	hasLetter := false
	for i := 0; i < len(label); i++ {
		if label[i] >= 'a' && label[i] <= 'z' {
			hasLetter = true
			break
		}
	}
	if !hasLetter {
		return false
	}
	if strings.HasPrefix(label, "0x") && len(label) > 2 && isHex(label[2:]) {
		return false
	}
	return true
}

func hasValidSuffix(host, suffix string) bool {
	if !strings.HasSuffix(host, suffix) || len(host) <= len(suffix) {
		return false
	}
	prefix := host[:len(host)-len(suffix)]
	for _, label := range strings.Split(prefix, ".") {
		if !validLabel(label, false) {
			return false
		}
	}
	return true
}

func validLabel(label string, allowUnderscore bool) bool {
	if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
		return false
	}
	for i := 0; i < len(label); i++ {
		c := label[i]
		ok := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || (allowUnderscore && c == '_')
		if !ok {
			return false
		}
	}
	return true
}

func isHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}
