package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Role is what a machine does in the cluster.
//
// +kubebuilder:validation:Enum=control-plane;worker
type Role string

const (
	RoleControlPlane Role = "control-plane"
	RoleWorker       Role = "worker"
)

// Provider says where a machine's server comes from. Exactly one field is
// set.
//
// +kubebuilder:validation:MinProperties=1
// +kubebuilder:validation:MaxProperties=1
type Provider struct {
	Hetzner *HetznerProvider `json:"hetzner,omitempty"`
}

// HetznerProvider is a Hetzner Cloud server. The controller creates it unless
// a server with the machine's name already exists, and deletes it with the
// machine.
type HetznerProvider struct {
	// ServerType is the server's type, such as cpx21.
	//
	// +kubebuilder:validation:MinLength=1
	ServerType string `json:"serverType"`
	// Image is the server's image, such as debian-13.
	//
	// +kubebuilder:validation:MinLength=1
	Image string `json:"image"`
	// Location is the server's location, such as hil.
	//
	// +kubebuilder:validation:MinLength=1
	Location string `json:"location"`
}

// MachineSpec is the machine that's wanted.
type MachineSpec struct {
	Role Role `json:"role"`
	// KubernetesVersion is the version the machine should run, such as
	// v1.36.0. Changing it upgrades the machine in place.
	//
	// +kubebuilder:validation:Pattern=`^v\d+\.\d+\.\d+$`
	KubernetesVersion string   `json:"kubernetesVersion"`
	Provider          Provider `json:"provider"`
}

// The conditions of a machine. Each has one writer.
const (
	// MachineServerCreated is whether the machine's server exists. The machine
	// controller sets it.
	MachineServerCreated = "ServerCreated"
	// MachineNodeReady is whether the machine's node is in the cluster and
	// ready. The machine controller sets it.
	MachineNodeReady = "NodeReady"
	// MachineReady sums up the others: it's true when they all are.
	MachineReady = "Ready"
)

// MachineStatus is the machine as it was last observed. All of it can be
// worked out again from the provider and the cluster.
type MachineStatus struct {
	// ProviderID is the server's ID at its provider, such as hcloud://12345.
	// The server is found by the machine's name, not by this.
	ProviderID string `json:"providerID,omitempty"`
	// Address is the machine's IP on the cluster network.
	Address string `json:"address,omitempty"`
	// NodeName is the machine's node, once it has joined.
	NodeName string `json:"nodeName,omitempty"`
	// KubernetesVersion is the version the machine runs, as its node reports
	// it. It trails spec.kubernetesVersion during an upgrade.
	KubernetesVersion string `json:"kubernetesVersion,omitempty"`
	// Conditions say how the machine is doing, and why. Each condition's
	// observedGeneration is the spec it was judged against.
	//
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// Machine is one server in the cluster. Its server and its node have its
// name, so the name has to work as a hostname.
//
// +kubebuilder:validation:XValidation:rule="self.metadata.name.matches('^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$')",message="name must be a hostname: at most 63 lowercase letters, digits and '-'"
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster
// +kubebuilder:printcolumn:name="Role",type=string,JSONPath=`.spec.role`
// +kubebuilder:printcolumn:name="Version",type=string,JSONPath=`.spec.kubernetesVersion`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Node",type=string,JSONPath=`.status.nodeName`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type Machine struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// +kubebuilder:validation:XValidation:rule="self.role == oldSelf.role",message="role can't change"
	// +kubebuilder:validation:XValidation:rule="self.provider == oldSelf.provider",message="provider can't change"
	Spec   MachineSpec   `json:"spec"`
	Status MachineStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type MachineList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Machine `json:"items"`
}

func init() {
	SchemeBuilder.Register(&Machine{}, &MachineList{})
}
