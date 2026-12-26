package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"k8s.io/apimachinery/pkg/util/version"
)

const (
	_resyncInterval = 30 * time.Second
	_cctlReleaseURL = "https://github.com/M0BBU/cctl/releases/download/%s/%s"
)

// ErrInvalidConfig wraps invalid config errors.
var ErrInvalidConfig = errors.New("invalid config")

// errRestart signals Run to exit cleanly so systemd restarts into a newly
// installed cctl-agent binary.
var errRestart = errors.New("restart required")

// Reconciler drives the node towards the last applied NodeConfig.
type Reconciler struct {
	ConfigPath string
	Version    string
	Prereqs    Prereqs
	Kubeadm    Kubeadm
	Binaries   Binaries
	// SeedAPIServers gives the apiserver proxy the config's apiservers, which
	// it uses until it discovers the cluster's own.
	SeedAPIServers func([]string)
	Log            *slog.Logger

	mu           sync.Mutex
	prereqsReady bool
	triggerOnce  sync.Once
	trigger      chan struct{}
}

// Config returns the last applied NodeConfig, and false if none is stored yet.
func (r *Reconciler) Config() (NodeConfig, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.readConfig()
}

// Apply writes the config to the disk and wakes the reconciler. Concurrent
// calls are safe, writes are atomic.
func (r *Reconciler) Apply(cfg NodeConfig) error {
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidConfig, err)
	}
	r.mu.Lock()
	err := r.writeConfig(cfg)
	r.mu.Unlock()
	if err != nil {
		return err
	}
	select {
	case r.triggerCh() <- struct{}{}:
	default:
	}
	return nil
}

// Run reconciles the node based on the last applied config.
func (r *Reconciler) Run(ctx context.Context) error {
	ch := r.triggerCh()
	t := time.NewTicker(_resyncInterval)
	defer t.Stop()
	for {
		err := r.reconcile(ctx)
		if errors.Is(err, errRestart) {
			r.Log.Info("restarting for agent upgrade")
			return nil
		}
		if err != nil && ctx.Err() == nil {
			r.Log.Warn("reconcile failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ch:
		case <-t.C:
		}
	}
}

func (r *Reconciler) triggerCh() chan struct{} {
	r.triggerOnce.Do(func() {
		r.trigger = make(chan struct{}, 1)
	})
	return r.trigger
}

func (r *Reconciler) reconcile(ctx context.Context) error {
	cfg, ok, err := r.readConfig()
	if err != nil {
		return err
	}
	// Self-update before prereqs or k8s binaries so a broken release can always
	// be recovered by pushing a newer agentVersion.
	if ok && cfg.AgentVersion != "" && cfg.AgentVersion != r.Version && r.Version != "dev" {
		return r.upgradeAgent(ctx, cfg.AgentVersion)
	}

	if r.Prereqs != nil && !r.prereqsReady {
		if err := r.Prereqs.Ensure(ctx); err != nil {
			return err
		}
		r.prereqsReady = true
	}

	if !ok {
		return nil
	}
	r.SeedAPIServers(cfg.APIServers)
	if err := r.Binaries.Ensure(ctx, cfg.KubernetesVersion); err != nil {
		return err
	}

	ok, err = r.Kubeadm.Bootstrapped()
	if err != nil {
		return err
	}
	if !ok {
		err = r.bootstrap(ctx, cfg)
	} else {
		// the only valid transition *after* bootstrapping should be upgrading the
		// kubernetes version.
		err = r.upgrade(ctx, cfg)
	}
	if err != nil {
		return err
	}

	cur, err := r.Binaries.Current()
	if err != nil || cur == "" {
		return err
	}
	return r.Binaries.Prune(cfg.KubernetesVersion, cur)
}

// readConfig returns the stored config, and false if there isn't one.
func (r *Reconciler) readConfig() (NodeConfig, bool, error) {
	data, err := os.ReadFile(r.ConfigPath)
	if errors.Is(err, fs.ErrNotExist) {
		return NodeConfig{}, false, nil
	}
	if err != nil {
		return NodeConfig{}, false, err
	}
	var cfg NodeConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return NodeConfig{}, false, fmt.Errorf("parse %s: %w", r.ConfigPath, err)
	}
	return cfg, true, nil
}

// writeConfig atomically writes cfg to ConfigPath.
func (r *Reconciler) writeConfig(cfg NodeConfig) error {
	data, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(r.ConfigPath), ".node-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), r.ConfigPath)
}

func (r *Reconciler) bootstrap(ctx context.Context, cfg NodeConfig) error {
	err := r.Binaries.UseKubelet(cfg.KubernetesVersion)
	if err != nil {
		return err
	}
	if cfg.Address == "" {
		cfg.Address, err = addressIn(cfg.Network)
		if err != nil {
			return err
		}
	}
	if cfg.Init != nil {
		return r.Kubeadm.Init(ctx, cfg)
	}
	if cfg.Join != nil {
		return r.Kubeadm.Join(ctx, cfg)
	}
	return errors.New("no init or join set in node config")
}

// addressIn returns the address this node has in network. It's an error if
// it has none, which is so until the network's interface is up.
func addressIn(network netip.Prefix) (string, error) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return "", err
	}
	for _, addr := range addrs {
		ipNet, ok := addr.(*net.IPNet)
		if !ok {
			continue
		}
		ip, ok := netip.AddrFromSlice(ipNet.IP)
		if ok && network.Contains(ip.Unmap()) {
			return ip.Unmap().String(), nil
		}
	}
	return "", fmt.Errorf("no address in network %s yet", network)
}

func (r *Reconciler) upgrade(ctx context.Context, cfg NodeConfig) error {
	cur, err := r.Binaries.Current()
	if err != nil {
		return err
	}
	if cur == "" || cur == cfg.KubernetesVersion {
		return nil
	}
	// Never go backwards, such as when an upgrade is reverted while it runs.
	curVer, err := version.ParseSemantic(cur)
	if err != nil {
		return fmt.Errorf("parse current kubelet version %q: %w", cur, err)
	}
	if c, err := curVer.Compare(cfg.KubernetesVersion); err != nil || c > 0 {
		return err
	}

	r.Log.Info("upgrading kubernetes", "from", cur, "to", cfg.KubernetesVersion, "apply", cfg.UpgradeApply)
	if cfg.UpgradeApply {
		err = r.Kubeadm.UpgradeApply(ctx, cfg.KubernetesVersion)
	} else {
		err = r.Kubeadm.UpgradeNode(ctx, cfg.KubernetesVersion)
	}
	if err != nil {
		return err
	}
	if err := r.Binaries.UseKubelet(cfg.KubernetesVersion); err != nil {
		return err
	}
	if err := restartKubelet(ctx); err != nil {
		_ = r.Binaries.UseKubelet(cur)
		return err
	}
	return nil
}

func restartKubelet(ctx context.Context) error {
	if err := runCommand(ctx, "systemctl", "daemon-reload"); err != nil {
		return err
	}
	return runCommand(ctx, "systemctl", "restart", "kubelet")
}

func (r *Reconciler) upgradeAgent(ctx context.Context, version string) error {
	if !_agentReleaseVersion.MatchString(version) {
		return fmt.Errorf("invalid agent version %q", version)
	}
	r.Log.Info("upgrading cctl-agent", "from", r.Version, "to", version)

	client := &http.Client{Timeout: _downloadTimeout}
	sumURL := fmt.Sprintf(_cctlReleaseURL, version, "checksums.txt")
	want, err := fetchChecksum(ctx, client, sumURL, "install.sh")
	if err != nil {
		return err
	}

	tmp, err := os.MkdirTemp("", "cctl-upgrade-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	script := filepath.Join(tmp, "install.sh")
	scriptURL := fmt.Sprintf(_cctlReleaseURL, version, "install.sh")
	if err := downloadFile(ctx, client, scriptURL, want, script, 0o700); err != nil {
		return err
	}

	cmd := exec.CommandContext(ctx, "sh", script)
	cmd.Env = append(os.Environ(), "CCTL_NO_RESTART=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("install.sh %s: %w\n%s", version, err, out)
	}
	return errRestart
}
