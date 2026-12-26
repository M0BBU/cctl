// Package manifests embeds the Kubernetes manifests that cctl init applies.
package manifests

import "embed"

// Bootstrap holds the CRDs, CNI, cctl-agent RBAC, and cctl-controller
// manifests applied by cctl init.
//
//go:embed crds/cctl.cleinad.com_*.yaml controller/rbac.yaml controller/deployment.yaml flannel.yaml rbac.yaml
var Bootstrap embed.FS
