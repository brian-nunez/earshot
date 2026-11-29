# modernc.org/libc patch

The device index uses SQLite through `modernc.org/libc`, a Go translation
of musl. On x86_64, musl calls legacy path syscalls such as `stat` and
`lstat`. Android's app seccomp filter on x86_64 kills any process that
makes those calls, so the library crashed on x86_64 emulators and
Chromebooks before it recorded anything. arm64 has no legacy path
syscalls, so arm64 phones were not affected.

The fix routes every libc syscall through `atSyscall6`, which issues the
`*at` form of each legacy path syscall with `AT_FDCWD`. The meaning is the
same, and desktop Linux accepts both forms.

`scripts/patched-tree.sh` applies these files in a disposable copy of the
module, so `go.mod` keeps the released libc and nothing is forked. The
script checks the libc version and the checksum of each replaced file
against `v<version>/manifest`, and fails when either differs. A libc
upgrade therefore stops `make patch-check` until the patch is reviewed and
regenerated for the new version, or deleted once upstream ships a fix.

The Android library build (`make android-aar`) and the `make patch-check`
gate use the patched copy. Other builds use libc unchanged. See
[ADR 0004](../../docs/adr/0004-patch-libc-syscalls-in-a-build-tree.md).
