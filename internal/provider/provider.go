package provider

import (
	"context"
	"errors"
	"net"
)

var (
	// ErrNotFound is what Get returns when there's no host with the name.
	ErrNotFound = errors.New("host not found")
)

// HostSpec is the host spec.
type HostSpec struct {
	// Name is the host's name.
	Name string
	// UserData is the cloud-init the host boots with.
	UserData string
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
	// Get returns the host with the name, or ErrNotFound.
	Get(ctx context.Context, name string) (Host, error)
	// Create creates a host. It fails if one with the name exists.
	Create(ctx context.Context, spec HostSpec) (Host, error)
	// Delete deletes the host with the name.
	Delete(ctx context.Context, name string) error
}
