package main

import (
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"

	"github.com/M0BBU/cctl/gen/cctl/agent/v1/agentv1connect"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const _agentURL = "http://127.0.0.1:9090"

const usage = `usage: cctl <command> [flags]

commands:
  version   print the cctl version
  init      bootstrap this node as the first control plane node of a new cluster
  status    query the local cctl-agent's status
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, "cctl:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return errors.New("no command given")
	}
	switch cmd, rest := args[0], args[1:]; cmd {
	case "init":
		return initCmd(rest)
	case "status":
		return status(rest)
	case "version", "--version":
		fmt.Println(version)
		return nil
	case "-h", "--help", "help":
		fmt.Print(usage)
		return nil
	default:
		fmt.Fprint(os.Stderr, usage)
		return fmt.Errorf("unknown command %q", cmd)
	}
}

// agentClient returns a client for the local cctl-agent.
func agentClient() agentv1connect.AgentServiceClient {
	return agentv1connect.NewAgentServiceClient(http.DefaultClient, _agentURL)
}
