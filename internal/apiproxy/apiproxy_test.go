package apiproxy

import (
	"context"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func newProxy(path string, seed ...string) *Proxy {
	return &Proxy{
		Addr:       "127.0.0.1:0",
		APIServers: seed,
		StatePath:  path,
		Log:        slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

// start runs Serve with a cancelled context, so it sets the initial
// apiservers and returns straight away.
func start(t *testing.T, p *Proxy) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := p.Serve(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestSeedFromConfig(t *testing.T) {
	p := newProxy(filepath.Join(t.TempDir(), "apiservers.json"), "10.0.0.1:6443")
	start(t, p)
	if got := *p.current.Load(); !slices.Equal(got, []string{"10.0.0.1:6443"}) {
		t.Fatalf("current = %v", got)
	}
}

func TestSavedListSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "apiservers.json")
	p := newProxy(path, "10.0.0.1:6443")
	start(t, p)
	p.SetAPIServers([]string{"10.0.0.3:6443", "10.0.0.2:6443"})

	// A restarted proxy prefers the saved list over its seed.
	p = newProxy(path, "10.0.0.1:6443")
	start(t, p)
	want := []string{"10.0.0.2:6443", "10.0.0.3:6443"}
	if got := *p.current.Load(); !slices.Equal(got, want) {
		t.Fatalf("current = %v, want %v", got, want)
	}
}

func TestSetAPIServersSkipsUnchanged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "apiservers.json")
	p := newProxy(path)
	p.SetAPIServers([]string{"10.0.0.1:6443", "10.0.0.2:6443"})
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	// Same set in a different order isn't a change, so nothing is rewritten.
	p.SetAPIServers([]string{"10.0.0.2:6443", "10.0.0.1:6443"})
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("file rewritten for unchanged list: %v", err)
	}
}

// TestHalfClose checks that a client can finish sending and still receive the
// whole response: the upstream only replies after it sees EOF.
func TestHalfClose(t *testing.T) {
	upstream, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer upstream.Close()
	go func() {
		c, err := upstream.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		req, _ := io.ReadAll(c) // returns once the client's FIN is forwarded
		c.Write(append([]byte("got: "), req...))
	}()

	p := newProxy(filepath.Join(t.TempDir(), "apiservers.json"))
	p.SetAPIServers([]string{upstream.Addr().String()})

	front, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer front.Close()
	go func() {
		c, err := front.Accept()
		if err != nil {
			return
		}
		p.handle(context.Background(), c)
	}()

	client, err := net.Dial("tcp", front.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if _, err := client.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	if err := client.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	client.SetReadDeadline(time.Now().Add(5 * time.Second))
	got, err := io.ReadAll(client)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "got: hello" {
		t.Fatalf("response = %q, want %q", got, "got: hello")
	}
}
