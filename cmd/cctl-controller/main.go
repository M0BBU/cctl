// Command cctl-controller reconciles a cluster's machines.
package main

import (
	"flag"
	"fmt"
	"log/slog"
	"os"

	"github.com/go-logr/logr"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"

	cctlv1alpha1 "github.com/M0BBU/cctl/api/v1alpha1"
	"github.com/M0BBU/cctl/internal/controller"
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
	pools := &controller.MachinePoolReconciler{Client: mgr.GetClient(), APIReader: mgr.GetAPIReader()}
	if err := pools.SetupWithManager(mgr); err != nil {
		return err
	}
	if err := (&controller.MachineReconciler{Client: mgr.GetClient()}).SetupWithManager(mgr); err != nil {
		return err
	}
	if err := (&controller.UpgradeReconciler{Client: mgr.GetClient()}).SetupWithManager(mgr); err != nil {
		return err
	}

	ctrl.Log.Info("starting cctl-controller", "version", version)
	return mgr.Start(ctrl.SetupSignalHandler())
}
