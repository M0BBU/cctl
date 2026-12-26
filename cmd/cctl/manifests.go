package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/yaml"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"

	cctlv1alpha1 "github.com/M0BBU/cctl/api/v1alpha1"
	"github.com/M0BBU/cctl/manifests"
)

const (
	_fieldManager = "cctl"
	_timeout      = 30 * time.Second
)

func newScheme() (*runtime.Scheme, error) {
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		return nil, err
	}
	if err := cctlv1alpha1.AddToScheme(scheme); err != nil {
		return nil, err
	}
	return scheme, nil
}

// kubeClient returns a controller-runtime client for the kubeconfig at path.
func kubeClient(kubeconfigPath string, scheme *runtime.Scheme) (client.Client, error) {
	cfg, err := clientcmd.BuildConfigFromFlags("", kubeconfigPath)
	if err != nil {
		return nil, err
	}
	cfg.Timeout = _timeout
	return client.New(cfg, client.Options{Scheme: scheme})
}

func applyObject(ctx context.Context, c client.Client, obj client.Object) error {
	if err := c.Patch(ctx, obj, client.Apply,
		client.FieldOwner(_fieldManager),
		client.ForceOwnership,
	); err != nil {
		return fmt.Errorf("apply %s %s: %w", obj.GetObjectKind().GroupVersionKind().Kind, obj.GetName(), err)
	}
	return nil
}

// applyManifests server-side applies every manifest in manifests.Bootstrap.
func applyManifests(ctx context.Context, c client.Client) error {
	return fs.WalkDir(manifests.Bootstrap, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		f, err := manifests.Bootstrap.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		return applyYAML(ctx, c, name, f)
	})
}

// applyYAML server-side applies every document from r.
func applyYAML(ctx context.Context, c client.Client, name string, r io.Reader) error {
	docs := yaml.NewYAMLOrJSONDecoder(r, 4096)
	for {
		var obj unstructured.Unstructured
		if err := docs.Decode(&obj.Object); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if len(obj.Object) == 0 {
			continue
		}
		if err := applyObject(ctx, c, &obj); err != nil {
			return err
		}
	}
}
