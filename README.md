# cctl

Tooling for a self-hosted Kubernetes cluster:

- `cctl` — operator CLI
- `cctl-agent` — node agent, runs on each host under systemd

## Layout

```
cmd/cctl/                  CLI entrypoint
cmd/cctl-agent/            agent entrypoint (flags, logging, signal handling)
proto/                     Connect/protobuf API definitions (source of truth)
gen/                       generated Go code from proto/ (committed; `buf generate`)
internal/agent/            AgentService implementation + /healthz
internal/apiproxy/         localhost L4 proxy to the apiserver
deploy/cctl-agent.service  systemd unit
flake.nix                  dev shell (go, buf, linters)
```

## Development

```sh
nix develop            # or `direnv allow` (go, gopls, golangci-lint, delve, kubectl)
go run ./cmd/cctl-agent
go run ./cmd/cctl status
```

### Changing the API

Edit `proto/cctl/agent/v1/agent.proto`, then:

```sh
buf lint && buf generate
```

Commit the regenerated `gen/` alongside the proto change.

## Build

```sh
make                                   # both binaries, host platform
make GOOS=linux GOARCH=amd64 agent     # agent for x86_64 nodes
make GOOS=linux GOARCH=arm64 agent     # agent for arm64 nodes
make test
```

The dev shell sets `CGO_ENABLED=0`, so binaries are static and cross-compile
cleanly.

The version comes from `git describe --tags --always --dirty` and is stamped
in with `-ldflags "-X main.version=..."`; tag a release with
`git tag v0.1.0`. Plain `go build`/`go run` builds report `dev`. Check it with
`cctl version` or `cctl-agent -version`.

## Install the agent on a node

```sh
GOOS=linux GOARCH=amd64 go build -o bin/ ./cmd/cctl-agent
scp bin/cctl-agent node:/usr/local/bin/cctl-agent
scp deploy/cctl-agent.service node:/etc/systemd/system/
ssh node 'systemctl daemon-reload && systemctl enable --now cctl-agent'
journalctl -u cctl-agent -f
```

Agent config is via flags or env (`/etc/default/cctl-agent`):

| Flag           | Env                     | Default          |                                    |
|----------------|-------------------------|------------------|------------------------------------|
| `--listen`     | `CCTL_AGENT_LISTEN`     | `127.0.0.1:9090` | Connect API                        |
| `--node-name`  | `NODE_NAME`             | hostname         | set if kubelet uses `--hostname-override` |
| `--proxy-port` |                         | `7045`           | apiserver proxy on `127.0.0.1`     |
| `--apiservers` | `CCTL_AGENT_APISERVERS` |                  | comma-separated `host:port` list   |
