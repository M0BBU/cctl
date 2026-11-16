package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

const (
	_defaultReleaseURL = "https://dl.k8s.io/release"
	_downloadTimeout   = 10 * time.Minute
)

// Binaries manages the kubeadm and kubelet binaries installed on the host.
type Binaries interface {
	// Ensure that the correct kubeadm/kubelet version is installed.
	Ensure(ctx context.Context, version string) error
	// UseKubelet points the kubelet unit at version's kubelet.
	UseKubelet(version string) error
	// Current returns the version the kubelet runs, or "" if the kubelet was
	// never set. It errors if that version is no longer installed.
	Current() (string, error)
	// Prune removes every installed version not in keep, and any leftovers
	// from interrupted downloads.
	Prune(keep ...string) error
}

// ReleaseBinaries is a Binaries that downloads the official kubernetes release
// binaries.
//
// Layout under Dir:
//
//	v1.36.0/kubeadm
//	v1.36.0/kubelet
//	.v1.37.0-*/        download in progress, renamed into place when done
//	bin/kubelet        symlink to the current version's kubelet
type ReleaseBinaries struct {
	Dir     string
	BaseURL string
	Client  *http.Client
	Log     *slog.Logger
}

var _ Binaries = (*ReleaseBinaries)(nil)

func (b *ReleaseBinaries) Ensure(ctx context.Context, version string) error {
	_, err := os.Stat(b.versionDir(version))
	if err == nil {
		return nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("check version exists: %w", err)
	}

	if err := os.MkdirAll(b.Dir, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", b.Dir, err)
	}
	tmp, err := os.MkdirTemp(b.Dir, "."+version+"-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	for _, binary := range []string{"kubeadm", "kubelet"} {
		dst := filepath.Join(tmp, binary)
		if err := b.download(ctx, b.binaryURL(version, binary), dst); err != nil {
			return err
		}
	}
	return os.Rename(tmp, b.versionDir(version))
}

func (b *ReleaseBinaries) download(ctx context.Context, url, dst string) error {
	want, err := b.checksum(ctx, url)
	if err != nil {
		return err
	}

	body, err := b.get(ctx, url)
	if err != nil {
		return err
	}
	defer body.Close()

	f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(f, h), body); err != nil {
		return fmt.Errorf("download %s: %w", url, err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return fmt.Errorf("checksum mismatch for %s: got %s, want %s", url, got, want)
	}
	if err := f.Sync(); err != nil {
		return err
	}
	return f.Close()
}

func (b *ReleaseBinaries) checksum(ctx context.Context, url string) (string, error) {
	body, err := b.get(ctx, url+".sha256")
	if err != nil {
		return "", err
	}
	defer body.Close()

	sum, err := io.ReadAll(io.LimitReader(body, 1<<10))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(sum)), nil
}

func (b *ReleaseBinaries) get(ctx context.Context, url string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := b.client().Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return resp.Body, nil
}

func (b *ReleaseBinaries) UseKubelet(version string) error {
	target := filepath.Join(b.versionDir(version), "kubelet")
	if _, err := os.Stat(target); err != nil {
		return fmt.Errorf("kubelet %s not installed: %w", version, err)
	}
	if err := os.MkdirAll(filepath.Dir(b.kubeletLink()), 0o755); err != nil {
		return err
	}
	tmp := b.kubeletLink() + ".tmp"
	if err := os.Remove(tmp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Symlink(target, tmp); err != nil {
		return err
	}
	defer os.Remove(tmp)
	return os.Rename(tmp, b.kubeletLink())
}

func (b *ReleaseBinaries) Current() (string, error) {
	if _, err := os.Lstat(b.kubeletLink()); errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	path, err := filepath.EvalSymlinks(b.kubeletLink())
	if err != nil {
		return "", fmt.Errorf("resolve kubelet: %w", err)
	}
	return filepath.Base(filepath.Dir(path)), nil
}

func (b *ReleaseBinaries) Prune(keep ...string) error {
	entries, err := os.ReadDir(b.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}

	var errs []error
	for _, e := range entries {
		if e.Name() == "bin" || slices.Contains(keep, e.Name()) {
			continue
		}
		b.Log.Info("removing binaries", "name", e.Name())
		if err := os.RemoveAll(filepath.Join(b.Dir, e.Name())); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// versionDir is where version's binaries are installed.
func (b *ReleaseBinaries) versionDir(version string) string {
	return filepath.Join(b.Dir, version)
}

// kubeletLink is the path the kubelet unit runs.
func (b *ReleaseBinaries) kubeletLink() string {
	return filepath.Join(b.Dir, "bin", "kubelet")
}

// binaryURL is where name for version is downloaded from. Its checksum is at
// the same URL with ".sha256" appended.
func (b *ReleaseBinaries) binaryURL(version, name string) string {
	return fmt.Sprintf("%s/%s/bin/%s/%s/%s",
		b.baseURL(), version, runtime.GOOS, runtime.GOARCH, name)
}

func (b *ReleaseBinaries) baseURL() string {
	if b.BaseURL != "" {
		return b.BaseURL
	}
	return _defaultReleaseURL
}

func (b *ReleaseBinaries) client() *http.Client {
	if b.Client != nil {
		return b.Client
	}
	return &http.Client{Timeout: _downloadTimeout}
}
