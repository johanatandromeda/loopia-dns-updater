package net

import (
	"fmt"
	"github.com/johanatandromeda/loopia-dns-updater/pkg/config"
	"log/slog"
	"net"
	"os"
	"strings"
)

// Carrier-grade NAT range (RFC 6598). Not reachable from the internet,
// but not covered by IsPrivate.
var cgnat = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

type Address struct {
	Ipv4 net.Addr
	Ipv6 net.Addr
}

func GetGlobalAddresses(config config.Config) (map[string]Address, error) {

	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}

	ifInConf := map[string]struct{}{}

	for _, domain := range config.Domains {
		for _, iface := range domain.Interfaces {
			ifInConf[iface.IfName] = struct{}{}
		}
	}

	addresses := make(map[string]Address)
	shortLived := shortLivedIpv6()

	for _, i := range ifaces {
		slog.Debug("Found interface " + i.Name)
		if _, ok := ifInConf[i.Name]; ok {
			addrs, err := i.Addrs()
			if err != nil {
				return nil, err
			}
			for _, addr := range addrs {
				ip, _, err := net.ParseCIDR(addr.String())
				if err != nil {
					return nil, err
				}
				slog.Debug(fmt.Sprintf("Found address %s", ip))
				if cgnat.Contains(ip) {
					slog.Warn(fmt.Sprintf("Skipping carrier-grade NAT address %s on %s", ip, i.Name))
					continue
				}
				if ip.IsGlobalUnicast() && !ip.IsPrivate() {
					if strings.Contains(ip.String(), ":") {
						a := getAddressEntry(i.Name, addresses)
						// After a prefix change, the address with the old prefix stays on the
						// interface as deprecated. Use it only if there is no other address.
						if a.Ipv6 != nil && shortLived[ip.String()] {
							slog.Debug(fmt.Sprintf("Skipping deprecated or temporary IPv6 address %s for %s", addr, i.Name))
							continue
						}
						slog.Debug(fmt.Sprintf("Adding global IPv6 address %s for %s", addr, i.Name))
						a.Ipv6 = addr
						addresses[i.Name] = a
					} else if strings.Contains(ip.String(), ".") {
						slog.Debug(fmt.Sprintf("Adding global IPv4 address %s for %s", addr, i.Name))
						a := getAddressEntry(i.Name, addresses)
						a.Ipv4 = addr
						addresses[i.Name] = a
					}
				}
			}
		}
	}

	// Sanity check
	for ifName, addr := range addresses {
		if addr.Ipv6 == nil && addr.Ipv4 == nil {
			return nil, fmt.Errorf("No global IPv4 or IPv6 address found for interface %s", ifName)
		}
	}

	return addresses, nil
}

func getAddressEntry(name string, addresses map[string]Address) Address {
	if addr, ok := addresses[name]; ok {
		return addr
	} else {
		addr = Address{}
		return addr
	}
}

// shortLivedIpv6 returns the deprecated and temporary IPv6 addresses. It reads
// them from /proc because net.Interface.Addrs does not return address flags.
// That file exists only on Linux, so the result is empty on other systems.
func shortLivedIpv6() map[string]bool {
	const temporary, deprecated = 0x01, 0x20 // From linux/if_addr.h

	shortLived := make(map[string]bool)
	data, _ := os.ReadFile("/proc/net/if_inet6")
	for line := range strings.Lines(string(data)) {
		var ip net.IP
		var index, prefixLen, scope, flags int
		if _, err := fmt.Sscanf(line, "%x %x %x %x %x", &ip, &index, &prefixLen, &scope, &flags); err != nil {
			slog.Warn(fmt.Sprintf("Can't parse if_inet6 line '%s': %s", line, err))
			continue
		}
		if flags&(temporary|deprecated) != 0 {
			shortLived[ip.String()] = true
		}
	}
	return shortLived
}
