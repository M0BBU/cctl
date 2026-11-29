// Package v1alpha1 is the cctl.cleinad.com/v1alpha1 API: the machines of a cluster.
//
// +kubebuilder:object:generate=true
// +groupName=cctl.cleinad.com
package v1alpha1

import (
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/scheme"
)

var (
	GroupVersion = schema.GroupVersion{Group: "cctl.cleinad.com", Version: "v1alpha1"}

	SchemeBuilder = &scheme.Builder{GroupVersion: GroupVersion}

	// AddToScheme adds this API's types to a scheme.
	AddToScheme = SchemeBuilder.AddToScheme
)
