package agent

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"

	"k8s.io/apimachinery/pkg/util/version"
)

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
	KubernetesVersion string   `json:"kubernetesVersion"`
	APIServers        []string `json:"apiservers"`
	// Address is the node's IP on the cluster network. A joining node can
	// leave it empty and set Network.
	Address string `json:"address"`
	// Network is the cluster network, as a CIDR such as 10.0.0.0/16. A joining
	// node with no address uses the one it has in this network.
	Network string `json:"network,omitempty"`
	Role    Role   `json:"role"`
	// Either Init or Join is set.
	Init *Init `json:"init,omitempty"`
	Join *Join `json:"join,omitempty"`
	// Set only for the control plane!
	PKI *PKI `json:"pki,omitempty"`
}

type Init struct {
	PodCIDR string `json:"podCIDR"`
}

type Join struct {
	Token      string `json:"token"`
	CACertHash string `json:"caCertHash"`
}

// PKI is the CA material every control plane node shares, PEM-encoded.
type PKI struct {
	CA             KeyPair `json:"ca"`
	FrontProxyCA   KeyPair `json:"frontProxyCA"`
	EtcdCA         KeyPair `json:"etcdCA"`
	ServiceAccount KeyPair `json:"serviceAccount"`
}

type KeyPair struct {
	Cert string `json:"cert"`
	Key  string `json:"key"`
}

func (c NodeConfig) Validate() error {
	if _, err := version.ParseSemantic(c.KubernetesVersion); err != nil {
		return fmt.Errorf("kubernetes version: %w", err)
	}
	// Release downloads are named with the v.
	if !strings.HasPrefix(c.KubernetesVersion, "v") {
		return fmt.Errorf("kubernetes version %q must start with v, like v1.36.0", c.KubernetesVersion)
	}

	if len(c.APIServers) == 0 {
		return errors.New("no seed apiservers set")
	}
	for _, s := range c.APIServers {
		if _, _, err := net.SplitHostPort(s); err != nil {
			return fmt.Errorf("apiservers: %w", err)
		}
	}

	if c.Address == "" && (c.Join == nil || c.Network == "") {
		return errors.New("no address set, and only a joining node with a network can find its own")
	}
	if c.Address != "" {
		if _, err := netip.ParseAddr(c.Address); err != nil {
			return fmt.Errorf("address: %w", err)
		}
	}
	if c.Network != "" {
		if _, err := netip.ParsePrefix(c.Network); err != nil {
			return fmt.Errorf("network: %w", err)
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

	pkiSet := c.PKI != nil
	if c.Role == RoleControlPlane && !pkiSet {
		return errors.New("control plane bootstrap needs pki")
	}
	if c.Role != RoleControlPlane && pkiSet {
		return errors.New("pki can only be set for control plane node")
	}
	if pkiSet {
		return c.PKI.validate()
	}
	return nil
}

func (p *PKI) validate() error {
	for _, pair := range []KeyPair{p.CA, p.FrontProxyCA, p.EtcdCA, p.ServiceAccount} {
		if pair.Cert == "" || pair.Key == "" {
			return errors.New("pki: every key pair needs a cert and key")
		}
	}
	return nil
}
