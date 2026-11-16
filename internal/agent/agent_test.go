package agent

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"

	agentv1 "github.com/M0BBU/cctl/gen/cctl/agent/v1"
	"github.com/M0BBU/cctl/gen/cctl/agent/v1/agentv1connect"
)

func TestGetStatus(t *testing.T) {
	a := &Agent{NodeName: "test-node", Version: "v1.2.3", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	srv := httptest.NewServer(a.Handler())
	defer srv.Close()

	client := agentv1connect.NewAgentServiceClient(http.DefaultClient, srv.URL)
	resp, err := client.GetStatus(context.Background(), connect.NewRequest(&agentv1.GetStatusRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if resp.Msg.GetNodeName() != "test-node" || resp.Msg.GetVersion() != "v1.2.3" {
		t.Fatalf("status = %v", resp.Msg)
	}
}
