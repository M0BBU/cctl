package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ClusterName is the name of a cluster's one Cluster.
const ClusterName = "cluster"

// HetznerProviderSpec is what every server in a Hetzner Cloud cluster shares.
type HetznerProviderSpec struct {
	// Network is the name of the private network the servers are attached to.
	//
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Network string `json:"network"`
}

// ProviderSpec is the cluster's provider, and its settings.
//
// +kubebuilder:validation:MinProperties=1
// +kubebuilder:validation:MaxProperties=1
// +kubebuilder:validation:XValidation:rule="has(self.hetzner)",message="a provider must be set"
type ProviderSpec struct {
	// +optional
	Hetzner *HetznerProviderSpec `json:"hetzner,omitempty"`
}

// ClusterSpec is the cluster's infrastructure and access configuration.
type ClusterSpec struct {
	// Name names the cluster in kubeconfigs and provider server labels.
	//
	// +required
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="name can't change"
	Name string `json:"name"`
	// NetworkCIDR is the cluster network, such as 10.0.0.0/16. Every node has
	// an address in it.
	//
	// +required
	// +kubebuilder:validation:MaxLength=43
	// +kubebuilder:validation:XValidation:rule="isCIDR(self)",message="networkCIDR must be a valid CIDR, such as 10.0.0.0/16"
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="networkCIDR can't change"
	NetworkCIDR string `json:"networkCIDR"`
	// AuthorizedKeys are the SSH public keys that can log in on newly created
	// nodes for break-glass debugging.
	//
	// +optional
	// +listType=set
	// +kubebuilder:validation:MaxItems=64
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=4096
	AuthorizedKeys []string `json:"authorizedKeys,omitempty"`
	// Provider is where the cluster's hosts come from.
	//
	// +required
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="provider can't change"
	Provider ProviderSpec `json:"provider"`
}

// Cluster holds the cluster's infrastructure and access configuration. A
// cluster has one, named cluster.
//
// +kubebuilder:validation:XValidation:rule="self.metadata.name == 'cluster'",message="a cluster has one Cluster, named cluster"
// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Cluster
// +kubebuilder:printcolumn:name="Cluster",type=string,JSONPath=`.spec.name`
// +kubebuilder:printcolumn:name="Network",type=string,JSONPath=`.spec.networkCIDR`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type Cluster struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// +required
	Spec ClusterSpec `json:"spec"`
}

// +kubebuilder:object:root=true
type ClusterList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Cluster `json:"items"`
}

func init() {
	SchemeBuilder.Register(&Cluster{}, &ClusterList{})
}
