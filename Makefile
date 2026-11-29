VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X main.version=$(VERSION)

CONTROLLER_GEN := go run sigs.k8s.io/controller-tools/cmd/controller-gen@v0.23.0

.PHONY: all cctl agent controller generate test

all: cctl agent controller

cctl:
	go build -ldflags "$(LDFLAGS)" -o bin/ ./cmd/cctl

agent:
	go build -ldflags "$(LDFLAGS)" -o bin/ ./cmd/cctl-agent

controller:
	go build -ldflags "$(LDFLAGS)" -o bin/ ./cmd/cctl-controller

# Regenerates the deepcopy methods and CRDs from api/. Run it after changing
# the types there.
generate:
	$(CONTROLLER_GEN) object paths=./api/...
	$(CONTROLLER_GEN) crd paths=./api/... output:crd:dir=cmd/cctl/manifests

test:
	go test ./...
