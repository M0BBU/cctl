package main

import (
	"context"
	"fmt"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"

	agentv1 "github.com/M0BBU/cctl/gen/cctl/agent/v1"
)

const _statusUsage = `usage: cctl status

Prints the status of the local cctl-agent.
`

func status(args []string) error {
	fs := newFlagSet("cctl status", _statusUsage)
	if err := fs.Parse(args); err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := agentClient().GetStatus(ctx, connect.NewRequest(&agentv1.GetStatusRequest{}))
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
