// Package fsspool implements port.Spool on a local directory.
//
// Every operation goes through an os.Root, so a file name can never reach
// outside the spool directory, and names must be plain and visible. Writes
// are atomic: data goes to a hidden temporary file that is synced and then
// renamed into place. Files are created owner-only.
//
// A Spool is safe for concurrent use on distinct names. Call Close when
// done.
package fsspool
