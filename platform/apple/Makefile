# Checks for the Swift bridge package. Every tool runs through
# scripts/tools.sh, which pins Swift and SwiftLint in make/development.mk.
# On Linux, Swift runs in the swift:$(SWIFT_VERSION)-noble container with the
# repository mounted, and so does SwiftLint, which needs its SourceKit library.

REPOSITORY_ROOT := $(abspath ../..)
include $(REPOSITORY_ROOT)/make/development.mk

.DEFAULT_GOAL := check

SWIFT = $(TOOLS) swift
SWIFTLINT = $(TOOLS) swiftlint
SWIFT_PATHS = Package.swift Sources Tests
# swift-format reads the root configuration explicitly, so a nested
# .swift-format cannot change the rules for part of the tree. The path is
# relative because the Swift container mounts the repository at /src.
SWIFT_FORMAT_CONFIG = ../../.swift-format
XCFRAMEWORK = Frameworks/Earshot.xcframework
UNAME_S := $(shell uname -s)

.PHONY: check format format-check lint test build bind-check xcframework clean

check: format-check lint test

format:
	$(SWIFT) format format --configuration "$(SWIFT_FORMAT_CONFIG)" --in-place --recursive --parallel $(SWIFT_PATHS)

format-check:
	$(SWIFT) format lint --configuration "$(SWIFT_FORMAT_CONFIG)" --strict --recursive --parallel $(SWIFT_PATHS)

# SwiftLint reads .swiftlint.yml at the repository root and lints
# platform/apple from there. --no-cache keeps container and host runs from
# sharing a cache keyed by absolute paths.
lint:
	cd "$(REPOSITORY_ROOT)" && $(SWIFTLINT) lint --strict --quiet --no-cache --config .swiftlint.yml

# On macOS the manifest adds EarshotGoBinding, which needs the xcframework.
test: require-xcframework
	$(SWIFT) test --disable-xctest

build: require-xcframework
	$(SWIFT) build

.PHONY: require-xcframework
require-xcframework:
ifeq ($(UNAME_S),Darwin)
	@test -d "$(XCFRAMEWORK)" || { \
		echo "ERROR: $(XCFRAMEWORK) is missing. Run 'make -C platform/apple xcframework' first."; \
		exit 1; \
	}
endif

# Builds the gomobile framework for iOS, the iOS simulator, and macOS.
# It needs macOS with Xcode.
xcframework:
ifeq ($(UNAME_S),Darwin)
	cd "$(REPOSITORY_ROOT)" && $(TOOLS) gomobile bind \
		-target=ios,iossimulator,macos \
		-o platform/apple/$(XCFRAMEWORK) \
		./bind/ios
else
	@echo "ERROR: xcframework needs macOS with Xcode."; exit 1
endif

# Proves the generated framework still matches EarshotGoBinding: rebuilds
# it from bind/ios, then builds and tests every target against it. Linux
# cannot build the framework, so it reports the skip and succeeds.
bind-check:
ifeq ($(UNAME_S),Darwin)
	$(MAKE) xcframework
	$(MAKE) check
else
	@echo "bind-check: skipped on $(UNAME_S). EarshotGoBinding builds only on macOS."
endif

clean:
	rm -rf .build .swiftpm
