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
CONFIG=${CONFIG:-deploy/config.yaml}

cd "$(dirname "$0")/.."

make GOOS=linux GOARCH="$GOARCH" agent

stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
cp bin/cctl-agent deploy/cctl-agent.service "$stage"/
cp "$CONFIG" "$stage"/config.yaml

# Stage under /tmp first: copying straight over a running binary fails with
# "text file busy".
ssh -o ProxyJump="$JUMP" "$NODE" 'rm -rf /tmp/cctl-agent-deploy'
scp -r -o ProxyJump="$JUMP" "$stage" "$NODE":/tmp/cctl-agent-deploy

ssh -o ProxyJump="$JUMP" "$NODE" bash -s <<'EOF'
set -euo pipefail
cd /tmp/cctl-agent-deploy
install -m 0755 cctl-agent /usr/local/bin/cctl-agent
install -D -m 0644 config.yaml /etc/cctl-agent/config.yaml
install -m 0644 cctl-agent.service /etc/systemd/system/cctl-agent.service
systemctl daemon-reload
systemctl enable cctl-agent
systemctl restart cctl-agent
rm -rf /tmp/cctl-agent-deploy
systemctl --no-pager status cctl-agent
EOF
