package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadConfig(t *testing.T) {
	const valid = `
domains:
  - name: example.com
    ignore: [ignored.example.com]
    interfaces:
      - ifName: eth0
        matchUnknown4: true
        match6: [www.example.com]
loopia:
  username: user
  password: secret
executeOnChange: /bin/hook
`
	tests := []struct {
		name, content string
		wantErr       bool
	}{
		{"valid", valid, false},
		{"unknown key", valid + "unknownKey: true\n", true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fileName := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(fileName, []byte(test.content), 0o600); err != nil {
				t.Fatal(err)
			}
			conf, err := ReadConfig(fileName)
			if (err != nil) != test.wantErr {
				t.Fatalf("Expected error %t, got %v", test.wantErr, err)
			}
			if !test.wantErr && conf.Domains[0].Interfaces[0].Match6[0] != "www.example.com" {
				t.Errorf("Unexpected config: %v", conf)
			}
		})
	}
}
