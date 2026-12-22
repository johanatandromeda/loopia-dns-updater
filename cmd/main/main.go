package main

import (
	"errors"
	"flag"
	"fmt"
	"github.com/johanatandromeda/loopia-dns-updater/pkg/config"
	"github.com/johanatandromeda/loopia-dns-updater/pkg/dns"
	"github.com/johanatandromeda/loopia-dns-updater/pkg/net"
	os_util "github.com/johanatandromeda/loopia-dns-updater/pkg/os-util"
	"log"
	"log/slog"
	"os"
	"path"
	"strings"
)

var version = ""

func main() {

	var programLevel = new(slog.LevelVar) // Info by default
	h := slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: programLevel})
	slog.SetDefault(slog.New(h))

	fmt.Printf("Starting loopia-ipv6-updater V %s\n", version)

	configFile := flag.String("c", "/etc/loopia-dns-updater.yaml", "Config file")
	dataDir := flag.String("s", "/var/lib/loopia-dns-updater", "Data directory")
	help := flag.Bool("h", false, "Show help")
	debug := flag.Bool("d", false, "Debug")
	quiet := flag.Bool("q", false, "Quiet")
	dry := flag.Bool("n", false, "Dry run")

	flag.Parse()

	if *help {
		flag.Usage()
		os.Exit(0)
	}

	if *debug {
		programLevel.Set(slog.LevelDebug)
	}

	if *quiet {
		programLevel.Set(slog.LevelWarn)
	}

	slog.Info("Using conf file " + *configFile)

	conf, err := config.ReadConfig(*configFile)
	if err != nil {
		log.Fatal(err)
	}

	addresses, err := net.GetGlobalAddresses(conf)
	if err != nil {
		log.Fatal(err)
	}

	ipState := calculateIpState(addresses, conf)
	changed, err := checkIfChanged(ipState, *dataDir)
	if err != nil {
		log.Fatal(err)
	}
	if changed {
		slog.Debug(conf.ExecuteOnChange)
		if strings.TrimSpace(conf.ExecuteOnChange) != "" {
			os_util.ExecuteCmd(conf.ExecuteOnChange, *dry)
		}
		if err := dns.UpdateRecords(conf, addresses, *dry); err != nil {
			// Exit before saving the IP state, so the next run retries.
			log.Fatal(err)
		}
	} else {
		slog.Info("Interfaces have not changed IP")
	}
	if !*dry {
		writeIpState(ipState, *dataDir)
	}
}

func checkIfChanged(newIps string, dataDir string) (bool, error) {
	if _, err := os.Stat(dataDir); errors.Is(err, os.ErrNotExist) {
		err := os.Mkdir(dataDir, 0o700)
		if err != nil {
			return false, err
		}
	}
	dataFile := path.Join(dataDir, "ifstate")
	_, exists := os.Stat(dataFile)
	if os.IsNotExist(exists) {
		slog.Debug("No previous run detected")
		return true, nil
	}
	oldIpsBytes, err := os.ReadFile(dataFile)
	if err != nil {
		_ = os.Remove(dataFile)
		slog.Warn(fmt.Sprintf("Old interface IP file %s corrupted. Deleteing it", dataFile))
		return true, nil
	}
	oldIps := string(oldIpsBytes)
	if oldIps != newIps {
		slog.Info(fmt.Sprintf("IP addresses or config have changed:\nOld:\n%s\nNew:\n%s", oldIps, newIps))
	}
	return oldIps != newIps, nil
}

func writeIpState(newIps string, dataDir string) {
	dataFile := path.Join(dataDir, "ifstate")
	_ = os.WriteFile(dataFile, []byte(newIps), 0o600)
}

// calculateIpState includes the domains so that a change to them is applied
// without an IP change. It leaves out the login and the hook because they do not
// affect the records.
func calculateIpState(addresses map[string]net.Address, conf config.Config) string {
	return fmt.Sprintf("%v\n%v\n", addresses, conf.Domains)
}
