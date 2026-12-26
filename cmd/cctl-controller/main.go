package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/netip"
	"os"

	"github.com/go-logr/logr"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"

	cctlv1alpha1 "github.com/M0BBU/cctl/api/v1alpha1"
	"github.com/M0BBU/cctl/internal/controller"
	"github.com/M0BBU/cctl/internal/provider"
	"github.com/M0BBU/cctl/internal/provider/hetzner"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "cctl-controller:", err)
		os.Exit(1)
	}
}

func run() error {
	leaderElect := flag.Bool("leader-elect", false, "run only while holding the leader lease, for more than one replica")
	flag.Parse()

	ctrl.SetLogger(logr.FromSlogHandler(slog.NewJSONHandler(os.Stderr, nil)))

	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		return err
	}
	if err := cctlv1alpha1.AddToScheme(scheme); err != nil {
		return err
	}

	cfg, err := ctrl.GetConfig()
	if err != nil {
		return err
	}
	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme: scheme,
		// Reading a type no controller watches is an error, not a new cache.
		Cache:                   cache.Options{ReaderFailOnMissingInformer: true},
		LeaderElection:          *leaderElect,
		LeaderElectionID:        "cctl-controller",
		LeaderElectionNamespace: "kube-system",
	})
	if err != nil {
		return err
	}

	pools := &controller.MachinePoolReconciler{
		Client:    mgr.GetClient(),
		APIReader: mgr.GetAPIReader(),
	}
	if err := pools.SetupWithManager(mgr); err != nil {
		return err
	}

	ctx := ctrl.SetupSignalHandler()
	cluster, err := loadCluster(ctx, mgr.GetAPIReader())
	if err != nil {
		return err
	}
	networkCIDR, err := netip.ParsePrefix(cluster.Spec.NetworkCIDR)
	if err != nil {
		return fmt.Errorf("Cluster %s: invalid networkCIDR: %w", cluster.Name, err)
	}
	provider, err := newProvider(cluster)
	if err != nil {
		return err
	}
	machines := &controller.MachineReconciler{
		Client:      mgr.GetClient(),
		APIReader:   mgr.GetAPIReader(),
		Provider:    provider,
		NetworkCIDR: networkCIDR,
		Events:      mgr.GetEventRecorder("cctl-controller"),
	}
	if err := machines.SetupWithManager(mgr); err != nil {
		return err
	}

	upgrader := &controller.UpgradeReconciler{
		Client:    mgr.GetClient(),
		APIReader: mgr.GetAPIReader(),
	}
	if err := upgrader.SetupWithManager(mgr); err != nil {
		return err
	}

	ctrl.Log.Info("starting cctl-controller", "version", version)
	return mgr.Start(ctx)
}

// loadCluster returns the cluster's Cluster resource.
func loadCluster(ctx context.Context, reader client.Reader) (*cctlv1alpha1.Cluster, error) {
	var cluster cctlv1alpha1.Cluster
	key := client.ObjectKey{Name: cctlv1alpha1.ClusterName}
	if err := reader.Get(ctx, key, &cluster); err != nil {
		return nil, err
	}
	return &cluster, nil
}

// newProvider returns the provider the cluster's hosts come from.
func newProvider(cluster *cctlv1alpha1.Cluster) (provider.Provider, error) {
	switch p := cluster.Spec.Provider; {
	case p.Hetzner != nil:
		return hetzner.New(cluster.Spec.Name, p.Hetzner.Network)
	default:
		return nil, fmt.Errorf("Cluster %s: no provider", cluster.Name)
	}
}
