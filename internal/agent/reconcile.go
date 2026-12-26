package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	_resyncInterval = 30 * time.Second

	// _pkiDir is where kubeadm looks for certificates and keys.
	_pkiDir = "/etc/kubernetes/pki"
)

// ErrInvalidConfig wraps invalid config errors.
var ErrInvalidConfig = errors.New("invalid config")

// Reconciler drives the node towards the last applied NodeConfig.
type Reconciler struct {
	ConfigPath string
	Prereqs    Prereqs
	Kubeadm    Kubeadm
	Binaries   Binaries
	// SeedAPIServers gives the apiserver proxy the config's apiservers, which
	// it uses until it discovers the cluster's own.
	SeedAPIServers func([]string)
	Log            *slog.Logger

	prereqsReady bool
	triggerOnce  sync.Once
	trigger      chan struct{}
}

func (r *Reconciler) triggerCh() chan struct{} {
	r.triggerOnce.Do(func() {
		r.trigger = make(chan struct{}, 1)
	})
	return r.trigger
}

// Apply writes the config to the disk and wakes the reconciler. Concurrent
// calls are safe, writes are atomic.
func (r *Reconciler) Apply(cfg NodeConfig) error {
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidConfig, err)
	}
	if err := r.writeConfig(cfg); err != nil {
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
		if err := r.reconcile(ctx); err != nil && ctx.Err() == nil {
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

func (r *Reconciler) reconcile(ctx context.Context) error {
	if r.Prereqs != nil && !r.prereqsReady {
		if err := r.Prereqs.Ensure(ctx); err != nil {
			return err
		}
		r.prereqsReady = true
	}

	cfg, ok, err := r.readConfig()
	if err != nil {
		return err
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
	if cfg.PKI != nil {
		if err := writePKI(_pkiDir, *cfg.PKI); err != nil {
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
	return nil
}

// pkiFile is one of the files kubeadm keeps a PKI in.
type pkiFile struct {
	name string
	data *string
	perm fs.FileMode
}

// pkiFiles lists pki's files with kubeadm's names, pointing into pki so they
// can be read or written.
func pkiFiles(pki *PKI) []pkiFile {
	return []pkiFile{
		{"ca.crt", &pki.CA.Cert, 0o644},
		{"ca.key", &pki.CA.Key, 0o600},
		{"front-proxy-ca.crt", &pki.FrontProxyCA.Cert, 0o644},
		{"front-proxy-ca.key", &pki.FrontProxyCA.Key, 0o600},
		{"etcd/ca.crt", &pki.EtcdCA.Cert, 0o644},
		{"etcd/ca.key", &pki.EtcdCA.Key, 0o600},
		// The service account "cert" is the public key.
		{"sa.pub", &pki.ServiceAccount.Cert, 0o644},
		{"sa.key", &pki.ServiceAccount.Key, 0o600},
	}
}

// writePKI writes pki where kubeadm looks for it, so it signs this node's
// certificates with the cluster's CAs instead of generating its own.
func writePKI(dir string, pki PKI) error {
	for _, f := range pkiFiles(&pki) {
		path := filepath.Join(dir, f.name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(*f.data), f.perm); err != nil {
			return fmt.Errorf("write %s: %w", path, err)
		}
	}
	return nil
}
