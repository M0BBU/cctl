package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"
)

const (
	_resyncInterval = 30 * time.Second
)

// ErrInvalidConfig wraps invalid config errors.
var ErrInvalidConfig = errors.New("invalid config")

// Reconciler drives the node towards the last applied NodeConfig.
type Reconciler struct {
	ConfigPath string
	Kubeadm    Kubeadm
	Binaries   Binaries
	Log        *slog.Logger
}

// Apply writes the config to the disk. Concurrent calls are safe, writes
// are atomic.
func (r *Reconciler) Apply(cfg NodeConfig) error {
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidConfig, err)
	}
	return r.writeConfig(cfg)
}

// Run reconciles the node based on the last applied config.
func (r *Reconciler) Run(ctx context.Context) error {
	t := time.NewTicker(_resyncInterval)
	defer t.Stop()
	for {
		if err := r.reconcile(ctx); err != nil && ctx.Err() == nil {
			r.Log.Warn("reconcile failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

func (r *Reconciler) reconcile(ctx context.Context) error {
	cfg, ok, err := r.readConfig()
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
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
	return r.Binaries.Prune(cfg.KubernetesVersion)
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
	if cfg.Init != nil {
		return r.Kubeadm.Init(ctx, cfg)
	}
	if cfg.Join != nil {
		return r.Kubeadm.Join(ctx, cfg)
	}
	return errors.New("no init or join set in node config")
}

func (r *Reconciler) upgrade(ctx context.Context, cfg NodeConfig) error {
	return nil
}
