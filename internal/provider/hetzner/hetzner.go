package hetzner

import (
	"context"
	"fmt"
	"net"
	"os"

	"github.com/hetznercloud/hcloud-go/v2/hcloud"

	"github.com/M0BBU/cctl/internal/provider"
)

// _tokenEnv is the environment variable with the Hetzner Cloud API token. In
// the cluster, the controller's deployment sets it from a Secret.
const _tokenEnv = "HCLOUD_TOKEN"

var _ provider.Provider = (*Provider)(nil)

// Provider creates hosts as servers in one Hetzner Cloud project.
type Provider struct {
	client  *hcloud.Client
	network string
}

// New returns a Hetzner provider for the project whose API token is in the
// environment. Its servers are attached to the network called network.
func New(network string) (*Provider, error) {
	token := os.Getenv(_tokenEnv)
	if token == "" {
		return nil, fmt.Errorf("%s isn't set", _tokenEnv)
	}
	return &Provider{
		client:  hcloud.NewClient(hcloud.WithToken(token)),
		network: network,
	}, nil
}

func (p *Provider) Get(ctx context.Context, name string) (provider.Host, error) {
	server, _, err := p.client.Server.Get(ctx, name)

	if err != nil {
		return provider.Host{}, err
	}
	if server == nil {
		return provider.Host{}, provider.ErrNotFound
	}
	return host(server), nil
}

func (p *Provider) Create(ctx context.Context, spec provider.HostSpec) (provider.Host, error) {
	network, err := p.findNetwork(ctx)
	if err != nil {
		return provider.Host{}, err
	}
	result, _, err := p.client.Server.Create(ctx, hcloud.ServerCreateOpts{
		Name:       spec.Name,
		Image:      &hcloud.Image{Name: spec.Image},
		ServerType: &hcloud.ServerType{Name: spec.ServerType},
		Location:   &hcloud.Location{Name: spec.Location},
		UserData:   spec.UserData,
		Networks:   []*hcloud.Network{network},
		// A host is only on the cluster network, so it reaches the internet
		// through that network's gateway.
		PublicNet: &hcloud.ServerCreatePublicNet{
			EnableIPv4: false,
			EnableIPv6: false,
		},
	})
	if err != nil {
		return provider.Host{}, err
	}
	return host(result.Server), nil
}

func (p *Provider) Delete(ctx context.Context, name string) error {
	server, _, err := p.client.Server.GetByName(ctx, name)
	if err != nil {
		return err
	}
	if server == nil {
		return nil
	}
	_, _, err = p.client.Server.DeleteWithResult(ctx, server)
	if hcloud.IsError(err, hcloud.ErrorCodeNotFound) {
		return nil
	}
	return err
}

func (p *Provider) findNetwork(ctx context.Context) (*hcloud.Network, error) {
	network, _, err := p.client.Network.GetByName(ctx, p.network)
	if err != nil {
		return nil, err
	}
	if network == nil {
		return nil, fmt.Errorf("no network called %q", p.network)
	}
	return network, nil
}

func host(server *hcloud.Server) provider.Host {
	return provider.Host{
		ID:      fmt.Sprintf("hcloud://%d", server.ID),
		Address: address(server),
	}
}

func address(server *hcloud.Server) net.IP {
	if len(server.PrivateNet) == 0 {
		return nil
	}
	return server.PrivateNet[0].IP
}
