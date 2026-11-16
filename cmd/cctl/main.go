// Command cctl is the operator CLI for the cluster and its node agents.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"

	agentv1 "github.com/M0BBU/cctl/gen/cctl/agent/v1"
	"github.com/M0BBU/cctl/gen/cctl/agent/v1/agentv1connect"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const usage = `usage: cctl <command> [flags]

commands:
  status    query a node agent's status
  version   print the cctl version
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

func status(args []string) error {
	fs := flag.NewFlagSet("cctl status", flag.ContinueOnError)
	addr := fs.String("agent", "http://127.0.0.1:9090", "base URL of the cctl-agent")
	if err := fs.Parse(args); err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client := agentv1connect.NewAgentServiceClient(http.DefaultClient, *addr)
	resp, err := client.GetStatus(ctx, connect.NewRequest(&agentv1.GetStatusRequest{}))
	if err != nil {
		return err
	}
	out, err := protojson.MarshalOptions{Multiline: true}.Marshal(resp.Msg)
	if err != nil {
		return err
	}
	fmt.Println(string(out))
	return nil
}
