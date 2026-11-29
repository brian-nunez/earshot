// Package retention decides when a recorded chunk may be deleted from the
// device.
//
// Every chunk stays for a rolling window after its audio ends, 30 minutes
// by default. A chunk captured with data sharing on also stays until the
// server acks it, so audio is never lost to an outage. A chunk captured with
// sharing off never leaves the device and expires with the window.
//
// Policy is a value and safe for concurrent use.
package retention
