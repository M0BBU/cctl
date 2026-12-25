package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	_containerdVersion = "2.2.0"
	_runcVersion       = "v1.3.0"
	_cniPluginsVersion = "v1.10.0"
	_crictlVersion     = "v1.36.0"
)

const (
	_k8sConfFile = "/etc/modules-load.d/k8s.conf"
	_cctlConfFile = "/etc/sysctl.d/99-cctl.conf"
)

const (
	_cniURL        = "https://github.com/containernetworking/plugins/releases/download/%s/%s"
	_containerdURL = "https://github.com/containerd/containerd/releases/download/v%s/%s"
	_runcURL       = "https://github.com/opencontainers/runc/releases/download/%s/%s"
	_crictlURL     = "https://github.com/kubernetes-sigs/cri-tools/releases/download/%s/%s"
)

const _containerdConfig = `version = 3

[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.runc.options]
  SystemdCgroup = true
`

const _containerdUnit = `[Unit]
Description=containerd container runtime
Documentation=https://containerd.io
After=network.target dbus.service

[Service]
ExecStartPre=-/sbin/modprobe overlay
ExecStart=/usr/local/bin/containerd
Type=notify
Delegate=yes
KillMode=process
Restart=always
RestartSec=5
LimitNPROC=infinity
LimitCORE=infinity
TasksMax=infinity
OOMScoreAdjust=-999

[Install]
WantedBy=multi-user.target
`

const _crictlConfig = `runtime-endpoint: unix:///run/containerd/containerd.sock
image-endpoint: unix:///run/containerd/containerd.sock
timeout: 10
`

// Prereqs ensures the host has the kernel settings, container runtime, and CNI
// plugins that Kubernetes needs.
type Prereqs interface {
	Ensure(ctx context.Context) error
}

// HostPrereqs installs and configures Kubernetes host prerequisites on a
// systemd Linux host.
type HostPrereqs struct {
	StateDir string
	Client   *http.Client
	Log      *slog.Logger
}

var _ Prereqs = (*HostPrereqs)(nil)

func (p *HostPrereqs) Ensure(ctx context.Context) error {
	if err := p.ensureKernel(ctx); err != nil {
		return err
	}
	if err := p.ensureCNI(ctx); err != nil {
		return err
	}
	if err := p.ensureContainerd(ctx); err != nil {
		return err
	}
	return p.ensureCrictl(ctx)
}

func (p *HostPrereqs) ensureKernel(ctx context.Context) error {
	modulesConf := "overlay\nbr_netfilter\n"
	if err := writeFile(_k8sConfFile, modulesConf, 0o644); err != nil {
		return err
	}
	for _, mod := range []string{"overlay", "br_netfilter"} {
		if out, err := exec.CommandContext(ctx, "modprobe", mod).CombinedOutput(); err != nil {
			return fmt.Errorf("modprobe %s: %w\n%s", mod, err, out)
		}
	}

	sysctlConf := "" +
		"net.ipv4.ip_forward = 1\n" +
		"net.bridge.bridge-nf-call-iptables = 1\n" +
		"net.bridge.bridge-nf-call-ip6tables = 1\n"
	if err := writeFile(_cctlConfFile, sysctlConf, 0o644); err != nil {
		return err
	}
	for _, path := range []string{
		"/proc/sys/net/ipv4/ip_forward",
		"/proc/sys/net/bridge/bridge-nf-call-iptables",
		"/proc/sys/net/bridge/bridge-nf-call-ip6tables",
	} {
		if err := os.WriteFile(path, []byte("1\n"), 0o644); err != nil {
			return fmt.Errorf("set %s: %w", path, err)
		}
	}
	return nil
}

func (p *HostPrereqs) ensureCNI(ctx context.Context) error {
	if ok, err := p.isInstalled("cni-plugins", _cniPluginsVersion); err != nil || ok {
		return err
	}

	asset := fmt.Sprintf("cni-plugins-linux-%s-%s.tgz", runtime.GOARCH, _cniPluginsVersion)
	url := fmt.Sprintf(_cniURL, _cniPluginsVersion, asset)
	want, err := fetchChecksum(ctx, p.client(), url+".sha256", asset)
	if err != nil {
		return err
	}

	tmp, err := os.MkdirTemp("", "cni-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	archive := filepath.Join(tmp, asset)
	if err := downloadFile(ctx, p.client(), url, want, archive, 0o644); err != nil {
		return err
	}
	if err := extractTarGz(archive, "/opt/cni/bin", ""); err != nil {
		return err
	}
	return p.markInstalled("cni-plugins", _cniPluginsVersion)
}

func (p *HostPrereqs) ensureContainerd(ctx context.Context) error {
	version := _containerdVersion + "+" + _runcVersion
	if ok, err := p.isInstalled("containerd", version); err != nil || ok {
		return err
	}

	asset := fmt.Sprintf("containerd-%s-linux-%s.tar.gz", _containerdVersion, runtime.GOARCH)
	url := fmt.Sprintf(_containerdURL, _containerdVersion, asset)
	want, err := fetchChecksum(ctx, p.client(), url+".sha256sum", asset)
	if err != nil {
		return err
	}

	tmp, err := os.MkdirTemp("", "containerd-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	archive := filepath.Join(tmp, asset)
	if err := downloadFile(ctx, p.client(), url, want, archive, 0o644); err != nil {
		return err
	}
	if err := extractTarGz(archive, "/usr/local/bin", "bin/"); err != nil {
		return err
	}

	runcAsset := "runc." + runtime.GOARCH
	runcURL := fmt.Sprintf(_runcURL, _runcVersion, runcAsset)
	runcSumURL := fmt.Sprintf(_runcURL, _runcVersion, "runc.sha256sum")
	runcWant, err := fetchChecksum(ctx, p.client(), runcSumURL, runcAsset)
	if err != nil {
		return err
	}
	if err := downloadFile(ctx, p.client(), runcURL, runcWant, "/usr/local/sbin/runc", 0o755); err != nil {
		return err
	}

	if err := writeFile("/etc/containerd/config.toml", _containerdConfig, 0o644); err != nil {
		return err
	}
	if err := writeFile("/etc/systemd/system/containerd.service", _containerdUnit, 0o644); err != nil {
		return err
	}
	for _, args := range [][]string{
		{"daemon-reload"},
		{"enable", "containerd"},
		{"restart", "containerd"},
	} {
		if err := runCommand(ctx, "systemctl", args...); err != nil {
			return err
		}
	}
	return p.markInstalled("containerd", version)
}

func (p *HostPrereqs) ensureCrictl(ctx context.Context) error {
	if ok, err := p.isInstalled("crictl", _crictlVersion); err != nil || ok {
		return err
	}

	asset := fmt.Sprintf("crictl-%s-linux-%s.tar.gz", _crictlVersion, runtime.GOARCH)
	url := fmt.Sprintf(_crictlURL, _crictlVersion, asset)
	want, err := fetchChecksum(ctx, p.client(), url+".sha256", asset)
	if err != nil {
		return err
	}

	tmp, err := os.MkdirTemp("", "crictl-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	archive := filepath.Join(tmp, asset)
	if err := downloadFile(ctx, p.client(), url, want, archive, 0o644); err != nil {
		return err
	}
	if err := extractTarGz(archive, "/usr/local/bin", ""); err != nil {
		return err
	}
	if err := writeFile("/etc/crictl.yaml", _crictlConfig, 0o644); err != nil {
		return err
	}
	return p.markInstalled("crictl", _crictlVersion)
}

func runCommand(ctx context.Context, name string, args ...string) error {
	if out, err := exec.CommandContext(ctx, name, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("%s %s: %w\n%s", name, strings.Join(args, " "), err, out)
	}
	return nil
}

func (p *HostPrereqs) client() *http.Client {
	if p.Client != nil {
		return p.Client
	}
	return &http.Client{Timeout: _downloadTimeout}
}

func (p *HostPrereqs) versionMarker(name string) string {
	return filepath.Join(p.StateDir, name+".version")
}

func (p *HostPrereqs) isInstalled(name, version string) (bool, error) {
	data, err := os.ReadFile(p.versionMarker(name))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(string(data)) == version, nil
}

func (p *HostPrereqs) markInstalled(name, version string) error {
	return writeFile(p.versionMarker(name), version+"\n", 0o644)
}

func writeFile(path, content string, perm fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), perm)
}
