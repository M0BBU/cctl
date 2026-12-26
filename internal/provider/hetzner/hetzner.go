package hetzner

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"

	"github.com/hetznercloud/hcloud-go/v2/hcloud"

	"github.com/M0BBU/cctl/internal/cloudinit"
	"github.com/M0BBU/cctl/internal/provider"
)

// _tokenEnv is the environment variable with the Hetzner Cloud API token. In
// the cluster, the controller's deployment sets it from a Secret.
const _tokenEnv = "HCLOUD_TOKEN"

// _clusterLabel is the label on every server the provider creates. Its value
// is the cluster's name.
const _clusterLabel = "cctl.cleinad.com/cluster"

var _ provider.Provider = (*Provider)(nil)

// Provider creates hosts as servers in one Hetzner Cloud project. Its hosts
// are the servers with the cluster's label: it doesn't see the project's
// other servers, so it can't delete them.
type Provider struct {
	client  *hcloud.Client
	cluster string
	network string
}

// New returns a Hetzner provider for the project whose API token is in the
// environment. Its servers are labelled with cluster, the cluster's name, and
// attached to the network called network.
func New(cluster, network string) (*Provider, error) {
	token := os.Getenv(_tokenEnv)
	if token == "" {
		return nil, fmt.Errorf("%s isn't set", _tokenEnv)
	}
	return &Provider{
		client:  hcloud.NewClient(hcloud.WithToken(token)),
		cluster: cluster,
		network: network,
	}, nil
}

func (p *Provider) Get(ctx context.Context, name string) (provider.Host, error) {
	return p.get(ctx, name)
}

func (p *Provider) Ensure(ctx context.Context, spec provider.HostSpec) (provider.Host, error) {
	h, err := p.get(ctx, spec.Name)
	if errors.Is(err, provider.ErrNotFound) {
		h, err = p.create(ctx, spec)
	}
	return h, err
}

func (p *Provider) Delete(ctx context.Context, name string) (bool, error) {
	server, err := p.find(ctx, name)
	if err != nil {
		return false, err
	}
	if server == nil {
		return true, nil
	}
	_, _, err = p.client.Server.DeleteWithResult(ctx, server)
	if hcloud.IsError(err, hcloud.ErrorCodeNotFound) {
		return true, nil
	}
	return false, stable(err)
}

func (p *Provider) get(ctx context.Context, name string) (provider.Host, error) {
	server, err := p.find(ctx, name)
	if err != nil {
		return provider.Host{}, err
	}
	if server == nil {
		return provider.Host{}, provider.ErrNotFound
	}
	return host(server), nil
}

func (p *Provider) create(ctx context.Context, spec provider.HostSpec) (provider.Host, error) {
	network, err := p.findNetwork(ctx)
	if err != nil {
		return provider.Host{}, err
	}
	userData, err := cloudinit.Render(cloudinit.Config{
		AgentVersion:   spec.AgentVersion,
		AuthorizedKeys: spec.AuthorizedKeys,
		NodeConfig:     &spec.NodeConfig,
	})
	if err != nil {
		return provider.Host{}, err
	}
	result, _, err := p.client.Server.Create(ctx, hcloud.ServerCreateOpts{
		Name:       spec.Name,
		Image:      &hcloud.Image{Name: spec.Image},
		ServerType: &hcloud.ServerType{Name: spec.ServerType},
		Location:   &hcloud.Location{Name: spec.Location},
		UserData:   string(userData),
		Labels:     map[string]string{_clusterLabel: p.cluster},
		Networks:   []*hcloud.Network{network},
	})
	if err != nil {
		return provider.Host{}, stable(err)
	}
	return host(result.Server), nil
}

func (p *Provider) find(ctx context.Context, name string) (*hcloud.Server, error) {
	server, _, err := p.client.Server.GetByName(ctx, name)
	if err != nil {
		return nil, stable(err)
	}
	if server == nil || server.Labels[_clusterLabel] != p.cluster {
		return nil, nil
	}
	return server, nil
}

func (p *Provider) findNetwork(ctx context.Context) (*hcloud.Network, error) {
	network, _, err := p.client.Network.GetByName(ctx, p.network)
	if err != nil {
		return nil, stable(err)
	}
	if network == nil {
		return nil, fmt.Errorf("no network called %q", p.network)
	}
	return network, nil
}

func stable(err error) error {
	var apiErr hcloud.Error
	if errors.As(err, &apiErr) {
		return fmt.Errorf("%s (%s)", apiErr.Message, apiErr.Code)
	}
	return err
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
