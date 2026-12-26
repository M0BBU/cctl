#!/bin/sh
# Installs cctl-agent, and the kubelet unit for the kubelet it manages. Run as
# root, after a container runtime is installed:
#
#   curl -fsSL https://github.com/M0BBU/cctl/releases/download/<version>/install.sh | sh
#
# Releases fill in the version. CCTL_AGENT_BINARY installs a local build
# instead of downloading one.
set -eu

VERSION=${CCTL_VERSION:-@VERSION@}
RELEASE_URL=https://github.com/M0BBU/cctl/releases/download

if [ "$(id -u)" -ne 0 ]; then
	echo "install.sh: must run as root" >&2
	exit 1
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

if [ -n "${CCTL_AGENT_BINARY:-}" ]; then
	cp "$CCTL_AGENT_BINARY" "$tmp/cctl-agent"
else
	case $VERSION in
	@*)
		echo "install.sh: set CCTL_VERSION, e.g. CCTL_VERSION=v0.1.0" >&2
		exit 1
		;;
	esac
	case $(uname -m) in
	x86_64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	*)
		echo "install.sh: unsupported architecture $(uname -m)" >&2
		exit 1
		;;
	esac
	curl -fsSL --retry 5 --retry-all-errors -o "$tmp/checksums.txt" "$RELEASE_URL/$VERSION/checksums.txt"
	for bin in cctl-agent cctl; do
		asset=$bin-linux-$arch
		curl -fsSL --retry 5 --retry-all-errors -o "$tmp/$asset" "$RELEASE_URL/$VERSION/$asset"
		(cd "$tmp" && grep "  $asset\$" checksums.txt | sha256sum -c --quiet -)
		mv "$tmp/$asset" "$tmp/$bin"
	done
fi

install -m 0755 "$tmp/cctl-agent" /usr/local/bin/cctl-agent
if [ -f "$tmp/cctl" ]; then
	install -m 0755 "$tmp/cctl" /usr/local/bin/cctl
fi

cat >/etc/systemd/system/cctl-agent.service <<'EOF'
[Unit]
Description=cctl node agent (cctl-agent)
Documentation=https://github.com/M0BBU/cctl
After=network-online.target
Wants=network-online.target

[Service]
Type=exec
ExecStart=/usr/local/bin/cctl-agent -config /etc/cctl-agent/config.yaml
ConfigurationDirectory=cctl-agent
StateDirectory=cctl-agent
# kubeadm finds the kubelet the agent installed on PATH.
Environment=PATH=/opt/cctl/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
Restart=always
RestartSec=5

# No ProtectSystem: kubeadm writes all over the host (/etc/kubernetes,
# /var/lib/kubelet, /var/lib/etcd, systemd units), and the agent installs
# binaries under /opt/cctl.
NoNewPrivileges=yes
ProtectHome=yes
PrivateTmp=yes

[Install]
WantedBy=multi-user.target
EOF

# The upstream kubelet unit and kubeadm drop-in, running the kubelet that
# cctl-agent links to /opt/cctl/bin/kubelet.
cat >/etc/systemd/system/kubelet.service <<'EOF'
[Unit]
Description=kubelet: The Kubernetes Node Agent
Documentation=https://kubernetes.io/docs/
Wants=network-online.target
After=network-online.target

[Service]
ExecStart=/opt/cctl/bin/kubelet
Restart=always
StartLimitInterval=0
RestartSec=10

[Install]
WantedBy=multi-user.target
EOF

mkdir -p /etc/systemd/system/kubelet.service.d
cat >/etc/systemd/system/kubelet.service.d/10-kubeadm.conf <<'EOF'
[Service]
Environment="KUBELET_KUBECONFIG_ARGS=--bootstrap-kubeconfig=/etc/kubernetes/bootstrap-kubelet.conf --kubeconfig=/etc/kubernetes/kubelet.conf"
Environment="KUBELET_CONFIG_ARGS=--config=/var/lib/kubelet/config.yaml"
EnvironmentFile=-/var/lib/kubelet/kubeadm-flags.env
EnvironmentFile=-/etc/default/kubelet
ExecStart=
ExecStart=/opt/cctl/bin/kubelet $KUBELET_KUBECONFIG_ARGS $KUBELET_CONFIG_ARGS $KUBELET_KUBEADM_ARGS $KUBELET_EXTRA_ARGS
EOF

systemctl daemon-reload
# Enabled but not started: kubeadm starts the kubelet when the agent
# bootstraps the node.
systemctl enable kubelet
systemctl enable cctl-agent
if [ -z "${CCTL_NO_RESTART:-}" ]; then
	systemctl restart cctl-agent
fi
