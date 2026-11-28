package fsspool_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/brian-nunez/earshot/core/domain"
	"github.com/brian-nunez/earshot/driver/fsspool"
)

func open(t *testing.T) (*fsspool.Spool, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "spool")
	s, err := fsspool.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, dir
}

func TestWriteReadRemove(t *testing.T) {
	s, dir := open(t)
	if err := s.Write("a.wav", []byte("one")); err != nil {
		t.Fatal(err)
	}
	if err := s.Write("a.wav", []byte("two")); err != nil {
		t.Fatal(err)
	}
	got, err := s.Read("a.wav")
	if err != nil || string(got) != "two" {
		t.Fatalf("Read = %q, %v", got, err)
	}
	info, err := os.Stat(filepath.Join(dir, "a.wav"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("file mode = %v, %v", info.Mode(), err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("temporary files left behind: %v", entries)
	}
	if err := s.Remove("a.wav"); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove("a.wav"); err != nil {
		t.Fatalf("removing a missing file = %v", err)
	}
	if _, err := s.Read("a.wav"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("Read(missing) = %v", err)
	}
}

func TestRejectsUnsafeNames(t *testing.T) {
	s, _ := open(t)
	for _, name := range []string{"", ".hidden", "../escape", "a/b", `a\b`} {
		if err := s.Write(name, nil); !errors.Is(err, fsspool.ErrInvalidName) {
			t.Errorf("Write(%q) = %v", name, err)
		}
		if _, err := s.Read(name); !errors.Is(err, fsspool.ErrInvalidName) {
			t.Errorf("Read(%q) = %v", name, err)
		}
		if err := s.Remove(name); !errors.Is(err, fsspool.ErrInvalidName) {
			t.Errorf("Remove(%q) = %v", name, err)
		}
	}
}

func TestOpenFailures(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := fsspool.Open(filepath.Join(file, "sub")); err == nil {
		t.Fatal("Open under a file succeeded")
	}
	unreadable := filepath.Join(t.TempDir(), "locked")
	if err := os.Mkdir(unreadable, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(unreadable, 0o700) })
	if _, err := fsspool.Open(unreadable); err == nil && os.Geteuid() != 0 {
		t.Fatal("Open of an unreadable directory succeeded")
	}
}

func TestOperationsFailAfterClose(t *testing.T) {
	s, dir := open(t)
	if err := s.Write("b.wav", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "d.wav"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "d.wav", "child"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Write("d.wav", []byte("x")); err == nil {
		t.Fatal("Write over a directory succeeded")
	}
	if err := s.Remove("d.wav"); err == nil {
		t.Fatal("Remove of a non-empty directory succeeded")
	}
	if _, err := s.Read("d.wav"); err == nil {
		t.Fatal("Read of a directory succeeded")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Write("c.wav", nil); err == nil {
		t.Fatal("Write after Close succeeded")
	}
}
