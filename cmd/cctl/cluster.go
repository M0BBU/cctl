package main

import (
	"context"
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"sigs.k8s.io/yaml"

	"github.com/M0BBU/cctl/internal/clusterconfig"
)

// applyClusterConfig stores the bootstrap config in the cluster, for the
// controller to set up later nodes from.
func applyClusterConfig(ctx context.Context, dyn dynamic.Interface, cluster *clusterconfig.Config) error {
	data, err := yaml.Marshal(cluster)
	if err != nil {
		return err
	}
	obj := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1",
		"kind":       "ConfigMap",
		"metadata": map[string]any{
			"name":      clusterconfig.ConfigMap,
			"namespace": clusterconfig.Namespace,
		},
		"data": map[string]any{clusterconfig.Key: string(data)},
	}}
	configMaps := dyn.Resource(schema.GroupVersionResource{Version: "v1", Resource: "configmaps"})
	opts := metav1.ApplyOptions{FieldManager: _fieldManager, Force: true}
	if _, err := configMaps.Namespace(clusterconfig.Namespace).Apply(ctx, clusterconfig.ConfigMap, obj, opts); err != nil {
		return fmt.Errorf("apply ConfigMap %s: %w", clusterconfig.ConfigMap, err)
	}
	return nil
}
