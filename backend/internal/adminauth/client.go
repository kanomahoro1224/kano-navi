package adminauth

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// ErrTrustedProxies reports a malformed ADMIN_TRUSTED_PROXIES.
var ErrTrustedProxies = errors.New("ADMIN_TRUSTED_PROXIES must list IP addresses or CIDR ranges")

// ParseTrustedProxies reads ADMIN_TRUSTED_PROXIES: IP addresses and CIDR
// ranges separated by commas or whitespace. Only an empty or whitespace-only
// value trusts no proxy; any entry that is not an address or range, such as
// a host name, a port or a zone, is malformed.
func ParseTrustedProxies(value string) ([]netip.Prefix, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	fields := strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r' })
	if len(fields) == 0 {
		return nil, ErrTrustedProxies
	}
	prefixes := make([]netip.Prefix, 0, len(fields))
	for _, field := range fields {
		var prefix netip.Prefix
		if strings.Contains(field, "/") {
			parsed, err := netip.ParsePrefix(field)
			if err != nil {
				return nil, ErrTrustedProxies
			}
			prefix = parsed
		} else {
			addr, err := netip.ParseAddr(field)
			if err != nil || addr.Zone() != "" {
				return nil, ErrTrustedProxies
			}
			prefix = netip.PrefixFrom(addr, addr.BitLen())
		}
		// An IPv4-mapped range matches the IPv4 addresses it maps.
		if addr := prefix.Addr(); addr.Is4In6() && prefix.Bits() >= 96 {
			prefix = netip.PrefixFrom(addr.Unmap(), prefix.Bits()-96)
		}
		prefixes = append(prefixes, prefix.Masked())
	}
	return prefixes, nil
}

// clientKey is the failure-limit bucket of a request: its client's address,
// with an IPv6 client's whole /64, since one host commonly holds one. The
// client is the connection's peer, unless the peer is a trusted proxy: then
// it is the right-most X-Forwarded-For entry that is not a trusted proxy,
// the address the outermost trusted proxy saw. Entries left of it come from
// the client and are never read. Without trusted proxies, forwarded headers
// never count.
func (a *Auth) clientKey(r *http.Request) string {
	peer, ok := parseClientAddr(peerHost(r.RemoteAddr))
	if !ok {
		return remoteAddress(r)
	}
	client := peer
	if a.trustedProxy(peer) {
		entries := forwardedFor(r)
		for i := len(entries) - 1; i >= 0; i-- {
			addr, ok := parseClientAddr(entries[i])
			if !ok {
				// A proxy writes clean entries; anything else stops the walk
				// at the last trusted hop rather than at a client's choice.
				break
			}
			client = addr
			if !a.trustedProxy(addr) {
				break
			}
		}
	}
	if client.Is4() {
		return client.String()
	}
	return netip.PrefixFrom(client, 64).Masked().String()
}

func (a *Auth) trustedProxy(addr netip.Addr) bool {
	for _, prefix := range a.cfg.TrustedProxies {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// forwardedFor lists every X-Forwarded-For entry in order, across repeated
// headers.
func forwardedFor(r *http.Request) []string {
	var entries []string
	for _, value := range r.Header.Values("X-Forwarded-For") {
		for _, entry := range strings.Split(value, ",") {
			entries = append(entries, strings.TrimSpace(entry))
		}
	}
	return entries
}

func peerHost(remote string) string {
	remote = strings.TrimSpace(remote)
	if host, _, err := net.SplitHostPort(remote); err == nil {
		return host
	}
	return remote
}

// parseClientAddr reads an address as a peer or a proxy writes it: bare, in
// brackets, or with a port. IPv4-mapped addresses become IPv4, and zones are
// dropped.
func parseClientAddr(value string) (netip.Addr, bool) {
	value = strings.TrimSpace(value)
	addr, err := netip.ParseAddr(value)
	if err != nil {
		port, portErr := netip.ParseAddrPort(value)
		if portErr != nil {
			trimmed := strings.TrimSuffix(strings.TrimPrefix(value, "["), "]")
			if addr, err = netip.ParseAddr(trimmed); err != nil || trimmed == value {
				return netip.Addr{}, false
			}
		} else {
			addr = port.Addr()
		}
	}
	return addr.Unmap().WithZone(""), true
}
