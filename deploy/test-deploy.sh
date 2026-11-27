#!/usr/bin/env bash
# Build cctl-agent and install it on a test node, optionally behind a jump
# host.
#
#   NODE=root@10.0.0.2 deploy/test-deploy.sh
#   NODE=root@10.0.0.3 JUMP=user@bastion GOARCH=arm64 deploy/test-deploy.sh
set -euo pipefail

NODE=${NODE:?set NODE to the ssh destination, e.g. root@10.0.0.2}
# ProxyJump=none connects directly.
JUMP=${JUMP:-none}
GOARCH=${GOARCH:-amd64}

cd "$(dirname "$0")/.."

make GOOS=linux GOARCH="$GOARCH" agent

stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
cp bin/cctl-agent deploy/install.sh "$stage"/

# Stage under /tmp first: copying straight over a running binary fails with
# "text file busy".
ssh -o ProxyJump="$JUMP" "$NODE" 'rm -rf /tmp/cctl-agent-deploy'
scp -r -o ProxyJump="$JUMP" "$stage" "$NODE":/tmp/cctl-agent-deploy

ssh -o ProxyJump="$JUMP" "$NODE" bash -s <<'EOF'
set -euo pipefail
cd /tmp/cctl-agent-deploy
CCTL_AGENT_BINARY=./cctl-agent sh install.sh
rm -rf /tmp/cctl-agent-deploy
systemctl --no-pager status cctl-agent
EOF
