package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// MachineTemplate is what a pool's machines are created from.
type MachineTemplate struct {
	// Spec is the spec of the machines the pool creates. A change to it only
	// reaches the machines created afterwards.
	Spec MachineSpec `json:"spec"`
}

// The conditions of a pool. The pool controller sets them.
const (
	// MachinePoolReady is whether the pool has all its machines, and they're
	// all ready.
	MachinePoolReady = "Ready"
)

// The reasons for a pool's Ready condition.
const (
	ReasonAllMachinesReady = "AllMachinesReady"
	// ReasonScalingUp and ReasonScalingDown are a pool with too few or too
	// many machines.
	ReasonScalingUp   = "ScalingUp"
	ReasonScalingDown = "ScalingDown"
	// ReasonMachineNotReady is a pool with the right number of machines, not
	// all of them ready.
	ReasonMachineNotReady = "MachineNotReady"
)

// MachinePoolSpec is the pool that's wanted.
type MachinePoolSpec struct {
	// Replicas is how many machines the pool should have.
	//
	// +kubebuilder:validation:Minimum=0
	Replicas int32           `json:"replicas"`
	Template MachineTemplate `json:"template"`
}

// MachinePoolStatus is the pool as it was last observed.
type MachinePoolStatus struct {
	// ObservedGeneration is the spec the rest of the status was worked out
	// from. Until it equals metadata.generation, the status is out of date.
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	// Replicas is how many machines the pool has.
	//
	// +optional
	// +kubebuilder:default=0
	Replicas int32 `json:"replicas"`
	// ReadyReplicas is how many of them are ready.
	//
	// +optional
	// +kubebuilder:default=0
	ReadyReplicas int32 `json:"readyReplicas"`
	// Conditions say how the pool is doing, and why.
	//
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// MachinePool is a set of machines that are alike. They're named after it,
// with a random suffix, such as workers-x7k2p.
//
// +kubebuilder:validation:XValidation:rule="self.metadata.name.matches('^[a-z0-9]([-a-z0-9]{0,55}[a-z0-9])?$')",message="name must be at most 57 lowercase letters, digits and '-'"
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:subresource:scale:specpath=.spec.replicas,statuspath=.status.replicas
// +kubebuilder:resource:scope=Cluster
// +kubebuilder:printcolumn:name="Role",type=string,JSONPath=`.spec.template.spec.role`
// +kubebuilder:printcolumn:name="Replicas",type=integer,JSONPath=`.spec.replicas`
// +kubebuilder:printcolumn:name="Ready",type=integer,JSONPath=`.status.readyReplicas`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type MachinePool struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// +kubebuilder:validation:XValidation:rule="self.template.spec.role == oldSelf.template.spec.role",message="role can't change"
	// +kubebuilder:validation:XValidation:rule="self.template.spec.role != 'control-plane' || self.replicas % 2 == 1",message="a control-plane pool needs an odd number of replicas"
	Spec   MachinePoolSpec   `json:"spec"`
	Status MachinePoolStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type MachinePoolList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []MachinePool `json:"items"`
}

func init() {
	SchemeBuilder.Register(&MachinePool{}, &MachinePoolList{})
}
