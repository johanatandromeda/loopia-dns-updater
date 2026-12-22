package dns

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	gonet "net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/johanatandromeda/loopia-dns-updater/pkg/config"
	"github.com/johanatandromeda/loopia-dns-updater/pkg/net"
	"github.com/jonlil/loopia-go"
)

var wan = net.Address{
	Ipv4: netip.MustParsePrefix("192.0.2.1/24"),
	Ipv6: netip.MustParsePrefix("2001:db8:1::1/64"),
}

func TestInterfaceFor(t *testing.T) {
	domain := config.Domain{
		Ignore: []string{"ignored.example.com", "both.example.com"},
		Interfaces: []config.Interface{
			{IfName: "wan", MatchUnknown4: true, Match4: []string{"both.example.com"}},
			{IfName: "dmz", MatchUnknown6: true, Match4: []string{"both.example.com"}, Match6: []string{"both.example.com"}},
			{IfName: "lan", Match6: []string{"host.example.com"}},
		},
	}
	tests := []struct{ name, recordType, fqdn, want string }{
		{"first of two listed", "A", "both.example.com", "wan"},
		{"listed for AAAA", "AAAA", "both.example.com", "dmz"},
		{"listed before unknown", "AAAA", "host.example.com", "lan"},
		{"unknown A", "A", "host.example.com", "wan"},
		{"unknown AAAA", "AAAA", "other.example.com", "dmz"},
		{"ignored", "A", "ignored.example.com", ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := interfaceFor(domain, test.recordType, test.fqdn); got != test.want {
				t.Errorf("Expected %q, got %q", test.want, got)
			}
		})
	}
}

func TestNewValue(t *testing.T) {
	ipv6 := func(prefix string) net.Address { return net.Address{Ipv6: netip.MustParsePrefix(prefix)} }
	tests := []struct {
		name, recordType, current string
		address                   net.Address
		want                      string
		wantErr                   bool
	}{
		{"A", "A", "198.51.100.1", wan, "192.0.2.1", false},
		{"AAAA keeps the host part", "AAAA", "2001:db8:ffff::be24:11ff:fe00:1", wan, "2001:db8:1:0:be24:11ff:fe00:1", false},
		{"prefix within a byte", "AAAA", "2001:db8:ffff:ffff::5", ipv6("2001:db8:1:20::1/60"), "2001:db8:1:2f::5", false},
		{"whole address", "AAAA", "2001:db8:ffff::5", ipv6("2001:db8:1::1/128"), "2001:db8:1::1", false},
		{"no IPv4 address", "A", "198.51.100.1", net.Address{}, "", true},
		{"no IPv6 address", "AAAA", "2001:db8:ffff::5", net.Address{}, "", true},
		{"invalid AAAA record", "AAAA", "invalid", wan, "", true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := newValue(loopia.Record{Type: test.recordType, Value: test.current}, test.address)
			if got != test.want || (err != nil) != test.wantErr {
				t.Errorf("Expected %q and error %t, got %q and %v", test.want, test.wantErr, got, err)
			}
		})
	}
}

func TestUpdateRecords(t *testing.T) {
	loopiaCallInterval = 0
	conf := config.Config{Domains: []config.Domain{{
		Name: "example.com",
		Interfaces: []config.Interface{
			{IfName: "wan", Match4: []string{"www.example.com", "done.example.com"}, Match6: []string{"www.example.com"}},
			{IfName: "wan2", Match4: []string{"@.example.com"}},
		},
	}}}
	zone := map[string][]string{
		"@":     {"A 198.51.100.1"},
		"www":   {"A 198.51.100.1", "AAAA 2001:db8:ffff::5", "AAAA 2001:db8:ffff::6", "TXT text"},
		"done":  {"A 192.0.2.1"},
		"other": {"A 198.51.100.1"},
	}
	reads := []string{"getSubdomains", "getZoneRecords @", "getZoneRecords done", "getZoneRecords www"}
	updates := []string{
		"updateZoneRecord www 192.0.2.1",
		"updateZoneRecord www 2001:db8:1::5",
		"updateZoneRecord www 2001:db8:1::6",
	}
	apexUpdate := "updateZoneRecord @ 192.0.2.2"
	both := map[string]net.Address{"wan": wan, "wan2": {Ipv4: netip.MustParsePrefix("192.0.2.2/24")}}

	tests := []struct {
		name      string
		addresses map[string]net.Address
		answer    string
		dry       bool
		want      []string
		wantErr   bool
	}{
		{"all updated", both, "OK", false, slices.Concat(reads, updates, []string{apexUpdate}), false},
		{"dry run", both, "OK", true, reads, false},
		{"rejected", both, "RATE_LIMITED", false, slices.Concat(reads, updates, []string{apexUpdate}), true},
		{"one address missing", map[string]net.Address{"wan": wan}, "OK", false, slices.Concat(reads, updates), true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			calls := fakeLoopia(t, zone, test.answer)
			err := UpdateRecords(conf, test.addresses, test.dry)
			if (err != nil) != test.wantErr {
				t.Errorf("Expected error %t, got %v", test.wantErr, err)
			}
			slices.Sort(*calls)
			slices.Sort(test.want)
			if !slices.Equal(*calls, test.want) {
				t.Errorf("Expected calls:\n%s\ngot:\n%s", strings.Join(test.want, "\n"), strings.Join(*calls, "\n"))
			}
		})
	}
}

// fakeLoopia sends all API calls to a local server and records them. It replaces
// http.DefaultTransport because loopia-go has a fixed URL.
func fakeLoopia(t *testing.T, zone map[string][]string, answer string) *[]string {
	var calls []string
	method := regexp.MustCompile(`<methodName>(\w+)</methodName>`)
	text := regexp.MustCompile(`<string>([^<]*)</string>`)

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		name := method.FindStringSubmatch(string(body))[1]
		var args []string
		for _, match := range text.FindAllStringSubmatch(string(body), -1) {
			args = append(args, match[1])
		}
		// The first arguments are username, password, domain and subdomain.
		var values string
		switch name {
		case "getSubdomains":
			calls = append(calls, name)
			for subdomain := range zone {
				values += "<value><string>" + subdomain + "</string></value>"
			}
		case "getZoneRecords":
			calls = append(calls, name+" "+args[3])
			for _, record := range zone[args[3]] {
				recordType, value, _ := strings.Cut(record, " ")
				values += "<value><struct>" +
					"<member><name>type</name><value><string>" + recordType + "</string></value></member>" +
					"<member><name>rdata</name><value><string>" + value + "</string></value></member>" +
					"</struct></value>"
			}
		case "updateZoneRecord":
			calls = append(calls, name+" "+args[3]+" "+args[len(args)-1])
		}
		result := "<array><data>" + values + "</data></array>"
		if name == "updateZoneRecord" {
			result = "<string>" + answer + "</string>"
		}
		fmt.Fprintf(w, `<?xml version="1.0"?><methodResponse><params><param><value>%s</value></param></params></methodResponse>`, result)
	}))

	original := http.DefaultTransport
	http.DefaultTransport = &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (gonet.Conn, error) {
			return new(gonet.Dialer).DialContext(ctx, network, server.Listener.Addr().String())
		},
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}
	t.Cleanup(func() {
		http.DefaultTransport = original
		server.Close()
	})
	return &calls
}
