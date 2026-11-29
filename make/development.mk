# Shared development settings and tool pins. Every Makefile includes this
# file after setting REPOSITORY_ROOT. scripts/tools.sh and every CI workflow
# read the pins below, so a version changes here and nowhere else.

# Go toolchain. go.mod carries GO_MOD_VERSION as its go directive and
# REQUIRED_GO_VERSION as its toolchain line, so GOTOOLCHAIN=auto switches to
# the pinned toolchain on any machine.
REQUIRED_GO_VERSION := 1.27.4
GO_MOD_VERSION := 1.26.0

# Go tools, installed into .tools/ by scripts/tools.sh. A golangci-lint
# version change also updates the archive checksums in scripts/tools.sh.
# gomobile and gobind are pinned by the tool directives in go.mod.
REQUIRED_GOLANGCI_LINT_VERSION := 2.15.0
GOVULNCHECK_VERSION := v1.10.0
DEADCODE_VERSION := v0.53.0
GREMLINS_VERSION := v0.6.0

# Swift tools. swift-format ships with the Swift toolchain. A SwiftLint
# version change also updates its archive checksums in scripts/tools.sh.
SWIFT_VERSION := 6.3.3
SWIFTLINT_VERSION := 0.65.1

# Android SDK components installed by scripts/tools.sh android-sdk. Kotlin,
# Gradle plugin, ktlint, detekt, and library versions live in
# platform/android/gradle/libs.versions.toml.
JAVA_VERSION := 21
ANDROID_CMDLINE_TOOLS_BUILD := 16111833
ANDROID_COMPILE_SDK := 36
ANDROID_MIN_SDK := 26
ANDROID_BUILD_TOOLS := 36.1.0
ANDROID_NDK := 30.0.16248370

# Emulator smoke test (nightly). The x86_64 image runs under KVM on Linux.
ANDROID_EMULATOR_VERSION := 37.3.10
ANDROID_SYSTEM_IMAGE_API := 36
ANDROID_SYSTEM_IMAGE_TAG := google_apis
ANDROID_SYSTEM_IMAGE_VERSION := 7.0.0
EMULATOR_BOOT_TIMEOUT := 300

REPOSITORY_ROOT ?= $(CURDIR)
GO_BINARY ?= go
TOOLS = "$(REPOSITORY_ROOT)/scripts/tools.sh"
GOLANGCI_LINT_COMMAND = $(TOOLS) golangci-lint

# The repository builds from go.mod alone, never through a personal go.work.
export GOWORK := off

.PHONY: check-go check-golangci-lint doctor print-go-version print-java-version print-swift-version tools

check-go:
	@if ! command -v "$(GO_BINARY)" >/dev/null 2>&1; then \
		echo "ERROR: Go is required. Install any Go 1.21+ toolchain; go.mod switches to $(REQUIRED_GO_VERSION)."; \
		exit 1; \
	fi
	@actual="$$(cd "$(REPOSITORY_ROOT)" && $(GO_BINARY) env GOVERSION 2>/dev/null)"; \
	if [ "$$actual" != "go$(REQUIRED_GO_VERSION)" ]; then \
		echo "ERROR: Go $(REQUIRED_GO_VERSION) is required; found $${actual:-unknown}."; \
		echo "Unset GOTOOLCHAIN or set it to auto so go.mod can select the pinned toolchain."; \
		exit 1; \
	fi

check-golangci-lint: check-go
	@if ! $(GOLANGCI_LINT_COMMAND) version >/dev/null; then \
		echo "ERROR: golangci-lint $(REQUIRED_GOLANGCI_LINT_VERSION) could not be installed or run."; \
		echo "Run 'make tools' and resolve the error it reports."; \
		exit 1; \
	fi

doctor: check-golangci-lint
	@echo "Developer environment is ready."
	@echo "  Go: $$($(GO_BINARY) env GOVERSION)"
	@$(TOOLS) versions | sed 's/^/  /'

tools: check-go
	@echo "Installing pinned developer tools in $(REPOSITORY_ROOT)/.tools..."
	@$(TOOLS) install

print-go-version:
	@echo "$(REQUIRED_GO_VERSION)"

print-java-version:
	@echo "$(JAVA_VERSION)"

print-swift-version:
	@echo "$(SWIFT_VERSION)"

# Integration test services, started by scripts/integration.sh.
POSTGRES_IMAGE := postgres:18.1
MINIO_IMAGE := cgr.dev/chainguard/minio@sha256:ddfab4c402bf32e7701600d16d8c40dbccfab4c4e5340eef4c324394349c7926
