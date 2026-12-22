package net

import (
	"fmt"
	"github.com/johanatandromeda/loopia-dns-updater/pkg/config"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"strings"
)

// Carrier-grade NAT range (RFC 6598). Not reachable from the internet,
// but not covered by IsPrivate.
var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// Address holds the public addresses of an interface. IsValid returns false for
// an address that the interface does not have.
type Address struct {
	Ipv4 netip.Prefix
	Ipv6 netip.Prefix
}

func GetGlobalAddresses(conf config.Config) (map[string]Address, error) {
	// The file exists only on Linux. On other systems all addresses are treated
	// as equal.
	ifInet6, _ := os.ReadFile("/proc/net/if_inet6")
	shortLived := shortLivedIpv6(string(ifInet6))

	addresses := make(map[string]Address)
	for _, domain := range conf.Domains {
		for _, ifaceConf := range domain.Interfaces {
			iface, err := net.InterfaceByName(ifaceConf.IfName)
			if err != nil {
				return nil, fmt.Errorf("Can't find interface %s: %w", ifaceConf.IfName, err)
			}
			addrs, err := iface.Addrs()
			if err != nil {
				return nil, fmt.Errorf("Can't read addresses of interface %s: %w", iface.Name, err)
			}
			address, err := publicAddress(iface.Name, addrs, shortLived)
			if err != nil {
				return nil, err
			}
			addresses[iface.Name] = address
		}
	}
	return addresses, nil
}

func publicAddress(ifName string, addrs []net.Addr, shortLived map[netip.Addr]bool) (Address, error) {
	var address Address
	for _, addr := range addrs {
		prefix, err := netip.ParsePrefix(addr.String())
		if err != nil {
			return address, err
		}
		ip := prefix.Addr()
		switch {
		case cgnat.Contains(ip):
			slog.Warn(fmt.Sprintf("Skipping carrier-grade NAT address %s on %s", ip, ifName))
		case !ip.IsGlobalUnicast() || ip.IsPrivate():
			slog.Debug(fmt.Sprintf("Skipping non-public address %s on %s", ip, ifName))
		case ip.Is4():
			address.Ipv4 = prefix
		// After a prefix change, the address with the old prefix stays on the
		// interface as deprecated. Use it only if there is no other address.
		case address.Ipv6.IsValid() && shortLived[ip]:
			slog.Debug(fmt.Sprintf("Skipping deprecated or temporary address %s on %s", ip, ifName))
		default:
			address.Ipv6 = prefix
		}
	}
	slog.Debug(fmt.Sprintf("Using %v for %s", address, ifName))
	return address, nil
}

// shortLivedIpv6 returns the deprecated and temporary addresses in the content of
// /proc/net/if_inet6. net.Interface.Addrs does not return these flags.
func shortLivedIpv6(ifInet6 string) map[netip.Addr]bool {
	const temporary, deprecated = 0x01, 0x20 // From linux/if_addr.h

	shortLived := make(map[netip.Addr]bool)
	for line := range strings.Lines(ifInet6) {
		var ip []byte
		var index, prefixLen, scope, flags int
		if _, err := fmt.Sscanf(line, "%x %x %x %x %x", &ip, &index, &prefixLen, &scope, &flags); err != nil {
			slog.Warn(fmt.Sprintf("Can't parse if_inet6 line '%s': %s", line, err))
			continue
		}
		if addr, ok := netip.AddrFromSlice(ip); ok && flags&(temporary|deprecated) != 0 {
			shortLived[addr] = true
		}
	}
	return shortLived
}
