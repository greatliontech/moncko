//go:build conformance

package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// The $range per-outcome region runs (docs/design/domain-algebra.md §0): "valid" drives statically-known
// success tuples (byteExact), "invalid" drives statically-known error tuples (both-reject by code). The
// mixed / runtime-determined space (field-path args, over-large) is a separate agreement run
// (expr_range_agreement_diff_test.go, regions ⊥ agreement), so each region run here keeps a single, honest
// outcome. The closures rangeValid / rangeInvalid (expr_regions_helpers_test.go) define the boundary these
// generators must respect: genRangeValid* ⊆ rangeValid, genRangeInvalid* ⊆ rangeInvalid.

// --- valid run (byteExact) ---

// genRangeValidArg draws an arg that is always a valid $range bound: a field path ($a — seeded valid by
// genRangeValidDoc) or a small integral constant across the three integral kinds (int32 / a small int64 /
// an integral double like 3.0). Kept in [-8, 8] so no tuple can be over-large.
func genRangeValidArg(t *rapid.T) any {
	switch rapid.IntRange(0, 3).Draw(t, "rva") {
	case 0:
		return "$a"
	case 1:
		return int32(rapid.IntRange(-8, 8).Draw(t, "rvai"))
	case 2:
		return int64(rapid.IntRange(-8, 8).Draw(t, "rval"))
	default:
		return float64(rapid.IntRange(-8, 8).Draw(t, "rvad")) // integral double (e.g. 3.0) → success
	}
}

// genRangeValidStep draws a valid (NON-ZERO) step constant — int or integral double, magnitude 1..3 so the
// sequence stays small. Never a field path (a field could resolve to 0 → 34449), keeping the run cleanly valid.
func genRangeValidStep(t *rapid.T) any {
	m := int32(rapid.IntRange(1, 3).Draw(t, "rvsm"))
	if rapid.Bool().Draw(t, "rvsn") {
		m = -m
	}
	if rapid.Bool().Draw(t, "rvsd") {
		return float64(m)
	}
	return m
}

// genRangeValidDoc seeds {_id, a} with a small valid integral value (always present), the field-path source
// for genRangeValidArg's "$a" draw.
func genRangeValidDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("a", value.Int32(int32(rapid.IntRange(-8, 8).Draw(t, "rvfa"))))
	return mustRawDoc(d)
}

// genRangeValidSpec applies $range to 2 or 3 always-valid args (start/end[/step]) → {r: {$range: [...]}}.
// Every tuple it emits is rangeValid, so the run is a clean byteExact success differential.
func genRangeValidSpec(t *rapid.T) bson.D {
	args := bson.A{genRangeValidArg(t), genRangeValidArg(t)}
	if rapid.Bool().Draw(t, "rv3") {
		args = append(args, genRangeValidStep(t))
	}
	return bD(bE("r", bD(bE("$range", args))))
}

// --- invalid run (both-reject by code) ---

// genRangeBadArg draws a value that makes a $range bound invalid: non-numeric (string/bool), nullish (null),
// non-integral (1.5), or out-of-int32-range (a huge long). Each → an eval error (34443/34444/34445/34446,
// position-dependent); bothFail asserts the backends agree on whichever code, not a fixed one.
func genRangeBadArg(t *rapid.T) any {
	switch rapid.IntRange(0, 4).Draw(t, "rba") {
	case 0:
		return "x" // non-numeric → 34443/34445
	case 1:
		return true // non-numeric → 34443/34445
	case 2:
		return nil // null → non-numeric → 34443/34445
	case 3:
		return 1.5 // non-integral → 34444/34446
	default:
		return int64(5000000000) // out of int32 range → 34444/34446
	}
}

// genRangeInvalidDoc seeds {_id, ok, bad}: "ok" a valid small int (a benign field-path filler), "bad" a value
// that is always an invalid $range bound (the field-path source for an eval-time error, vs the constant-folded
// path a bad constant takes).
func genRangeInvalidDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("ok", value.Int32(int32(rapid.IntRange(-8, 8).Draw(t, "rifo"))))
	switch rapid.IntRange(0, 3).Draw(t, "rifb") {
	case 0:
		d.Set("bad", value.Str("x"))
	case 1:
		d.Set("bad", value.Null{})
	case 2:
		d.Set("bad", value.Double(1.5))
	default:
		d.Set("bad", value.Int64(5000000000))
	}
	return mustRawDoc(d)
}

// genRangeInvalidSpec applies $range to 2 or 3 args with at least one GUARANTEED-invalid arg at a random
// position, so every tuple errors (rangeInvalid). The bad arg is a bad constant or "$bad" (field path → an
// eval-time error rather than a constant fold); non-bad positions are valid fillers (a small int, "$ok", or a
// non-zero step constant). A bad arg in the step position may additionally be 0 (→ 34449 non-zero-step).
func genRangeInvalidSpec(t *rapid.T) bson.D {
	arity := rapid.IntRange(2, 3).Draw(t, "ri-arity")
	badPos := rapid.IntRange(0, arity-1).Draw(t, "ri-badpos")
	args := make(bson.A, arity)
	for i := 0; i < arity; i++ {
		if i == badPos {
			if i == 2 && rapid.Bool().Draw(t, "ri-stepzero") {
				args[i] = int32(0) // step == 0 → 34449
			} else if rapid.Bool().Draw(t, "ri-badfield") {
				args[i] = "$bad" // field-path bad value → eval-time error
			} else {
				args[i] = genRangeBadArg(t)
			}
			continue
		}
		// A valid filler. The step position must be non-zero, so reuse the valid-step generator there.
		if i == 2 {
			args[i] = genRangeValidStep(t)
			continue
		}
		if rapid.Bool().Draw(t, "ri-fillfield") {
			args[i] = "$ok"
		} else {
			args[i] = int32(rapid.IntRange(-8, 8).Draw(t, "ri-fill"))
		}
	}
	return bD(bE("r", bD(bE("$range", args))))
}
