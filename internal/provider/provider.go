package provider

import (
	"context"
	"errors"
	"net"

	"github.com/M0BBU/cctl/internal/agent"
)

var (
	// ErrNotFound is what Get returns when there's no host with the name.
	ErrNotFound = errors.New("host not found")
)

// HostSpec is the host spec.
type HostSpec struct {
	// Name is the host's name.
	Name string
	// AgentVersion is the cctl-agent release to install on the host.
	AgentVersion string
	// AuthorizedKeys are the SSH public keys that can log in on the host.
	AuthorizedKeys []string
	// NodeConfig is the config the host's agent boots with.
	NodeConfig agent.NodeConfig
	// ServerType is the hosts server type.
	ServerType string
	// Image is the host's OS image, such as debian-13.
	Image string
	// Location is where the host runs, such as hil.
	Location string
}

// Host is a host as the provider reports it.
type Host struct {
	// ID is the host's ID at the provider, such as hcloud://12345.
	ID string
	// Address is the host's IP. It's nil until the host has one.
	Address net.IP
}

// Provider is a host provider. For example, Hetzner.
type Provider interface {
	// Get gets the host from the provider.
	Get(ctx context.Context, name string) (Host, error)
	// Ensure ensures that the host is created.
	Ensure(ctx context.Context, spec HostSpec) (Host, error)
	// Delete deletes the host with the name and returns
	// whether it is gone.
	Delete(ctx context.Context, name string) (bool, error)
}
