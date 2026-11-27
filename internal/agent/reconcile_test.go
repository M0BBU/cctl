package agent

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestWritePKI(t *testing.T) {
	dir := t.TempDir()
	pair := func(name string) KeyPair {
		return KeyPair{Cert: name + " cert", Key: name + " key"}
	}
	err := writePKI(dir, PKI{
		CA:             pair("ca"),
		FrontProxyCA:   pair("front-proxy-ca"),
		EtcdCA:         pair("etcd-ca"),
		ServiceAccount: pair("sa"),
	})
	if err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string]struct {
		data string
		perm fs.FileMode
	}{
		"ca.crt":             {"ca cert", 0o644},
		"ca.key":             {"ca key", 0o600},
		"front-proxy-ca.crt": {"front-proxy-ca cert", 0o644},
		"front-proxy-ca.key": {"front-proxy-ca key", 0o600},
		"etcd/ca.crt":        {"etcd-ca cert", 0o644},
		"etcd/ca.key":        {"etcd-ca key", 0o600},
		"sa.pub":             {"sa cert", 0o644},
		"sa.key":             {"sa key", 0o600},
	} {
		path := filepath.Join(dir, name)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != want.data {
			t.Errorf("%s = %q, want %q", name, data, want.data)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want.perm {
			t.Errorf("%s mode = %v, want %v", name, got, want.perm)
		}
	}
}
