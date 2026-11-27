package agent

import (
	"context"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

// asYAML returns v as kubeadm would read it from its --config file.
func asYAML(t *testing.T, v any) map[string]any {
	t.Helper()
	data, err := yaml.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := yaml.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestInitConfig(t *testing.T) {
	initCfg, clusterCfg := initConfig(NodeConfig{
		KubernetesVersion: "v1.36.0",
		Address:           "10.0.0.3",
		Role:              RoleControlPlane,
		Init:              &Init{PodCIDR: "10.244.0.0/16"},
	}, "127.0.0.1:7045")

	got := asYAML(t, initCfg)
	want := map[string]any{
		"apiVersion":       "kubeadm.k8s.io/v1beta4",
		"kind":             "InitConfiguration",
		"localAPIEndpoint": map[string]any{"advertiseAddress": "10.0.0.3"},
		"nodeRegistration": map[string]any{"kubeletExtraArgs": []any{
			map[string]any{"name": "node-ip", "value": "10.0.0.3"},
		}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("InitConfiguration = %v, want %v", got, want)
	}

	got = asYAML(t, clusterCfg)
	want = map[string]any{
		"apiVersion":           "kubeadm.k8s.io/v1beta4",
		"kind":                 "ClusterConfiguration",
		"kubernetesVersion":    "v1.36.0",
		"controlPlaneEndpoint": "127.0.0.1:7045",
		"networking":           map[string]any{"podSubnet": "10.244.0.0/16"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ClusterConfiguration = %v, want %v", got, want)
	}
}

func TestJoinConfig(t *testing.T) {
	for role, wantControlPlane := range map[Role]bool{
		RoleControlPlane: true,
		RoleWorker:       false,
	} {
		t.Run(string(role), func(t *testing.T) {
			got := asYAML(t, joinConfig(NodeConfig{
				Address: "10.0.0.4",
				Role:    role,
				Join:    &Join{Token: "abcdef.0123456789abcdef", CACertHash: "sha256:00"},
			}, "127.0.0.1:7045"))
			want := map[string]any{
				"apiVersion": "kubeadm.k8s.io/v1beta4",
				"kind":       "JoinConfiguration",
				"discovery": map[string]any{"bootstrapToken": map[string]any{
					"apiServerEndpoint": "127.0.0.1:7045",
					"token":             "abcdef.0123456789abcdef",
					"caCertHashes":      []any{"sha256:00"},
				}},
				"nodeRegistration": map[string]any{"kubeletExtraArgs": []any{
					map[string]any{"name": "node-ip", "value": "10.0.0.4"},
				}},
			}
			if wantControlPlane {
				want["controlPlane"] = map[string]any{
					"localAPIEndpoint": map[string]any{"advertiseAddress": "10.0.0.4"},
				}
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("joinConfig() = %v, want %v", got, want)
			}
		})
	}
}

func TestKubeadmRunError(t *testing.T) {
	k := &KubeadmCLI{Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	err := k.run(context.Background(), "sh", "-c", "echo preflight failed; exit 1")
	if err == nil || !strings.Contains(err.Error(), "preflight failed") {
		t.Fatalf("run() = %v, want an error with kubeadm's output", err)
	}
}
