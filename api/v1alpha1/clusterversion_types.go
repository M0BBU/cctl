package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ClusterVersionName is the name of a cluster's one ClusterVersion.
const ClusterVersionName = "cluster"

// The annotations on a node that an upgrade goes by. The Kubernetes version a
// node runs isn't one of them: its kubelet reports that in the node's status.
const (
	// DesiredKubernetesVersionAnnotation is the Kubernetes version the node
	// should move to. The upgrade controller sets it, on one node at a time,
	// and the node's agent acts on it.
	DesiredKubernetesVersionAnnotation = "cctl.cleinad.com/desired-kubernetes-version"
	// DesiredAgentVersionAnnotation is the same, for the node's agent.
	DesiredAgentVersionAnnotation = "cctl.cleinad.com/desired-agent-version"
	// UpgradeModeAnnotation tells a node whether to run `kubeadm upgrade apply`
	// ("apply", for the first control-plane node) or `kubeadm upgrade node`
	// ("node", the default).
	UpgradeModeAnnotation = "cctl.cleinad.com/upgrade-mode"
	// AgentVersionAnnotation is the agent the node runs. The agent sets it.
	AgentVersionAnnotation = "cctl.cleinad.com/agent-version"
)

// The conditions of a ClusterVersion. The upgrade controller sets them.
const (
	// ClusterVersionKubernetesReady is whether every node runs the spec's
	// Kubernetes version.
	ClusterVersionKubernetesReady = "KubernetesReady"
	// ClusterVersionAgentReady is whether every node runs the spec's agent.
	ClusterVersionAgentReady = "AgentReady"
)

// ClusterVersionSpec is the versions that are wanted.
type ClusterVersionSpec struct {
	// KubernetesVersion is the version every node should run, such as v1.36.0.
	//
	// +required
	// +kubebuilder:validation:MaxLength=32
	// +kubebuilder:validation:Pattern=`^v\d+\.\d+\.\d+$`
	// +kubebuilder:validation:XValidation:rule="int(self.substring(1).split('.')[0]) == int(oldSelf.substring(1).split('.')[0])",message="cannot change Kubernetes major version"
	// +kubebuilder:validation:XValidation:rule="int(self.substring(1).split('.')[1]) <= int(oldSelf.substring(1).split('.')[1]) + 1",message="cannot skip Kubernetes minor versions"
	// +kubebuilder:validation:XValidation:rule="int(self.substring(1).split('.')[1]) > int(oldSelf.substring(1).split('.')[1]) || (int(self.substring(1).split('.')[1]) == int(oldSelf.substring(1).split('.')[1]) && int(self.substring(1).split('.')[2]) >= int(oldSelf.substring(1).split('.')[2]))",message="cannot downgrade Kubernetes version"
	KubernetesVersion string `json:"kubernetesVersion"`
	// AgentVersion is the cctl-agent release every node should run, such as
	// v0.1.0.
	//
	// +kubebuilder:validation:Pattern=`^v\d+\.\d+\.\d+$`
	AgentVersion string `json:"agentVersion"`
}

// ComponentStatus is how far the nodes are from one of the spec's versions.
type ComponentStatus struct {
	// UpdatedNodes is how many nodes run the spec's version.
	//
	// +optional
	// +kubebuilder:default=0
	UpdatedNodes int32 `json:"updatedNodes"`
}

// ClusterVersionStatus is how far the nodes are from the spec.
type ClusterVersionStatus struct {
	// ObservedGeneration is the spec the rest of the status was worked out
	// from. Until it equals metadata.generation, the status is out of date.
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	// Nodes is how many nodes the cluster has.
	//
	// +optional
	// +kubebuilder:default=0
	Nodes int32 `json:"nodes"`
	// Kubernetes is how far they are from spec.kubernetesVersion.
	//
	// +optional
	// +kubebuilder:default={}
	Kubernetes ComponentStatus `json:"kubernetes"`
	// Agent is how far they are from spec.agentVersion.
	//
	// +optional
	// +kubebuilder:default={}
	Agent ComponentStatus `json:"agent"`
	// Conditions say how each upgrade is doing, and why.
	//
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// ClusterVersion is the versions a cluster's nodes should run. A new machine
// starts on them, and changing them upgrades the nodes in place, one at a
// time. A cluster has one, named cluster.
//
// +kubebuilder:validation:XValidation:rule="self.metadata.name == 'cluster'",message="a cluster has one ClusterVersion, named cluster"
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster
// +kubebuilder:printcolumn:name="Kubernetes",type=string,JSONPath=`.spec.kubernetesVersion`
// +kubebuilder:printcolumn:name="Agent",type=string,JSONPath=`.spec.agentVersion`
// +kubebuilder:printcolumn:name="Nodes",type=integer,JSONPath=`.status.nodes`
// +kubebuilder:printcolumn:name="Kubernetes-Ready",type=string,JSONPath=`.status.conditions[?(@.type=="KubernetesReady")].status`
// +kubebuilder:printcolumn:name="Agent-Ready",type=string,JSONPath=`.status.conditions[?(@.type=="AgentReady")].status`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type ClusterVersion struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   ClusterVersionSpec   `json:"spec"`
	Status ClusterVersionStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type ClusterVersionList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ClusterVersion `json:"items"`
}

func init() {
	SchemeBuilder.Register(&ClusterVersion{}, &ClusterVersionList{})
}
