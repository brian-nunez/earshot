package fsspool

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/brian-nunez/earshot/core/domain"
)

// ErrInvalidName reports a file name that is empty, hidden, or contains a
// path separator.
var ErrInvalidName = errors.New("fsspool: invalid file name")

// Spool stores chunk files in one directory. It implements port.Spool.
type Spool struct {
	root *os.Root
}

// Open creates dir with owner-only permissions if needed and returns a
// Spool confined to it.
func Open(dir string) (*Spool, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	return &Spool{root: root}, nil
}

// Close releases the directory handle.
func (s *Spool) Close() error {
	return s.root.Close()
}

// Write stores data under name atomically: readers see the old file or
// the complete new one, never a partial write. The file and the directory
// are synced before Write returns.
func (s *Spool) Write(name string, data []byte) (err error) {
	if err := validName(name); err != nil {
		return err
	}
	tmp := "." + name + ".tmp"
	f, err := s.root.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, s.root.Remove(tmp))
		}
	}()
	if _, err := f.Write(data); err != nil {
		return errors.Join(err, f.Close())
	}
	if err := f.Sync(); err != nil {
		return errors.Join(err, f.Close())
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := s.root.Rename(tmp, name); err != nil {
		return err
	}
	return s.syncDir()
}

// syncDir flushes the directory entry, so a renamed file survives a crash
// along with the index row that names it.
func (s *Spool) syncDir() error {
	d, err := s.root.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

// Read returns the contents of name, or an error matching
// domain.ErrNotFound when it does not exist.
func (s *Spool) Read(name string) ([]byte, error) {
	if err := validName(name); err != nil {
		return nil, err
	}
	data, err := s.root.ReadFile(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w: %s", domain.ErrNotFound, name)
	}
	return data, err
}

// Remove deletes name. Removing a missing file succeeds.
func (s *Spool) Remove(name string) error {
	if err := validName(name); err != nil {
		return err
	}
	if err := s.root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// validName accepts plain, visible file names only.
func validName(name string) error {
	if name == "" || strings.HasPrefix(name, ".") || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("%w: %q", ErrInvalidName, name)
	}
	return nil
}
