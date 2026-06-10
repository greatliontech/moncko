// Package conformance is moncko's differential test harness (architecture §5, docs/design/testing.md):
// rapid generators over the value model, no-oracle property tests, and — behind //go:build
// conformance — the symmetric two-client differential against a real mongo:8.0.23 (testcontainers).
//
// It is test-support only: it has no production code (this file exists solely so the package is
// buildable), and its generators/harness live in _test.go files, keeping rapid and testcontainers
// out of any non-test build.
package conformance
