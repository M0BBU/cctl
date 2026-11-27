package main

import (
	"crypto/x509"
	"fmt"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestWrongCA(t *testing.T) {
	for err, want := range map[error]bool{
		fmt.Errorf("get: %w", x509.UnknownAuthorityError{}): true,
		apierrors.NewUnauthorized("bad cert"):               true,
		// The apiserver is still starting, or kubeadm hasn't granted
		// cluster-admin yet: worth retrying.
		apierrors.NewForbidden(schema.GroupResource{Resource: "roles"}, "x", nil): false,
		fmt.Errorf("connection refused"):                                          false,
	} {
		if got := wrongCA(err); got != want {
			t.Errorf("wrongCA(%v) = %v, want %v", err, got, want)
		}
	}
}
