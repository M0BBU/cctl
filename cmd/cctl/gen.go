package main

import (
	"errors"
	"fmt"
	"os"
)

const _genUsage = `usage: cctl gen <secrets|cloud-init> [flags]

  secrets      generate a new cluster's secrets
  cloud-init   print the cloud-init that sets up the cluster's first node
`

const _genSecretsUsage = `usage: cctl gen secrets [flags]

Generates a new cluster's CAs for cctl init. Keep the file safe and backed up:
it holds the cluster's private keys, and is the only copy outside the nodes.

flags:
`

func gen(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "secrets":
			return genSecrets(args[1:])
		case "cloud-init":
			return genCloudInit(args[1:])
		}
	}
	fmt.Fprint(os.Stderr, _genUsage)
	return errors.New("gen needs a thing to generate")
}

func genSecrets(args []string) error {
	fs := newFlagSet("cctl gen secrets", _genSecretsUsage)
	output := fs.String("output", "secrets.yaml", "where to write the secrets")
	if err := fs.Parse(args); err != nil {
		return err
	}

	pki, err := newPKI()
	if err != nil {
		return err
	}
	err = saveSecrets(*output, &clusterSecrets{PKI: pki})
	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("%s already exists and may belong to a cluster: remove it first to make a new one", *output)
	}
	if err != nil {
		return err
	}
	fmt.Printf("Wrote new cluster secrets to %s\n", *output)
	return nil
}
