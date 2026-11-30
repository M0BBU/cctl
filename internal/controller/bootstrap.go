package controller

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	cctlv1alpha1 "github.com/M0BBU/cctl/api/v1alpha1"
	"github.com/M0BBU/cctl/internal/agent"
	"github.com/M0BBU/cctl/internal/apiwatch"
	"github.com/M0BBU/cctl/internal/cloudinit"
)

// _joinTokenTTL is how long a new host has to join the cluster.
const _joinTokenTTL = time.Hour

// userData returns the cloud-init that makes the machine's host join the
// cluster, on the cluster's versions. Each call makes a new join token.
func (r *MachineReconciler) userData(ctx context.Context, machine *cctlv1alpha1.Machine) ([]byte, error) {
	// A control plane node needs the cluster's CA keys, which don't belong in
	// cloud-init.
	if machine.Spec.Role != cctlv1alpha1.RoleWorker {
		return nil, fmt.Errorf("can't create a %s machine yet", machine.Spec.Role)
	}
	var version cctlv1alpha1.ClusterVersion
	if err := r.Client.Get(ctx, client.ObjectKey{Name: cctlv1alpha1.ClusterVersionName}, &version); err != nil {
		return nil, err
	}
	apiservers, err := r.apiservers(ctx)
	if err != nil {
		return nil, err
	}
	caCertHash, err := r.caCertHash(ctx)
	if err != nil {
		return nil, err
	}
	token, err := r.newJoinToken(ctx, machine)
	if err != nil {
		return nil, err
	}
	return cloudinit.Render(cloudinit.Config{
		AgentVersion: version.Spec.AgentVersion,
		NodeConfig: &agent.NodeConfig{
			KubernetesVersion: version.Spec.KubernetesVersion,
			APIServers:        apiservers,
			Network:           r.NetworkCIDR,
			Role:              agent.RoleWorker,
			Join: &agent.Join{
				Token:      token,
				CACertHash: caCertHash,
			},
		},
	})
}

// apiservers returns the cluster's apiservers, as host:port.
func (r *MachineReconciler) apiservers(ctx context.Context) ([]string, error) {
	var list discoveryv1.EndpointSliceList
	err := r.APIReader.List(ctx, &list,
		client.InNamespace(metav1.NamespaceDefault),
		client.MatchingLabels{discoveryv1.LabelServiceName: "kubernetes"},
	)
	if err != nil {
		return nil, err
	}
	slices := make([]*discoveryv1.EndpointSlice, len(list.Items))
	for i := range list.Items {
		slices[i] = &list.Items[i]
	}
	apiservers := apiwatch.APIServers(slices)
	if len(apiservers) == 0 {
		return nil, errors.New("no ready apiserver endpoints")
	}
	return apiservers, nil
}

// caCertHash returns the hash of the cluster CA's public key, which a joining
// node checks the cluster against.
func (r *MachineReconciler) caCertHash(ctx context.Context) (string, error) {
	var configMap corev1.ConfigMap
	key := client.ObjectKey{Namespace: metav1.NamespaceSystem, Name: "kube-root-ca.crt"}
	if err := r.APIReader.Get(ctx, key, &configMap); err != nil {
		return "", err
	}
	block, _ := pem.Decode([]byte(configMap.Data["ca.crt"]))
	if block == nil {
		return "", fmt.Errorf("ConfigMap %s: no certificate", key.Name)
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", fmt.Errorf("ConfigMap %s: %w", key.Name, err)
	}
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// newJoinToken creates a bootstrap token the machine's host can join the
// cluster with, and returns it. The cluster deletes it when it expires.
func (r *MachineReconciler) newJoinToken(ctx context.Context, machine *cctlv1alpha1.Machine) (string, error) {
	// A token is 6 characters of ID and 16 of secret, lowercase letters and
	// digits. rand.Text returns 26 of those in uppercase.
	text := strings.ToLower(rand.Text())
	id, secret := text[:6], text[6:22]
	err := r.Client.Create(ctx, &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: metav1.NamespaceSystem,
			Name:      "bootstrap-token-" + id,
		},
		Type: corev1.SecretTypeBootstrapToken,
		StringData: map[string]string{
			"description":                    "join token for machine " + machine.Name,
			"token-id":                       id,
			"token-secret":                   secret,
			"expiration":                     time.Now().Add(_joinTokenTTL).UTC().Format(time.RFC3339),
			"usage-bootstrap-authentication": "true",
			"usage-bootstrap-signing":        "true",
			// The group kubeadm init lets join as a node.
			"auth-extra-groups": "system:bootstrappers:kubeadm:default-node-token",
		},
	})
	if err != nil {
		return "", err
	}
	return id + "." + secret, nil
}
