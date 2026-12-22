package main

import (
	"net/netip"
	"testing"

	"github.com/johanatandromeda/loopia-dns-updater/pkg/config"
	"github.com/johanatandromeda/loopia-dns-updater/pkg/net"
)

func TestCheckIfChanged(t *testing.T) {
	newConf := func() config.Config {
		return config.Config{Domains: []config.Domain{{Name: "example.com"}}}
	}
	newAddresses := func() map[string]net.Address {
		return map[string]net.Address{
			"wan": {Ipv4: netip.MustParsePrefix("192.0.2.1/24")},
			"lan": {Ipv6: netip.MustParsePrefix("2001:db8:1::1/64")},
		}
	}
	tests := []struct {
		name   string
		change func(addresses map[string]net.Address, conf *config.Config)
		want   bool
	}{
		{"nothing", func(map[string]net.Address, *config.Config) {}, false},
		{"hook", func(_ map[string]net.Address, conf *config.Config) { conf.ExecuteOnChange = "/bin/hook" }, false},
		{"login", func(_ map[string]net.Address, conf *config.Config) { conf.Loopia.Password = "secret" }, false},
		{"domain", func(_ map[string]net.Address, conf *config.Config) {
			conf.Domains[0].Ignore = []string{"a.example.com"}
		}, true},
		{"address", func(addresses map[string]net.Address, _ *config.Config) { addresses["wan"] = net.Address{} }, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dataDir := t.TempDir()
			writeIpState(calculateIpState(newAddresses(), newConf()), dataDir)

			addresses, conf := newAddresses(), newConf()
			test.change(addresses, &conf)
			got, err := checkIfChanged(calculateIpState(addresses, conf), dataDir)
			if err != nil {
				t.Fatal(err)
			}
			if got != test.want {
				t.Errorf("Expected changed %t, got %t", test.want, got)
			}
		})
	}
}

func TestCheckIfChangedFirstRun(t *testing.T) {
	changed, err := checkIfChanged("state", t.TempDir())
	if err != nil || !changed {
		t.Errorf("Expected a change on the first run, got %t and %v", changed, err)
	}
}
