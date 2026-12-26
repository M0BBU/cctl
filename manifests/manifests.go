// Package manifests embeds the Kubernetes manifests that cctl init applies.
package manifests

import "embed"

// Bootstrap holds the CRDs, CNI, and cctl-agent RBAC applied by cctl init.
//
//go:embed crds/cctl.cleinad.com_*.yaml flannel.yaml rbac.yaml
var Bootstrap embed.FS
