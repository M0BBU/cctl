package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"

	"golang.org/x/crypto/ssh"

	"github.com/M0BBU/cctl/internal/cloudinit"
	"github.com/M0BBU/cctl/internal/clusterconfig"
)

const _genCloudInitUsage = `usage: cctl gen cloud-init --authorized-keys <file> [flags]

Prints the cloud-init config for the cluster's first node. Assumes a Debian
environment. The keys can log in over ssh as ` + cloudinit.User + `.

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
	out, err := cloudinit.Render(cloudinit.Config{
		AgentVersion:   cluster.AgentVersion,
		AuthorizedKeys: keys,
	})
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
