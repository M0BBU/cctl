package main

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"

	"sigs.k8s.io/yaml"
)

// Config is the config for cctl-agent.
type Config struct {
	// Listen is the address that it listens on.
	Listen string `json:"listen"`
	// ProxyPort is the localhost port for the proxying to apiserver.
	ProxyPort int `json:"proxyPort"`
	// APIServers is the initial "seed" of apiservers that cctl-agent uses to
	// start watching for apiserver endpoint updates.
	APIServers []string `json:"apiservers"`
	// Kubeconfig is the kubeconfig used to watch apiserver endpoints.
	Kubeconfig string `json:"kubeconfig"`
	// BinDir is where cctl-agent installs the kubeadm and kubelet binaries,
	// one directory per kubernetes version.
	BinDir string `json:"binDir"`
	// StateDir is where cctl-agent persists state across restarts, such as the
	// last known apiserver list.
	StateDir string `json:"stateDir"`
}

// loadConfig reads the config at path.
func loadConfig(path string) (Config, error) {
	cfg := defaultConfig()
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if err := yaml.UnmarshalStrict(data, &cfg); err != nil {
		return cfg, fmt.Errorf("parse %s: %w", path, err)
	}
	if err := cfg.validate(); err != nil {
		return cfg, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

func defaultConfig() Config {
	return Config{
		Listen:     "127.0.0.1:9090",
		ProxyPort:  7045,
		Kubeconfig: "/etc/kubernetes/kubelet.conf",
		BinDir:     "/opt/cctl",
		StateDir:   "/var/lib/cctl-agent",
	}
}

func (c Config) validate() error {
	if _, _, err := net.SplitHostPort(c.Listen); err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	if c.ProxyPort < 1 || c.ProxyPort > 65535 {
		return fmt.Errorf("proxyPort: %d out of range", c.ProxyPort)
	}
	for _, s := range c.APIServers {
		if _, _, err := net.SplitHostPort(s); err != nil {
			return fmt.Errorf("apiservers: %w", err)
		}
	}
	if c.Kubeconfig == "" {
		return errors.New("empty kubeconfig")
	}
	if c.BinDir == "" {
		return errors.New("empty binDir")
	}
	if c.StateDir == "" {
		return errors.New("empty stateDir")
	}
	return nil
}
