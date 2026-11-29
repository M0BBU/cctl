package main

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"text/template"

	"golang.org/x/crypto/ssh"
	"sigs.k8s.io/yaml"

	"github.com/M0BBU/cctl/internal/clusterconfig"
)

//go:embed cloud-init.yaml.tmpl
var _cloudInit string

// _sshUser is the login that cloud-init creates on a node.
const _sshUser = "admin"

const _genCloudInitUsage = `usage: cctl gen cloud-init --authorized-keys <file> [flags]

Prints the cloud-init config for the cluster's first node. Assumes a Debian
environment. The keys can log in over ssh as ` + _sshUser + `.

flags:
`

func genCloudInit(args []string) error {
	fs := newFlagSet("cctl gen cloud-init", _genCloudInitUsage)
	clusterPath := fs.String("cluster", "cluster.yaml", "the bootstrap config")
	keysPath := fs.String("authorized-keys", "", "a file of public keys, such as ~/.ssh/id_ed25519.pub (required)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *keysPath == "" {
		return errors.New("--authorized-keys is required")
	}
	keys, err := loadAuthorizedKeys(*keysPath)
	if err != nil {
		return err
	}
	cluster, err := clusterconfig.Load(*clusterPath)
	if err != nil {
		return err
	}
	out, err := renderCloudInit(cluster, keys)
	if err != nil {
		return err
	}
	_, err = os.Stdout.Write(out)
	return err
}

// loadAuthorizedKeys returns the public keys in the file at path, one a line.
func loadAuthorizedKeys(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var keys []string
	for len(bytes.TrimSpace(data)) > 0 {
		key, _, _, rest, err := ssh.ParseAuthorizedKey(data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		keys = append(keys, string(bytes.TrimSpace(ssh.MarshalAuthorizedKey(key))))
		data = rest
	}
	if len(keys) == 0 {
		return nil, errors.New(path + ": no keys")
	}
	return keys, nil
}

func renderCloudInit(cluster *clusterconfig.Config, keys []string) ([]byte, error) {
	tmpl, err := template.New("cloud-init").Option("missingkey=error").Parse(_cloudInit)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	err = tmpl.Execute(&out, map[string]any{
		"User":           _sshUser,
		"AuthorizedKeys": keys,
		"AgentVersion":   cluster.AgentVersion,
	})
	if err != nil {
		return nil, err
	}
	if err := yaml.Unmarshal(out.Bytes(), &map[string]any{}); err != nil {
		return nil, fmt.Errorf("rendered cloud-init isn't yaml: %w", err)
	}
	return out.Bytes(), nil
}
