# Android native bridge: format, lint, test, and build the gomobile library.
# Tool pins (JDK, Android SDK, NDK) come from make/development.mk. Gradle,
# plugin, and library pins live in gradle/libs.versions.toml.

REPOSITORY_ROOT := $(abspath $(CURDIR)/../..)
include $(REPOSITORY_ROOT)/make/development.mk

.DEFAULT_GOAL := check

AAR := bridge/libs/earshot.aar
# Pass GRADLE_FLAGS=--offline to build from the local Gradle cache only.
GRADLE_FLAGS ?=
# CI runners preset ANDROID_SDK_ROOT to their own SDK, and Gradle fails when
# it disagrees with ANDROID_HOME, so both point at the pinned SDK.
GRADLE = sdk="$$($(TOOLS) android-sdk)" && ANDROID_HOME="$$sdk" ANDROID_SDK_ROOT="$$sdk" ./gradlew --console=plain $(GRADLE_FLAGS)

LINT_TASKS := ktlintCheck detekt :bridge:lintDebug
TEST_TASKS := :bridge-api:test :bridge:test
ARCH_TASKS := :architecture:test
# check compiles the emulator smoke test so it never breaks unnoticed.
SMOKE_COMPILE_TASKS := :bridge:assembleDebugAndroidTest

# Emulator smoke test pins. The emulator and system image install into the
# pinned SDK from scripts/tools.sh. The image ABI follows the host.
# Seconds to wait for the emulator to finish booting.

.PHONY: aar arch-test check check-java emulator-smoke format lint test verification-metadata

check-java:
	@actual="$$(java -XshowSettings:properties -version 2>&1 | awk -F' = ' '/java.specification.version/ {print $$2}')"; \
	if [ "$$actual" != "$(JAVA_VERSION)" ]; then \
		echo "ERROR: JDK $(JAVA_VERSION) is required on PATH; found $${actual:-none}."; \
		exit 1; \
	fi

# The bridge compiles against the generated library, so every Gradle target
# builds it first when it is missing or older than any Go source it is built
# from. Go test files never reach the library, so they are left out.
AAR_INPUTS := $(shell cd "$(REPOSITORY_ROOT)" && find bind adapter core driver api -type f -name '*.go' ! -name '*_test.go' 2>/dev/null; find patches -type f 2>/dev/null) go.mod go.sum

$(AAR): $(addprefix $(REPOSITORY_ROOT)/,$(AAR_INPUTS))
	$(MAKE) aar

# The library builds from scripts/patched-tree.sh: a copy of the
# module with patches/ applied. The modernc.org/libc patch keeps SQLite from
# making syscalls that Android's x86_64 seccomp filter forbids.
aar: check-java
	mkdir -p "$(dir $(REPOSITORY_ROOT)/platform/android/$(AAR))"
	tree="$$($(REPOSITORY_ROOT)/scripts/patched-tree.sh)" && sdk="$$($(TOOLS) android-sdk)" && \
		cd "$$tree" && \
		ANDROID_HOME="$$sdk" ANDROID_SDK_ROOT="$$sdk" ANDROID_NDK_HOME="$$sdk/ndk/$(ANDROID_NDK)" \
		$(TOOLS) gomobile bind -target=android -androidapi $(ANDROID_MIN_SDK) \
		-javapkg com.briannunez.earshot.bind -o "$(REPOSITORY_ROOT)/platform/android/$(AAR)" ./bind/android

format: check-java $(AAR)
	$(GRADLE) ktlintFormat

lint: check-java $(AAR)
	$(GRADLE) $(LINT_TASKS)

test: check-java $(AAR)
	$(GRADLE) $(TEST_TASKS)

arch-test: check-java
	$(GRADLE) $(ARCH_TASKS)

check: check-java $(AAR)
	$(GRADLE) $(LINT_TASKS) $(TEST_TASKS) $(ARCH_TASKS) $(SMOKE_COMPILE_TASKS)

# Regenerates gradle/verification-metadata.xml after a version change.
# --refresh-dependencies re-resolves cached metadata so every POM, module,
# and BOM is recorded. Review the diff: every new checksum is trusted from
# this point on.
verification-metadata: check-java $(AAR)
	$(GRADLE) --refresh-dependencies --write-verification-metadata sha256 ktlintFormat $(LINT_TASKS) $(TEST_TASKS) $(ARCH_TASKS) $(SMOKE_COMPILE_TASKS) help

# Boots a headless emulator from the pinned system image, runs the :bridge
# instrumented smoke test against the real generated library, and always
# stops the emulator. The AVD and emulator state live under .tools/. Needs
# hardware acceleration (KVM on Linux).
emulator-smoke: check-java $(AAR)
	ANDROID_SDK="$$($(TOOLS) android-sdk)" \
	EMULATOR_VERSION="$(ANDROID_EMULATOR_VERSION)" \
	SYSTEM_IMAGE_API="$(ANDROID_SYSTEM_IMAGE_API)" \
	SYSTEM_IMAGE_TAG="$(ANDROID_SYSTEM_IMAGE_TAG)" \
	SYSTEM_IMAGE_VERSION="$(ANDROID_SYSTEM_IMAGE_VERSION)" \
	TOOLS_DIR="$(REPOSITORY_ROOT)/.tools" \
	BOOT_TIMEOUT="$(EMULATOR_BOOT_TIMEOUT)" \
	GRADLE_FLAGS="$(GRADLE_FLAGS)" \
	scripts/emulator-smoke.sh
