package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"

	"github.com/M0BBU/cctl/internal/agent"
	"github.com/M0BBU/cctl/internal/apiproxy"
	"github.com/M0BBU/cctl/internal/apiwatch"
	"github.com/M0BBU/cctl/internal/nodewatch"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if err := run(); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, "cctl-agent:", err)
		os.Exit(1)
	}
}

func run() error {
	fs := flag.NewFlagSet("cctl-agent", flag.ContinueOnError)
	configPath := fs.String("config", "/etc/cctl-agent/config.yaml", "config file for cctl agent")
	showVersion := fs.Bool("version", false, "print the version and exit")
	if err := fs.Parse(os.Args[1:]); err != nil {
		return err
	}

	if *showVersion {
		fmt.Println(version)
		return nil
	}
	cfg, err := loadConfig(*configPath)
	if err != nil {
		return err
	}

	name, err := os.Hostname()
	if err != nil {
		return fmt.Errorf("hostname unavailable: %w", err)
	}

	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	log.Info("starting cctl-agent", "version", version, "node", name)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	proxyAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(cfg.ProxyPort))
	p := &apiproxy.Proxy{
		Addr:      proxyAddr,
		StatePath: filepath.Join(cfg.StateDir, "apiservers.json"),
		Log:       log.With("component", "apiproxy"),
	}
	r := &agent.Reconciler{
		ConfigPath: filepath.Join(cfg.StateDir, agent.NodeConfigFile),
		Version:    version,
		Prereqs: &agent.HostPrereqs{
			StateDir: cfg.StateDir,
			Log:      log.With("component", "prereqs"),
		},
		Kubeadm: &agent.KubeadmCLI{
			Dir:      cfg.BinDir,
			Endpoint: proxyAddr,
			Log:      log.With("component", "kubeadm"),
		},
		Binaries: &agent.ReleaseBinaries{
			Dir: cfg.BinDir,
			Log: log.With("component", "binaries"),
		},
		SeedAPIServers: p.SetSeeds,
		Log:            log.With("component", "reconciler"),
	}
	a := &agent.Agent{
		Addr:       cfg.Listen,
		NodeName:   name,
		Version:    version,
		StateDir:   cfg.StateDir,
		Log:        log,
		Reconciler: r,
	}
	w := &apiwatch.Watcher{
		Kubeconfig: cfg.Kubeconfig,
		OnChange:   p.SetDiscovered,
		Log:        log.With("component", "apiwatch"),
	}
	nw := &nodewatch.Watcher{
		Kubeconfig: cfg.Kubeconfig,
		NodeName:   name,
		Version:    version,
		Store:      r,
		Log:        log.With("component", "nodewatch"),
	}
	servers := []func(context.Context) error{
		a.Serve,
		p.Serve,
		w.Run,
		nw.Run,
		r.Run,
	}
	return startServers(ctx, servers)
}

func startServers(ctx context.Context, servers []func(context.Context) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	errs := make(chan error, len(servers))
	for _, serve := range servers {
		go func() { errs <- serve(ctx) }()
	}

	err := <-errs
	cancel()
	for range len(servers) - 1 {
		err = errors.Join(err, <-errs)
	}
	return err
}
