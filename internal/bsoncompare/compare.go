// Package bsoncompare is the contract-relevant document-comparison oracle of the differential test harness
// (docs/design/testing.md §5; docs/design/differential-core.md §3). It compares two BSON documents (or
// sequences) on EXACTLY the projection MongoDB's contract guarantees — no more (server-constructed field
// order, same-type NaN payloads, and explicitly-named low-bit double paths are documented non-contracts
// and are NOT compared), no less (no loosening that hides a real divergence).
//
// It is pure and hermetic: it imports only bson + the stdlib — no driver, no test framework, no backends —
// so the relation is unit-tested without an oracle. The relation modes are a CLOSED set (Spec): a caller
// can only obtain a Spec from the constructors below, so the harness exposes no ad-hoc comparison
// (differential-core.md invariant I1).
package bsoncompare

import (
	"bytes"
	"math"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
)

type cmpMode int
type cmpOrder int

const (
	modeByteExact cmpMode = iota
	modeLogical
	modeBoundedDoubleApprox
)

const (
	orderOrdered cmpOrder = iota
	orderSet
)

// Spec is a contract-relevant comparison mode — a CLOSED descriptor (I1): obtainable only from the
// constructors below, so every comparison the harness performs is one of the §5 modes.
type Spec struct {
	order               cmpOrder
	mode                cmpMode
	constructedDocPaths []string
	boundedDoublePaths  []string
}

// ByteExact compares documents byte-for-byte — for client-sent / passthrough bytes (testing.md §5).
func ByteExact() Spec { return Spec{mode: modeByteExact} }

// Logical is field-order-insensitive at the result root (and at the named constructed embedded-document
// paths), value-exact everywhere else — for server-constructed result documents whose field order is a
// documented non-contract.
func Logical(constructedPaths ...string) Spec {
	return Spec{mode: modeLogical, constructedDocPaths: constructedPaths}
}

// LogicalSet is Logical with result-order insensitivity (array order stays sensitive).
func LogicalSet(constructedPaths ...string) Spec {
	return Spec{order: orderSet, mode: modeLogical, constructedDocPaths: constructedPaths}
}

// BoundedDouble is Logical with a relative tolerance on the named top-level same-type double scalar paths
// whose low bits are a documented non-contract (libm/recurrence rounding). Every other value, BSON type,
// field presence, array order, and unlisted finite double path stays exact.
func BoundedDouble(boundedPaths ...string) Spec {
	if len(boundedPaths) == 0 {
		panic("bsoncompare: BoundedDouble requires at least one path")
	}
	for _, p := range boundedPaths {
		if p == "" || strings.Contains(p, ".") || strings.Contains(p, "[]") {
			panic("bsoncompare: BoundedDouble requires explicit top-level scalar paths")
		}
	}
	return Spec{mode: modeBoundedDoubleApprox, boundedDoublePaths: boundedPaths}
}

// WithConstructed returns the spec with extra server-constructed document paths merged in (deduped) — how
// per-probe / per-operation projection policy (differential-core.md §4.4) folds into the relation.
func (s Spec) WithConstructed(extra ...string) Spec {
	if len(extra) == 0 {
		return s
	}
	seen := map[string]bool{}
	merged := make([]string, 0, len(s.constructedDocPaths)+len(extra))
	for _, p := range s.constructedDocPaths {
		if !seen[p] {
			seen[p] = true
			merged = append(merged, p)
		}
	}
	for _, p := range extra {
		if !seen[p] {
			seen[p] = true
			merged = append(merged, p)
		}
	}
	s.constructedDocPaths = merged
	return s
}

// Set reports whether the document sequence is compared as a set (result order insensitive).
func (s Spec) Set() bool { return s.order == orderSet }

func (s Spec) String() string {
	if s.order == orderSet {
		return s.mode.String() + "-set"
	}
	return s.mode.String()
}

func (m cmpMode) String() string {
	switch m {
	case modeByteExact:
		return "byte-exact"
	case modeLogical:
		return "logical"
	case modeBoundedDoubleApprox:
		return "bounded-double-approx"
	default:
		return "unknown"
	}
}

// DocsEqual reports whether two documents are equal under spec.
func DocsEqual(oracle, moncko bson.Raw, spec Spec) bool {
	switch spec.mode {
	case modeByteExact:
		return bytes.Equal(oracle, moncko)
	case modeLogical:
		return newRawCompare(nil, spec.constructedDocPaths...).docEqual(oracle, moncko, "")
	case modeBoundedDoubleApprox:
		return newRawCompare(spec.boundedDoublePaths, spec.constructedDocPaths...).docEqual(oracle, moncko, "")
	default:
		panic("bsoncompare: unknown compare mode")
	}
}

// SeqEqual reports whether two document sequences are equal under spec (ordered or set).
func SeqEqual(oracle, moncko []bson.Raw, spec Spec) bool {
	if len(oracle) != len(moncko) {
		return false
	}
	if !spec.Set() {
		for i := range oracle {
			if !DocsEqual(oracle[i], moncko[i], spec) {
				return false
			}
		}
		return true
	}
	used := make([]bool, len(moncko))
	for _, od := range oracle {
		found := false
		for j, md := range moncko {
			if used[j] || !DocsEqual(od, md, spec) {
				continue
			}
			used[j] = true
			found = true
			break
		}
		if !found {
			return false
		}
	}
	return true
}

type rawCompare struct {
	boundedDoublePaths map[string]bool
	logicalDocs        map[string]bool
}

func newRawCompare(boundedDoublePaths []string, constructedDocPaths ...string) rawCompare {
	logicalDocs := map[string]bool{"": true}
	for _, p := range constructedDocPaths {
		logicalDocs[p] = true
	}
	bounded := make(map[string]bool, len(boundedDoublePaths))
	for _, p := range boundedDoublePaths {
		bounded[p] = true
	}
	return rawCompare{boundedDoublePaths: bounded, logicalDocs: logicalDocs}
}

// docEqual compares one document at path. Only the root document and explicitly named constructed
// document paths are field-order-insensitive; every other embedded document must remain byte-identical.
func (c rawCompare) docEqual(a, b bson.Raw, path string) bool {
	if bytes.Equal(a, b) {
		return true
	}
	if !c.logicalDocs[path] {
		return false
	}
	ae, errA := a.Elements()
	be, errB := b.Elements()
	if errA != nil || errB != nil || len(ae) != len(be) {
		return false
	}
	bm := make(map[string][]bson.RawValue, len(be))
	for _, e := range be {
		bm[e.Key()] = append(bm[e.Key()], e.Value())
	}
	for _, e := range ae {
		cands := bm[e.Key()]
		found := -1
		for i, bv := range cands {
			if c.valEqual(e.Value(), bv, joinRawPath(path, e.Key())) {
				found = i
				break
			}
		}
		if found < 0 {
			return false
		}
		bm[e.Key()] = append(cands[:found], cands[found+1:]...)
	}
	return true
}

func (c rawCompare) valEqual(a, b bson.RawValue, path string) bool {
	if a.Type != b.Type {
		return false
	}
	switch a.Type {
	case bson.TypeEmbeddedDocument:
		return c.docEqual(bson.Raw(a.Value), bson.Raw(b.Value), path)
	case bson.TypeArray:
		aa, _ := a.ArrayOK()
		ba, _ := b.ArrayOK()
		ae, errA := bson.Raw(aa).Elements()
		be, errB := bson.Raw(ba).Elements()
		if errA != nil || errB != nil || len(ae) != len(be) {
			return false
		}
		for i := range ae { // arrays are order-sensitive
			if !c.valEqual(ae[i].Value(), be[i].Value(), path+"[]") {
				return false
			}
		}
		return true
	case bson.TypeDouble:
		if c.boundedDoublePaths[path] {
			return boundedDoubleApproxEqual(a.Double(), b.Double())
		}
		// A NaN double's bit pattern (sign + payload) is NOT contractual: an aggregation that yields NaN
		// propagates whichever NaN the accumulation happens to encounter first, and mongod does not
		// guarantee $group accumulates in input order. Finite values, +/-0, and +/-Inf remain byte-exact.
		x, y := a.Double(), b.Double()
		if math.IsNaN(x) && math.IsNaN(y) {
			return true
		}
		return bytes.Equal(a.Value, b.Value)
	default:
		return bytes.Equal(a.Value, b.Value)
	}
}

func boundedDoubleApproxEqual(x, y float64) bool {
	if x == y { // exact, including matching +/-Inf and +0/-0 (where the tolerance below would be NaN/Inf)
		return true
	}
	if math.IsNaN(x) && math.IsNaN(y) {
		return true
	}
	if math.IsInf(x, 0) || math.IsInf(y, 0) {
		return false // a non-matching infinity (incl. +Inf vs -Inf, or Inf vs finite) is a real difference
	}
	return math.Abs(x-y) <= 1e-9*(1+math.Max(math.Abs(x), math.Abs(y)))
}

func joinRawPath(base, field string) string {
	if base == "" {
		return field
	}
	return base + "." + field
}
