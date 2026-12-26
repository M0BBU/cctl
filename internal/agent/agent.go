package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"time"

	"connectrpc.com/connect"

	agentv1 "github.com/M0BBU/cctl/gen/cctl/agent/v1"
	"github.com/M0BBU/cctl/gen/cctl/agent/v1/agentv1connect"
)

type Agent struct {
	Addr     string
	NodeName string
	Version  string
	StateDir string
	Log      *slog.Logger

	Reconciler *Reconciler
}

var _ agentv1connect.AgentServiceHandler = (*Agent)(nil)

func (a *Agent) GetStatus(
	context.Context,
	*connect.Request[agentv1.GetStatusRequest],
) (*connect.Response[agentv1.GetStatusResponse], error) {

	return connect.NewResponse(&agentv1.GetStatusResponse{
		NodeName: a.NodeName,
		Version:  a.Version,
	}), nil
}

func (a *Agent) ApplyConfig(
	_ context.Context,
	req *connect.Request[agentv1.ApplyConfigRequest],
) (*connect.Response[agentv1.ApplyConfigResponse], error) {

	cfg, err := parseNodeConfig(req.Msg.GetNodeConfig())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err := a.Reconciler.Apply(cfg); err != nil {
		if errors.Is(err, ErrInvalidConfig) {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&agentv1.ApplyConfigResponse{}), nil
}

func parseNodeConfig(p *agentv1.NodeConfig) (NodeConfig, error) {
	cfg := NodeConfig{
		KubernetesVersion: p.GetKubernetesVersion(),
		APIServers:        slices.Clone(p.GetApiservers()),
		Address:           p.GetAddress(),
	}
	if n := p.GetNetwork(); n != "" {
		prefix, err := netip.ParsePrefix(n)
		if err != nil {
			return NodeConfig{}, fmt.Errorf("network: %w", err)
		}
		cfg.Network = prefix
	}
	switch {
	case p.GetControlPlane() != nil:
		cp := p.GetControlPlane()
		cfg.Role = RoleControlPlane
		cfg.Join = parseJoin(cp.GetJoin())
		cfg.PKI = parsePKI(cp.GetPki())
		if in := cp.GetInit(); in != nil {
			cfg.Init = &Init{
				PodCIDR: in.GetPodCidr(),
			}
		}
	case p.GetWorker() != nil:
		cfg.Role = RoleWorker
		cfg.Join = parseJoin(p.GetWorker().GetJoin())
	}
	return cfg, nil
}

func parseJoin(p *agentv1.Join) *Join {
	if p == nil {
		return nil
	}
	return &Join{
		Token:      p.GetToken(),
		CACertHash: p.GetCaCertHash(),
	}
}

func parsePKI(p *agentv1.PKI) *PKI {
	if p == nil {
		return nil
	}
	pair := func(p *agentv1.KeyPair) KeyPair {
		return KeyPair{
			Cert: p.GetCert(),
			Key:  p.GetKey(),
		}
	}
	return &PKI{
		CA:             pair(p.GetCa()),
		FrontProxyCA:   pair(p.GetFrontProxyCa()),
		EtcdCA:         pair(p.GetEtcdCa()),
		ServiceAccount: pair(p.GetServiceAccount()),
	}
}

func (a *Agent) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle(agentv1connect.NewAgentServiceHandler(a))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok\n"))
	})
	return mux
}

// Serve runs the API on a.Addr until ctx is cancelled.
func (a *Agent) Serve(ctx context.Context) error {
	ln, err := net.Listen("tcp", a.Addr)
	if err != nil {
		return err
	}

	// Cleartext HTTP/2 is needed for Connect/gRPC streaming without TLS.
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	srv := &http.Server{
		Handler:           a.Handler(),
		Protocols:         &protocols,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	a.Log.Info("api listening", "addr", ln.Addr().String())
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
