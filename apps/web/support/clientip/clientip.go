// Package clientip groups client addresses for the rate limits of a public
// server.
package clientip

import "net/netip"

// Network is what a per-address limit counts per: an IPv4 address, or the
// /64 of an IPv6 one, which a single client holds whole.
func Network(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil || addr.Is4() || addr.Is4In6() {
		return ip
	}
	prefix, _ := addr.Prefix(64)
	return prefix.String()
}
