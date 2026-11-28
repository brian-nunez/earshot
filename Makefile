.NOTPARALLEL: check

include make/development.mk

# Big build temp files stay out of a size-limited /tmp.
export TMPDIR := $(REPOSITORY_ROOT)/.tools/tmp
$(shell mkdir -p "$(TMPDIR)")

FUZZTIME ?= 10s
MUTATION_PACKAGES ?= api core adapter driver/httpupload driver/sqlite server/ingest

# Cross-compile targets: every OS and word size the module ships to.
CROSS_TARGETS ?= linux/amd64 linux/arm64 linux/arm linux/386 darwin/arm64 darwin/amd64 windows/amd64

.DEFAULT_GOAL := help

.PHONY: patch-check help check go-check build cross-vet format format-check lint vet tidy-check tests coverage-check deadcode vuln \
	test-scripts no-bypass guardrail-check clean-tree test-fuzz test-integration test-mutation \
	apple-check apple-bind-check android-check android-aar android-emulator-smoke clean

help:
	@echo "earshot developer commands:"
	@echo "  make doctor                  Validate local tool versions"
	@echo "  make tools                   Install the pinned Go tools into .tools/"
	@echo "  make check                   Run every pull request check (Go, Swift, Kotlin)"
	@echo "  make go-check                Run the Go checks only"
	@echo "  make format                  Apply Go formatting"
	@echo "  make lint                    Run golangci-lint"
	@echo "  make vet                     Run go vet with every build tag"
	@echo "  make cross-vet               Vet every OS and word size in CROSS_TARGETS"
	@echo "  make tests                   Run race-enabled Go tests"
	@echo "  make coverage-check          Require 100% coverage in api, core, adapter, bind"
	@echo "  make deadcode                Fail on unreachable functions"
	@echo "  make vuln                    Fail on known vulnerabilities"
	@echo "  make tidy-check              Fail when go.mod or go.sum is not tidy"
	@echo "  make patch-check             Check that patches/ apply and pass the SQLite tests"
	@echo "  make test-scripts            Run the tests for scripts/"
	@echo "  make no-bypass               Fail on lint suppressions or test skips in any language"
	@echo "  make guardrail-check         Audit this branch for guardrail changes and bypasses"
	@echo "  make apple-check             Swift format, lint, and tests (Docker on Linux)"
	@echo "  make apple-bind-check        macOS: rebuild the xcframework and check every Swift target"
	@echo "  make android-check           Kotlin format, lint, Android Lint, tests, architecture"
	@echo "  make android-aar             Build the gomobile Android library"
	@echo "  make android-emulator-smoke  Run the instrumented smoke test on an emulator"
	@echo "  make test-fuzz               Fuzz every target for FUZZTIME (default 10s)"
	@echo "  make test-integration        Run integration tests against Docker services"
	@echo "  make test-mutation           Report mutation-test efficacy for MUTATION_PACKAGES"

check: doctor go-check apple-check android-check

go-check: test-scripts no-bypass format-check lint vet cross-vet tidy-check build coverage-check deadcode vuln patch-check

build: check-go
	$(GO_BINARY) build ./...
	CGO_ENABLED=0 $(GO_BINARY) build ./api/... ./core/... ./server/...

cross-vet: check-go
	@set -e; for target in $(CROSS_TARGETS); do \
		echo "Vetting $$target..."; \
		GOOS=$${target%/*} GOARCH=$${target#*/} $(GO_BINARY) vet ./...; \
	done

format: check-golangci-lint
	$(GOLANGCI_LINT_COMMAND) fmt ./...

format-check: check-golangci-lint
	@if ! $(GOLANGCI_LINT_COMMAND) fmt --diff ./...; then \
		echo "ERROR: Go formatting differs. Run 'make format' and review the changes."; \
		exit 1; \
	fi

lint: check-golangci-lint
	$(GOLANGCI_LINT_COMMAND) run ./...

vet: check-go
	$(GO_BINARY) vet ./...
	$(GO_BINARY) vet -tags integration ./...

tidy-check: check-go
	@if ! $(GO_BINARY) mod tidy -diff; then \
		echo "ERROR: go.mod is not tidy. Run 'go mod tidy' and commit the result."; \
		exit 1; \
	fi
	@if ! grep -qx 'go $(GO_MOD_VERSION)' go.mod || ! grep -qx 'toolchain go$(REQUIRED_GO_VERSION)' go.mod; then \
		echo "ERROR: go.mod must carry 'go $(GO_MOD_VERSION)' and 'toolchain go$(REQUIRED_GO_VERSION)' from make/development.mk."; \
		exit 1; \
	fi

tests: check-go
	$(GO_BINARY) test -race ./...

test: tests

coverage-check: check-go
	@scripts/coverage-check.sh coverage.out

deadcode: check-go
	@out="$$($(TOOLS) deadcode -test ./...)"; \
	if [ -n "$$out" ]; then \
		printf '%s\n' "$$out"; \
		echo "ERROR: unreachable functions. Delete them, or test the API that should reach them."; \
		exit 1; \
	fi

vuln: check-go
	$(TOOLS) govulncheck ./...

test-scripts:
	@bash scripts/guardrail-check_test.sh
	@bash scripts/check-no-bypass_test.sh

no-bypass:
	@scripts/check-no-bypass.sh

# Exits 1 when the branch changes a guardrail; set GUARDRAIL_APPROVED=true
# after review. CI runs the same script in guardrails.yml.
guardrail-check:
	@bash scripts/guardrail-check.sh

# Proves every patch under patches/ still applies to the resolved module and
# that the SQLite index and the bindings pass their tests with it applied.
patch-check: check-go
	@tree="$$(scripts/patched-tree.sh)" && cd "$$tree" && \
		$(GO_BINARY) test -race -count=1 ./driver/sqlite/... ./adapter/... ./bind/... && \
		GOOS=linux GOARCH=386 $(GO_BINARY) vet ./driver/sqlite/... && \
		GOOS=linux GOARCH=arm64 $(GO_BINARY) vet ./driver/sqlite/...

clean-tree:
	@scripts/check-clean-tree.sh

apple-check:
	$(MAKE) -C platform/apple check

apple-bind-check:
	$(MAKE) -C platform/apple bind-check

android-check:
	$(MAKE) -C platform/android check

android-aar:
	$(MAKE) -C platform/android aar

android-emulator-smoke:
	$(MAKE) -C platform/android emulator-smoke

test-fuzz: check-go
	@FUZZTIME=$(FUZZTIME) scripts/fuzz.sh

test-integration: check-go
	@scripts/integration.sh

test-mutation: check-go
	@scripts/mutation.sh $(MUTATION_PACKAGES)

clean:
	rm -rf coverage.out coverage.html .tools/tmp
	$(MAKE) -C platform/apple clean
