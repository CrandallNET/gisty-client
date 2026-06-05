# Makefile centralizes the local development workflow so builds, tests, and
# cleanup all use the same workspace-local Go cache configuration.

# BINARY_NAME defines the exact CLI artifact name requested for this project.
BINARY_NAME := gisty

# GO_CACHE_DIR keeps Go's build cache inside the workspace to avoid writes to
# host-level cache directories that are blocked in this environment.
GO_CACHE_DIR := $(CURDIR)/.gocache

# GO_MOD_CACHE_DIR keeps downloaded modules local to the repository for the same
# sandboxing reason as GO_CACHE_DIR.
GO_MOD_CACHE_DIR := $(CURDIR)/.gomodcache

# GO_PATH_DIR keeps GOPATH-managed files in the repository so all generated
# artifacts are easy to inspect and remove with `make clean`.
GO_PATH_DIR := $(CURDIR)/.gopath

# GO_ENV applies the workspace-local Go paths consistently across every target.
GO_ENV := GOCACHE=$(GO_CACHE_DIR) GOMODCACHE=$(GO_MOD_CACHE_DIR) GOPATH=$(GO_PATH_DIR)

# `.PHONY` marks workflow targets that do not correspond to real files, which
# prevents stale files from accidentally suppressing command execution.
.PHONY: build test clean

# `build` is the default target so plain `make` produces the CLI binary.
build:
	$(GO_ENV) go build -o $(BINARY_NAME) .

# `test` runs the full Go test suite with the same local cache settings used by
# the build so test execution behaves consistently in this sandbox.
test:
	$(GO_ENV) go test ./...

# `clean` removes the compiled binary and the local Go cache directories so the
# repository can be returned to a minimal generated-artifact state.
clean:
	rm -f $(BINARY_NAME)
	chmod -R u+w $(GO_CACHE_DIR) $(GO_MOD_CACHE_DIR) $(GO_PATH_DIR) 2>/dev/null || true
	rm -rf $(GO_CACHE_DIR) $(GO_MOD_CACHE_DIR) $(GO_PATH_DIR)

# Setting the default goal explicitly makes the intended plain `make` behavior
# obvious to readers instead of relying on target ordering alone.
.DEFAULT_GOAL := build
