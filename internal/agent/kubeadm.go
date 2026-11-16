package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"sigs.k8s.io/yaml"
)

const (
	_kubeadmAPIVersion = "kubeadm.k8s.io/v1beta4"

	_kubeadmTimeout   = 20 * time.Minute
	_kubeadmStopDelay = 30 * time.Second

	_kubeletConf = "/etc/kubernetes/kubelet.conf"
)

// Kubeadm runs kubeadm on this node. Tests can replace it with a fake.
type Kubeadm interface {
	// Init runs kubeadm init.
	Init(ctx context.Context, cfg NodeConfig) error
	// Join runs kubeadm join.
	Join(ctx context.Context, cfg NodeConfig) error
	// Bootstrapped returns whether or not init and join have already ran.
	Bootstrapped() (bool, error)
	// Reset undoes init or join, using version's kubeadm.
	Reset(ctx context.Context, version string) error
	// UpgradeApply upgrades the cluster and the control plane node to
	// version. It is run on the first control plane node to be upgraded.
	UpgradeApply(ctx context.Context, version string) error
	// UpgradeNode upgrades this node to version, which the cluster must
	// already be at.
	UpgradeNode(ctx context.Context, version string) error
}

// KubeadmCLI is a Kubeadm that runs the kubeadm binary installed for each
// version by ReleaseBinaries.
type KubeadmCLI struct {
	// Dir holds a directory per version, each with a kubeadm binary. It is
	// the same as ReleaseBinaries.Dir.
	Dir      string
	Endpoint string
	Log      *slog.Logger
}

var _ Kubeadm = (*KubeadmCLI)(nil)

func (k *KubeadmCLI) Init(ctx context.Context, cfg NodeConfig) error {
	return k.runWithConfig(ctx, cfg.KubernetesVersion, initConfig(cfg, k.Endpoint), "init")
}

func (k *KubeadmCLI) Join(ctx context.Context, cfg NodeConfig) error {
	return k.runWithConfig(ctx, cfg.KubernetesVersion, joinConfig(cfg, k.Endpoint), "join")
}

func (k *KubeadmCLI) Bootstrapped() (bool, error) {
	// NOTE: This does not always mean that the node is fully bootstrapped as
	// it is possible that the kubeadm failed midway, but still wrote this file.
	// Nonetheless, it's a decent approximation which should work most of the time.
	_, err := os.Stat(_kubeletConf)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func (k *KubeadmCLI) Reset(ctx context.Context, version string) error {
	return k.run(ctx, k.path(version), "reset", "--force")
}

func (k *KubeadmCLI) UpgradeApply(ctx context.Context, version string) error {
	return k.run(ctx, k.path(version), "upgrade", "apply", version, "--yes")
}

func (k *KubeadmCLI) UpgradeNode(ctx context.Context, version string) error {
	return k.run(ctx, k.path(version), "upgrade", "node")
}

// path is version's kubeadm binary.
func (k *KubeadmCLI) path(version string) string {
	return filepath.Join(k.Dir, version, "kubeadm")
}

// runWithConfig runs version's kubeadm with config written to a temporary
// --config file, which keeps secrets such as the bootstrap token out of the
// process arguments.
func (k *KubeadmCLI) runWithConfig(ctx context.Context, version string, config any, args ...string) error {
	data, err := yaml.Marshal(config)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp("", "kubeadm-*.yaml") // created 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return k.run(ctx, k.path(version), append(args, "--config", f.Name())...)
}

// run runs the kubeadm binary at path.
func (k *KubeadmCLI) run(ctx context.Context, path string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, _kubeadmTimeout)
	defer cancel()

	k.Log.Info("running kubeadm", "path", path, "args", args)
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = _kubeadmStopDelay

	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("kubeadm %s: %w\n%s", strings.Join(args, " "), err, out)
	}
	k.Log.Debug("kubeadm finished", "args", args, "output", string(out))
	return nil
}

// Types for setting the kubeadm config.
type clusterConfiguration struct {
	APIVersion           string     `json:"apiVersion"`
	Kind                 string     `json:"kind"`
	KubernetesVersion    string     `json:"kubernetesVersion"`
	ControlPlaneEndpoint string     `json:"controlPlaneEndpoint"`
	Networking           networking `json:"networking"`
}

type networking struct {
	PodSubnet string `json:"podSubnet"`
}

type joinConfiguration struct {
	APIVersion string    `json:"apiVersion"`
	Kind       string    `json:"kind"`
	Discovery  discovery `json:"discovery"`
	// ControlPlane is set, even if empty, to join as a control plane node.
	ControlPlane *joinControlPlane `json:"controlPlane,omitempty"`
}

type discovery struct {
	BootstrapToken bootstrapTokenDiscovery `json:"bootstrapToken"`
}

type bootstrapTokenDiscovery struct {
	APIServerEndpoint string   `json:"apiServerEndpoint"`
	Token             string   `json:"token"`
	CACertHashes      []string `json:"caCertHashes"`
}

type joinControlPlane struct{}

func initConfig(cfg NodeConfig, endpoint string) clusterConfiguration {
	return clusterConfiguration{
		APIVersion:           _kubeadmAPIVersion,
		Kind:                 "ClusterConfiguration",
		KubernetesVersion:    cfg.KubernetesVersion,
		ControlPlaneEndpoint: endpoint,
		Networking: networking{
			PodSubnet: cfg.Init.PodCIDR,
		},
	}
}

func joinConfig(cfg NodeConfig, endpoint string) joinConfiguration {
	join := joinConfiguration{
		APIVersion: _kubeadmAPIVersion,
		Kind:       "JoinConfiguration",
		Discovery: discovery{
			BootstrapToken: bootstrapTokenDiscovery{
				APIServerEndpoint: endpoint,
				Token:             cfg.Join.Token,
				CACertHashes:      []string{cfg.Join.CACertHash},
			},
		},
	}
	if cfg.Role == RoleControlPlane {
		join.ControlPlane = &joinControlPlane{}
	}
	return join
}
