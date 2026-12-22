package dns

import (
	"errors"
	"fmt"
	"github.com/johanatandromeda/loopia-dns-updater/pkg/config"
	"github.com/johanatandromeda/loopia-dns-updater/pkg/net"
	"github.com/jonlil/loopia-go"
	"log/slog"
	gonet "net"
	"net/http"
	"net/netip"
	"slices"
	"time"
)

// Loopia allows at most 60 API calls per minute, see
// https://support.loopia.com/wiki/loopia-api-before-you-begin/
// One call per second keeps every run below that limit.
// This is a variable so that the tests can run without the wait.
var loopiaCallInterval = time.Second

// loopia-go reports a rejected request in status, not in err.
const loopiaSuccess = "success"

// UpdateRecords returns an error if any record update failed.
func UpdateRecords(conf config.Config, addresses map[string]net.Address, dry bool) error {
	client, err := loopia.New(conf.Loopia.Username, conf.Loopia.Password)
	if err != nil {
		return err
	}
	// loopia-go uses http.DefaultTransport, which does not limit the wait for an
	// answer. A server that accepts the connection but never answers would block
	// the run forever.
	http.DefaultTransport.(*http.Transport).ResponseHeaderTimeout = 30 * time.Second

	failed := false
	for _, domain := range conf.Domains {
		slog.Info(fmt.Sprintf("Processing domain %s", domain.Name))
		time.Sleep(loopiaCallInterval)
		subdomains, err := client.GetSubdomains(domain.Name)
		if err != nil {
			return err
		}
		for _, subdomain := range subdomains {
			fqdn := subdomain.Name + "." + domain.Name
			ifNames := map[string]string{
				"A":    interfaceFor(domain, "A", fqdn),
				"AAAA": interfaceFor(domain, "AAAA", fqdn),
			}
			// Skip unmanaged names here because each GetZoneRecords call counts
			// towards the rate limit.
			if ifNames["A"] == "" && ifNames["AAAA"] == "" {
				slog.Debug(fmt.Sprintf("Skipping %s", fqdn))
				continue
			}
			time.Sleep(loopiaCallInterval)
			records, err := client.GetZoneRecords(domain.Name, subdomain.Name)
			if err != nil {
				return err
			}
			for _, record := range records {
				ifName := ifNames[record.Type]
				if ifName == "" {
					continue
				}
				if err := updateIfNeeded(client, addresses[ifName], record, domain.Name, subdomain.Name, dry); err != nil {
					slog.Error(fmt.Sprintf("Update from %s failed for %s of type %s: %s", ifName, fqdn, record.Type, err))
					failed = true
				}
			}
		}
	}
	if failed {
		return errors.New("one or more DNS updates failed")
	}
	return nil
}

// interfaceFor returns the name of the interface that a record gets its address
// from, or "" if the record is not managed.
func interfaceFor(domain config.Domain, recordType string, fqdn string) string {
	unknown := ""
	for _, iface := range domain.Interfaces {
		match, matchUnknown := iface.Match4, iface.MatchUnknown4
		if recordType == "AAAA" {
			match, matchUnknown = iface.Match6, iface.MatchUnknown6
		}
		if slices.Contains(match, fqdn) {
			return iface.IfName
		}
		if matchUnknown {
			unknown = iface.IfName
		}
	}
	if slices.Contains(domain.Ignore, fqdn) {
		return ""
	}
	return unknown
}

func updateIfNeeded(client *loopia.API, address net.Address, record loopia.Record, domain string, subdomain string, dry bool) error {
	newIp, err := newValue(record, address)
	if err != nil {
		return err
	}
	fqdn := subdomain + "." + domain
	if newIp == record.Value {
		slog.Debug(fmt.Sprintf("No update required for %s of type %s", fqdn, record.Type))
		return nil
	}
	if dry {
		slog.Info(fmt.Sprintf("Dry run: Would update %s to %s for %s of type %s", record.Value, newIp, fqdn, record.Type))
		return nil
	}
	slog.Info(fmt.Sprintf("Updating %s to %s for %s of type %s", record.Value, newIp, fqdn, record.Type))
	record.Value = newIp
	time.Sleep(loopiaCallInterval)
	status, err := client.UpdateZoneRecord(domain, subdomain, record)
	if err == nil && status.Status != loopiaSuccess {
		err = fmt.Errorf("Loopia answered %s", status.Cause)
	}
	return err
}

// newValue replaces the whole address of an A record, but only the prefix of an
// AAAA record. The rest of an IPv6 address belongs to the host that the record
// points to, which can be a different host than this one.
func newValue(record loopia.Record, address net.Address) (string, error) {
	if record.Type == "A" {
		if !address.Ipv4.IsValid() {
			return "", errors.New("no public IPv4 address")
		}
		return address.Ipv4.Addr().String(), nil
	}
	if !address.Ipv6.IsValid() {
		return "", errors.New("no public IPv6 address")
	}
	current, err := netip.ParseAddr(record.Value)
	if err != nil {
		return "", err
	}
	ip, network := current.As16(), address.Ipv6.Addr().As16()
	mask := gonet.CIDRMask(address.Ipv6.Bits(), 128)
	for i := range ip {
		ip[i] = network[i]&mask[i] | ip[i]&^mask[i]
	}
	return netip.AddrFrom16(ip).String(), nil
}
