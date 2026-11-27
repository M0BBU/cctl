# cctl

`cctl` is a small set of tools to run a self-hosted kubernetes cluster. It's built
on top of `kubeadm`.

The design follows the design of other self-hosted kubernetes distributions
(Talos, etc..) where there is a small agent running on every single host that
exposes an API to perform certain actions (such as initializing the first node
or joining a new node).

## Install

You'll need to install `cctl-agent` on the host first. You can run this:

```sh
curl -fsSL https://github.com/M0BBU/cctl/releases/download/v0.1.0/install.sh | sudo sh
```

It assumes that the prerequisites for kubelet/kubeadm are already installed.

Afterwards, build the CLI and run these commands.

```sh
go install github.com/M0BBU/cctl/cmd/cctl@v0.1.0

cctl gen secrets --output secrets.yaml
cctl init --host <ssh-host> --address <node-ip> --secrets secrets.yaml
```

Note that `cctl` (the CLI) uses ssh to authenticate to the host.

I personally run my cluster on Hetzner, so I use cloud-init to install
`cctl-agent` along with the prerequisites, then I run the commands above to
bootstrap.
