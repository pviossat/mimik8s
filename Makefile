.PHONY: build lint test test-cluster e2e e2e-existing-node e2e-created-node e2e-clean

CLUSTER ?= mimik8s-e2e

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X github.com/pviossat/mimik8s/pkg/internal/version.version=$(VERSION)

build:
	go build -ldflags "$(LDFLAGS)" -o bin/mimik8s ./cmd/mimik8s

lint:
	golangci-lint run

test:
	go test -race ./...

# Create the kind cluster of e2e-existing-node with a worker mimik8s-node-0 for mimik8s to
# adopt, or reuse it, and point kubectl at it.
# Remove it with make e2e-clean.
test-cluster: export CLUSTER := $(CLUSTER)
test-cluster:
	@bash -c 'set -euo pipefail; source tests/kind.sh; ensure_cluster_with_node'

# End-to-end tests, each against a throwaway kind cluster. They are independent:
# make -j2 e2e runs them at the same time.
e2e: e2e-existing-node e2e-created-node

e2e-existing-node:
	CLUSTER=$(CLUSTER) ./tests/e2e-existing-node.sh

e2e-created-node:
	CLUSTER=$(CLUSTER)-created ./tests/e2e-created-node.sh

e2e-clean:
	@CLUSTER=$(CLUSTER) bash -c 'set -euo pipefail; source tests/kind.sh; delete_cluster'
	@CLUSTER=$(CLUSTER)-created bash -c 'set -euo pipefail; source tests/kind.sh; delete_cluster'
