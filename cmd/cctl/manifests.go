package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"time"

	"golang.org/x/crypto/ssh"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/restmapper"
	"k8s.io/client-go/tools/clientcmd"
)

const (
	_apiserverAddr = "127.0.0.1:6443"
	_fieldManager = "cctl"

	_timeout = 30 * time.Second
)

// _manifests is the minimal manifests to bootstrap the cluster.
// flannel.yaml is pinned in flake.nix.
//
//go:embed manifests/*.yaml
var _manifests embed.FS

// kubeClients returns clients for kubeconfig's cluster.
func kubeClients(node *ssh.Client, kubeconfig []byte) (dynamic.Interface, discovery.DiscoveryInterface, error) {
	cfg, err := clientcmd.RESTConfigFromKubeConfig(kubeconfig)
	if err != nil {
		return nil, nil, err
	}
	cfg.Dial = func(ctx context.Context, _, _ string) (net.Conn, error) {
		return node.DialContext(ctx, "tcp", _apiserverAddr)
	}
	cfg.Timeout = _timeout

	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, nil, err
	}
	disco, err := discovery.NewDiscoveryClientForConfig(cfg)
	if err != nil {
		return nil, nil, err
	}
	return dyn, disco, nil
}

// applyManifests applies every object in _manifests. It uses server-side
// apply, so running it again changes nothing.
func applyManifests(ctx context.Context, dyn dynamic.Interface, disco discovery.DiscoveryInterface) error {
	groups, err := restmapper.GetAPIGroupResources(disco)
	if err != nil {
		return err
	}
	mapper := restmapper.NewDiscoveryRESTMapper(groups)
	opts := metav1.ApplyOptions{
		FieldManager: _fieldManager,
		Force: true,
	}

	names, err := fs.Glob(_manifests, "manifests/*.yaml")
	if err != nil {
		return err
	}
	for _, name := range names {
		f, err := _manifests.Open(name)
		if err != nil {
			return err
		}
		docs := yaml.NewYAMLOrJSONDecoder(f, 4096)
		for {
			var obj unstructured.Unstructured
			if err := docs.Decode(&obj.Object); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			if len(obj.Object) == 0 {
				continue
			}

			gvk := obj.GroupVersionKind()
			mapping, err := mapper.RESTMapping(gvk.GroupKind(), gvk.Version)
			if err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}

			var objects dynamic.ResourceInterface = dyn.Resource(mapping.Resource)
			if mapping.Scope.Name() == meta.RESTScopeNameNamespace {
				objects = dyn.Resource(mapping.Resource).Namespace(obj.GetNamespace())
			}
			if _, err := objects.Apply(ctx, obj.GetName(), &obj, opts); err != nil {
				return fmt.Errorf("apply %s %s: %w", gvk.Kind, obj.GetName(), err)
			}
		}
	}
	return nil
}
