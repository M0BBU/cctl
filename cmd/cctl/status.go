package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"

	agentv1 "github.com/M0BBU/cctl/gen/cctl/agent/v1"
)

const _statusUsage = `usage: cctl status --host <ssh-host>

Prints the status of cctl-agent on a node.

flags:
`

func status(args []string) error {
	fs := newFlagSet("cctl status", _statusUsage)
	host := fs.String("host", "", "the node, as [ssh://][user@]host[:port] (required)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *host == "" {
		return errors.New("--host is required")
	}

	node, err := dialSSH(*host)
	if err != nil {
		return err
	}
	defer node.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := agentClient(node).GetStatus(ctx, connect.NewRequest(&agentv1.GetStatusRequest{}))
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
