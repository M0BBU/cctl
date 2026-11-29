// Package clusterconfig is cluster.yaml, the bootstrap config.
package clusterconfig

import (
	"fmt"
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

// Config is cluster.yaml, the bootstrap config: what it takes to create a
// cluster and set up its nodes. cctl init stores it in the cluster, where the
// controller reads it to set up the nodes that come later.
type Config struct {
	// Name names the cluster in kubeconfigs.
	Name              string `json:"name"`
	KubernetesVersion string `json:"kubernetesVersion"`
	// AgentVersion is the cctl-agent release that cloud-init installs.
	AgentVersion string `json:"agentVersion"`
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
	return &cfg, nil
}
