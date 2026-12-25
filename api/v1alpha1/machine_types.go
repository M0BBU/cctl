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

// MachineSpec is the machine that's wanted. Its server comes from the
// cluster's provider, and is described in that provider's terms. It says
// nothing of versions: a machine starts on the cluster's ClusterVersion, and
// is upgraded through its node.
type MachineSpec struct {
	Role Role `json:"role"`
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

// The conditions of a machine. The machine controller sets them.
const (
	// MachineReady is whether the machine's node is in the cluster and ready.
	MachineReady = "Ready"
)

// The reasons for a machine's Ready condition, in the order a machine goes
// through them.
const (
	// ReasonCreatingServer is a machine with no server yet, or one that has no
	// address.
	ReasonCreatingServer = "CreatingServer"
	// ReasonWaitingForNode is a machine whose server is up, and hasn't joined
	// the cluster.
	ReasonWaitingForNode = "WaitingForNode"
	// ReasonNodeNotReady is a machine whose node has joined, and isn't ready.
	ReasonNodeNotReady = "NodeNotReady"
	ReasonNodeReady    = "NodeReady"
	// ReasonBootstrapTimeout is a machine whose node did not join in time.
	ReasonBootstrapTimeout = "BootstrapTimeout"
	// ReasonServerLost is a machine whose server no longer exists at its
	// provider.
	ReasonServerLost = "ServerLost"
	// ReasonDeleting is a machine that's being deleted.
	ReasonDeleting = "Deleting"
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
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Node",type=string,JSONPath=`.status.nodeName`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type Machine struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="a machine's spec can't change"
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
