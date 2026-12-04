// Package version exposes the single Nimbus release identifier to every Go
// binary. Release builds override Current with -ldflags when required; the
// The checked-in default is kept in sync with VERSION by version_test.go.
package version

// Current is the Nimbus semantic version without a leading "v".
var Current = "1.2.1"
