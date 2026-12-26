package apiwatch

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"strconv"
	"time"

	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/utils/ptr"
)

type Watcher struct {
	Kubeconfig string
	OnChange   func([]string)
	Log        *slog.Logger
}

// Run waits for the kubeconfig, then watches until ctx is cancelled.
func (w *Watcher) Run(ctx context.Context) error {
	client, err := WaitForClient(ctx, w.Kubeconfig, w.Log)
	if err != nil || client == nil {
		return err
	}

	factory := informers.NewSharedInformerFactoryWithOptions(client, 0,
		informers.WithNamespace(metav1.NamespaceDefault),
		informers.WithTweakListOptions(func(o *metav1.ListOptions) {
			o.LabelSelector = discoveryv1.LabelServiceName + "=kubernetes"
		}),
	)
	lister := factory.Discovery().V1().EndpointSlices().Lister()
	inf := factory.Discovery().V1().EndpointSlices().Informer()

	update := func() {
		slices, err := lister.List(labels.Everything())
		if err != nil {
			w.Log.Warn("listing endpointslices", "err", err)
			return
		}
		addrs := APIServers(slices)
		if len(addrs) == 0 {
			w.Log.Warn("no ready apiserver endpoints; keeping previous list")
			return
		}
		w.OnChange(addrs)
	}
	if _, err := inf.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc:    func(any) { update() },
		UpdateFunc: func(any, any) { update() },
		DeleteFunc: func(any) { update() },
	}); err != nil {
		return err
	}

	factory.Start(ctx.Done())
	defer factory.Shutdown()

	// TODO: decide whether failing to sync should be fatal. Not syncing usually
	// means no reachable apiserver, and the proxy can keep its seed list.
	cache.WaitForCacheSync(ctx.Done(), inf.HasSynced)
	w.Log.Info("watching apiserver endpointslices")

	<-ctx.Done()
	return nil
}

// WaitForClient waits for kubeconfig to exist and builds a clientset from it.
// It returns (nil, nil) if ctx is cancelled first.
func WaitForClient(ctx context.Context, kubeconfig string, log *slog.Logger) (kubernetes.Interface, error) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		if _, err := os.Stat(kubeconfig); err == nil {
			break
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		log.Debug("waiting for kubeconfig", "path", kubeconfig)
		select {
		case <-ctx.Done():
			return nil, nil
		case <-t.C:
		}
	}

	cfg, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
	if err != nil {
		return nil, fmt.Errorf("loading kubeconfig: %w", err)
	}
	return kubernetes.NewForConfig(cfg)
}

// APIServers flattens EndpointSlices into ready host:port addresses for the
// "https" port.
func APIServers(slices []*discoveryv1.EndpointSlice) []string {
	var out []string
	for _, s := range slices {
		port := httpsPort(s)
		if port == "" {
			continue
		}
		for _, ep := range s.Endpoints {
			if !ptr.Deref(ep.Conditions.Ready, true) { // nil means ready
				continue
			}
			for _, addr := range ep.Addresses {
				out = append(out, net.JoinHostPort(addr, port))
			}
		}
	}
	return out
}

// httpsPort returns the slice's "https" port, or "" if it has none.
func httpsPort(s *discoveryv1.EndpointSlice) string {
	for _, p := range s.Ports {
		if ptr.Deref(p.Name, "") == "https" && p.Port != nil {
			return strconv.Itoa(int(*p.Port))
		}
	}
	return ""
}
