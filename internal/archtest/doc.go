// Package archtest holds the architecture tests that guard earshot's layer
// boundaries. It has no production code.
//
// boundary_test.go parses every Go file in the module and enforces the
// dependency graph between api, core, driver, native, adapter, bind,
// platform, and server; that only native/ packages use cgo; that the core
// never reads the wall clock; and that the gomobile binding surface stays
// bindable and matches its golden files. .golangci.yml enforces most of the
// same graph with depguard, so either check alone catches a regression.
package archtest
