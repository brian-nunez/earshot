# 0004. Patch libc syscalls in a disposable build tree

- Status: Accepted
- Date: 2026-11-28
- Deciders: Brian Nunez

## Context

The device index uses SQLite through bkit's rdb driver, `modernc.org/sqlite`,
and `modernc.org/libc`. On x86_64, libc's musl code calls legacy path
syscalls such as `stat` and `lstat`. Android's app seccomp filter on x86_64
allows only the `*at` forms that bionic uses, so the process died with
SIGSYS before recording anything. The emulator smoke test found it. arm64
has no legacy path syscalls. The latest libc (v1.82.14) still makes the
calls. Switching SQLite libraries is not an option now.

## Decision

- `patches/modernc-libc/v1.80.1` holds a replacement for libc's
  `syscall_musl.go` that routes every syscall through `atSyscall6`, plus
  `atSyscall6` itself. On linux/amd64 it maps the legacy path syscalls
  (open, stat, lstat, access, and the directory, link, rename, chmod, and
  pipe calls) to their `*at` forms with `AT_FDCWD`. Other architectures
  pass through.
- `scripts/patched-tree.sh` copies the Go source to `.tools/patched-tree`,
  copies libc from the module cache, checks the libc version and the
  sha256 of the replaced file against the manifest, applies the patch, and
  adds a `replace` to the copy's `go.mod` only.
- The Android library builds from that tree. `make patch-check` runs in
  every pull request and proves the patch applies and the SQLite, adapter,
  and binding tests pass with it.
- Go's `-overlay` flag cannot replace files in the module cache, and
  gomobile rejects vendored builds, which is why the tree is a copy.

## Consequences

- `go.mod` keeps the released libc, so desktop, server, and test builds are
  unchanged.
- A libc upgrade fails `patch-check` until the patch is reviewed against the
  new version, or deleted once upstream ships the fix. The fix should be
  reported upstream.
- x86 (32-bit) Android is not remapped. No emulator covers it today.
