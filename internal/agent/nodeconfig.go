package agent

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"strings"

	"k8s.io/apimachinery/pkg/util/version"
)

var _agentReleaseVersion = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

type Role string

const (
	RoleControlPlane Role = "control-plane"
	RoleWorker       Role = "worker"
)

const (
	// DefaultStateDir is where cctl-agent keeps its state, unless its config
	// says otherwise.
	DefaultStateDir = "/var/lib/cctl-agent"
	// NodeConfigFile is the file in the state dir that holds the NodeConfig.
	NodeConfigFile = "node.json"
)

// NodeConfig is the desired state of a node, and the format it is stored in.
type NodeConfig struct {
	KubernetesVersion string `json:"kubernetesVersion"`
	// AgentVersion is the desired cctl-agent release for this node.
	AgentVersion string `json:"agentVersion,omitempty"`
	// UpgradeApply is true when this control-plane node should run
	// `kubeadm upgrade apply` instead of `kubeadm upgrade node`.
	UpgradeApply bool     `json:"upgradeApply,omitempty"`
	APIServers   []string `json:"apiservers"`
	// Address is the node's IP on the cluster network. A joining node can
	// leave it empty and set Network.
	Address string `json:"address"`
	// Network is the cluster network, such as 10.0.0.0/16. A joining node with
	// no address uses the one it has in this network.
	Network netip.Prefix `json:"network,omitzero"`
	Role    Role         `json:"role"`
	// Either Init or Join is set.
	Init *Init `json:"init,omitempty"`
	Join *Join `json:"join,omitempty"`
}

type Init struct {
	PodCIDR string `json:"podCIDR"`
}

type Join struct {
	Token      string `json:"token"`
	CACertHash string `json:"caCertHash"`
}

func (c NodeConfig) Validate() error {
	if _, err := version.ParseSemantic(c.KubernetesVersion); err != nil {
		return fmt.Errorf("kubernetes version: %w", err)
	}
	// Release downloads are named with the v.
	if !strings.HasPrefix(c.KubernetesVersion, "v") {
		return fmt.Errorf("kubernetes version %q must start with v, like v1.36.0", c.KubernetesVersion)
	}
	if c.AgentVersion != "" && !_agentReleaseVersion.MatchString(c.AgentVersion) {
		return fmt.Errorf("agent version %q must look like v0.1.0", c.AgentVersion)
	}

	if len(c.APIServers) == 0 {
		return errors.New("no seed apiservers set")
	}
	for _, s := range c.APIServers {
		if _, _, err := net.SplitHostPort(s); err != nil {
			return fmt.Errorf("apiservers: %w", err)
		}
	}

	if c.Address == "" && !c.Network.IsValid() {
		return errors.New("either address or network must be set")
	}
	if c.Address != "" {
		if _, err := netip.ParseAddr(c.Address); err != nil {
			return fmt.Errorf("address: %w", err)
		}
	}

	if c.Role != RoleControlPlane && c.Role != RoleWorker {
		return fmt.Errorf("invalid role %s", c.Role)
	}

	if c.Init != nil && c.Join != nil {
		return errors.New("init and join cannot be set at the same time")
	}
	if c.Init != nil {
		if c.Role != RoleControlPlane {
			return errors.New("init can only be set for a control plane node")
		}
		if _, err := netip.ParsePrefix(c.Init.PodCIDR); err != nil {
			return fmt.Errorf("pod cidr: %w", err)
		}
	}
	if c.Join != nil {
		if c.Join.Token == "" || c.Join.CACertHash == "" {
			return errors.New("join needs a token and ca cert hash")
		}
	}
	return nil
}
