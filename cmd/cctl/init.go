package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"connectrpc.com/connect"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/controller-runtime/pkg/client"

	cctlv1alpha1 "github.com/M0BBU/cctl/api/v1alpha1"
	agentv1 "github.com/M0BBU/cctl/gen/cctl/agent/v1"
)

const (
	_apiserverPort = "6443"
	_adminConfPath = "/etc/kubernetes/admin.conf"
	_pkiDir        = "/etc/kubernetes/pki"
	_pkiSecretName = "cctl-pki"
	_hetznerSecret = "cctl-hetzner"
	_hetznerEnvVar = "HCLOUD_TOKEN"

	// _podCIDR is the network in manifests/flannel.yaml. Hardcoded so that
	// they match.
	_podCIDR = "10.244.0.0/16"

	_applyTimeout  = 30 * time.Second
	_initTimeout   = 15 * time.Minute
	_retryInterval = 5 * time.Second
)

const _initUsage = `usage: cctl init [flags]

Bootstraps this host as the first control plane node of a new cluster (akin to
kubeadm init). Run as root after installing cctl-agent.

cluster.yaml contains the Cluster and ClusterVersion manifests:

  apiVersion: cctl.cleinad.com/v1alpha1
  kind: Cluster
  metadata:
    name: cluster
  spec:
    name: home
    networkCIDR: 10.0.0.0/16
    provider:
      hetzner:
        network: k8s-cluster
  ---
  apiVersion: cctl.cleinad.com/v1alpha1
  kind: ClusterVersion
  metadata:
    name: cluster
  spec:
    kubernetesVersion: v1.36.0
    agentVersion: v0.3.0

flags:
`

func initCmd(args []string) error {
	fs := newFlagSet("cctl init", _initUsage)
	clusterPath := fs.String("cluster", "cluster.yaml", "path to Cluster and ClusterVersion manifests")
	address := fs.String("address", "", "this node's IP on the cluster network (auto-detected from Cluster.spec.networkCIDR if empty)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	if os.Geteuid() != 0 {
		return errors.New("must run as root")
	}

	scheme, err := newScheme()
	if err != nil {
		return err
	}
	cluster, version, err := loadClusterManifests(*clusterPath, scheme)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	applyCtx, cancel := context.WithTimeout(ctx, _applyTimeout)
	defer cancel()
	_, err = agentClient().ApplyConfig(applyCtx, connect.NewRequest(&agentv1.ApplyConfigRequest{
		NodeConfig: &agentv1.NodeConfig{
			KubernetesVersion: version.Spec.KubernetesVersion,
			// First node seeds its proxy with its own local apiserver.
			Apiservers: []string{net.JoinHostPort("127.0.0.1", _apiserverPort)},
			Address:    *address,
			Network:    cluster.Spec.NetworkCIDR,
			Role: &agentv1.NodeConfig_ControlPlane{
				ControlPlane: &agentv1.ControlPlane{
					Bootstrap: &agentv1.ControlPlane_Init{
						Init: &agentv1.Init{
							PodCidr: _podCIDR,
						},
					},
				},
			},
		},
	}))
	if err != nil {
		return fmt.Errorf("send config to cctl-agent: %w", err)
	}
	fmt.Println("Sent config to cctl-agent")

	fmt.Println("Waiting for the control plane...")
	var lastErr error
	err = wait.PollUntilContextTimeout(ctx, _retryInterval, _initTimeout, true, func(ctx context.Context) (bool, error) {
		if _, err := os.Stat(_adminConfPath); errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		err := bootstrapCluster(ctx, scheme, cluster, version)
		if err == nil {
			return true, nil
		}
		if lastErr == nil || err.Error() != lastErr.Error() {
			fmt.Printf("  not ready: %v\n", err)
		}
		lastErr = err
		return false, nil
	})
	if err != nil {
		return fmt.Errorf("control plane not ready, check `journalctl -u cctl-agent`: %w", errors.Join(err, lastErr))
	}

	fmt.Printf("Control plane is up! Admin kubeconfig is at %s\n", _adminConfPath)
	if os.Getenv(_hetznerEnvVar) == "" && cluster.Spec.Provider.Hetzner != nil {
		fmt.Printf("\nCreate the Hetzner token Secret for cctl-controller:\n\n  kubectl create secret generic %s -n kube-system --from-literal=token=<HCLOUD_TOKEN>\n", _hetznerSecret)
	}
	return nil
}

func bootstrapCluster(
	ctx context.Context,
	scheme *runtime.Scheme,
	cluster *cctlv1alpha1.Cluster,
	version *cctlv1alpha1.ClusterVersion,
) error {
	c, err := kubeClient(_adminConfPath, scheme)
	if err != nil {
		return err
	}
	if err := applyManifests(ctx, c); err != nil {
		return err
	}
	if err := applyObject(ctx, c, cluster.DeepCopy()); err != nil {
		return err
	}
	if err := applyObject(ctx, c, version.DeepCopy()); err != nil {
		return err
	}
	if err := applyPKISecret(ctx, c); err != nil {
		return err
	}
	if token := os.Getenv(_hetznerEnvVar); token != "" {
		return applySecret(ctx, c, _hetznerSecret, map[string]string{"token": token})
	}
	return nil
}

// loadClusterManifests decodes the Cluster and ClusterVersion resources from
// path directly into typed Go structs.
func loadClusterManifests(
	path string,
	scheme *runtime.Scheme,
) (*cctlv1alpha1.Cluster, *cctlv1alpha1.ClusterVersion, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()

	var (
		cluster *cctlv1alpha1.Cluster
		version *cctlv1alpha1.ClusterVersion
	)
	r := yaml.NewYAMLReader(bufio.NewReader(f))
	decode := serializer.NewCodecFactory(scheme).UniversalDeserializer().Decode
	for {
		doc, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", path, err)
		}
		if len(bytes.TrimSpace(doc)) == 0 {
			continue
		}
		obj, _, err := decode(doc, nil, nil)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", path, err)
		}
		switch o := obj.(type) {
		case *cctlv1alpha1.Cluster:
			cluster = o
		case *cctlv1alpha1.ClusterVersion:
			version = o
		default:
			return nil, nil, fmt.Errorf("%s: unexpected %T", path, obj)
		}
	}
	if cluster == nil {
		return nil, nil, fmt.Errorf("%s: missing Cluster resource", path)
	}
	if version == nil {
		return nil, nil, fmt.Errorf("%s: missing ClusterVersion resource", path)
	}
	return cluster, version, nil
}

// applyPKISecret uploads the CAs that kubeadm init generated into
// kube-system/cctl-pki so cctl-controller can bootstrap additional control
// plane nodes later.
func applyPKISecret(ctx context.Context, c client.Client) error {
	files := map[string]string{
		"ca.crt":             "ca.crt",
		"ca.key":             "ca.key",
		"front-proxy-ca.crt": "front-proxy-ca.crt",
		"front-proxy-ca.key": "front-proxy-ca.key",
		"etcd-ca.crt":        "etcd/ca.crt",
		"etcd-ca.key":        "etcd/ca.key",
		"sa.pub":             "sa.pub",
		"sa.key":             "sa.key",
	}
	stringData := make(map[string]string, len(files))
	for key, rel := range files {
		b, err := os.ReadFile(filepath.Join(_pkiDir, rel))
		if err != nil {
			return fmt.Errorf("read %s: %w", rel, err)
		}
		stringData[key] = string(b)
	}
	return applySecret(ctx, c, _pkiSecretName, stringData)
}

func applySecret(ctx context.Context, c client.Client, name string, stringData map[string]string) error {
	secret := &corev1.Secret{
		TypeMeta: metav1.TypeMeta{
			APIVersion: "v1",
			Kind:       "Secret",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: metav1.NamespaceSystem,
		},
		Type:       corev1.SecretTypeOpaque,
		StringData: stringData,
	}
	return applyObject(ctx, c, secret)
}
