package config

import (
	"errors"
	"gopkg.in/yaml.v2"
	"log"
	"os"
	"strings"
)

type Config struct {
	Domains []Domain `yaml:"domains"`
	Loopia  struct {
		Username     string `yaml:"username"`
		Password     string `yaml:"password"`
		PasswordFile string `yaml:"passwordFile"`
	} `yaml:"loopia"`
	ExecuteOnChange string `yaml:"executeOnChange"`
}

type Domain struct {
	Name       string      `yaml:"name"`
	Ignore     []string    `yaml:"ignore"`
	Interfaces []Interface `yaml:"interfaces"`
}

type Interface struct {
	IfName        string   `yaml:"ifName"`
	MatchUnknown4 bool     `yaml:"matchUnknown4"`
	MatchUnknown6 bool     `yaml:"matchUnknown6"`
	Match4        []string `yaml:"match4"`
	Match6        []string `yaml:"match6"`
}

func ReadConfig(fileName string) (Config, error) {
	f, err := os.Open(fileName)
	if err != nil {
		return Config{}, err
	}
	defer func(f *os.File) {
		_ = f.Close()
	}(f)

	var cfg Config
	decoder := yaml.NewDecoder(f)
	// Fail on unknown keys, so typos in the config are reported.
	decoder.SetStrict(true)
	err = decoder.Decode(&cfg)
	if err != nil {
		return cfg, err
	}
	if cfg.Loopia.PasswordFile != "" {
		if cfg.Loopia.Password != "" {
			return cfg, errors.New("Set either loopia.password or loopia.passwordFile, not both")
		}
		password, err := os.ReadFile(cfg.Loopia.PasswordFile)
		if err != nil {
			return cfg, err
		}
		// Most editors end a file with a newline, which is not part of the password.
		cfg.Loopia.Password = strings.TrimRight(string(password), "\r\n")
	}
	cfg.SanityCheck()
	return cfg, nil
}

func (c *Config) SanityCheck() {
	for _, domain := range c.Domains {
		foundMatchUnknown4 := false
		foundMatchUnknown6 := false
		for _, iface := range domain.Interfaces {
			if iface.MatchUnknown4 {
				if foundMatchUnknown4 {
					log.Fatalf("Duplicate matchUnknown4 in domain %s", domain.Name)
				}
				foundMatchUnknown4 = true
			}
			if iface.MatchUnknown6 {
				if foundMatchUnknown6 {
					log.Fatalf("Duplicate matchUnknown6 in domain %s", domain.Name)
				}
				foundMatchUnknown6 = true
			}
		}
	}
}
