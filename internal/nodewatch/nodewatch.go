package nodewatch

import (
	"context"
	"encoding/json"
	"log/slog"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/cache"

	cctlv1alpha1 "github.com/M0BBU/cctl/api/v1alpha1"
	"github.com/M0BBU/cctl/internal/agent"
	"github.com/M0BBU/cctl/internal/apiwatch"
)

// ConfigStore reads and updates the node's persisted NodeConfig.
type ConfigStore interface {
	Config() (agent.NodeConfig, bool, error)
	Apply(agent.NodeConfig) error
}

// Watcher watches this node's Kubernetes Node object, reports the running
// cctl-agent version, and applies desired version annotations into NodeConfig.
type Watcher struct {
	Kubeconfig string
	NodeName   string
	Version    string
	Store      ConfigStore
	Log        *slog.Logger
}

// Run waits for Kubeconfig, then watches this node until ctx is cancelled.
func (w *Watcher) Run(ctx context.Context) error {
	client, err := apiwatch.WaitForClient(ctx, w.Kubeconfig, w.Log)
	if err != nil || client == nil {
		return err
	}

	factory := informers.NewSharedInformerFactoryWithOptions(client, 0,
		informers.WithTweakListOptions(func(o *metav1.ListOptions) {
			o.FieldSelector = fields.OneTermEqualSelector("metadata.name", w.NodeName).String()
		}),
	)
	inf := factory.Core().V1().Nodes().Informer()

	handle := func(obj any) {
		node, ok := obj.(*corev1.Node)
		if !ok {
			return
		}
		if err := w.reportVersion(ctx, client, node); err != nil {
			w.Log.Warn("reporting agent version", "err", err)
		}
		if err := w.syncDesired(node); err != nil {
			w.Log.Warn("syncing desired versions", "err", err)
		}
	}
	if _, err := inf.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc:    handle,
		UpdateFunc: func(_, newObj any) { handle(newObj) },
	}); err != nil {
		return err
	}

	factory.Start(ctx.Done())
	defer factory.Shutdown()

	cache.WaitForCacheSync(ctx.Done(), inf.HasSynced)
	w.Log.Info("watching node", "node", w.NodeName)

	<-ctx.Done()
	return nil
}

func (w *Watcher) reportVersion(
	ctx context.Context,
	client kubernetes.Interface,
	node *corev1.Node,
) error {
	if node.Annotations[cctlv1alpha1.AgentVersionAnnotation] != w.Version {
		patch, err := json.Marshal(map[string]any{
			"metadata": map[string]any{
				"annotations": map[string]string{
					cctlv1alpha1.AgentVersionAnnotation: w.Version,
				},
			},
		})
		if err != nil {
			return err
		}
		if _, err := client.CoreV1().Nodes().Patch(ctx, w.NodeName,
			types.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
			return err
		}
	}
	return nil
}

func (w *Watcher) syncDesired(node *corev1.Node) error {
	cfg, ok, err := w.Store.Config()
	if err != nil || !ok {
		return err
	}
	var (
		desiredK8s string
		desiredCctl string
		upgradeApply bool

		changed bool
	)
	desiredK8s = node.Annotations[cctlv1alpha1.DesiredKubernetesVersionAnnotation]
	desiredCctl = node.Annotations[cctlv1alpha1.DesiredAgentVersionAnnotation]
	upgradeApply = node.Annotations[cctlv1alpha1.UpgradeModeAnnotation] == "apply"

	if desiredK8s != "" && desiredK8s != cfg.KubernetesVersion {
		cfg.KubernetesVersion = desiredK8s
		changed = true
	}
	if desiredCctl != "" && desiredCctl != cfg.AgentVersion {
		cfg.AgentVersion = desiredCctl
		changed = true
	}
	if upgradeApply != cfg.UpgradeApply {
		cfg.UpgradeApply = upgradeApply
		changed = true
	}
	if changed {
		return w.Store.Apply(cfg)
	}
	return nil
}
