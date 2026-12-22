package net

import (
	"net"
	"net/netip"
	"testing"
)

func TestShortLivedIpv6(t *testing.T) {
	const ifInet6 = `20010db8000100000000000000000001 02 40 00 80     eth0
20010db8000200000000000000000001 02 40 00 20     eth0
20010db8000300000000000000000001 02 40 00 01     eth0
not a valid line
`
	got := shortLivedIpv6(ifInet6)
	if len(got) != 2 || !got[netip.MustParseAddr("2001:db8:2::1")] || !got[netip.MustParseAddr("2001:db8:3::1")] {
		t.Errorf("Expected the deprecated and the temporary address, got %v", got)
	}
}

func TestPublicAddress(t *testing.T) {
	const current, deprecated = "2001:db8:1::1/64", "2001:db8:2::1/64"
	shortLived := map[netip.Addr]bool{netip.MustParsePrefix(deprecated).Addr(): true}

	tests := []struct {
		name       string
		addrs      []string
		ipv4, ipv6 string
	}{
		{"public addresses", []string{"8.8.4.4/24", current}, "8.8.4.4/24", current},
		{"private and link-local", []string{"192.168.1.1/24", "fd00::1/64", "fe80::1/64"}, "", ""},
		{"carrier-grade NAT", []string{"100.64.0.1/10"}, "", ""},
		{"deprecated first", []string{deprecated, current}, "", current},
		{"deprecated last", []string{current, deprecated}, "", current},
		{"only deprecated", []string{deprecated}, "", deprecated},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var addrs []net.Addr
			for _, addr := range test.addrs {
				ip, ipNet, err := net.ParseCIDR(addr)
				if err != nil {
					t.Fatal(err)
				}
				addrs = append(addrs, &net.IPNet{IP: ip, Mask: ipNet.Mask})
			}
			got, err := publicAddress("eth0", addrs, shortLived)
			if err != nil {
				t.Fatal(err)
			}
			if want := (Address{Ipv4: prefix(test.ipv4), Ipv6: prefix(test.ipv6)}); got != want {
				t.Errorf("Expected %v, got %v", want, got)
			}
		})
	}
}

func prefix(s string) netip.Prefix {
	if s == "" {
		return netip.Prefix{}
	}
	return netip.MustParsePrefix(s)
}
