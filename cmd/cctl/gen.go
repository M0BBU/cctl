package main

import (
	"errors"
	"fmt"
	"os"
)

const _genUsage = `usage: cctl gen secrets [flags]

Generates a new cluster's CAs for cctl init. Keep the file safe and backed up:
it holds the cluster's private keys, and is the only copy outside the nodes.

flags:
`

func gen(args []string) error {
	if len(args) == 0 || args[0] != "secrets" {
		fmt.Fprint(os.Stderr, _genUsage)
		return errors.New("gen needs a thing to generate: secrets")
	}
	fs := newFlagSet("cctl gen secrets", _genUsage)
	output := fs.String("output", "secrets.yaml", "where to write the secrets")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}

	pki, err := newPKI()
	if err != nil {
		return err
	}
	err = saveSecrets(*output, pki)
	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("%s already exists and may belong to a cluster: remove it first to make a new one", *output)
	}
	if err != nil {
		return err
	}
	fmt.Printf("Wrote new cluster secrets to %s\n", *output)
	return nil
}
