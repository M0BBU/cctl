package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func writeConfig(t *testing.T, s string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadConfig(t *testing.T) {
	path := writeConfig(t, `
listen: 0.0.0.0:9090
apiservers:
  - 10.0.0.1:6443
  - 10.0.0.2:6443
kubeconfig: /etc/kubernetes/admin.conf
`)
	got, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		Listen:     "0.0.0.0:9090",
		ProxyPort:  7045,
		APIServers: []string{"10.0.0.1:6443", "10.0.0.2:6443"},
		Kubeconfig: "/etc/kubernetes/admin.conf",
		BinDir:     "/opt/cctl",
		StateDir:   "/var/lib/cctl-agent",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("loadConfig() = %+v, want %+v", got, want)
	}
}

func TestLoadConfigMissing(t *testing.T) {
	got, err := loadConfig(filepath.Join(t.TempDir(), "nope.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, defaultConfig()) {
		t.Fatalf("loadConfig() = %+v, want defaults", got)
	}
}

func TestLoadConfigInvalid(t *testing.T) {
	for name, s := range map[string]string{
		"unknown field": "lisen: 127.0.0.1:9090\n",
		"bad port":      "proxyPort: 70000\n",
		"bad listen":    "listen: 9090\n",
		"bad apiserver": "apiservers: [10.0.0.1]\n",
		"no kubeconfig": "kubeconfig: \"\"\n",
		"no binDir":     "binDir: \"\"\n",
		"no stateDir":   "stateDir: \"\"\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := loadConfig(writeConfig(t, s)); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}
