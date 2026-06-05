// Package pipeline is moncko's aggregation pipeline engine: it parses, validates, and executes
// aggregation and update-pipeline stages over value.Document streams. Command code remains responsible
// for wire request/reply envelopes, command options, cursors, and hint validation.
package pipeline
