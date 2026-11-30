package clusterconfig

import (
	"fmt"
	"net/netip"
	"os"
	"regexp"

	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/yaml"
)

// Where cctl init stores the config in the cluster.
const (
	Namespace = "kube-system"
	ConfigMap = "cctl-cluster"
	Key       = "cluster.yaml"
)

var _releaseVersion = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

// Config is cluster.yaml
type Config struct {
	Name              string `json:"name"`
	KubernetesVersion string `json:"kubernetesVersion"`
	// AgentVersion is the cctl-agent release that cloud-init installs.
	AgentVersion string `json:"agentVersion"`
	// NetworkCIDR is the cluster network, such as 10.0.0.0/16. Every node has
	// an address in it.
	NetworkCIDR string   `json:"networkCIDR"`
	Provider    Provider `json:"provider"`
}

// Provider is the cluster's provider, and its settings.
type Provider struct {
	Hetzner *Hetzner `json:"hetzner,omitempty"`
}

// Hetzner is what every server in a Hetzner Cloud cluster shares.
type Hetzner struct {
	// Network is the name of the private network the servers are attached to.
	Network string `json:"network"`
}

// Load reads and checks the config at path.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	cfg, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

// Parse checks data and returns it as a config.
func Parse(data []byte) (*Config, error) {
	var cfg Config
	if err := yaml.UnmarshalStrict(data, &cfg); err != nil {
		return nil, err
	}
	if len(validation.IsDNS1123Label(cfg.Name)) > 0 {
		return nil, fmt.Errorf("name needs lowercase letters, digits and '-', got %q", cfg.Name)
	}
	if !_releaseVersion.MatchString(cfg.KubernetesVersion) {
		return nil, fmt.Errorf("kubernetesVersion needs a version such as v1.36.0, got %q", cfg.KubernetesVersion)
	}
	if !_releaseVersion.MatchString(cfg.AgentVersion) {
		return nil, fmt.Errorf("agentVersion needs a cctl-agent release such as v0.1.0, got %q", cfg.AgentVersion)
	}
	if _, err := netip.ParsePrefix(cfg.NetworkCIDR); err != nil {
		return nil, fmt.Errorf("networkCIDR needs a network such as 10.0.0.0/16, got %q", cfg.NetworkCIDR)
	}
	if cfg.Provider.Hetzner == nil {
		return nil, fmt.Errorf("provider needs a provider, such as hetzner")
	}
	if cfg.Provider.Hetzner.Network == "" {
		return nil, fmt.Errorf("provider.hetzner.network needs the name of the cluster's private network")
	}
	return &cfg, nil
}
