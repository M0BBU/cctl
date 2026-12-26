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
	k8sversion "k8s.io/apimachinery/pkg/util/version"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	cctlv1alpha1 "github.com/M0BBU/cctl/api/v1alpha1"
	"github.com/M0BBU/cctl/internal/agent"
	"github.com/M0BBU/cctl/internal/apiwatch"
)

const (
	// _joinTokenTTL is how long a new host has to join the cluster.
	_joinTokenTTL = time.Hour
	_machineLabel = "cctl.cleinad.com/machine"
)

// bootstrap is a small struct that contains the neccessary info to bootstrap a
// new node.
type bootstrap struct {
	AgentVersion   string
	AuthorizedKeys []string
	NodeConfig     agent.NodeConfig
}

// bootstrapConfig returns the bootstrap info for a new machine.
func (r *MachineReconciler) bootstrapConfig(
	ctx context.Context,
	machine *cctlv1alpha1.Machine,
) (bootstrap, error) {
	if machine.Spec.Role != cctlv1alpha1.RoleWorker {
		return bootstrap{}, fmt.Errorf("can't create a %s machine yet", machine.Spec.Role)
	}

	var cluster cctlv1alpha1.Cluster
	if err := r.APIReader.Get(ctx, client.ObjectKey{
		Name: cctlv1alpha1.ClusterName,
	}, &cluster); err != nil {
		return bootstrap{}, err
	}

	var version cctlv1alpha1.ClusterVersion
	if err := r.Client.Get(ctx, client.ObjectKey{
		Name: cctlv1alpha1.ClusterVersionName,
	}, &version); err != nil {
		return bootstrap{}, err
	}

	kubeVersion, err := r.workerKubernetesVersion(ctx)
	if err != nil {
		return bootstrap{}, err
	}
	servers, err := r.apiservers(ctx)
	if err != nil {
		return bootstrap{}, err
	}
	caCertHash, err := r.caCertHash(ctx)
	if err != nil {
		return bootstrap{}, err
	}
	token, err := r.newJoinToken(ctx, machine)
	if err != nil {
		return bootstrap{}, err
	}
	return bootstrap{
		AgentVersion:   version.Spec.AgentVersion,
		AuthorizedKeys: cluster.Spec.AuthorizedKeys,
		NodeConfig: agent.NodeConfig{
			KubernetesVersion: kubeVersion,
			APIServers:        servers,
			Network:           r.NetworkCIDR,
			Role:              agent.RoleWorker,
			Join: &agent.Join{
				Token:      token,
				CACertHash: caCertHash,
			},
		},
	}, nil
}

// workerKubernetesVersion returns the lowest kubelet version among control
// plane nodes so a new worker never joins with a kubelet newer than the
// control plane during an upgrade.
func (r *MachineReconciler) workerKubernetesVersion(ctx context.Context) (string, error) {
	var list corev1.NodeList
	if err := r.Client.List(ctx, &list, client.HasLabels{_controlPlaneLabel}); err != nil {
		return "", err
	}
	var (
		lowest    *k8sversion.Version
		lowestRaw string
	)
	for i := range list.Items {
		raw := list.Items[i].Status.NodeInfo.KubeletVersion
		v, err := k8sversion.ParseSemantic(raw)
		if err != nil {
			continue
		}
		if lowest == nil || v.LessThan(lowest) {
			lowest = v
			lowestRaw = raw
		}
	}
	if lowestRaw == "" {
		return "", errors.New("no control plane nodes with a valid kubelet version")
	}
	return lowestRaw, nil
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

// caCertHash returns the hash of the cluster CA's public key, the joining node
// uses it to verify.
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

// newJoinToken returns a bootstrap token the machine's host can join the
// cluster with, reusing an existing valid one if present. Expires within an
// hour.
func (r *MachineReconciler) newJoinToken(
	ctx context.Context,
	machine *cctlv1alpha1.Machine,
) (string, error) {
	existing, err := r.getJoinToken(ctx, machine)
	if err != nil {
		return "", err
	}
	if existing != nil {
		return string(existing.Data["token-id"]) + "." + string(existing.Data["token-secret"]), nil
	}

	// A token is 6 characters of ID and 16 of secret, lowercase letters and
	// digits. rand.Text returns 26 of those in uppercase.
	text := strings.ToLower(rand.Text())
	id, secret := text[:6], text[6:22]
	s := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: metav1.NamespaceSystem,
			Name:      "bootstrap-token-" + id,
			Labels:    map[string]string{_machineLabel: machine.Name},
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
	}
	if err := controllerutil.SetControllerReference(machine, s, r.Client.Scheme()); err != nil {
		return "", err
	}
	if err := r.Client.Create(ctx, s); err != nil {
		return "", err
	}
	return id + "." + secret, nil
}

// deleteJoinToken deletes the machine's bootstrap token, if one exists.
func (r *MachineReconciler) deleteJoinToken(
	ctx context.Context,
	machine *cctlv1alpha1.Machine,
) error {
	s, err := r.getJoinToken(ctx, machine)
	if err != nil || s == nil {
		return err
	}
	return client.IgnoreNotFound(r.Client.Delete(ctx, s))
}

// getJoinToken returns the machine's active bootstrap token Secret, or nil if
// none exists.
func (r *MachineReconciler) getJoinToken(
	ctx context.Context,
	machine *cctlv1alpha1.Machine,
) (*corev1.Secret, error) {
	var list corev1.SecretList
	err := r.APIReader.List(ctx, &list,
		client.InNamespace(metav1.NamespaceSystem),
		client.MatchingLabels{_machineLabel: machine.Name},
	)
	if err != nil {
		return nil, err
	}
	for i := range list.Items {
		s := &list.Items[i]
		if !s.DeletionTimestamp.IsZero() {
			continue
		}
		if exp, err := time.Parse(time.RFC3339, string(s.Data["expiration"])); err == nil && time.Now().After(exp) {
			continue
		}
		if len(s.Data["token-id"]) > 0 && len(s.Data["token-secret"]) > 0 {
			return s, nil
		}
	}
	return nil, nil
}
