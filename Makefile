VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X main.version=$(VERSION)

.PHONY: all cctl agent test

all: cctl agent

cctl:
	go build -ldflags "$(LDFLAGS)" -o bin/ ./cmd/cctl

agent:
	go build -ldflags "$(LDFLAGS)" -o bin/ ./cmd/cctl-agent

test:
	go test ./...
