package main

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"strings"
	"time"

	"connectrpc.com/connect"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/util/wait"

	agentv1 "github.com/M0BBU/cctl/gen/cctl/agent/v1"
)

const (
	_defaultKubernetesVersion = "v1.36.0"
	_apiserverPort            = "6443"
	// _podCIDR is the network in manifests/flannel.yaml. Hardcoded so that
	// they match.
	_podCIDR = "10.244.0.0/16"

	_applyTimeout  = 30 * time.Second
	_initTimeout   = 15 * time.Minute
	_retryInterval = 5 * time.Second
)

const _initUsage = `usage: cctl init --host <ssh-host> --address <ip> [flags]

Bootstraps the first node in a cluster (akin to kubeadm init). Uses ssh for
authentication.

--host is anything that ssh accepts.

flags:
`

func initCmd(args []string) error {
	fs := newFlagSet("cctl init", _initUsage)
	host := fs.String("host", "", "the node to bootstrap, as ssh accepts it (required)")
	address := fs.String("address", "", "the node's IP on the cluster network (required)")
	kubernetesVersion := fs.String("kubernetes-version", _defaultKubernetesVersion, "kubernetes version")
	secretsPath := fs.String("secrets", "secrets.yaml", "the cluster's CAs, from cctl gen secrets")
	kubeconfigPath := fs.String("kubeconfig", "kubeconfig", "where to write the admin kubeconfig")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	if *host == "" {
		return errors.New("--host is required")
	}
	if net.ParseIP(*address) == nil {
		return fmt.Errorf("--address needs an IP, got %q", *address)
	}

	pki, err := loadSecrets(*secretsPath)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("no %s: create one with `cctl gen secrets`", *secretsPath)
	}
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	node, err := dialSSH(*host)
	if err != nil {
		return err
	}
	defer node.Close()

	kubeconfig, err := newAdminKubeconfig(pki.Ca, "https://"+_apiserverAddr)
	if err != nil {
		return fmt.Errorf("admin kubeconfig: %w", err)
	}
	if err := os.WriteFile(*kubeconfigPath, kubeconfig, 0o600); err != nil {
		return err
	}

	applyCtx, cancel := context.WithTimeout(ctx, _applyTimeout)
	defer cancel()
	_, err = agentClient(node).ApplyConfig(applyCtx, connect.NewRequest(&agentv1.ApplyConfigRequest{
		NodeConfig: &agentv1.NodeConfig{
			KubernetesVersion: *kubernetesVersion,
			// First node seeds its proxy with its own apiserver.
			Apiservers: []string{net.JoinHostPort(*address, _apiserverPort)},
			Address:    *address,
			Role: &agentv1.NodeConfig_ControlPlane{
				ControlPlane: &agentv1.ControlPlane{
					Bootstrap: &agentv1.ControlPlane_Init{
						Init: &agentv1.Init{
							PodCidr: _podCIDR,
						},
					},
					Pki: pki,
				},
			},
		},
	}))
	if err != nil {
		return fmt.Errorf("send config to the agent on %s: %w", *host, err)
	}
	fmt.Printf("Sent init config to %s\n", *host)

	dyn, disco, err := kubeClients(node, kubeconfig)
	if err != nil {
		return err
	}
	fmt.Println("Waiting for the control plane, which takes a few minutes on a new node...")
	var lastErr error
	err = wait.PollUntilContextTimeout(ctx, _retryInterval, _initTimeout, true, func(ctx context.Context) (bool, error) {
		err := applyManifests(ctx, dyn, disco)
		if err == nil || wrongCA(err) {
			return true, err
		}
		if lastErr == nil || err.Error() != lastErr.Error() {
			fmt.Printf("  not ready: %v\n", err)
		}
		lastErr = err
		return false, nil
	})
	if wrongCA(err) {
		return fmt.Errorf("the cluster on %s was initialized with different CAs than the ones in %s: %w", *host, *secretsPath, err)
	}
	if err != nil {
		return fmt.Errorf("control plane not ready, check `journalctl -u cctl-agent` on the node: %w", errors.Join(err, lastErr))
	}

	fmt.Printf(`Control plane is up on %s

The kubeconfig points at 127.0.0.1, so reach the apiserver through an SSH tunnel:

  ssh -N -L 6443:%s %s &
  export KUBECONFIG=%s
  kubectl get nodes
`, *host, _apiserverAddr, *host, *kubeconfigPath)
	return nil
}

func wrongCA(err error) bool {
	var unknownAuthority x509.UnknownAuthorityError
	return errors.As(err, &unknownAuthority) || apierrors.IsUnauthorized(err)
}
