//go:build conformance

package conformance

import (
	"fmt"

	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// The $range per-outcome region runs (docs/design/domain-algebra.md §0): "valid" drives statically-known
// success tuples (byteExact), "invalid" drives statically-known error tuples (both-reject by code). Both lower
// the SAME []value.Value argument tuple their generator-honesty meta-test reads (genRangeValidTuple /
// genRangeInvalidTuple, expr_range_regions_test.go), so the differential's input and the region's Domain claim
// cannot drift (§5; the Structural-enforcement collapse). The args are constants — the mixed / runtime-
// determined / field-path space is the agreement run's (expr_range_agreement_diff_test.go, regions ⊥ agreement).

// rangeArgConst lowers one $range tuple element to its BSON literal for a $project arg. A tuple holds only the
// scalar kinds genRangeValid/InvalidTuple draw; an unexpected kind is a generator/lowering drift, caught loudly.
func rangeArgConst(v value.Value) any {
	switch x := v.(type) {
	case value.Int32:
		return int32(x)
	case value.Int64:
		return int64(x)
	case value.Double:
		return float64(x)
	case value.Str:
		return string(x)
	case value.Bool:
		return bool(x)
	case value.Null:
		return nil
	default:
		panic(fmt.Sprintf("range tuple: unexpected element kind %T", v))
	}
}

// rangeArgsSpec lowers a $range argument tuple to {r: {$range: [consts...]}} — the constant $project the valid /
// invalid runs apply.
func rangeArgsSpec(tup []value.Value) bson.D {
	args := make(bson.A, len(tup))
	for i, v := range tup {
		args[i] = rangeArgConst(v)
	}
	return bD(bE("r", bD(bE("$range", args))))
}

// genRangeIDDoc seeds {_id} — the valid/invalid runs apply constant-arg $range, so the corpus carries no
// operand fields (the tuple lives entirely in the spec).
func genRangeIDDoc(_ *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	return mustRawDoc(d)
}

// genRangeValidSpec / genRangeInvalidSpec lower the tuple source to the run's $project: valid → a byteExact
// success differential; invalid → a both-reject (projectErrorTrial / bothFail) differential.
func genRangeValidSpec(t *rapid.T) bson.D   { return rangeArgsSpec(genRangeValidTuple(t)) }
func genRangeInvalidSpec(t *rapid.T) bson.D { return rangeArgsSpec(genRangeInvalidTuple(t)) }
