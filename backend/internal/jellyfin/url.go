package jellyfin

import (
	"errors"
	"net/netip"
	"net/url"
	"strings"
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

func AllowsCredentials(raw string) bool {
	return CheckCredentialURL(raw) == nil
}

func isPrivateHost(rawHost string) bool {
	rawHost = strings.ToLower(strings.TrimSpace(rawHost))
	if rawHost == "" {
		return false
	}
	if addr, err := netip.ParseAddr(rawHost); err == nil {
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
