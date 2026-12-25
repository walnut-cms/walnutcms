// Package netguard provides shared SSRF protections for outbound HTTP
// (webhooks, importers, and similar fetches). Callers choose a Policy for
// scheme/port rules; IP classification is shared.
package netguard

import (
	"net"
)

var blockedIPv6Networks = mustNetworks(
	"100::/64",       // discard-only
	"2001:2::/48",    // benchmarking
	"2001:db8::/32",  // documentation
	"2001:10::/28",   // deprecated ORCHID
	"2001:20::/28",   // ORCHIDv2
	"64:ff9b:1::/48", // local-use translation
)

// IsPublicIP reports whether ip is safe for untrusted outbound connections.
// Loopback, private, link-local, multicast, unspecified, documentation,
// benchmarking, CGNAT, metadata-adjacent, and similar ranges are rejected.
func IsPublicIP(ip net.IP) bool {
	if ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() ||
		ip.IsMulticast() || ip.IsInterfaceLocalMulticast() ||
		ip.IsLinkLocalMulticast() || ip.IsLinkLocalUnicast() {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		first, second := v4[0], v4[1]
		if first == 0 || first == 127 || first >= 224 ||
			(first == 100 && second >= 64 && second <= 127) ||
			(first == 192 && second == 0 && v4[2] == 0) ||
			(first == 192 && second == 0 && v4[2] == 2) ||
			(first == 198 && (second == 18 || second == 19)) ||
			(first == 198 && second == 51 && v4[2] == 100) ||
			(first == 203 && second == 0 && v4[2] == 113) {
			return false
		}
	} else {
		for _, network := range blockedIPv6Networks {
			if network.Contains(ip) {
				return false
			}
		}
	}
	return ip.IsGlobalUnicast()
}

func mustNetworks(values ...string) []*net.IPNet {
	result := make([]*net.IPNet, 0, len(values))
	for _, value := range values {
		_, network, err := net.ParseCIDR(value)
		if err != nil {
			panic(err)
		}
		result = append(result, network)
	}
	return result
}
