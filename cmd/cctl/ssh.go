package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
)

// dialSSH connects to host, written [ssh://][user@]host[:port].
func dialSSH(host string) (*ssh.Client, error) {
	// url.Parse needs the scheme to tell a user and port from a path.
	u, err := url.Parse("ssh://" + strings.TrimPrefix(host, "ssh://"))
	if err != nil || u.Hostname() == "" {
		return nil, fmt.Errorf("--host %q: want [ssh://][user@]host[:port]", host)
	}
	name := u.User.Username()
	if name == "" {
		me, err := user.Current()
		if err != nil {
			return nil, err
		}
		name = me.Username
	}
	addr := net.JoinHostPort(u.Hostname(), cmp.Or(u.Port(), "22"))
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	hostKeys, err := knownhosts.New(filepath.Join(home, ".ssh", "known_hosts"))
	if err != nil {
		return nil, err
	}
	client, err := ssh.Dial("tcp", addr, &ssh.ClientConfig{
		User:            name,
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(signers(home)...)},
		HostKeyCallback: hostKeys,
		Timeout:         15 * time.Second,
	})
	var keyErr *knownhosts.KeyError
	if errors.As(err, &keyErr) && len(keyErr.Want) == 0 {
		return nil, fmt.Errorf("%s isn't in ~/.ssh/known_hosts: connect once with ssh to add it", addr)
	}
	return client, err
}

// httpClient returns an HTTP client whose every connection goes to addr on
// the node.
func httpClient(c *ssh.Client, addr string) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return c.DialContext(ctx, "tcp", addr)
			},
		},
	}
}

// signers returns ssh-agent's keys.
func signers(home string) []ssh.Signer {
	var all []ssh.Signer
	if conn, err := net.Dial("unix", os.Getenv("SSH_AUTH_SOCK")); err == nil {
		if s, err := agent.NewClient(conn).Signers(); err == nil {
			all = append(all, s...)
		}
	}
	for _, name := range []string{"id_ed25519", "id_ecdsa", "id_rsa"} {
		data, err := os.ReadFile(filepath.Join(home, ".ssh", name))
		if err != nil {
			continue
		}
		if s, err := ssh.ParsePrivateKey(data); err == nil {
			all = append(all, s)
		}
	}
	return all
}
