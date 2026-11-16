package agent

import (
	"errors"
	"fmt"
	"net"
	"net/netip"

	"k8s.io/apimachinery/pkg/util/version"
)

type Role string

const (
	RoleControlPlane Role = "control-plane"
	RoleWorker       Role = "worker"
)

// NodeConfig is the desired state of a node, and the format it is stored in.
type NodeConfig struct {
	KubernetesVersion string   `json:"kubernetesVersion"`
	APIServers        []string `json:"apiservers"`
	Role              Role     `json:"role"`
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

	if len(c.APIServers) == 0 {
		return errors.New("no seed apiservers set")
	}
	for _, s := range c.APIServers {
		if _, _, err := net.SplitHostPort(s); err != nil {
			return fmt.Errorf("apiservers: %w", err)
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

	joiningControlPlane := c.Join != nil && c.Role == RoleControlPlane
	pkiSet := c.PKI != nil
	if joiningControlPlane && !pkiSet {
		return errors.New("control plane join needs pki")
	}
	if !joiningControlPlane && pkiSet {
		return errors.New("pki can only be set for control plane join")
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
