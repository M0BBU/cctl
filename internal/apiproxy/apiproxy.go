package apiproxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math/rand"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const _drainTimeout = 30 * time.Second

// Proxy proxies any connections to the apiserver.
//
// It has two sources of apiservers: seeds from the node config, and the list
// discovered from the cluster once it's up. Discovered apiservers win, and
// seeds are used until there are any.
type Proxy struct {
	Addr string
	// StatePath is where the discovered apiservers are saved on every change.
	StatePath string
	Log       *slog.Logger

	mu sync.Mutex
	// seeded from ApplyConfig/Reconciler -> we use this to bootstrap the watcher
	seeds []string
	// continuously reconciled by the watcher
	discovered []string
	current    atomic.Pointer[[]string]
}

// state is the on-disk format of StatePath.
type state struct {
	APIServers []string `json:"apiservers"`
}

func (p *Proxy) Serve(ctx context.Context) error {
	addrs, err := p.load()
	if err != nil {
		p.Log.Warn("failed to read saved apiservers",
			"path", p.StatePath,
			"err", err)
	}
	p.mu.Lock()
	if p.discovered == nil {
		p.discovered = slices.Sorted(slices.Values(addrs))
		p.update()
	}
	p.mu.Unlock()

	ln, err := net.Listen("tcp", p.Addr)
	if err != nil {
		return err
	}
	go func() {
		<-ctx.Done()
		ln.Close()
	}()

	p.Log.Info("apiserver proxy listening",
		"addr", ln.Addr().String(),
		"apiservers", p.apiservers())
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if errors.Is(err, net.ErrClosed) {
				return err
			}
			p.Log.Warn("accept failed", "err", err)
			continue
		}
		go p.handle(ctx, conn)
	}
}

// SetSeeds sets the apiservers used until any are discovered from the
// cluster.
func (p *Proxy) SetSeeds(addrs []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.seeds = slices.Sorted(slices.Values(addrs))
	p.update()
}

// SetDiscovered sets the apiservers discovered from the cluster, and saves
// them so they survive restarts.
func (p *Proxy) SetDiscovered(addrs []string) {
	addrs = slices.Sorted(slices.Values(addrs))

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.discovered != nil && slices.Equal(p.discovered, addrs) {
		return
	}
	if err := p.save(addrs); err != nil {
		p.Log.Warn("saving apiservers", "path", p.StatePath, "err", err)
	}
	p.discovered = addrs
	p.update()
}

// update points new connections at the discovered apiservers, or the seeds
// if none have been discovered. p.mu must be held.
func (p *Proxy) update() {
	addrs := p.discovered
	if len(addrs) == 0 {
		addrs = p.seeds
	}
	if slices.Equal(p.apiservers(), addrs) {
		return
	}
	p.current.Store(&addrs)
	p.Log.Info("apiservers updated", "apiservers", addrs)
}

// apiservers returns the apiservers in use, or nil if none have been set.
func (p *Proxy) apiservers() []string {
	if cur := p.current.Load(); cur != nil {
		return *cur
	}
	return nil
}

// load returns the list saved at StatePath, or nil if there isn't one.
func (p *Proxy) load() ([]string, error) {
	data, err := os.ReadFile(p.StatePath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var s state
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	return s.APIServers, nil
}

// save atomically writes addrs to StatePath.
func (p *Proxy) save(addrs []string) error {
	state := state{
		APIServers: addrs,
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	dir := filepath.Dir(p.StatePath)
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("directory %s does not exist", dir)
	}
	tmp, err := os.CreateTemp(dir, ".apiservers-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p.StatePath)
}

func (p *Proxy) handle(ctx context.Context, client net.Conn) {
	defer client.Close()

	conn, err := p.dial(ctx)
	if err != nil {
		p.Log.Warn("no upstream available", "client", client.RemoteAddr().String(), "err", err)
		return
	}
	defer conn.Close()

	log := p.Log.With("client", client.RemoteAddr().String(), "upstream", conn.RemoteAddr().String())
	done := make(chan struct{}, 2)
	go func() {
		if _, err := io.Copy(conn, client); err != nil && !isDisconnect(err) {
			log.Warn("proxy copy failed", "direction", "client->upstream", "err", err)
		}
		conn.(*net.TCPConn).CloseWrite()
		done <- struct{}{}
	}()
	go func() {
		if _, err := io.Copy(client, conn); err != nil && !isDisconnect(err) {
			log.Warn("proxy copy failed", "direction", "upstream->client", "err", err)
		}
		client.(*net.TCPConn).CloseWrite()
		done <- struct{}{}
	}()

	<-done
	deadline := time.Now().Add(_drainTimeout)
	client.SetDeadline(deadline)
	conn.SetDeadline(deadline)
	<-done
}

func (p *Proxy) dial(ctx context.Context) (net.Conn, error) {
	addrs := slices.Clone(p.apiservers())
	rand.Shuffle(len(addrs), func(i, j int) {
		addrs[i], addrs[j] = addrs[j], addrs[i]
	})
	if len(addrs) == 0 {
		return nil, errors.New("no apiservers known")
	}

	d := net.Dialer{
		Timeout: 3 * time.Second,
	}
	var errs []error
	for _, addr := range addrs {
		conn, err := d.DialContext(ctx, "tcp", addr)
		if err != nil {
			errs = append(errs, fmt.Errorf("dial %s: %w", addr, err))
			continue
		}
		return conn, nil
	}
	return nil, errors.Join(errs...)
}

// isDisconnect reports whether err is just a peer or the proxy hanging up.
func isDisconnect(err error) bool {
	return errors.Is(err, net.ErrClosed) ||
		errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, io.EOF) ||
		errors.Is(err, os.ErrDeadlineExceeded)
}
