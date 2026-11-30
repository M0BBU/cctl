// Package cloudinit renders the cloud-init config that sets up a node.
package cloudinit

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"text/template"

	"sigs.k8s.io/yaml"

	"github.com/M0BBU/cctl/internal/agent"
)

//go:embed cloud-init.yaml.tmpl
var _template string

// User is the login that cloud-init creates on a node.
const User = "admin"

// _nodeConfigPath is where cctl-agent looks for the config it starts with.
const _nodeConfigPath = agent.DefaultStateDir + "/" + agent.NodeConfigFile

// Config is what a node's cloud-init is rendered from.
type Config struct {
	// AgentVersion is the cctl-agent release to install.
	AgentVersion string
	// AuthorizedKeys are the public keys that can log in over ssh as User.
	// With none, nobody can.
	AuthorizedKeys []string
	// NodeConfig is the config the node's agent starts with, which makes the
	// node join by itself. It needs no address if it has a network.
	// A node without one waits to be sent its config.
	NodeConfig *agent.NodeConfig
}

// Render returns the cloud-init config for cfg.
func Render(cfg Config) ([]byte, error) {
	data := map[string]any{
		"User":           User,
		"AuthorizedKeys": cfg.AuthorizedKeys,
		"AgentVersion":   cfg.AgentVersion,
		"NodeConfig":     "",
		"NodeConfigPath": _nodeConfigPath,
	}
	if cfg.NodeConfig != nil {
		nodeConfig, err := json.Marshal(cfg.NodeConfig)
		if err != nil {
			return nil, err
		}
		data["NodeConfig"] = string(nodeConfig)
	}

	tmpl, err := template.New("cloud-init").Option("missingkey=error").Parse(_template)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := tmpl.Execute(&out, data); err != nil {
		return nil, err
	}
	if err := yaml.Unmarshal(out.Bytes(), &map[string]any{}); err != nil {
		return nil, fmt.Errorf("rendered cloud-init isn't yaml: %w", err)
	}
	return out.Bytes(), nil
}
