// Package port declares the interfaces the core depends on: clock, encoder,
// spool, index, uploader, transcriber, and event sink.
//
// Drivers implement these interfaces. The adapter layer picks the drivers
// for a platform and passes them to the core, so the core never imports a
// driver, a binding, or a platform bridge. Each port documents its own
// contract; implementations must be safe for concurrent use unless a port
// says otherwise.
package port
