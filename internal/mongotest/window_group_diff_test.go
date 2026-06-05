//go:build conformance

package mongotest

import (
	"math"
	"testing"

	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// --- $group differential ---

// genGroupDoc builds a corpus document for $group: a unique _id, an always-present small-int group key g
// (so the group key is a sortable scalar — off the multikey-sort gap), an accumulator input n (numeric or
// missing) for $sum/$avg, and an arbitrary scalar v for the comparison/collection accumulators
// ($min/$max/$first/$last/$push).
func genGroupDoc(t *rapid.T, id int, decimalMode bool) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 3).Draw(t, "g"))))
	if rapid.IntRange(0, 3).Draw(t, "npresent") != 0 { // ~1/4 missing
		d.Set("n", genGroupSumInput(t, decimalMode))
	}
	if rapid.IntRange(0, 9).Draw(t, "vpresent") != 0 {
		d.Set("v", genGroupScalar(t))
	}
	return mustRawDoc(d)
}

// sumDoubles is a magnitude-spread double corpus for the $sum/$avg accumulator: fractions that compound
// rounding (0.1/0.2/0.3), values straddling the 2^53 exact-integer boundary, far-apart magnitudes
// (1e16 vs 0.1 — where naive left-to-right summation loses the small term but DoubleDoubleSummation
// keeps it), overflow-to-Inf magnitudes, and the NaN/±Inf/−0 specials.
var sumDoubles = []float64{
	0, 0.1, 0.2, 0.3, -0.1, 1.5, -2.5, 1, -1, 3.14159, 1e16, -1e16, 1e15, 1e8, 1e-8, 123456.789,
	9007199254740992, 9007199254740993, math.MaxFloat64, -math.MaxFloat64, math.SmallestNonzeroFloat64,
	math.NaN(), math.Inf(1), math.Inf(-1), math.Copysign(0, -1),
}

var sumFiniteDoubles = []float64{
	0, 0.1, 0.2, 0.3, -0.1, 1.5, -2.5, 1, -1, 3.14159, 1e16, -1e16, 1e15, 1e8, 1e-8, 123456.789,
	9007199254740992, 9007199254740993, math.MaxFloat64, -math.MaxFloat64, math.SmallestNonzeroFloat64,
	math.Copysign(0, -1),
}

// genSumInput draws a non-decimal numeric accumulator input: small/large int32 and int64 (exercising
// the exact getLong recovery and the int64-overflow→double path) and doubles from the magnitude-spread
// corpus plus fully random doubles (exercising the DoubleDoubleSummation compensation).
func genSumInput(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 6).Draw(t, "nkind") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-50, 50).Draw(t, "n32")))
	case 1:
		return value.Int64(int64(rapid.IntRange(-50, 50).Draw(t, "n64")))
	case 2:
		return value.Int32(rapid.Int32().Draw(t, "n32big"))
	case 3:
		return value.Int64(rapid.Int64().Draw(t, "n64big"))
	case 4, 5:
		return value.Double(rapid.SampledFrom(sumDoubles).Draw(t, "ndbl"))
	default:
		return value.Double(genFloat(t))
	}
}

func genFiniteSumInput(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 5).Draw(t, "nfkind") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-50, 50).Draw(t, "nf32")))
	case 1:
		return value.Int64(int64(rapid.IntRange(-50, 50).Draw(t, "nf64")))
	case 2:
		return value.Int32(rapid.Int32().Draw(t, "nf32big"))
	case 3:
		return value.Int64(rapid.Int64().Draw(t, "nf64big"))
	default:
		return value.Double(rapid.SampledFrom(sumFiniteDoubles).Draw(t, "nfdbl"))
	}
}

func genFiniteDecimal(t *rapid.T) value.Value {
	return rapid.SampledFrom([]value.Value{
		dmDec("0"), dmDec("1"), dmDec("-1"), dmDec("1.5"), dmDec("1.50"), dmDec("0.1"),
		dmDec("3.14159"), dmDec("9223372036854775808"), dmDec("1.0000000000000000000000000000001"),
	}).Draw(t, "ngdec")
}

func genGroupSumInput(t *rapid.T, decimalMode bool) value.Value {
	if !decimalMode {
		return genSumInput(t)
	}
	if rapid.IntRange(0, 3).Draw(t, "ngdecimal") == 0 {
		return genFiniteDecimal(t)
	}
	return genFiniteSumInput(t)
}

// genGroupScalar draws an accumulator-value scalar from the real BSON types. It omits only the
// MinKey/MaxKey sentinels: mongod mangles them into an empty document {} when they pass through a
// re-serializing stage inside a server-built array (e.g. {$push}→$sort), a non-contractual artifact of
// those internal-use-only types (moncko preserves them). Decimal is included — a decimal that ties in
// value with a double/int in $min/$max is handled by the keep-last accumulator rule. The types fully
// exercise $min/$max/$first/$last/$push.
func genGroupScalar(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 8).Draw(t, "gskind") {
	case 0:
		return value.Null{}
	case 1:
		return value.Bool(rapid.Bool().Draw(t, "gsbool"))
	case 2:
		return value.Int32(int32(rapid.IntRange(-50, 50).Draw(t, "gsi32")))
	case 3:
		return value.Int64(int64(rapid.IntRange(-50, 50).Draw(t, "gsi64")))
	case 4:
		return value.Double(genFloat(t))
	case 5:
		return value.Str(genStr(t, "gsstr"))
	case 6:
		return genOID(t)
	case 7:
		return value.Datetime(int64(rapid.IntRange(-100000, 100000).Draw(t, "gsdt")))
	default:
		return rapid.SampledFrom(decimalSamples).Draw(t, "gsdec")
	}
}

// genGroupSpec builds a $group specification: an _id group key ("$g", null, or a constant) and a
// random subset of the implemented accumulators ($sum/$avg over the non-decimal numeric field n, $min/$max/
// $first/$last/$push over the scalar field v, $count, and a constant $sum). Occasionally it emits a
// deliberately invalid spec to pin the parse-error codes (missing _id 15955, _id twice 15948,
// accumulator-not-object 40234, two accumulators 40238, unknown accumulator 15952, $count-with-args
// 14). Known-but-unimplemented accumulators are never generated — the oracle implements them, so they
// are an implementation gap, not a parity case.
func genGroupSpec(t *rapid.T) any {
	if rapid.IntRange(0, 7).Draw(t, "ginvalid") == 0 {
		return rapid.SampledFrom([]any{
			bD(bE("c", bD(bE("$sum", int32(1))))),                                    // 15955 no _id
			bD(bE("_id", "$g"), bE("_id", "$g")),                                     // 15948 _id twice
			bD(bE("_id", "$g"), bE("c", int32(5))),                                   // 40234 accumulator not object
			bD(bE("_id", "$g"), bE("c", bD(bE("$sum", int32(1)), bE("$min", "$v")))), // 40238 two accumulators
			bD(bE("_id", "$g"), bE("c", bD(bE("$nope", int32(1))))),                  // 15952 unknown accumulator
			bD(bE("_id", "$g"), bE("c", bD(bE("$concatArrays", "$v")))),              // 15952 (array expression, not an accumulator in v8.0)
			bD(bE("_id", "$g"), bE("c", bD(bE("$setUnion", "$v")))),                  // 15952 (likewise)
			bD(bE("_id", "$g"), bE("c", bD(bE("$count", int32(1))))),                 // 14 $count takes no args
		}).Draw(t, "gbad")
	}
	spec := bson.D{}
	switch rapid.IntRange(0, 2).Draw(t, "idkind") {
	case 1:
		spec = append(spec, bE("_id", nil)) // single group
	default:
		spec = append(spec, bE("_id", "$g"))
	}
	accs := []struct {
		name, op string
		arg      any
	}{
		{"s", "$sum", "$n"}, {"av", "$avg", "$n"}, {"mn", "$min", "$v"}, {"mx", "$max", "$v"},
		{"f", "$first", "$v"}, {"l", "$last", "$v"}, {"ps", "$push", "$v"}, {"s1", "$sum", int32(1)},
	}
	for _, a := range accs {
		if rapid.Bool().Draw(t, "use_"+a.name) {
			spec = append(spec, bE(a.name, bD(bE(a.op, a.arg))))
		}
	}
	if rapid.Bool().Draw(t, "use_cnt") || len(spec) == 1 {
		spec = append(spec, bE("cnt", bD(bE("$count", bD()))))
	}
	return spec
}

// TestDiffGroupRapid: a random $group over a random corpus must produce the same groups on moncko and
// the oracle (value-exact, field-order-insensitive — logicalSpec(); $push order is fixed by a
// leading $sort, and a trailing $sort orders the groups since mongod's group order is unspecified),
// and an invalid spec must fail with the same parse-error code.
func TestDiffGroupRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		decimalMode := rapid.Bool().Draw(t, "gdecimalMode")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genGroupDoc(t, i, decimalMode)
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))), // fix the input order ($first/$last/$push determinism)
			bD(bE("$group", genGroupSpec(t))),
			bD(bE("$sort", bD(bE("_id", 1)))), // order the groups for a deterministic zip compare
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

func groupDecimalDoc(id int, n value.Value) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("n", n)
	return mustRawDoc(d)
}

// TestDiffGroupDecimalAccumulators pins the Decimal128 branch of AccumulatorSum/AccumulatorAvg using
// MongoDB's own accumulator_test.cpp examples: pure decimal, decimal+int/long, and finite decimal+double.
// Double-derived NaN payload/cohort behavior (explicit double NaN or ±Inf cancellation) remains under the
// double→decimal byte boundary tracked in decimal-update-bytes.md, so these cases avoid NaN-producing
// non-decimal totals.
func TestDiffGroupDecimalAccumulators(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	cases := []struct {
		name string
		vals []value.Value
	}{
		{"two decimals", []value.Value{dmDec("-10.100"), dmDec("20.200")}},
		{"long long decimal", []value.Value{value.Int64(10), value.Int64(10), dmDec("10.000")}},
		{"double decimal", []value.Value{value.Double(2.5), dmDec("2.5")}},
		{"double infinity decimal", []value.Value{value.Double(math.Inf(1)), dmDec("2.5")}},
		{"double negative infinity decimal", []value.Value{value.Double(math.Inf(-1)), dmDec("2.5")}},
		{"avg precise decimals", []value.Value{dmDec("-1234567890.1234567889"), dmDec("-1234567890.1234567891")}},
		{"avg precise mixed long decimal", []value.Value{value.Int64(1234567890123456788), value.Int64(1234567890123456789), dmDec("1234567890123456790.037037036703702")}},
		{"avg precise mixed double decimal", []value.Value{value.Double(1.0e22), dmDec("9999999999999999999999.9999999999")}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			clearColl(t, b, coll)
			docs := make([]bson.Raw, len(c.vals))
			for i, v := range c.vals {
				docs[i] = groupDecimalDoc(i, v)
			}
			insertBoth(t, b, coll, docs)
			groupSpec := bD(
				bE("_id", nil),
				bE("s", bD(bE("$sum", "$n"))),
				bE("av", bD(bE("$avg", "$n"))),
			)
			cmd := bD(
				bE("aggregate", coll),
				bE("pipeline", bson.A{
					bD(bE("$sort", bD(bE("_id", 1)))),
					bD(bE("$group", groupSpec)),
				}),
				bE("cursor", bD()),
			)
			compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
		})
	}
}

// --- $setWindowFields differential (chunk 1: documents-window $sum/$avg/$min/$max/$count/$push) ---

// genWindowDoc builds a corpus document: a unique _id, a small-int partition key g, a UNIQUE sort key s
// (drawn from a permutation, so sortBy {s} is a total order within every partition — window membership
// and $push order are then deterministic and identical on both backends, with no reliance on mongod's
// unspecified within-partition tie order), a numeric field n for $sum/$avg, and a scalar v for
// $min/$max/$push.
func genWindowDoc(t *rapid.T, id, s int, decimalMode bool) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "wg"))))
	d.Set("s", value.Int32(int32(s)))
	if rapid.IntRange(0, 3).Draw(t, "wnpresent") != 0 { // ~1/4 missing
		if decimalMode {
			d.Set("n", genGroupSumInput(t, true))
		} else {
			d.Set("n", genSumInput(t))
		}
	}
	if rapid.IntRange(0, 9).Draw(t, "wvpresent") != 0 {
		d.Set("v", genWindowScalar(t))
	}
	return mustRawDoc(d)
}

// genWindowScalar draws a $min/$max/$push value. Unlike genGroupScalar it keeps int32 as the only finite
// numeric type (doubles are only the non-finite NaN/±Inf, which never equal a finite int), so no two
// values can be value-equal yet byte-different. That sidesteps the engine-dependent cross-type tie-break
// of window $min/$max (windowMinMax's note), while still exercising the cross-canonical-type order
// (null < number < string < date) and same-type ordering. NaN/±Inf exercise the numeric-order extremes.
func genWindowScalar(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 5).Draw(t, "wskind") {
	case 0:
		return value.Null{}
	case 1:
		return value.Bool(rapid.Bool().Draw(t, "wsbool"))
	case 2:
		return value.Int32(int32(rapid.IntRange(-50, 50).Draw(t, "wsi32")))
	case 3:
		return value.Double(rapid.SampledFrom([]float64{math.NaN(), math.Inf(1), math.Inf(-1)}).Draw(t, "wsdbl"))
	case 4:
		return value.Str(genStr(t, "wsstr"))
	default:
		return value.Datetime(int64(rapid.IntRange(-100000, 100000).Draw(t, "wsdt")))
	}
}

// windowSpecs is the curated set of valid document-based window bounds plus nil (= no 'window' field, the
// default [unbounded, unbounded]). It exercises the non-removable executor (every left-unbounded form,
// including left-unbounded/right-bounded), the removable executor (every bounded form), and
// current/look-behind/look-ahead offsets. Every bound is forward-ordered (lower <= upper), so all are valid.
var windowSpecs = []any{
	nil,
	bD(bE("documents", bson.A{"unbounded", "unbounded"})),
	bD(bE("documents", bson.A{"unbounded", "current"})),
	bD(bE("documents", bson.A{"unbounded", 0})),
	bD(bE("documents", bson.A{"unbounded", 2})),
	bD(bE("documents", bson.A{"unbounded", -1})),
	bD(bE("documents", bson.A{"current", "unbounded"})),
	bD(bE("documents", bson.A{0, "unbounded"})),
	bD(bE("documents", bson.A{1, "unbounded"})),
	bD(bE("documents", bson.A{-2, "unbounded"})),
	bD(bE("documents", bson.A{"current", "current"})),
	bD(bE("documents", bson.A{-1, 1})),
	bD(bE("documents", bson.A{-2, 0})),
	bD(bE("documents", bson.A{0, 2})),
	bD(bE("documents", bson.A{-1, "current"})),
	bD(bE("documents", bson.A{"current", 2})),
	bD(bE("documents", bson.A{1, 3})),
	bD(bE("documents", bson.A{-3, -1})),
}

// genWindowOutputField builds one output statement {op: arg[, window: {...}]} with a random window.
func genWindowOutputField(t *rapid.T, op, arg string) bson.D {
	body := bson.D{}
	if op == "$count" {
		body = append(body, bE(op, bD()))
	} else {
		body = append(body, bE(op, arg))
	}
	if w := rapid.SampledFrom(windowSpecs).Draw(t, "win_"+op); w != nil {
		body = append(body, bE("window", w))
	}
	return body
}

// genWindowSpec builds a $setWindowFields spec: an optional partitionBy ($g or none), a sortBy on the
// unique key s (ascending or descending), and a random non-empty subset of the chunk-1 window operators.
// Occasionally it emits a deliberately invalid spec to pin the parse-error codes. Known-but-unimplemented
// operators and range-based windows are never generated — the oracle implements them, so they are an
// implementation gap (loud-115), not a parity case.
func genWindowSpec(t *rapid.T) any {
	if rapid.IntRange(0, 9).Draw(t, "winvalid") == 0 {
		return rapid.SampledFrom([]any{
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$nope", "$n")))))),                                                                                  // 9 unrecognized window function
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$sum", "$n"), bE("$min", "$v")))))),                                                                 // 9 two functions
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$sum", "$n"), bE("bogus", 1)))))),                                                                   // 9 unknown argument
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$sum", "$n"), bE("window", bD(bE("documents", bson.A{1, -1})))))))),                                 // 5339900 bounds out of order
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("a", bD(bE("$sum", "$n"))), bE("a.b", bD(bE("$sum", "$n")))))),                                                  // 6307900 conflicting output paths
			bD(bE("partitionBy", "$g"), bE("sortBy", bD(bE("s", 1)))),                                                                                                           // 40414 missing output
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$sum", "$n"))))), bE("bogus", 1)),                                                                   // 40415 unknown stage field
			bD(bE("output", bD(bE("w", bD(bE("$sum", "$n"), bE("window", bD(bE("documents", bson.A{-1, 1})))))))),                                                               // 5339901 doc bounds require sortBy
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$shift", bD(bE("output", "$v"), bE("by", 1))), bE("window", bD(bE("documents", bson.A{0, 0})))))))), // 9 $shift rejects a window
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$shift", bD(bE("output", "$v")))))))),                                                               // 9 $shift requires by
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$rank", bD()), bE("window", bD(bE("documents", bson.A{0, 0})))))))),                                 // 5371601 rank takes no other args
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$rank", 5)))))),                                                                                     // 5371603 rank value must be {}
			bD(bE("sortBy", bD(bE("s", 1), bE("_id", 1))), bE("output", bD(bE("w", bD(bE("$denseRank", bD())))))),                                                               // 5371602 rank requires a single-element sortBy
		}).Draw(t, "wbad")
	}
	spec := bson.D{}
	if rapid.Bool().Draw(t, "wpart") {
		spec = append(spec, bE("partitionBy", "$g"))
	}
	dir := 1
	if rapid.Bool().Draw(t, "wsortdesc") {
		dir = -1
	}
	spec = append(spec, bE("sortBy", bD(bE("s", dir))))
	out := bson.D{}
	ops := []struct{ name, op, arg string }{
		{"ws", "$sum", "$n"}, {"wa", "$avg", "$n"}, {"wmn", "$min", "$v"},
		{"wmx", "$max", "$v"}, {"wp", "$push", "$v"}, {"wc", "$count", ""},
		{"wf", "$first", "$v"}, {"wl", "$last", "$v"},
	}
	for _, o := range ops {
		if rapid.Bool().Draw(t, "use_"+o.name) {
			out = append(out, bE(o.name, genWindowOutputField(t, o.op, o.arg)))
		}
	}
	if rapid.Bool().Draw(t, "use_wsh") { // $shift: positional, distinct {output, by, default} body
		shiftArgs := bD(bE("output", "$v"), bE("by", rapid.SampledFrom([]int{-2, -1, 1, 2}).Draw(t, "shby")))
		if rapid.Bool().Draw(t, "shhasdef") {
			shiftArgs = append(shiftArgs, bE("default", rapid.SampledFrom([]any{0, "shd", nil}).Draw(t, "shdef")))
		}
		out = append(out, bE("wsh", bD(bE("$shift", shiftArgs))))
	}
	// Rank functions take {} and no window; under this test's unique sortBy key they reduce to the
	// 1-based position (resetting per partition) — the tie behavior is exercised by TestDiffWindowRank.
	rankOps := []struct{ name, op string }{{"wrk", "$rank"}, {"wdr", "$denseRank"}, {"wdn", "$documentNumber"}}
	for _, o := range rankOps {
		if rapid.Bool().Draw(t, "use_"+o.name) {
			out = append(out, bE(o.name, bD(bE(o.op, bD()))))
		}
	}
	if len(out) == 0 {
		out = append(out, bE("wc", genWindowOutputField(t, "$count", "")))
	}
	spec = append(spec, bE("output", out))
	return spec
}

// genWindowRankDoc builds a corpus document for the rank differential: a unique _id, a partition key g,
// and a sort key s drawn from a SMALL range so sortBy ties are common. $rank/$denseRank assign equal
// ranks to tied documents, so each document's result is deterministic regardless of the (unspecified)
// order among tied documents — unlike $documentNumber, which is position-dependent and therefore not
// included here.
func genWindowRankDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "rg"))))
	switch rapid.IntRange(0, 4).Draw(t, "rspresent") {
	case 0:
		// leave s missing (~1/5) — missing/null sort together and tie for ranking (nullish equality)
	case 1:
		d.Set("s", value.Null{})
	default:
		d.Set("s", value.Int32(int32(rapid.IntRange(0, 3).Draw(t, "rs"))))
	}
	return mustRawDoc(d)
}

// TestDiffWindowRank: $rank/$denseRank over a tie-heavy sortBy must produce the same per-document rank on
// moncko and the oracle. The rank of a document depends only on its sortBy value (the count of smaller /
// distinct-smaller values), so it is well-defined even though the order among tied documents is
// unspecified; a trailing $sort on the unique _id orders the output for the compare.
func TestDiffWindowRank(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genWindowRankDoc(t, i)
		}
		insertBoth(t, b, coll, docs)
		spec := bson.D{}
		if rapid.Bool().Draw(t, "rpart") {
			spec = append(spec, bE("partitionBy", "$g"))
		}
		dir := 1
		if rapid.Bool().Draw(t, "rdesc") {
			dir = -1
		}
		spec = append(spec, bE("sortBy", bD(bE("s", dir))))
		spec = append(spec, bE("output", bD(bE("rk", bD(bE("$rank", bD()))), bE("dr", bD(bE("$denseRank", bD()))))))
		pipeline := bson.A{
			bD(bE("$setWindowFields", spec)),
			bD(bE("$sort", bD(bE("_id", 1)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// TestDiffWindowFields: a random $setWindowFields over a random corpus must produce the same per-document
// window results on moncko and the oracle (value-exact, field-order-insensitive — logicalSpec();
// $push array order is fixed by the total sortBy, and a trailing $sort on the unique _id orders the
// output for the zip compare). An invalid spec must fail with the same parse-error code.
func TestDiffWindowFields(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		perm := make([]int, n)
		for i := range perm {
			perm[i] = i
		}
		for i := n - 1; i > 0; i-- { // Fisher-Yates: a uniform permutation gives each doc a unique sort key s
			j := rapid.IntRange(0, i).Draw(t, "perm")
			perm[i], perm[j] = perm[j], perm[i]
		}
		docs := make([]bson.Raw, n)
		decimalMode := rapid.Bool().Draw(t, "wdecimalMode")
		for i := range docs {
			docs[i] = genWindowDoc(t, i, perm[i], decimalMode)
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))), // deterministic input order
			bD(bE("$setWindowFields", genWindowSpec(t))),
			bD(bE("$sort", bD(bE("_id", 1)))), // order the output for a deterministic zip compare
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

func windowDecimalDoc(id int, n value.Value) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(0))
	d.Set("s", value.Int32(int32(id)))
	d.Set("n", n)
	return mustRawDoc(d)
}

// TestDiffWindowDecimalSumAvg pins Decimal128 $setWindowFields $sum/$avg over both non-removable
// left-unbounded and removable bounded windows. Cases mirror window_function_sum/avg tests: finite
// decimal totals, Decimal128 NaN/±Inf, one-sided double ±Inf with a decimal in the window (which returns
// Decimal128 infinities), and type narrowing after decimals leave a removable window. Double-derived NaN
// payload bytes remain under the decimal-update-bytes deferral.
func TestDiffWindowDecimalSumAvg(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	cases := []struct {
		name string
		vals []value.Value
	}{
		{"finite decimal", []value.Value{dmDec("1.5"), value.Int32(2), dmDec("3.25"), value.Double(0.5)}},
		{"decimal nan inf", []value.Value{value.Int32(1), dmDec("NaN"), dmDec("Infinity"), value.Int32(3)}},
		{"decimal inf cancellation", []value.Value{dmDec("Infinity"), value.Int32(1), dmDec("-Infinity"), value.Int32(2)}},
		{"double inf with decimal", []value.Value{dmDec("1"), value.Double(math.Inf(1)), value.Int32(3)}},
		{"nonfinite decimal leaves", []value.Value{dmDec("NaN"), value.Double(1e16), value.Double(1), value.Double(-1e16)}},
		{"decimal leaves window", []value.Value{dmDec("-100000000000000000000000000000"), value.Double(1.5), dmDec("1"), value.Int32(2)}},
	}
	windowSpecs := []struct {
		name string
		spec bson.D
	}{
		{"left-unbounded", bD(bE("documents", bson.A{"unbounded", "current"}))},
		{"current-unbounded", bD(bE("documents", bson.A{"current", "unbounded"}))},
		{"bounded", bD(bE("documents", bson.A{-1, 1}))},
		{"current", bD(bE("documents", bson.A{"current", "current"}))},
	}
	for _, c := range cases {
		for _, wspec := range windowSpecs {
			t.Run(c.name+"/"+wspec.name, func(t *testing.T) {
				clearColl(t, b, coll)
				docs := make([]bson.Raw, len(c.vals))
				for i, v := range c.vals {
					docs[i] = windowDecimalDoc(i, v)
				}
				insertBoth(t, b, coll, docs)
				cmd := bD(
					bE("aggregate", coll),
					bE("pipeline", bson.A{
						bD(bE("$setWindowFields", bD(
							bE("sortBy", bD(bE("s", 1))),
							bE("output", bD(
								bE("ws", bD(bE("$sum", "$n"), bE("window", wspec.spec))),
								bE("wa", bD(bE("$avg", "$n"), bE("window", wspec.spec))),
							)),
						))),
						bD(bE("$sort", bD(bE("_id", 1)))),
					}),
					bE("cursor", bD()),
				)
				compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
			})
		}
	}
}

// genWindowStdDevDoc builds a corpus document for the left-unbounded window std-dev differential: a unique
// _id, a partition key g, a UNIQUE sort key s (a permutation value, for deterministic windows), and a
// numeric field x (sometimes missing/null → skipped). The non-removable Welford coerces every value to
// double immediately, so large int64 / fractional / non-finite values are all exercised: a non-finite
// value flows into the Welford and yields NaN (logicalSpec() is NaN-tolerant) — there is no
// removable executor in this test, so no null-vs-NaN divergence to avoid.
func genWindowStdDevDoc(t *rapid.T, id, s int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "swg"))))
	d.Set("s", value.Int32(int32(s)))
	switch rapid.IntRange(0, 8).Draw(t, "swxk") {
	case 0:
		// x missing → skipped
	case 1:
		d.Set("x", value.Null{}) // non-numeric → skipped
	case 2, 3:
		d.Set("x", value.Int32(int32(rapid.IntRange(-50, 50).Draw(t, "swx32"))))
	case 4:
		d.Set("x", value.Int64(int64(rapid.IntRange(-50, 50).Draw(t, "swx64"))))
	case 5: // a large int64 (>2^53)
		d.Set("x", value.Int64(rapid.SampledFrom([]int64{int64(1) << 60, -(int64(1) << 60), math.MaxInt64, math.MinInt64}).Draw(t, "swx64b")))
	case 6:
		d.Set("x", value.Double(float64(rapid.IntRange(-1000, 1000).Draw(t, "swxf"))/7.0)) // a fractional double
	case 7:
		d.Set("x", value.Double(float64(rapid.IntRange(-500, 500).Draw(t, "swxd"))))
	default: // a non-finite double → NaN result (Welford)
		d.Set("x", value.Double(rapid.SampledFrom([]float64{math.NaN(), math.Inf(1), math.Inf(-1)}).Draw(t, "swxnf")))
	}
	return mustRawDoc(d)
}

// leftUnboundedWindowSpecs are the left-unbounded document windows (plus nil = the default
// [unbounded, unbounded]). $stdDev uses only these: mongod runs them through the non-removable
// AccumulatorStdDev, which a fresh Welford recompute matches in both value (within tolerance) and result
// type. Bounded/removable windows are covered separately by TestDiffWindowStdDevBounded because their
// incremental sum-of-squares slide decides the degenerate-zero type (NumberInt vs NumberDouble).
var leftUnboundedWindowSpecs = []any{
	nil,
	bD(bE("documents", bson.A{"unbounded", "unbounded"})),
	bD(bE("documents", bson.A{"unbounded", "current"})),
	bD(bE("documents", bson.A{"unbounded", 0})),
	bD(bE("documents", bson.A{"unbounded", 2})),
	bD(bE("documents", bson.A{"unbounded", -1})),
}

// genStdDevField builds a $stdDevPop/$stdDevSamp output statement over the field x with a random
// left-unbounded window.
func genStdDevField(t *rapid.T, op string) bson.D {
	body := bD(bE(op, "$x"))
	if w := rapid.SampledFrom(leftUnboundedWindowSpecs).Draw(t, "sw_"+op); w != nil {
		body = append(body, bE("window", w))
	}
	return body
}

// TestDiffWindowStdDev: random $stdDevPop/$stdDevSamp over left-unbounded documents windows must agree
// with the oracle BYTE-EXACTLY (logicalSpec()). Window functions run the classic engine, so the
// non-removable executor is AccumulatorStdDev's sequential Welford, which windowStdDev replicates
// operation-for-operation (mongod's `if (delta != 0.0)` guard is a no-op: `mean += 0.0`/`m2 += 0.0` change
// nothing) — so m2, and therefore sqrt(m2/adjusted), are bit-identical. A unique sortBy key makes the
// windows deterministic; a trailing $sort on _id orders the output for the compare.
func TestDiffWindowStdDev(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		perm := make([]int, n)
		for i := range perm {
			perm[i] = i
		}
		for i := n - 1; i > 0; i-- {
			j := rapid.IntRange(0, i).Draw(t, "perm")
			perm[i], perm[j] = perm[j], perm[i]
		}
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genWindowStdDevDoc(t, i, perm[i])
		}
		insertBoth(t, b, coll, docs)
		spec := bson.D{}
		if rapid.Bool().Draw(t, "swpart") {
			spec = append(spec, bE("partitionBy", "$g"))
		}
		dir := 1
		if rapid.Bool().Draw(t, "swdesc") {
			dir = -1
		}
		spec = append(spec, bE("sortBy", bD(bE("s", dir))))
		out := bson.D{}
		if rapid.Bool().Draw(t, "use_sp") {
			out = append(out, bE("sp", genStdDevField(t, "$stdDevPop")))
		}
		if rapid.Bool().Draw(t, "use_ss") || len(out) == 0 {
			out = append(out, bE("ss", genStdDevField(t, "$stdDevSamp")))
		}
		spec = append(spec, bE("output", out))
		pipeline := bson.A{
			bD(bE("$setWindowFields", spec)),
			bD(bE("$sort", bD(bE("_id", 1)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- $setWindowFields bounded-window $stdDevPop/$stdDevSamp (removable executor) ---

// genWindowStdDevBoundedDoc mirrors genWindowStdDevDoc but draws the numeric field x from a SMALL range
// [-3, 3], so repeated values are common — frequent all-equal windows exercise the removable executor's
// degenerate path, where the m2 slide's floating error decides between NumberInt 0 and a Double (the
// non-removable form never produces NumberInt 0). Only finite numerics; missing/null are skipped.
func genWindowStdDevBoundedDoc(t *rapid.T, id, s int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "sbg"))))
	d.Set("s", value.Int32(int32(s)))
	switch rapid.IntRange(0, 9).Draw(t, "sbxk") {
	case 0:
		// x missing → skipped
	case 1:
		d.Set("x", value.Null{}) // non-numeric → skipped
	case 2, 3, 4: // a small range — frequent all-equal windows exercise the degenerate-zero path
		d.Set("x", value.Int32(int32(rapid.IntRange(-3, 3).Draw(t, "sbx32"))))
	case 5:
		d.Set("x", value.Int64(int64(rapid.IntRange(-3, 3).Draw(t, "sbx64s"))))
	case 6: // a large int64 (>2^53): pins the type-exact _sum seed (AddLong, not a rounded AddDouble)
		d.Set("x", value.Int64(rapid.SampledFrom([]int64{int64(1) << 60, -(int64(1) << 60), math.MaxInt64, math.MinInt64, (int64(1) << 53) + 1}).Draw(t, "sbx64b")))
	case 7: // a fractional double
		d.Set("x", value.Double(float64(rapid.IntRange(-1000, 1000).Draw(t, "sbxf"))/7.0))
	case 8: // a moderate-magnitude double
		d.Set("x", value.Double(float64(rapid.IntRange(-500, 500).Draw(t, "sbxd"))))
	default: // a non-finite double → the whole window is null (nonfinite diversion)
		d.Set("x", value.Double(rapid.SampledFrom([]float64{math.NaN(), math.Inf(1), math.Inf(-1)}).Draw(t, "sbxnf")))
	}
	return mustRawDoc(d)
}

// boundedStdDevSpecs are bounded (removable-executor) document windows — every lower bound is non-unbounded
// (a position offset or 'current'), so $stdDev runs through the removable WindowFunctionStdDev slide.
// Single-document windows ([current,current] / [0,0]) and all-equal windows pin the degenerate NumberInt 0
// (population) and null (sample, adjustedCount 0).
var boundedStdDevSpecs = []bson.D{
	bD(bE("documents", bson.A{"current", "current"})),
	bD(bE("documents", bson.A{0, 0})),
	bD(bE("documents", bson.A{-1, 0})),
	bD(bE("documents", bson.A{0, 1})),
	bD(bE("documents", bson.A{-2, 0})),
	bD(bE("documents", bson.A{0, 2})),
	bD(bE("documents", bson.A{-1, 1})),
	bD(bE("documents", bson.A{-2, 2})),
	bD(bE("documents", bson.A{1, 3})),
	bD(bE("documents", bson.A{-3, -1})),
	bD(bE("documents", bson.A{"current", 2})),
	bD(bE("documents", bson.A{-1, "current"})),
}

// TestDiffWindowStdDevBounded: random $stdDevPop/$stdDevSamp over BOUNDED documents windows must agree
// with the oracle BYTE-EXACTLY (logicalSpec()). moncko replays the removable executor's exact
// add/remove m2 slide on a DoubleDoubleSummation, so m2 is bit-identical to mongod's — which is what makes
// both the degenerate-zero NumberInt 0 (m2<0 / single-element population) AND the sqrt(m2/adjusted) Double
// reproduce exactly. A unique sortBy key makes the windows deterministic; a trailing $sort on _id orders
// the output.
func TestDiffWindowStdDevBounded(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		perm := make([]int, n)
		for i := range perm {
			perm[i] = i
		}
		for i := n - 1; i > 0; i-- {
			j := rapid.IntRange(0, i).Draw(t, "perm")
			perm[i], perm[j] = perm[j], perm[i]
		}
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genWindowStdDevBoundedDoc(t, i, perm[i])
		}
		insertBoth(t, b, coll, docs)
		spec := bson.D{}
		if rapid.Bool().Draw(t, "sbpart") {
			spec = append(spec, bE("partitionBy", "$g"))
		}
		dir := 1
		if rapid.Bool().Draw(t, "sbdesc") {
			dir = -1
		}
		spec = append(spec, bE("sortBy", bD(bE("s", dir))))
		out := bson.D{}
		if rapid.Bool().Draw(t, "sbuse_sp") {
			out = append(out, bE("sp", bD(bE("$stdDevPop", "$x"), bE("window", rapid.SampledFrom(boundedStdDevSpecs).Draw(t, "sbw_sp")))))
		}
		if rapid.Bool().Draw(t, "sbuse_ss") || len(out) == 0 {
			out = append(out, bE("ss", bD(bE("$stdDevSamp", "$x"), bE("window", rapid.SampledFrom(boundedStdDevSpecs).Draw(t, "sbw_ss")))))
		}
		spec = append(spec, bE("output", out))
		pipeline := bson.A{
			bD(bE("$setWindowFields", spec)),
			bD(bE("$sort", bD(bE("_id", 1)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- $setWindowFields $locf (last-observation-carried-forward fill) ---

// genWindowLocfDoc builds a corpus document for the $locf differential: a unique _id, a partition key g,
// a UNIQUE sort key s (a permutation value, for deterministic forward-carry order), and a fill field val
// that is ~1/4 missing and otherwise a genWindowScalar (which itself is sometimes null) — so both kinds
// of nullish input (missing and null) are exercised alongside real int32/bool/string/date/non-finite
// values. $locf carries forward the last NON-nullish val; the result is the exact carried value, so the
// differential compares byte-exactly.
func genWindowLocfDoc(t *rapid.T, id, s int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "lg"))))
	d.Set("s", value.Int32(int32(s)))
	if rapid.IntRange(0, 3).Draw(t, "lvpresent") != 0 { // ~1/4 missing (nullish, does not update the carry)
		d.Set("val", genWindowScalar(t))
	}
	return mustRawDoc(d)
}

// TestDiffWindowLocf: random $locf over a corpus must produce the same per-document carry-forward on
// moncko and the oracle (value-exact, field-order-insensitive — logicalSpec()). $locf has fixed
// [unbounded, current] bounds and rejects an explicit window, so the result depends only on the partition
// order: when a sortBy is present the unique key s makes it deterministic; the no-sortBy case omits the
// partitionBy too (a single partition processed in the leading-$sort input order on both backends). The
// output is projected onto either a new field or the input field itself (overwrite). A trailing $sort on
// _id orders the output for the zip compare; the invalid branch pins the parse-error codes.
func TestDiffWindowLocf(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		perm := make([]int, n)
		for i := range perm {
			perm[i] = i
		}
		for i := n - 1; i > 0; i-- {
			j := rapid.IntRange(0, i).Draw(t, "perm")
			perm[i], perm[j] = perm[j], perm[i]
		}
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genWindowLocfDoc(t, i, perm[i])
		}
		insertBoth(t, b, coll, docs)

		var spec any
		if rapid.IntRange(0, 9).Draw(t, "lvalid") == 0 {
			spec = rapid.SampledFrom([]any{
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$locf", "$val"), bE("window", bD(bE("documents", bson.A{"unbounded", "current"})))))))), // 9 $locf rejects a window
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$locf", "$val"), bE("$sum", "$val")))))),                                                // 9 two functions
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$locf", "$val"), bE("bogus", 1)))))),                                                    // 9 unknown argument
			}).Draw(t, "lbad")
		} else {
			sp := bson.D{}
			outField := rapid.SampledFrom([]string{"filled", "val"}).Draw(t, "loutf") // new field or overwrite the input field
			if rapid.Bool().Draw(t, "lhassort") {
				if rapid.Bool().Draw(t, "lpart") {
					sp = append(sp, bE("partitionBy", "$g"))
				}
				dir := 1
				if rapid.Bool().Draw(t, "ldesc") {
					dir = -1
				}
				sp = append(sp, bE("sortBy", bD(bE("s", dir))))
			}
			// else: no sortBy AND no partitionBy — a single partition in the leading-$sort input order,
			// deterministic on both backends (mongod inserts no $sort, moncko keeps input order).
			sp = append(sp, bE("output", bD(bE(outField, bD(bE("$locf", "$val"))))))
			spec = sp
		}

		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))), // deterministic input order (matters for the no-sortBy case)
			bD(bE("$setWindowFields", spec)),
			bD(bE("$sort", bD(bE("_id", 1)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- $setWindowFields $linearFill (linear interpolation fill) ---

// genWindowLinearFillDoc builds a corpus document for the $linearFill differential as a mutable
// *value.Document (the test mutates it per error mode): a unique _id, a partition key g, a UNIQUE sort
// key s (numeric or a date, per dateMode), and a fill field val that is ~2/5 nullish (missing or null,
// to be interpolated) and otherwise a finite int32/int64/double (a known point). An interpolated result
// is a double (approx-compared); a known point returns its exact fill value (byte-exact).
func genWindowLinearFillDoc(t *rapid.T, id, s int, dateMode bool) *value.Document {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "fg"))))
	if dateMode {
		d.Set("s", value.Datetime(int64(s)*86400000)) // unique day offsets → a strictly increasing date key
	} else {
		d.Set("s", value.Int32(int32(s)))
	}
	// Fill values stay within the exactly-representable-double regime (|v| < 2^53), where moncko's float64
	// interpolation equals mongod's Value arithmetic exactly; a known point returns its exact value.
	switch rapid.IntRange(0, 5).Draw(t, "fvk") {
	case 0:
		// val missing (nullish → interpolated/filled)
	case 1:
		d.Set("val", value.Null{}) // null (nullish → interpolated/filled)
	case 2:
		d.Set("val", value.Int32(int32(rapid.IntRange(-100000, 100000).Draw(t, "fvi"))))
	case 3:
		d.Set("val", value.Int64(int64(rapid.IntRange(-1000000, 1000000).Draw(t, "fvl"))))
	case 4:
		d.Set("val", value.Double(float64(rapid.IntRange(-1000000, 1000000).Draw(t, "fvf"))/7.0)) // fractional
	default:
		d.Set("val", value.Double(float64(rapid.IntRange(-100, 100).Draw(t, "fvd"))))
	}
	return d
}

// TestDiffWindowLinearFill: random $linearFill over a corpus must agree with the oracle BYTE-EXACTLY
// (logicalSpec()). The interpolation y1 + (x-x1)·((y2-y1)/(x2-x1)) is evaluated by moncko in
// float64 with the same operation tree and operand types (Date differences in exact-representable
// milliseconds) as mongod's Value arithmetic (ExpressionAdd/Subtract/Multiply/Divide), so every result —
// interpolated or a returned-as-is known point — is bit-identical for the finite numeric/Date corpus.
// Fill magnitudes stay below 2^53 (the corpus): beyond that, mongod's int64-intermediate arithmetic and
// moncko's float64 can differ in the last ULP (the documented int64-vs-double-intermediate boundary).
// The sortBy is the unique key s (numeric or a date) so the bracketing known points are deterministic;
// $linearFill rejects an explicit window and requires a single-element top-level sortBy, and descending
// sort is permitted (the interpolation is symmetric). A trailing $sort on _id orders the output for the
// zip compare. Three error modes pin the codes: an invalid parse (rejected window / missing sortBy / two
// functions / compound sortBy), a repeated sortBy value within a partition (6050106), and a non-numeric
// fill (TypeMismatch — mongod surfaces this either at the document's own type-check or via the
// interpolation's $subtract, both code 14).
func TestDiffWindowLinearFill(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		mode := rapid.IntRange(0, 9).Draw(t, "fmode") // 0 badParse, 1 repeatedSort, 2 stringFill, else valid
		dateMode := rapid.Bool().Draw(t, "fdate")
		nlo := 1
		if mode == 1 {
			nlo = 2 // repeatedSort needs at least two documents to collide on a sortBy value
		}
		n := rapid.IntRange(nlo, 8).Draw(t, "fndocs")
		perm := make([]int, n)
		for i := range perm {
			perm[i] = i
		}
		for i := n - 1; i > 0; i-- { // Fisher-Yates: a unique sort key per document
			j := rapid.IntRange(0, i).Draw(t, "perm")
			perm[i], perm[j] = perm[j], perm[i]
		}
		ds := make([]*value.Document, n)
		for i := range ds {
			ds[i] = genWindowLinearFillDoc(t, i, perm[i], dateMode)
		}
		switch mode {
		case 1: // repeatedSort: collapse to one partition and force two documents to share a sortBy value
			for _, d := range ds {
				d.Set("g", value.Int32(0))
			}
			sv, _ := ds[0].Get("s")
			ds[1].Set("s", sv)
		case 2: // stringFill: one document carries a non-numeric fill → TypeMismatch
			idx := rapid.IntRange(0, n-1).Draw(t, "fsidx")
			ds[idx].Set("val", value.Str(genStr(t, "fstr")))
		}
		docs := make([]bson.Raw, n)
		for i := range ds {
			raw, err := ds[i].ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		var spec any
		if mode == 0 {
			spec = rapid.SampledFrom([]any{
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("f", bD(bE("$linearFill", "$val"), bE("window", bD(bE("documents", bson.A{"unbounded", "unbounded"})))))))), // 9 $linearFill rejects a window
				bD(bE("output", bD(bE("f", bD(bE("$linearFill", "$val")))))),                                                   // 605001 requires a sortBy
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("f", bD(bE("$linearFill", "$val"), bE("$sum", "$val")))))), // 9 two functions
				bD(bE("sortBy", bD(bE("s", 1), bE("_id", 1))), bE("output", bD(bE("f", bD(bE("$linearFill", "$val")))))),       // 605001 requires a single-element sortBy
			}).Draw(t, "fbad")
		} else {
			sp := bson.D{}
			if rapid.Bool().Draw(t, "fpart") {
				sp = append(sp, bE("partitionBy", "$g"))
			}
			dir := 1
			if rapid.Bool().Draw(t, "fdesc") {
				dir = -1
			}
			sp = append(sp, bE("sortBy", bD(bE("s", dir))))
			sp = append(sp, bE("output", bD(bE("filled", bD(bE("$linearFill", "$val"))))))
			spec = sp
		}

		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$setWindowFields", spec)),
			bD(bE("$sort", bD(bE("_id", 1)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

func windowLinearFillDecimalDoc(id int, s value.Value, val value.Value, hasVal bool) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("s", s)
	if hasVal {
		d.Set("val", val)
	}
	return mustRawDoc(d)
}

// TestDiffWindowLinearFillDecimal pins the Decimal128 path in $linearFill. Mongod evaluates the
// interpolation formula through ordinary expression arithmetic, so a decimal fill value or decimal sortBy
// value promotes the interpolated result to Decimal128 and must compare byte-exactly.
func TestDiffWindowLinearFillDecimal(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	cases := []struct {
		name string
		docs []bson.Raw
	}{
		{"decimal fill", []bson.Raw{
			windowLinearFillDecimalDoc(0, value.Int32(0), dmDec("1.00"), true),
			windowLinearFillDecimalDoc(1, value.Int32(1), value.Null{}, true),
			windowLinearFillDecimalDoc(2, value.Int32(2), dmDec("3.00"), true),
		}},
		{"decimal sort", []bson.Raw{
			windowLinearFillDecimalDoc(0, dmDec("0.0"), value.Int32(1), true),
			windowLinearFillDecimalDoc(1, dmDec("0.5"), value.Null{}, true),
			windowLinearFillDecimalDoc(2, dmDec("1.0"), value.Int32(3), true),
		}},
		{"decimal fill date sort", []bson.Raw{
			windowLinearFillDecimalDoc(0, value.Datetime(0), dmDec("1.00"), true),
			windowLinearFillDecimalDoc(1, value.Datetime(86400000), value.Null{}, true),
			windowLinearFillDecimalDoc(2, value.Datetime(2*86400000), dmDec("3.00"), true),
		}},
		{"decimal fill and sort", []bson.Raw{
			windowLinearFillDecimalDoc(0, dmDec("0.00"), dmDec("-1.50"), true),
			windowLinearFillDecimalDoc(1, dmDec("0.25"), value.Null{}, true),
			windowLinearFillDecimalDoc(2, dmDec("1.00"), dmDec("2.50"), true),
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			clearColl(t, b, coll)
			insertBoth(t, b, coll, c.docs)
			cmd := bD(
				bE("aggregate", coll),
				bE("pipeline", bson.A{
					bD(bE("$setWindowFields", bD(
						bE("sortBy", bD(bE("s", 1))),
						bE("output", bD(bE("filled", bD(bE("$linearFill", "$val"))))),
					))),
					bD(bE("$sort", bD(bE("_id", 1)))),
				}),
				bE("cursor", bD()),
			)
			compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
		})
	}
}

// --- $fill (desugar to $setWindowFields + $addFields) ---

// genFillNumeric draws a numeric-or-nullish fill field within the exactly-representable-double regime
// (|v| < 2^53), where $linearFill interpolation is byte-exact. The bool reports presence (false = missing,
// a nullish input that gets interpolated/filled).
func genFillNumeric(t *rapid.T, label string) (value.Value, bool) {
	switch rapid.IntRange(0, 4).Draw(t, "fn_"+label) {
	case 0:
		return nil, false // missing (nullish)
	case 1:
		return value.Null{}, true // null (nullish)
	case 2:
		return value.Int32(int32(rapid.IntRange(-100000, 100000).Draw(t, "fni_"+label))), true
	case 3:
		return value.Int64(int64(rapid.IntRange(-1000000, 1000000).Draw(t, "fnl_"+label))), true
	default:
		return value.Double(float64(rapid.IntRange(-1000000, 1000000).Draw(t, "fnd_"+label)) / 7.0), true // fractional
	}
}

// genFillDoc builds a corpus document for the $fill differential: a unique _id, partition-key sources g
// (flat) and h.k (nested, for a dotted partitionByFields path), a UNIQUE sort key s (numeric or a date,
// per dateMode, for a deterministic method-fill order), and the fillable fields. 'lin' and the nested
// 'nf.v' (a dotted output target) are numeric-or-nullish in the byte-exact-interpolation regime; 'loc' and
// 'vv' are any scalar or nullish (locf carry-forward and the $ifNull value fill are byte-exact on every
// type). Each fill field is ~1/4–1/5 nullish so both kinds of nullish input are exercised against values.
func genFillDoc(t *rapid.T, id, s int, dateMode bool) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "fg"))))
	h := value.NewDocument()
	h.Set("k", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "fhk")))) // nested partition-key source
	d.Set("h", h)
	if dateMode {
		d.Set("s", value.Datetime(int64(s)*86400000)) // strictly-increasing day offsets → a unique date key
	} else {
		d.Set("s", value.Int32(int32(s)))
	}
	if v, ok := genFillNumeric(t, "lin"); ok {
		d.Set("lin", v)
	}
	if rapid.IntRange(0, 3).Draw(t, "flocp") != 0 { // ~1/4 missing (does not update the locf carry)
		d.Set("loc", genWindowScalar(t))
	}
	if rapid.IntRange(0, 3).Draw(t, "fvvp") != 0 {
		d.Set("vv", genWindowScalar(t))
	}
	nf := value.NewDocument() // nf.v: a nested numeric-or-nullish field (a dotted OUTPUT target)
	if v, ok := genFillNumeric(t, "nf"); ok {
		nf.Set("v", v)
	}
	d.Set("nf", nf)
	return mustRawDoc(d)
}

// genFillValue draws a 'value' output field's fill (the second $ifNull operand): a finite constant or an
// expression over the int32 field g (a field path or an $add), all byte-reproducible.
func genFillValue(t *rapid.T) any {
	switch rapid.IntRange(0, 4).Draw(t, "fv") {
	case 0:
		return int32(rapid.IntRange(-1000, 1000).Draw(t, "fvi"))
	case 1:
		return genStr(t, "fvs")
	case 2:
		return float64(rapid.IntRange(-1000, 1000).Draw(t, "fvd")) / 4.0
	case 3:
		return "$g" // a field-path expression
	default:
		return bD(bE("$add", bson.A{"$g", int32(rapid.IntRange(-10, 10).Draw(t, "fva"))})) // an operator expression
	}
}

// TestDiffFill: random $fill over a corpus must agree with the oracle BYTE-EXACTLY (logicalSpec(),
// NaN-double-tolerant). $fill is pure parse-time sugar — mongod desugars it to a $setWindowFields (method
// fields: locf→$locf, linear→$linearFill) followed by an $addFields (value fields: {$ifNull: ["$f",
// value]}); moncko performs the identical desugar, so the backends compute the same result whenever the
// underlying window/addFields ops agree (already oracle-verified). The corpus keeps $linearFill in its
// byte-exact regime (|v| < 2^53, a unique sort key). Method fills need a deterministic order: linear
// always carries a single-element sortBy (605001 otherwise); locf needs a sortBy whenever the stream is
// partitioned (else its single-partition order is the leading-$sort input order, deterministic on both).
// A trailing $sort on _id orders the output for the zip compare.
//
// The valid path widens the desugar surface: every partition form (none / partitionBy string / partitionBy
// object / partitionByFields flat / partitionByFields DOTTED / partitionByFields multi-field — exercising
// the setNestedField-replicating object builder), value fills by both constant and EXPRESSION (the raw
// element embedded into $ifNull), a dotted nested OUTPUT field (nf.v), and arbitrary mixes of all three
// methods across fields. A dedicated value-only branch pins the subtlety that a value-only $fill discards
// the $setWindowFields entirely — so a correctly-typed but invalid sortBy (direction 2) must NOT error.
// mode 0 pins the parse-error codes (including 6050204 winning over 605001 when both partitions are given
// with a sortBy-less linear field — the conflict check precedes the $setWindowFields parse).
func TestDiffFill(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		dateMode := rapid.Bool().Draw(t, "fdate")
		n := rapid.IntRange(1, 8).Draw(t, "fndocs")
		perm := make([]int, n)
		for i := range perm {
			perm[i] = i
		}
		for i := n - 1; i > 0; i-- { // Fisher-Yates: a unique sort key per document
			j := rapid.IntRange(0, i).Draw(t, "perm")
			perm[i], perm[j] = perm[j], perm[i]
		}
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genFillDoc(t, i, perm[i], dateMode)
		}
		insertBoth(t, b, coll, docs)

		var spec any
		if rapid.IntRange(0, 6).Draw(t, "fmode") == 0 {
			spec = rapid.SampledFrom([]any{
				int32(5),                                // 9       stage spec is not an object
				bD(bE("output", int32(5))),              // 14      'output' is not an object
				bD(bE("output", bD())),                  // 6050203 empty output object
				bD(bE("output", bD(bE("a", int32(5))))), // 6050200 output spec is not an object
				bD(bE("output", bD(bE("a", bD(bE("method", "locf"), bE("value", 1)))))),                                                    // 6050201 both method and value
				bD(bE("output", bD(bE("a", bD(bE("method", "bogus")))))),                                                                   // 6050202 method not locf/linear
				bD(bE("output", bD(bE("a", bD(bE("nope", 1)))))),                                                                           // 40415   unknown output-spec field
				bD(bE("output", bD(bE("a", bD(bE("method", int32(5))))))),                                                                  // 14      'method' is not a string
				bD(bE("output", bD(bE("a", bD(bE("method", "locf"))))), bE("bogus", 1)),                                                    // 40415   unknown top-level field
				bD(bE("sortBy", bD(bE("s", 1)))),                                                                                           // 40414   missing required 'output'
				bD(bE("output", bD(bE("a", bD(bE("method", "locf"))))), bE("partitionBy", "$g"), bE("partitionByFields", bson.A{"g"})),     // 6050204 both partitions
				bD(bE("output", bD(bE("lin", bD(bE("method", "linear"))))), bE("partitionBy", "$g"), bE("partitionByFields", bson.A{"g"})), // 6050204 wins over 605001 (conflict check precedes SWF parse)
				bD(bE("output", bD(bE("lin", bD(bE("method", "linear")))))),                                                                // 605001 linear requires a sortBy
				bD(bE("output", bD(bE("a", bD(bE("method", "locf"))))), bE("sortBy", int32(5))),                                            // 14 sortBy not an object
				bD(bE("output", bD(bE("a", bD(bE("method", "locf"))))), bE("partitionBy", int32(5))),                                       // 14 partitionBy neither object nor string
				bD(bE("output", bD(bE("a", bD(bE("method", "locf"))))), bE("partitionByFields", int32(5))),                                 // 14 partitionByFields not an array
				bD(bE("output", bD(bE("a", bD(bE("method", "locf"))))), bE("partitionByFields", bson.A{int32(5)})),                         // 14 partitionByFields element not a string
			}).Draw(t, "fbad")
		} else if rapid.IntRange(0, 11).Draw(t, "fvonly") == 0 {
			// A value-only $fill discards the $setWindowFields and ALL of its sortBy/partition validation:
			// only the $addFields runs, so a correctly-typed but semantically-invalid sortBy (direction 2,
			// which sortLess would reject if the SWF were built) must NOT error.
			spec = bD(
				bE("output", bD(bE("vv", bD(bE("value", genFillValue(t)))))),
				bE("sortBy", bD(bE("s", 2))),
			)
		} else {
			sp := bson.D{}
			// Each fillable field picks an independent method valid for its value domain (linear only for the
			// numeric-domain fields, which avoids a runtime type error). lin/nf.v are numeric; loc/vv are any.
			targets := []struct {
				field   string
				numeric bool
			}{{"lin", true}, {"loc", false}, {"vv", false}, {"nf.v", true}}
			out := bson.D{}
			var hasLinear, hasMethod bool
			for _, tg := range targets {
				if !rapid.Bool().Draw(t, "finc_"+tg.field) {
					continue
				}
				methods := []string{"locf", "value"}
				if tg.numeric {
					methods = []string{"linear", "locf", "value"}
				}
				switch rapid.SampledFrom(methods).Draw(t, "fm_"+tg.field) {
				case "linear":
					out = append(out, bE(tg.field, bD(bE("method", "linear"))))
					hasLinear, hasMethod = true, true
				case "locf":
					out = append(out, bE(tg.field, bD(bE("method", "locf"))))
					hasMethod = true
				case "value":
					out = append(out, bE(tg.field, bD(bE("value", genFillValue(t)))))
				}
			}
			if len(out) == 0 {
				out = append(out, bE("vv", bD(bE("value", genFillValue(t))))) // 'output' must have >=1 field
			}
			part := rapid.IntRange(0, 5).Draw(t, "fpart")
			// Method fills need a deterministic order: linear ALWAYS requires a single sortBy; any method
			// (locf/linear) over a partitioned stream needs one too (else its single-partition order = the
			// leading-$sort input order).
			extraSort := rapid.Bool().Draw(t, "fsort")
			useSort := hasLinear || (hasMethod && part != 0) || extraSort
			switch part {
			case 1:
				sp = append(sp, bE("partitionBy", "$g")) // string form
			case 2:
				sp = append(sp, bE("partitionBy", bD(bE("x", "$g")))) // object expression form
			case 3:
				sp = append(sp, bE("partitionByFields", bson.A{"g"})) // flat
			case 4:
				sp = append(sp, bE("partitionByFields", bson.A{"h.k"})) // dotted (nested partition key)
			case 5:
				sp = append(sp, bE("partitionByFields", bson.A{"g", "h.k"})) // multi-field, one dotted
			}
			if useSort {
				dir := 1
				if rapid.Bool().Draw(t, "fdesc") {
					dir = -1
				}
				sp = append(sp, bE("sortBy", bD(bE("s", dir))))
			}
			sp = append(sp, bE("output", out))
			spec = sp
		}

		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))), // deterministic input order (matters for the no-sortBy locf case)
			bD(bE("$fill", spec)),
			bD(bE("$sort", bD(bE("_id", 1)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- $densify (all bounds modes / numeric & date types; only NumberDecimal deferred — densify-modes.md) ---

// TestDiffDensify: random $densify must agree with the oracle byte-exactly (logicalSpec()).
// $densify desugars to a $sort + a generative $_internalDensify that fills gaps in the `field` on a step
// grid; moncko ports that streaming state machine, so this exercises the full surface:
//   - bounds: explicit [lo,hi), 'partition' (each partition's own [min,max)), and 'full' (the global
//     [min,max], inclusive) — partitioned OR not (partitioned 'full' triggers mongod's duplicate quirk:
//     a partition seen after the global min is tracked at globalMin-step, so the finish pass regenerates
//     its on-grid reals — the simulation reproduces it);
//   - numeric types int32 / int64 / FRACTIONAL double (tenths — c/10 is inexact, so incr(decr(lo)) != lo,
//     exercising the data-dependent gap-front vs finish anchor chain);
//   - DATE densification with fixed-duration units (day/hour/minute — c maps to dateBase + c·spacingMs) and
//     calendar units (month/quarter/year — day-spaced reals so the calendar dateAdd grid generates points).
//
// The corpus covers gaps, on-grid coincidence (dedup via table-advancement), off-grid / out-of-bounds
// reals, nullish pass-through, and EMPTY input (non-partitioned explicit still generates the full grid). A
// trailing $sort by (v[, p], _id) gives a total order for the zip compare (a generated doc lacks _id but is
// uniquely keyed by (v, p), except a partitioned-'full' duplicate, where the generated doc's missing _id
// sorts before the real). mode 0 pins the parse-error codes.
func TestDiffDensify(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		errorMode := rapid.IntRange(0, 4).Draw(t, "dmode") == 0
		// Date mode: densify a Date field with a fixed-duration (day/hour/minute) or calendar (month/quarter/
		// year) unit — both work in every bounds mode (the streaming simulation reproduces the data-dependent
		// anchor chain).
		dateMode := !errorMode && rapid.Bool().Draw(t, "ddate")
		calendarDate := dateMode && rapid.Bool().Draw(t, "dcal")
		bc := 0 // valid-path bounds: 0 explicit [lo,hi], 1 "partition", 2 "full"
		if !errorMode {
			bc = rapid.IntRange(0, 2).Draw(t, "dbc")
		}
		partBounds, fullBounds := bc == 1, bc == 2
		// 'partition' bounds REQUIRE partitionByFields; full (and explicit) may be partitioned or not — the
		// simulation reproduces the partitioned-'full' duplicate quirk faithfully.
		partitioned := partBounds || rapid.Bool().Draw(t, "dpart")
		// Numeric value/bound/step type: int32, int64, or FRACTIONAL double (tenths — c/10 is inexact, so
		// incr(decr(lo)) != lo, exercising the data-dependent anchor chain). Date mode uses an int32/int64 step.
		dblMode := !dateMode && rapid.Bool().Draw(t, "ddbl")
		useInt64 := !dblMode && rapid.Bool().Draw(t, "dint64")
		const dateBase = int64(1_000_000_000_000) // 2001-09-09
		var unit string
		var spacingMs int64 // ms between consecutive candidate instants
		if dateMode {
			ui := rapid.IntRange(0, 2).Draw(t, "dunit")
			if calendarDate {
				// Space the real instants by a large day-multiple (NOT the true calendar length) so the grid
				// spans several units and generates points; the dateAdd grid (calendar) won't align with the
				// day-spaced reals, so there is no on-grid coincidence — that just leaves the grid generation
				// itself (the dateAdd chain) under test, which is the byte-exact concern.
				unit = []string{"month", "quarter", "year"}[ui]
				spacingMs = []int64{40, 120, 400}[ui] * 86400000
			} else {
				unit = []string{"day", "hour", "minute"}[ui]
				spacingMs = []int64{86400000, 3600000, 60000}[ui] // == unit length → c land on the grid (dedup)
			}
		}
		mkVal := func(c int) value.Value {
			switch {
			case dateMode:
				return value.Datetime(dateBase + int64(c)*spacingMs)
			case dblMode:
				return value.Double(float64(c) / 10.0)
			default:
				return value.Int32(int32(c))
			}
		}
		mkBound := func(c int) any {
			switch {
			case dateMode:
				return bson.DateTime(dateBase + int64(c)*spacingMs)
			case dblMode:
				return float64(c) / 10.0
			case useInt64:
				return int64(c)
			default:
				return int32(c)
			}
		}
		step := rapid.IntRange(1, 4).Draw(t, "dstep")
		lo := rapid.IntRange(-4, 4).Draw(t, "dlo")
		hi := lo + step*rapid.IntRange(1, 6).Draw(t, "dk") // hi > lo, explicit grid ≤ 6 points

		// Distinct v candidates (shuffled) so every real densify value is unique → the trailing (v, p, _id)
		// sort is a total order. For explicit bounds the candidates straddle [lo-3, hi+3] so some land on the
		// grid (dedup) and some fall off / out of bounds; for 'partition'/'full' bounds the grid is data-driven
		// (each partition's own [min, max), or the global [min, max]), so a wider fixed range suffices.
		candLo, candHi := lo-3, hi+3
		if partBounds || fullBounds {
			candLo, candHi = -10, 10
		}
		cands := make([]int, 0, candHi-candLo+1)
		for x := candLo; x <= candHi; x++ {
			cands = append(cands, x)
		}
		for i := len(cands) - 1; i > 0; i-- {
			j := rapid.IntRange(0, i).Draw(t, "dshuf")
			cands[i], cands[j] = cands[j], cands[i]
		}
		n := rapid.IntRange(0, 8).Draw(t, "dn") // includes 0 (empty input)
		docs := make([]bson.Raw, 0, n)
		for i := 0; i < n; i++ {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			if partitioned {
				d.Set("p", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "dp"))))
			}
			switch rapid.IntRange(0, 6).Draw(t, "dvk") { // ~1/3 nullish (pass-through), else a distinct int
			case 0:
				// v missing
			case 1:
				d.Set("v", value.Null{})
			default:
				d.Set("v", mkVal(cands[i]))
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs = append(docs, raw)
		}
		if len(docs) > 0 { // n==0 is the empty-input case (the cleared collection is already empty)
			insertBoth(t, b, coll, docs)
		}

		var spec any
		if errorMode {
			spec = rapid.SampledFrom([]any{
				int32(5),             // 9       stage spec is not an object
				bD(bE("field", "v")), // 40414   missing required 'range'
				bD(bE("range", bD(bE("step", int32(1)), bE("bounds", bson.A{int32(0), int32(10)})))),                                      // 40414 missing required 'field'
				bD(bE("field", int32(5)), bE("range", bD(bE("step", int32(1)), bE("bounds", bson.A{int32(0), int32(10)})))),               // 14 field not a string
				bD(bE("field", "v"), bE("range", bD(bE("step", int32(1)), bE("bounds", bson.A{int32(0), int32(10)}))), bE("z", 1)),        // 40415 unknown top-level field
				bD(bE("field", "v"), bE("range", bD(bE("bounds", bson.A{int32(0), int32(10)})))),                                          // 40414 missing 'step'
				bD(bE("field", "v"), bE("range", bD(bE("step", int32(1))))),                                                               // 40414 missing 'bounds'
				bD(bE("field", "v"), bE("range", bD(bE("step", int32(0)), bE("bounds", bson.A{int32(0), int32(10)})))),                    // 5733401 step not positive
				bD(bE("field", "v"), bE("range", bD(bE("step", int32(-2)), bE("bounds", bson.A{int32(0), int32(10)})))),                   // 5733401 step negative
				bD(bE("field", "v"), bE("range", bD(bE("step", "x"), bE("bounds", bson.A{int32(0), int32(10)})))),                         // 14 step not numeric
				bD(bE("field", "v"), bE("range", bD(bE("step", int32(1)), bE("bounds", bson.A{int32(0), int32(5), int32(10)})))),          // 5733403 not two elements
				bD(bE("field", "v"), bE("range", bD(bE("step", int32(1)), bE("bounds", bson.A{int32(10), int32(0)})))),                    // 5733402 not ascending
				bD(bE("field", "v"), bE("range", bD(bE("step", int32(1)), bE("bounds", bson.A{int64(0), int64(10)})))),                    // 5876900 step int32 vs bounds int64
				bD(bE("field", "v"), bE("range", bD(bE("step", int32(1)), bE("unit", "day"), bE("bounds", bson.A{int32(0), int32(10)})))), // 5733409 numeric bounds with unit
				bD(bE("field", "v"), bE("range", bD(bE("step", int32(1)), bE("bounds", bson.A{int32(0), "x"})))),                          // 5733406 array[1] not numeric
				bD(bE("field", "v"), bE("range", bD(bE("step", int32(1)), bE("bounds", bson.A{"a", "b"})))),                               // 5946800 explicit bounds neither numeric nor dates
				bD(bE("field", "v"), bE("range", bD(bE("step", int32(1)), bE("bounds", "bogus")))),                                        // 5946802 bounds string not full/partition
				bD(bE("field", "v"), bE("range", bD(bE("step", int32(1)), bE("bounds", int32(5))))),                                       // 5733404 bounds wrong shape
				bD(bE("field", "v"), bE("range", bD(bE("step", 1.5), bE("unit", "day"), bE("bounds", "full")))),                           // 6586400 non-integral step with unit
				bD(bE("field", "v"), bE("range", bD(bE("step", int32(1)), bE("unit", "bogus"), bE("bounds", "full")))),                    // 9 unknown time unit
				bD(bE("field", "v"), bE("range", bD(bE("step", int32(1)), bE("bounds", "partition")))),                                    // 5733408 'partition' bounds without partitionByFields
				bD(bE("field", "v"), bE("partitionByFields", bson.A{"v"}), bE("range", bD(bE("step", int32(1)), bE("bounds", "full")))),   // 8993000 partitionByFields includes the densified field
			}).Draw(t, "dbad")
		} else {
			sp := bson.D{bE("field", "v")}
			if partitioned {
				sp = append(sp, bE("partitionByFields", bson.A{"p"}))
			}
			// step type matches the value/bound type (5876900 for numeric bounds); date mode requires a
			// whole-number step (int32/int64).
			stepV := any(int32(step))
			switch {
			case dblMode:
				stepV = float64(step) / 10.0
			case useInt64:
				stepV = int64(step)
			}
			rng := bson.D{bE("step", stepV)}
			if dateMode {
				rng = append(rng, bE("unit", unit))
			}
			switch {
			case partBounds:
				rng = append(rng, bE("bounds", "partition"))
			case fullBounds:
				rng = append(rng, bE("bounds", "full"))
			default:
				rng = append(rng, bE("bounds", bson.A{mkBound(lo), mkBound(hi)}))
			}
			sp = append(sp, bE("range", rng))
			spec = sp
		}

		sortKey := bson.D{bE("v", 1)}
		if partitioned {
			sortKey = append(sortKey, bE("p", 1))
		}
		sortKey = append(sortKey, bE("_id", 1))
		pipeline := bson.A{
			bD(bE("$densify", spec)),
			bD(bE("$sort", sortKey)), // total order for the zip compare (generated docs uniquely keyed by v[, p])
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- $setWindowFields $addToSet (set-valued, compared order-insensitively) ---

// genWindowAddToSetDoc builds a corpus document for the $addToSet differential: a unique _id, a partition
// key g, a UNIQUE sort key s (a permutation value, for deterministic windows), and a set field v that is
// ~1/4 missing and otherwise drawn from disjoint small domains (null, bool, a small-range int32, a
// small-domain string) — duplicates within a domain exercise dedup, and the disjoint domains avoid a
// cross-type value tie so the kept representative is unambiguous (Int32 is the only numeric type).
func genWindowAddToSetDoc(t *rapid.T, id, s int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "asg"))))
	d.Set("s", value.Int32(int32(s)))
	if rapid.IntRange(0, 3).Draw(t, "asvpresent") != 0 { // ~1/4 missing (skipped by $addToSet)
		switch rapid.IntRange(0, 3).Draw(t, "asvk") {
		case 0:
			d.Set("v", value.Null{}) // null is kept (only missing is skipped)
		case 1:
			d.Set("v", value.Bool(rapid.Bool().Draw(t, "asvb")))
		case 2:
			d.Set("v", value.Str(rapid.SampledFrom([]string{"a", "b", "c"}).Draw(t, "asvs")))
		default:
			d.Set("v", value.Int32(int32(rapid.IntRange(-2, 2).Draw(t, "asvi"))))
		}
	}
	return mustRawDoc(d)
}

// TestDiffWindowAddToSet: random $addToSet over documents windows (the full bounded + unbounded pool)
// must agree with the oracle on the per-document SET of distinct values (compared order-insensitively by
// value via compareGroupSet — mongod's $addToSet order is non-contractual). A unique sortBy key makes
// the windows deterministic; a trailing $sort on _id orders the output. The corpus deliberately includes
// missing inputs over bounded windows: the differential confirms whether the removable executor's
// no-missing-filter (window_function_add_to_set.h) is observable in the serialized result.
func TestDiffWindowAddToSet(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		perm := make([]int, n)
		for i := range perm {
			perm[i] = i
		}
		for i := n - 1; i > 0; i-- {
			j := rapid.IntRange(0, i).Draw(t, "perm")
			perm[i], perm[j] = perm[j], perm[i]
		}
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genWindowAddToSetDoc(t, i, perm[i])
		}
		insertBoth(t, b, coll, docs)
		spec := bson.D{}
		if rapid.Bool().Draw(t, "aspart") {
			spec = append(spec, bE("partitionBy", "$g"))
		}
		dir := 1
		if rapid.Bool().Draw(t, "asdesc") {
			dir = -1
		}
		spec = append(spec, bE("sortBy", bD(bE("s", dir))))
		spec = append(spec, bE("output", bD(bE("st", genWindowOutputField(t, "$addToSet", "$v")))))
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$setWindowFields", spec)),
			bD(bE("$sort", bD(bE("_id", 1)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareGroupSet(t, b, cmd, "st")
	})
}

// --- $setWindowFields $percentile/$median (exact nearest-rank over the window) ---

// genWindowPercentileDoc: a unique _id, a partition key g, a UNIQUE sort key s (a permutation value, for
// deterministic windows), and a finite numeric field x (int32/int64/double, sometimes null/missing →
// skipped). Only finite numerics are used: a NaN's position in mongod's flat_multiset is not contractual
// (windowPercentile's note), which is out of scope here.
func genWindowPercentileDoc(t *rapid.T, id, s int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "pwg"))))
	d.Set("s", value.Int32(int32(s)))
	switch rapid.IntRange(0, 6).Draw(t, "pwxk") {
	case 0:
		// x missing → skipped
	case 1:
		d.Set("x", value.Null{}) // non-numeric → skipped
	case 2:
		d.Set("x", value.Int64(int64(rapid.IntRange(-20, 20).Draw(t, "pwx64"))))
	case 3:
		d.Set("x", value.Double(float64(rapid.IntRange(-100000, 100000).Draw(t, "pwxf"))/7.0)) // fractional
	case 4: // a large int64 (>2^53): the nearest-rank selection coerces it to double on both sides
		d.Set("x", value.Int64(rapid.SampledFrom([]int64{int64(1) << 58, -(int64(1) << 58), (int64(1) << 53) + 5}).Draw(t, "pwxb")))
	default:
		d.Set("x", value.Int32(int32(rapid.IntRange(-20, 20).Draw(t, "pwx32"))))
	}
	return mustRawDoc(d)
}

// genWindowPercentileField builds a $percentile (random p) or $median output body with a random window
// (the full bounded + unbounded pool — both executors share the exact nearest-rank getValue). The
// percentiles stay STRICTLY below 1.0: the pinned mongo:8.0 release computes the window percentile via
// computeTrueRank without the p>=1.0 → n-1 guard (added later on v8.0), so p==1.0 reads one past the end
// of its sorted multiset and returns DBL_MIN garbage (non-deterministic UB), whereas moncko returns the
// spec-correct max. That single boundary is excluded from the differential; every p in [0, 1) is exact.
func genWindowPercentileField(t *rapid.T, median bool) bson.D {
	var inner bson.D
	if median {
		inner = bD(bE("$median", bD(bE("input", "$x"), bE("method", "approximate"))))
	} else {
		p := rapid.SampledFrom([]bson.A{{0.5}, {0.25, 0.75}, {0.0, 0.5, 0.9}, {0.1, 0.9}, {0.99}, {0.0}}).Draw(t, "pwp")
		inner = bD(bE("$percentile", bD(bE("input", "$x"), bE("p", p), bE("method", "approximate"))))
	}
	if w := rapid.SampledFrom(windowSpecs).Draw(t, "pww"); w != nil {
		inner = append(inner, bE("window", w))
	}
	return inner
}

// TestDiffWindowPercentile: random $percentile/$median over documents windows must agree with the oracle
// BYTE-EXACTLY (logicalSpec()) — the nearest-rank percentile selects a window input value coerced
// to double, which is bit-identical to the oracle's (for these window sizes, under the t-digest delta).
// The {input, p, method} body reuses the $group
// accumulator parse, so its codes are pinned by TestDiffGroupPercentileRapid; the invalid branch here
// pins the window-wrapper-specific codes (a sibling/unknown argument is "unexpected argument", and the
// reused method/p validations surface in the window context). A unique sortBy key makes the windows
// deterministic; a trailing $sort on _id orders the output.
func TestDiffWindowPercentile(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		perm := make([]int, n)
		for i := range perm {
			perm[i] = i
		}
		for i := n - 1; i > 0; i-- {
			j := rapid.IntRange(0, i).Draw(t, "perm")
			perm[i], perm[j] = perm[j], perm[i]
		}
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genWindowPercentileDoc(t, i, perm[i])
		}
		insertBoth(t, b, coll, docs)

		var spec any
		if rapid.IntRange(0, 7).Draw(t, "pwinvalid") == 0 {
			spec = rapid.SampledFrom([]any{
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$percentile", bD(bE("input", "$x"), bE("p", bson.A{0.5}), bE("method", "approximate"))), bE("bogus", 1)))))),                                                    // 9 unexpected argument
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$percentile", bD(bE("input", "$x"), bE("p", bson.A{0.5}), bE("method", "approximate"))), bE("$median", bD(bE("input", "$x"), bE("method", "approximate")))))))), // 9 sibling function = unexpected argument
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$percentile", bD(bE("input", "$x"), bE("p", bson.A{0.5}), bE("method", "exact")))))))),                                                                          // 2 bad method
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$percentile", bD(bE("input", "$x"), bE("method", "approximate")))))))),                                                                                          // 40414 missing p
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$percentile", bD(bE("input", "$x"), bE("p", bson.A{1.5}), bE("method", "approximate")))))))),                                                                    // 7750303 p out of range
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$median", bD(bE("input", "$x"), bE("method", "approximate"), bE("p", bson.A{0.5})))))))),                                                                        // 40415 median: p is unknown
			}).Draw(t, "pwbad")
		} else {
			sp := bson.D{}
			if rapid.Bool().Draw(t, "pwpart") {
				sp = append(sp, bE("partitionBy", "$g"))
			}
			dir := 1
			if rapid.Bool().Draw(t, "pwdesc") {
				dir = -1
			}
			sp = append(sp, bE("sortBy", bD(bE("s", dir))))
			out := bson.D{}
			if rapid.Bool().Draw(t, "pwuse_pc") {
				out = append(out, bE("pc", genWindowPercentileField(t, false)))
			}
			if rapid.Bool().Draw(t, "pwuse_md") || len(out) == 0 {
				out = append(out, bE("md", genWindowPercentileField(t, true)))
			}
			sp = append(sp, bE("output", out))
			spec = sp
		}

		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$setWindowFields", spec)),
			bD(bE("$sort", bD(bE("_id", 1)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- $setWindowFields $expMovingAvg (left-unbounded exponential moving average) ---

// genWindowExpMovingAvgDoc: a unique _id, a partition key g, a UNIQUE sort key s (a permutation value,
// for a deterministic incremental order), and a finite numeric field x (int32/int64/integer-double/
// fractional-double, sometimes null/missing → skipped). Only finite numerics are used (a NaN/Inf would
// propagate through the recurrence; out of scope for the relative-tolerance compare).
func genWindowExpMovingAvgDoc(t *rapid.T, id, s int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "emag"))))
	d.Set("s", value.Int32(int32(s)))
	switch rapid.IntRange(0, 6).Draw(t, "emaxk") {
	case 0:
		// x missing → skipped
	case 1:
		d.Set("x", value.Null{}) // non-numeric → skipped
	case 2:
		d.Set("x", value.Int64(int64(rapid.IntRange(-1000000, 1000000).Draw(t, "emax64"))))
	case 3:
		d.Set("x", value.Double(float64(rapid.IntRange(-10000000, 10000000).Draw(t, "emaxf"))/7.0)) // a fractional double
	case 4: // a large int64 (>2^53)
		d.Set("x", value.Int64(rapid.SampledFrom([]int64{int64(1) << 58, -(int64(1) << 58), math.MaxInt64}).Draw(t, "emaxb")))
	default:
		d.Set("x", value.Int32(int32(rapid.IntRange(-20, 20).Draw(t, "emax32"))))
	}
	return mustRawDoc(d)
}

// TestDiffWindowExpMovingAvg: random $expMovingAvg (N or alpha form) over the left-unbounded window must
// agree with the oracle within a relative tolerance (approxSpec() — mongod carries the recurrence
// in Decimal128 and rounds to double, moncko replays it in float64, so only the low bits differ; the
// first value is exact). $expMovingAvg fixes its bounds to [unbounded, current] (rejecting a 'window'
// field) and requires a sortBy; the invalid branch pins the FailedToParse codes for the rejected window,
// bad N/alpha, wrong field count, missing sortBy, and unrecognized field. A unique sortBy key makes the
// incremental order deterministic; a trailing $sort on _id orders the output.
func TestDiffWindowExpMovingAvg(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		perm := make([]int, n)
		for i := range perm {
			perm[i] = i
		}
		for i := n - 1; i > 0; i-- {
			j := rapid.IntRange(0, i).Draw(t, "perm")
			perm[i], perm[j] = perm[j], perm[i]
		}
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genWindowExpMovingAvgDoc(t, i, perm[i])
		}
		insertBoth(t, b, coll, docs)

		var spec any
		if rapid.IntRange(0, 7).Draw(t, "emainvalid") == 0 {
			spec = rapid.SampledFrom([]any{
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$expMovingAvg", bD(bE("input", "$x"), bE("N", 3))), bE("window", bD(bE("documents", bson.A{"unbounded", "current"})))))))), // 9 rejects a window (exactly one argument)
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$expMovingAvg", bD(bE("input", "$x")))))))),                                                                                // 9 needs two fields
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$expMovingAvg", bD(bE("input", "$x"), bE("N", 0)))))))),                                                                    // 9 N > 0
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$expMovingAvg", bD(bE("input", "$x"), bE("N", 2.5)))))))),                                                                  // 9 N integer
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$expMovingAvg", bD(bE("input", "$x"), bE("alpha", 1.5)))))))),                                                              // 9 alpha range
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$expMovingAvg", bD(bE("input", "$x"), bE("N", 3), bE("alpha", 0.5)))))))),                                                  // 9 three fields
				bD(bE("output", bD(bE("w", bD(bE("$expMovingAvg", bD(bE("input", "$x"), bE("N", 3)))))))),                                                                                                  // 9 requires a sortBy
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$expMovingAvg", bD(bE("input", "$x"), bE("bogus", 1)))))))),                                                                // 9 unrecognized field
			}).Draw(t, "emabad")
		} else {
			sp := bson.D{}
			if rapid.Bool().Draw(t, "emapart") {
				sp = append(sp, bE("partitionBy", "$g"))
			}
			dir := 1
			if rapid.Bool().Draw(t, "emadesc") {
				dir = -1
			}
			sp = append(sp, bE("sortBy", bD(bE("s", dir))))
			var arg bson.D
			if rapid.Bool().Draw(t, "emaNform") {
				arg = bD(bE("input", "$x"), bE("N", rapid.SampledFrom([]int{1, 2, 3, 5, 8}).Draw(t, "emaN")))
			} else {
				arg = bD(bE("input", "$x"), bE("alpha", rapid.SampledFrom([]float64{0.1, 0.25, 0.3, 0.5, 0.75, 0.9}).Draw(t, "emaA")))
			}
			sp = append(sp, bE("output", bD(bE("ema", bD(bE("$expMovingAvg", arg))))))
			spec = sp
		}

		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$setWindowFields", spec)),
			bD(bE("$sort", bD(bE("_id", 1)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), approxSpec())
	})
}

func windowExpMovingAvgDecimalDoc(id int, x value.Value, hasX bool) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(0))
	d.Set("s", value.Int32(int32(id)))
	if hasX {
		d.Set("x", x)
	}
	return mustRawDoc(d)
}

func bsonDecimal(s string) bson.Decimal128 {
	d := dmDec(s).(value.Decimal)
	return bson.NewDecimal128(d.H, d.L)
}

// TestDiffWindowExpMovingAvgDecimal pins $expMovingAvg's Decimal128 recurrence and result typing: mongod
// returns doubles until a decimal input has appeared in the prefix, then returns Decimal128 results.
func TestDiffWindowExpMovingAvgDecimal(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	cases := []struct {
		name string
		docs []bson.Raw
		arg  bson.D
	}{
		{"decimal appears after ints", []bson.Raw{
			windowExpMovingAvgDecimalDoc(0, value.Int32(1), true),
			windowExpMovingAvgDecimalDoc(1, value.Int32(3), true),
			windowExpMovingAvgDecimalDoc(2, dmDec("5.0"), true),
			windowExpMovingAvgDecimalDoc(3, value.Null{}, true),
			windowExpMovingAvgDecimalDoc(4, value.Int64(7), true),
		}, bD(bE("input", "$x"), bE("N", 3))},
		{"decimal alpha", []bson.Raw{
			windowExpMovingAvgDecimalDoc(0, dmDec("1.00"), true),
			windowExpMovingAvgDecimalDoc(1, value.Int64(3), true),
			windowExpMovingAvgDecimalDoc(2, dmDec("5.00"), true),
			windowExpMovingAvgDecimalDoc(3, value.Int32(9), true),
		}, bD(bE("input", "$x"), bE("alpha", bsonDecimal("0.25")))},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			clearColl(t, b, coll)
			insertBoth(t, b, coll, c.docs)
			cmd := bD(
				bE("aggregate", coll),
				bE("pipeline", bson.A{
					bD(bE("$setWindowFields", bD(
						bE("sortBy", bD(bE("s", 1))),
						bE("output", bD(bE("ema", bD(bE("$expMovingAvg", c.arg))))),
					))),
					bD(bE("$sort", bD(bE("_id", 1)))),
				}),
				bE("cursor", bD()),
			)
			compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
		})
	}
}

// --- $setWindowFields $integral / $derivative (trapezoidal integral, endpoint slope) ---

// genWindowUnitDoc builds a corpus document for the $integral/$derivative differential: a unique _id, a
// partition key g, the sortBy x value sVal (a strictly increasing numeric or Date, passed in so spacing
// varies), and a finite numeric input y (int32/int64/fractional-double). yNull forces y to null (to pin
// the null-input error codes); otherwise y is always present and numeric for the valid path.
func genWindowUnitDoc(t *rapid.T, id int, sVal value.Value, yNull bool) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "udg"))))
	d.Set("s", sVal)
	if yNull {
		d.Set("y", value.Null{})
	} else {
		// y stays within the exactly-representable-double regime (|v| < 2^53): there moncko's float64
		// trapezoid arithmetic equals mongod's int64-intermediate arithmetic exactly. (Beyond 2^53 the two
		// can differ in the last ULP — a genuine int64-vs-double-intermediate gap, not a correctness bug.)
		switch rapid.IntRange(0, 3).Draw(t, "udyk") {
		case 0:
			d.Set("y", value.Int32(int32(rapid.IntRange(-2000, 2000).Draw(t, "udy32"))))
		case 1:
			d.Set("y", value.Int64(int64(rapid.IntRange(-1000000, 1000000).Draw(t, "udy64"))))
		case 2:
			d.Set("y", value.Double(float64(rapid.IntRange(-1000000, 1000000).Draw(t, "udyf"))/7.0)) // fractional
		default:
			d.Set("y", value.Double(float64(rapid.IntRange(-200, 200).Draw(t, "udyd"))/10.0))
		}
	}
	return mustRawDoc(d)
}

// TestDiffWindowIntegralDerivative: random $integral (trapezoidal) and $derivative (endpoint slope) over
// documents windows must agree with the oracle BYTE-EXACTLY (logicalSpec()). $derivative is a
// deterministic divide of operands that are bit-identical within the corpus's exactly-representable-double
// regime (|v| < 2^53); $integral reads its running DoubleDoubleSummation off the replayed removable
// add/remove slide (slideIntegral), so its compensated sum matches mongod's. (Beyond 2^53 a numeric int64
// input lands in mongod's int64-intermediate arithmetic and moncko's float64 can differ in the last ULP —
// the documented boundary; the corpus stays below it.) An empty/single-document $derivative is null and a
// single-document no-unit $integral is the exact NumberInt 0. A numeric sortBy uses no 'unit'; a Date
// sortBy requires one (the result re-expresses
// the 1/ms or ms-area in 1/unit or unit-area). The sortBy x values are strictly increasing with varied
// gaps, so the trapezoid widths and slope denominators are exercised (not just consecutive-integer
// spacing). Error modes pin: parse codes (no-window $derivative, year/bogus/non-string unit, missing
// input, unexpected/compound args, missing sortBy); a unit/sortBy-type mismatch (5624900/5624901/5423901/
// 5423902); and a null input (5624903 for $derivative, 5423900 for $integral).
func TestDiffWindowIntegralDerivative(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	derivWins := []bson.D{
		bD(bE("documents", bson.A{-1, 0})),
		bD(bE("documents", bson.A{0, 1})),
		bD(bE("documents", bson.A{-2, 0})),
		bD(bE("documents", bson.A{0, 2})),
		bD(bE("documents", bson.A{-1, 1})),
		bD(bE("documents", bson.A{"unbounded", "current"})),
	}
	units := []string{"millisecond", "second", "minute", "hour", "day", "week"}
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		mode := rapid.IntRange(0, 9).Draw(t, "udmode") // 0 badParse, 1 wrongUnit, 2 nullInput, else valid
		dateMode := rapid.Bool().Draw(t, "uddate")
		n := rapid.IntRange(1, 8).Draw(t, "udn")
		cum := 0
		docs := make([]bson.Raw, n)
		for i := 0; i < n; i++ {
			cum += rapid.IntRange(1, 5).Draw(t, "udgap") // strictly increasing, varied spacing
			var sVal value.Value
			if dateMode {
				sVal = value.Datetime(int64(cum) * 3600000)
			} else {
				sVal = value.Int32(int32(cum))
			}
			docs[i] = genWindowUnitDoc(t, i, sVal, mode == 2 && i == 0) // nullInput: doc 0 carries a null y
		}
		insertBoth(t, b, coll, docs)

		var spec any
		if mode == 0 { // parse-error probes (all FailedToParse 9, except the year unit which is 5490710)
			spec = rapid.SampledFrom([]any{
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$derivative", bD(bE("input", "$y")))))))),                                                                  // 9 $derivative requires explicit window bounds
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$integral", bD(bE("input", "$y"), bE("unit", "year")))))))),                                                // 5490710 unit too large
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$integral", bD(bE("input", "$y"), bE("unit", "fortnight")))))))),                                           // 9 unknown unit
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$integral", bD(bE("input", "$y"), bE("unit", 5)))))))),                                                     // 9 unit not a string
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$integral", bD(bE("unit", "hour")))))))),                                                                   // 9 missing input
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$integral", bD(bE("input", "$y"), bE("bogus", 1)))))))),                                                    // 9 unexpected argument
				bD(bE("sortBy", bD(bE("s", 1), bE("_id", 1))), bE("output", bD(bE("w", bD(bE("$integral", bD(bE("input", "$y")))))))),                                                      // 9 non-compound sortBy
				bD(bE("output", bD(bE("w", bD(bE("$integral", bD(bE("input", "$y")))))))),                                                                                                  // 9 requires a sortBy
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$derivative", bD(bE("input", "$y"))), bE("window", bD(bE("documents", bson.A{0, 1}))), bE("bogus", 1)))))), // 9 unexpected top-level argument
			}).Draw(t, "udbad")
		} else {
			useUnit := dateMode
			if mode == 1 { // wrongUnit: mismatch the unit-ness against the sortBy type
				useUnit = !dateMode
			}
			mkArg := func() bson.D {
				a := bD(bE("input", "$y"))
				if useUnit {
					a = append(a, bE("unit", rapid.SampledFrom(units).Draw(t, "udunit")))
				}
				return a
			}
			sp := bson.D{}
			if mode == 2 { // nullInput: single partition so doc 0's null y is in the window
				dir := 1
				if rapid.Bool().Draw(t, "udnulldesc") {
					dir = -1
				}
				sp = append(sp, bE("sortBy", bD(bE("s", dir))))
				var of bson.D
				if rapid.Bool().Draw(t, "udnulli") {
					of = bD(bE("$integral", mkArg())) // default [unbounded,unbounded] → 5423900
				} else {
					of = bD(bE("$derivative", mkArg()), bE("window", bD(bE("documents", bson.A{"unbounded", "current"})))) // 5624903
				}
				sp = append(sp, bE("output", bD(bE("w", of))))
			} else {
				if rapid.Bool().Draw(t, "udpart") {
					sp = append(sp, bE("partitionBy", "$g"))
				}
				dir := 1
				if rapid.Bool().Draw(t, "uddesc") {
					dir = -1
				}
				sp = append(sp, bE("sortBy", bD(bE("s", dir))))
				out := bson.D{}
				if rapid.Bool().Draw(t, "uduse_i") {
					ifield := bD(bE("$integral", mkArg()))
					if rapid.Bool().Draw(t, "udihaswin") {
						ifield = append(ifield, bE("window", rapid.SampledFrom(derivWins).Draw(t, "udiwin")))
					}
					out = append(out, bE("intg", ifield))
				}
				if rapid.Bool().Draw(t, "uduse_d") || len(out) == 0 {
					dfield := bD(bE("$derivative", mkArg()), bE("window", rapid.SampledFrom(derivWins).Draw(t, "uddwin")))
					out = append(out, bE("deriv", dfield))
				}
				sp = append(sp, bE("output", out))
			}
			spec = sp
		}

		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$setWindowFields", spec)),
			bD(bE("$sort", bD(bE("_id", 1)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- $setWindowFields N family ($minN/$maxN/$firstN/$lastN) over documents windows ---

// genWindowNDoc: a unique _id, a partition key g, a UNIQUE sort key s (a permutation value, for
// deterministic windows), and a single-type int32 field x (sometimes null/missing). int32 is the only
// numeric type so $minN/$maxN ordering ties are byte-identical (which equal instance is kept is then
// immaterial); $minN/$maxN skip nullish, $firstN/$lastN keep window order and map missing→null.
func genWindowNDoc(t *rapid.T, id, s int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "nwg"))))
	d.Set("s", value.Int32(int32(s)))
	switch rapid.IntRange(0, 4).Draw(t, "nwxk") {
	case 0:
		// x missing
	case 1:
		d.Set("x", value.Null{})
	default:
		d.Set("x", value.Int32(int32(rapid.IntRange(0, 9).Draw(t, "nwx"))))
	}
	return mustRawDoc(d)
}

// genWindowNField builds a $minN/$maxN/$firstN/$lastN output statement {op: {input, n}, window?}.
func genWindowNField(t *rapid.T, op string) bson.D {
	body := bD(bE(op, bD(bE("input", "$x"), bE("n", int32(rapid.IntRange(1, 4).Draw(t, "nwn_"+op))))))
	if w := rapid.SampledFrom(windowSpecs).Draw(t, "nww_"+op); w != nil {
		body = append(body, bE("window", w))
	}
	return body
}

// genWindowNSpec builds a $setWindowFields spec exercising the N family, occasionally a deliberately
// invalid one to pin the parse / n-value codes (window functions use the CLASSIC validateN codes
// 5787902/5787903/5787908, not $group's SBE 7548606; an array spec is the object-expected 5787900, not
// $group's structural 40237).
func genWindowNSpec(t *rapid.T) any {
	if rapid.IntRange(0, 6).Draw(t, "nwinvalid") == 0 {
		op := rapid.SampledFrom([]string{"$minN", "$maxN", "$firstN", "$lastN"}).Draw(t, "nwbadop")
		sb := bD(bE("sortBy", bD(bE("s", 1))))
		return rapid.SampledFrom([]any{
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("r", bD(bE(op, bD(bE("input", "$x"), bE("n", int32(0))))))))),                      // n=0 → 5787908
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("r", bD(bE(op, bD(bE("input", "$x"), bE("n", int32(-2))))))))),                     // n<0 → 5787908
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("r", bD(bE(op, bD(bE("input", "$x"), bE("n", 2.5)))))))),                           // fractional → 5787903
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("r", bD(bE(op, bD(bE("input", "$x"), bE("n", "x")))))))),                           // non-numeric → 5787902
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("r", bD(bE(op, bD(bE("input", "$x")))))))),                                         // missing n → 5787906
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("r", bD(bE(op, bD(bE("n", int32(2))))))))),                                         // missing input → 5787907
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("r", bD(bE(op, bD(bE("input", "$x"), bE("n", int32(2)), bE("bad", int32(1))))))))), // unknown arg → 5787901
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("r", bD(bE(op, int32(5))))))),                                                      // spec not object → 5787900/5787801
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("r", bD(bE(op, bson.A{int32(1), int32(2)})))))),                                    // array spec → 5787900 (no 40237 in window)
			append(sb, bE("output", bD(bE("r", bD(bE(op, bD(bE("input", "$x"), bE("n", int32(2)))), bE("nope", int32(1))))))),                      // unexpected window-fn arg → 9
		}).Draw(t, "nwbad")
	}
	spec := bson.D{}
	if rapid.Bool().Draw(t, "nwpart") {
		spec = append(spec, bE("partitionBy", "$g"))
	}
	dir := 1
	if rapid.Bool().Draw(t, "nwdesc") {
		dir = -1
	}
	spec = append(spec, bE("sortBy", bD(bE("s", dir))))
	out := bson.D{}
	for _, oc := range []struct{ field, op string }{{"rmn", "$minN"}, {"rmx", "$maxN"}, {"rfn", "$firstN"}, {"rln", "$lastN"}} {
		if rapid.Bool().Draw(t, "nwuse_"+oc.field) {
			out = append(out, bE(oc.field, genWindowNField(t, oc.op)))
		}
	}
	if len(out) == 0 {
		out = append(out, bE("rmn", genWindowNField(t, "$minN")))
	}
	spec = append(spec, bE("output", out))
	return spec
}

// TestDiffWindowN: random $minN/$maxN/$firstN/$lastN over documents windows must agree with the oracle on
// the per-document arrays (value-exact, array-order-sensitive) and on the parse/n-value error codes.
func TestDiffWindowN(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		perm := make([]int, n)
		for i := range perm {
			perm[i] = i
		}
		for i := n - 1; i > 0; i-- {
			j := rapid.IntRange(0, i).Draw(t, "perm")
			perm[i], perm[j] = perm[j], perm[i]
		}
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genWindowNDoc(t, i, perm[i])
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$setWindowFields", genWindowNSpec(t))),
			bD(bE("$sort", bD(bE("_id", 1)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- $setWindowFields top/bottom family ($top/$bottom/$topN/$bottomN) over documents windows ---

// genWindowTBDoc: a unique _id, partition key g, UNIQUE window sort key s, an inner sort field t (small
// range → ties, resolved by appending the unique _id to the inner sortBy), and an output payload o.
func genWindowTBDoc(t *rapid.T, id, s int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "twg"))))
	d.Set("s", value.Int32(int32(s)))
	if rapid.IntRange(0, 3).Draw(t, "twtk") != 0 {
		d.Set("t", value.Int32(int32(rapid.IntRange(0, 4).Draw(t, "twt"))))
	}
	if rapid.IntRange(0, 4).Draw(t, "twok") != 0 {
		d.Set("o", value.Int32(int32(rapid.IntRange(0, 20).Draw(t, "two"))))
	}
	return mustRawDoc(d)
}

// genWindowTBSpec builds a $setWindowFields spec exercising the top/bottom family. The inner sortBy ends
// in the unique _id (a total order → no within-window ties → deterministic boundary outputs).
func genWindowTBSpec(t *rapid.T) any {
	op := rapid.SampledFrom([]string{"$top", "$bottom", "$topN", "$bottomN"}).Draw(t, "twop")
	single := op == "$top" || op == "$bottom"
	innerSort := rapid.SampledFrom([]bson.D{
		bD(bE("t", 1), bE("_id", 1)), bD(bE("t", -1), bE("_id", 1)), bD(bE("_id", 1)), bD(bE("_id", -1)),
	}).Draw(t, "twinner")
	output := rapid.SampledFrom([]any{"$o", "$_id", "$$ROOT"}).Draw(t, "twout")
	inner := bson.D{bE("output", output), bE("sortBy", innerSort)}
	if !single {
		inner = append(inner, bE("n", int32(rapid.IntRange(1, 4).Draw(t, "twn"))))
	}
	body := bD(bE(op, inner))
	if w := rapid.SampledFrom(windowSpecs).Draw(t, "tww"); w != nil {
		body = append(body, bE("window", w))
	}
	spec := bson.D{}
	if rapid.Bool().Draw(t, "twpart") {
		spec = append(spec, bE("partitionBy", "$g"))
	}
	dir := 1
	if rapid.Bool().Draw(t, "twdesc") {
		dir = -1
	}
	spec = append(spec, bE("sortBy", bD(bE("s", dir))))
	spec = append(spec, bE("output", bD(bE("r", body))))
	return spec
}

// TestDiffWindowTopBottom: random $top/$bottom/$topN/$bottomN over documents windows must agree with the
// oracle on the per-document boundary output values (value-exact, array-order-sensitive).
func TestDiffWindowTopBottom(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		perm := make([]int, n)
		for i := range perm {
			perm[i] = i
		}
		for i := n - 1; i > 0; i-- {
			j := rapid.IntRange(0, i).Draw(t, "perm")
			perm[i], perm[j] = perm[j], perm[i]
		}
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genWindowTBDoc(t, i, perm[i])
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$setWindowFields", genWindowTBSpec(t))),
			bD(bE("$sort", bD(bE("_id", 1)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- $setWindowFields range-based windows (select by sortBy value, not document position) ---

// genWindowRangeDoc: a unique _id, partition key g, a SPARSE unique sort key s (distinct values drawn
// from a wider range so range windows include varying document counts and have gaps), a numeric field n
// for $sum/$avg, and a scalar v for $min/$max/$push.
func genWindowRangeDoc(t *rapid.T, id, s int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "rwg"))))
	d.Set("s", value.Int32(int32(s)))
	if rapid.IntRange(0, 3).Draw(t, "rwnp") != 0 {
		d.Set("n", genSumInput(t))
	}
	if rapid.IntRange(0, 9).Draw(t, "rwvp") != 0 {
		d.Set("v", genWindowScalar(t))
	}
	return mustRawDoc(d)
}

// rangeWindowSpecs is the curated set of valid range-based window bounds: 'unbounded'/'current'/numeric
// (including fractional) offsets applied to the sortBy value. Forward-ordered so all are valid.
var rangeWindowSpecs = []any{
	bD(bE("range", bson.A{"unbounded", "unbounded"})),
	bD(bE("range", bson.A{"unbounded", "current"})),
	bD(bE("range", bson.A{"unbounded", 2})),
	bD(bE("range", bson.A{"current", "unbounded"})),
	bD(bE("range", bson.A{-2, "unbounded"})),
	bD(bE("range", bson.A{"current", "current"})),
	bD(bE("range", bson.A{-2, 2})),
	bD(bE("range", bson.A{-1, 3})),
	bD(bE("range", bson.A{0, 5})),
	bD(bE("range", bson.A{-3, 0})),
	bD(bE("range", bson.A{-1, 1})),
	bD(bE("range", bson.A{-1.5, 1.5})),
	bD(bE("range", bson.A{-0.5, 2.5})),
}

// genRangeField builds an output statement {op: arg, window: {range: …}} for an op over a range window.
func genRangeWinField(t *rapid.T, name, op, arg string) bson.D {
	var body bson.D
	if op == "$count" {
		body = bD(bE(op, bD()))
	} else {
		body = bD(bE(op, arg))
	}
	body = append(body, bE("window", rapid.SampledFrom(rangeWindowSpecs).Draw(t, "rwwin_"+name)))
	return body
}

// genWindowRangeSpec builds a $setWindowFields spec using range windows (sortBy must be ascending),
// occasionally a deliberately invalid one to pin the range sortBy / bounds codes.
func genWindowRangeSpec(t *rapid.T) any {
	if rapid.IntRange(0, 7).Draw(t, "rwinvalid") == 0 {
		return rapid.SampledFrom([]any{
			bD(bE("sortBy", bD(bE("s", -1))), bE("output", bD(bE("w", bD(bE("$sum", "$n"), bE("window", bD(bE("range", bson.A{-1, 1})))))))),              // 8947401 range needs ascending sortBy
			bD(bE("output", bD(bE("w", bD(bE("$sum", "$n"), bE("window", bD(bE("range", bson.A{-1, 1})))))))),                                             // 5339902 range needs a sortBy
			bD(bE("sortBy", bD(bE("s", 1), bE("_id", 1))), bE("output", bD(bE("w", bD(bE("$sum", "$n"), bE("window", bD(bE("range", bson.A{-1, 1})))))))), // 5339902 range needs a single-field sortBy
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$sum", "$n"), bE("window", bD(bE("range", bson.A{2, -2})))))))),               // 5339900 bounds out of order
		}).Draw(t, "rwbad")
	}
	spec := bson.D{}
	if rapid.Bool().Draw(t, "rwpart") {
		spec = append(spec, bE("partitionBy", "$g"))
	}
	spec = append(spec, bE("sortBy", bD(bE("s", 1)))) // range requires an ascending sortBy
	out := bson.D{}
	ops := []struct{ name, op, arg string }{
		{"ws", "$sum", "$n"}, {"wa", "$avg", "$n"}, {"wmn", "$min", "$v"}, {"wmx", "$max", "$v"},
		{"wp", "$push", "$v"}, {"wc", "$count", ""}, {"wf", "$first", "$v"}, {"wl", "$last", "$v"},
	}
	for _, o := range ops {
		if rapid.Bool().Draw(t, "rwuse_"+o.name) {
			out = append(out, bE(o.name, genRangeWinField(t, o.name, o.op, o.arg)))
		}
	}
	if rapid.Bool().Draw(t, "rwuse_n") { // a $minN over a range window exercises the N family + range spans
		out = append(out, bE("wn", bD(bE("$minN", bD(bE("input", "$v"), bE("n", int32(2)))), bE("window", rapid.SampledFrom(rangeWindowSpecs).Draw(t, "rwnwin")))))
	}
	if len(out) == 0 {
		out = append(out, bE("wc", genRangeWinField(t, "wc", "$count", "")))
	}
	spec = append(spec, bE("output", out))
	return spec
}

// TestDiffWindowRange: random range-based windows ($sum/$avg/$min/$max/$count/$push/$first/$last/$minN)
// over a sparse unique ascending sortBy must agree with the oracle per-document (value-exact,
// field-order-insensitive). The window is selected by sortBy VALUE, so the sparse key creates windows of
// varying size; a trailing $sort on _id orders the output. Invalid specs pin the range parse codes.
func TestDiffWindowRange(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		used := map[int]bool{}
		svals := make([]int, n)
		for i := range svals {
			for {
				x := rapid.IntRange(0, 4*n).Draw(t, "sval")
				if !used[x] {
					used[x], svals[i] = true, x
					break
				}
			}
		}
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genWindowRangeDoc(t, i, svals[i])
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$setWindowFields", genWindowRangeSpec(t))),
			bD(bE("$sort", bD(bE("_id", 1)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- $setWindowFields range windows with a time 'unit' (calendar dateAdd boundaries) ---

// genWindowRangeUnitDoc mirrors genWindowRangeDoc but with a Date sortBy s (passed in, strictly
// increasing) — the corpus for time-unit range windows. n is the byte-exact $sum/$avg input, v the
// $min/$max/$push scalar.
func genWindowRangeUnitDoc(t *rapid.T, id int, sMillis int64) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "ruwg"))))
	d.Set("s", value.Datetime(sMillis))
	if rapid.IntRange(0, 3).Draw(t, "ruwnp") != 0 {
		d.Set("n", genSumInput(t))
	}
	if rapid.IntRange(0, 9).Draw(t, "ruwvp") != 0 {
		d.Set("v", genWindowScalar(t))
	}
	return mustRawDoc(d)
}

// TestDiffWindowRangeUnit: time-unit range windows ({range: [lo,hi], unit: U}) over an ascending Date
// sortBy must agree with the oracle per-document (value-exact, field-order-insensitive — the window is
// selected by calendar-dateAdd boundaries, so membership and the byte-exact $sum slide depend on moncko's
// dateAdd matching mongod's). The Date keys are day-spaced with varied gaps and the units span fixed
// (day/week) and calendar (month/quarter/year) lengths. Error modes pin: the parse codes (fractional/
// bogus/non-string unit, bounds out of order, an extra window field) and the runtime 5429413 for a
// unitless range over a Date sortBy.
func TestDiffWindowRangeUnit(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	unitRangeSpecs := []bson.D{
		bD(bE("range", bson.A{"unbounded", "unbounded"}), bE("unit", "day")),
		bD(bE("range", bson.A{"unbounded", "current"}), bE("unit", "week")),
		bD(bE("range", bson.A{"current", "unbounded"}), bE("unit", "month")),
		bD(bE("range", bson.A{-1, 1}), bE("unit", "week")),
		bD(bE("range", bson.A{-2, 0}), bE("unit", "week")),
		bD(bE("range", bson.A{0, 1}), bE("unit", "month")),
		bD(bE("range", bson.A{-1, 0}), bE("unit", "month")),
		bD(bE("range", bson.A{-1, 1}), bE("unit", "month")),
		bD(bE("range", bson.A{0, 1}), bE("unit", "quarter")),
		bD(bE("range", bson.A{-1, 0}), bE("unit", "year")),
		bD(bE("range", bson.A{"current", "current"}), bE("unit", "day")),
		bD(bE("range", bson.A{-5, 5}), bE("unit", "day")),
	}
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		mode := rapid.IntRange(0, 9).Draw(t, "ruwmode") // 0 badParse, 1 noUnitOnDate, else valid
		n := rapid.IntRange(1, 8).Draw(t, "ruwndocs")
		base := int64(1577836800000) // 2020-01-01T00:00:00Z
		cum := int64(0)
		docs := make([]bson.Raw, n)
		for i := 0; i < n; i++ {
			cum += int64(rapid.IntRange(1, 12).Draw(t, "ruwgap")) // strictly increasing, varied day gaps
			docs[i] = genWindowRangeUnitDoc(t, i, base+cum*86400000)
		}
		insertBoth(t, b, coll, docs)

		var spec any
		switch mode {
		case 0: // parse-error probes
			spec = rapid.SampledFrom([]any{
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$sum", "$n"), bE("window", bD(bE("range", bson.A{-1.5, 1}), bE("unit", "day")))))))),               // 9 must be an integer
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$sum", "$n"), bE("window", bD(bE("range", bson.A{-1, 1}), bE("unit", "fortnight")))))))),           // 9 unknown unit
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$sum", "$n"), bE("window", bD(bE("range", bson.A{-1, 1}), bE("unit", 5)))))))),                     // 9 unit not a string
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$sum", "$n"), bE("window", bD(bE("range", bson.A{2, -2}), bE("unit", "day")))))))),                 // 5339900 bounds out of order
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$sum", "$n"), bE("window", bD(bE("range", bson.A{-1, 1}), bE("unit", "day"), bE("bogus", 1)))))))), // 9 unit cannot have other fields besides range
			}).Draw(t, "ruwbad")
		case 1: // a unitless range over a Date sortBy parses, then fails at runtime
			spec = bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$sum", "$n"), bE("window", bD(bE("range", bson.A{-1, 1}))))))))
		default:
			sp := bson.D{}
			if rapid.Bool().Draw(t, "ruwpart") {
				sp = append(sp, bE("partitionBy", "$g"))
			}
			sp = append(sp, bE("sortBy", bD(bE("s", 1)))) // range requires an ascending sortBy
			out := bson.D{}
			ops := []struct{ name, op, arg string }{
				{"ws", "$sum", "$n"}, {"wa", "$avg", "$n"}, {"wmn", "$min", "$v"}, {"wmx", "$max", "$v"},
				{"wp", "$push", "$v"}, {"wc", "$count", ""}, {"wf", "$first", "$v"}, {"wl", "$last", "$v"},
			}
			for _, o := range ops {
				if rapid.Bool().Draw(t, "ruwuse_"+o.name) {
					var body bson.D
					if o.op == "$count" {
						body = bD(bE(o.op, bD()))
					} else {
						body = bD(bE(o.op, o.arg))
					}
					body = append(body, bE("window", rapid.SampledFrom(unitRangeSpecs).Draw(t, "ruwwin_"+o.name)))
					out = append(out, bE(o.name, body))
				}
			}
			if len(out) == 0 {
				out = append(out, bE("wc", bD(bE("$count", bD()), bE("window", rapid.SampledFrom(unitRangeSpecs).Draw(t, "ruwwin0")))))
			}
			sp = append(sp, bE("output", out))
			spec = sp
		}

		pipeline := bson.A{
			bD(bE("$setWindowFields", spec)),
			bD(bE("$sort", bD(bE("_id", 1)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- $setWindowFields $covariancePop/$covarianceSamp over documents windows ---

// genWindowCovNum draws a finite numeric (int32/int64/finite double, small range) for a covariance
// input; non-finite values are out of scope (windowCovariance's note).
func genWindowCovNum(t *rapid.T, label string) value.Value {
	switch rapid.IntRange(0, 5).Draw(t, label+"k") {
	case 0:
		return value.Int64(int64(rapid.IntRange(-30, 30).Draw(t, label+"64")))
	case 1:
		return value.Double(float64(rapid.IntRange(-30, 30).Draw(t, label+"d")))
	case 2:
		return value.Double(float64(rapid.IntRange(-100000, 100000).Draw(t, label+"f")) / 7.0) // fractional
	case 3: // a large int64 (>2^53): the means use a type-exact RemovableSum (AddLong), so still byte-exact
		return value.Int64(rapid.SampledFrom([]int64{int64(1) << 58, -(int64(1) << 58), (int64(1) << 53) + 3}).Draw(t, label+"b"))
	default:
		return value.Int32(int32(rapid.IntRange(-30, 30).Draw(t, label+"32")))
	}
}

// genWindowCovDoc: a unique _id, partition key g, UNIQUE sort key s, and the finite numeric pair (x, y)
// (each sometimes missing → that document's pair is not counted, like mongod's validateValue).
func genWindowCovDoc(t *rapid.T, id, s int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "cwg"))))
	d.Set("s", value.Int32(int32(s)))
	if rapid.IntRange(0, 4).Draw(t, "cwxp") != 0 {
		d.Set("x", genWindowCovNum(t, "cwx"))
	}
	if rapid.IntRange(0, 4).Draw(t, "cwyp") != 0 {
		d.Set("y", genWindowCovNum(t, "cwy"))
	}
	return mustRawDoc(d)
}

// genWindowCovField builds a $covariancePop/$covarianceSamp output statement over the pair [$x, $y] with
// a random documents window.
func genWindowCovField(t *rapid.T, op string) bson.D {
	body := bD(bE(op, bson.A{"$x", "$y"}))
	if w := rapid.SampledFrom(windowSpecs).Draw(t, "cw_"+op); w != nil {
		body = append(body, bE("window", w))
	}
	return body
}

// TestDiffWindowCovariance: random $covariancePop/$covarianceSamp over documents windows must agree with
// the oracle BYTE-EXACTLY (logicalSpec()). windowCovariance replays mongod's online single-pass
// add/remove covariance over the removable slide (the means as DoubleDouble RemovableSums, cXY a
// DoubleDoubleSummation), so the compensated sums match bit-for-bit. Covariance's getValue is shared by
// both executors and is always Double, so all window forms are exercised.
func TestDiffWindowCovariance(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		perm := make([]int, n)
		for i := range perm {
			perm[i] = i
		}
		for i := n - 1; i > 0; i-- {
			j := rapid.IntRange(0, i).Draw(t, "perm")
			perm[i], perm[j] = perm[j], perm[i]
		}
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genWindowCovDoc(t, i, perm[i])
		}
		insertBoth(t, b, coll, docs)
		spec := bson.D{}
		if rapid.Bool().Draw(t, "cwpart") {
			spec = append(spec, bE("partitionBy", "$g"))
		}
		dir := 1
		if rapid.Bool().Draw(t, "cwdesc") {
			dir = -1
		}
		spec = append(spec, bE("sortBy", bD(bE("s", dir))))
		out := bson.D{}
		if rapid.Bool().Draw(t, "cwuse_cp") {
			out = append(out, bE("cp", genWindowCovField(t, "$covariancePop")))
		}
		if rapid.Bool().Draw(t, "cwuse_cs") || len(out) == 0 {
			out = append(out, bE("cs", genWindowCovField(t, "$covarianceSamp")))
		}
		spec = append(spec, bE("output", out))
		pipeline := bson.A{
			bD(bE("$setWindowFields", spec)),
			bD(bE("$sort", bD(bE("_id", 1)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- N-accumulators ($minN/$maxN/$firstN/$lastN) differential. The input field x is a single numeric
// type (int32) plus null/missing, so $minN/$maxN ordering ties are byte-identical (which equal
// instance is kept is then immaterial); $minN/$maxN skip nullish, $firstN/$lastN keep order and map
// missing→null. The leading $sort fixes the input order for $firstN/$lastN. ---

func genNAccDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "nag"))))
	switch rapid.IntRange(0, 4).Draw(t, "naxk") {
	case 0:
		// x missing
	case 1:
		d.Set("x", value.Null{})
	default:
		d.Set("x", value.Int32(int32(rapid.IntRange(0, 9).Draw(t, "nax"))))
	}
	return mustRawDoc(d)
}

func genNAccSpec(t *rapid.T) any {
	if rapid.IntRange(0, 6).Draw(t, "nainvalid") == 0 {
		op := rapid.SampledFrom([]string{"$minN", "$maxN", "$firstN", "$lastN"}).Draw(t, "nabadop")
		return rapid.SampledFrom([]any{
			bD(bE("_id", "$g"), bE("r", bD(bE(op, bD(bE("input", "$x"), bE("n", int32(0))))))),                      // n=0 → 5787908
			bD(bE("_id", "$g"), bE("r", bD(bE(op, bD(bE("input", "$x"), bE("n", int32(-2))))))),                     // n<0 → 5787908
			bD(bE("_id", "$g"), bE("r", bD(bE(op, bD(bE("input", "$x"), bE("n", 2.5)))))),                           // fractional → 5787903
			bD(bE("_id", "$g"), bE("r", bD(bE(op, bD(bE("input", "$x"), bE("n", "x")))))),                           // non-numeric → 5787902
			bD(bE("_id", "$g"), bE("r", bD(bE(op, bD(bE("input", "$x")))))),                                         // missing n → 5787906
			bD(bE("_id", "$g"), bE("r", bD(bE(op, bD(bE("n", int32(2))))))),                                         // missing input → 5787907
			bD(bE("_id", "$g"), bE("r", bD(bE(op, bD(bE("input", "$x"), bE("n", int32(2)), bE("bad", int32(1))))))), // unknown arg → 5787901
			bD(bE("_id", "$g"), bE("r", bD(bE(op, int32(5))))),                                                      // spec not object → 5787900/5787801
			bD(bE("_id", "$g"), bE("r", bD(bE(op, bson.A{int32(1), int32(2)})))),                                    // array spec → 40237 (unary check precedes the N parser)
		}).Draw(t, "nabad")
	}
	spec := bson.D{bE("_id", "$g")}
	for _, oc := range []struct{ field, op string }{{"rmn", "$minN"}, {"rmx", "$maxN"}, {"rfn", "$firstN"}, {"rln", "$lastN"}} {
		if rapid.Bool().Draw(t, "nause_"+oc.field) {
			k := int32(rapid.IntRange(1, 5).Draw(t, "nak_"+oc.field))
			spec = append(spec, bE(oc.field, bD(bE(oc.op, bD(bE("input", "$x"), bE("n", k))))))
		}
	}
	if len(spec) == 1 {
		spec = append(spec, bE("rmn", bD(bE("$minN", bD(bE("input", "$x"), bE("n", int32(2)))))))
	}
	return spec
}

// TestDiffGroupNRapid: random $minN/$maxN/$firstN/$lastN over a curated corpus must agree with the
// oracle on the grouped arrays (value-exact, order-sensitive) and on the parse/validation error codes.
func TestDiffGroupNRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genNAccDoc(t, i)
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))), // fix input order ($firstN/$lastN determinism)
			bD(bE("$group", genNAccSpec(t))),
			bD(bE("$sort", bD(bE("_id", 1)))), // order the groups for a deterministic compare
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- $top/$bottom/$topN/$bottomN differential. $top/$topN keep the first n in sortBy order,
// $bottom/$bottomN the last n; a missing sort field sorts as null and a missing output upconverts to
// null. Every sortBy ENDS WITH the unique _id, so the sort order is total: a sort-key tie on s/t is
// broken deterministically and the boundary selection + output order are fully defined. (When the sort
// key genuinely ties, mongod's tie order is non-contractual — SBE differs from the classic multimap's
// FIFO — so the corpus avoids that, the same way the $min/$max and N-accumulator corpora do.) ---

func genTopBottomDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "tbg"))))
	switch rapid.IntRange(0, 4).Draw(t, "tbsk") {
	case 0:
		// s missing → sorts as null
	case 1:
		d.Set("s", value.Null{})
	default:
		d.Set("s", value.Int32(int32(rapid.IntRange(0, 4).Draw(t, "tbs")))) // small range → ties
	}
	if rapid.IntRange(0, 3).Draw(t, "tbtk") != 0 {
		d.Set("t", value.Int32(int32(rapid.IntRange(0, 4).Draw(t, "tbt")))) // second sort field
	}
	if rapid.IntRange(0, 4).Draw(t, "tbok") != 0 {
		d.Set("o", value.Int32(int32(rapid.IntRange(0, 20).Draw(t, "tbo")))) // output payload, sometimes missing
	}
	return mustRawDoc(d)
}

func genTopBottomSpec(t *rapid.T) any {
	if rapid.IntRange(0, 6).Draw(t, "tbinvalid") == 0 {
		sb := bD(bE("s", 1))
		return rapid.SampledFrom([]any{
			bD(bE("_id", "$g"), bE("r", bD(bE("$topN", int32(5))))),                                                                           // spec not object → 5788001
			bD(bE("_id", "$g"), bE("r", bD(bE("$topN", bD(bE("output", "$_id"), bE("sortBy", sb)))))),                                         // N missing n → 5788003
			bD(bE("_id", "$g"), bE("r", bD(bE("$topN", bD(bE("n", int32(2)), bE("sortBy", sb)))))),                                            // missing output → 5788004
			bD(bE("_id", "$g"), bE("r", bD(bE("$topN", bD(bE("n", int32(2)), bE("output", "$_id")))))),                                        // missing sortBy → 5788005
			bD(bE("_id", "$g"), bE("r", bD(bE("$topN", bD(bE("n", int32(2)), bE("output", "$_id"), bE("sortBy", sb), bE("bad", int32(1))))))), // unknown arg → 5788002
			bD(bE("_id", "$g"), bE("r", bD(bE("$top", bD(bE("n", int32(2)), bE("output", "$_id"), bE("sortBy", sb)))))),                       // single + n → 5788002
			bD(bE("_id", "$g"), bE("r", bD(bE("$topN", bD(bE("n", int32(0)), bE("output", "$_id"), bE("sortBy", sb)))))),                      // n=0 → 7548606
			bD(bE("_id", "$g"), bE("r", bD(bE("$bottomN", bD(bE("n", 2.5), bE("output", "$_id"), bE("sortBy", sb)))))),                        // fractional n → 7548606
			bD(bE("_id", "$g"), bE("r", bD(bE("$topN", bD(bE("n", int32(2)), bE("output", "$_id"), bE("sortBy", bD(bE("s", int32(0))))))))),   // bad direction 0 → 15975
			bD(bE("_id", "$g"), bE("r", bD(bE("$topN", bD(bE("n", int32(2)), bE("output", "$_id"), bE("sortBy", bD(bE("s", int32(2))))))))),   // bad direction 2 → 15975
			bD(bE("_id", "$g"), bE("r", bD(bE("$topN", bson.A{1, 2})))),                                                                       // array spec → 40237 (unary check precedes the top/bottom parser)
		}).Draw(t, "tbbad")
	}
	op := rapid.SampledFrom([]string{"$top", "$bottom", "$topN", "$bottomN"}).Draw(t, "tbop")
	single := op == "$top" || op == "$bottom"
	// Each sortBy ends with the unique _id → a total order (no observable ties; see the section note).
	sortBy := rapid.SampledFrom([]bson.D{
		bD(bE("s", 1), bE("_id", 1)), bD(bE("s", -1), bE("_id", 1)),
		bD(bE("s", 1), bE("t", -1), bE("_id", 1)), bD(bE("t", 1), bE("s", -1), bE("_id", -1)),
		bD(bE("_id", 1)), bD(bE("_id", -1)),
	}).Draw(t, "tbsort")
	output := rapid.SampledFrom([]any{"$_id", "$o", "$$ROOT"}).Draw(t, "tbout")
	inner := bson.D{bE("output", output), bE("sortBy", sortBy)}
	if !single {
		inner = append(inner, bE("n", int32(rapid.IntRange(1, 4).Draw(t, "tbn"))))
	}
	var id any = "$g"
	if rapid.Bool().Draw(t, "tbsingleid") {
		id = nil // a single group
	}
	return bD(bE("_id", id), bE("r", bD(bE(op, inner))))
}

// TestDiffGroupTopBottomRapid: random $top/$bottom/$topN/$bottomN over a curated corpus must agree with
// the oracle on the boundary output values (value-exact, array-order-sensitive — logicalSpec())
// and on the parse/sort-pattern/n-value error codes.
func TestDiffGroupTopBottomRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 10).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genTopBottomDoc(t, i)
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))), // input order is immaterial (total sort order); exercises $sort→$group
			bD(bE("$group", genTopBottomSpec(t))),
			bD(bE("$sort", bD(bE("_id", 1)))), // order the groups for a deterministic compare
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- $stdDevPop/$stdDevSamp differential. mongod accumulates via Welford's online algorithm
// (accumulator_std_dev.cpp / sbe aggStdDevImpl — identical operations, same order), which moncko
// replicates operation-for-operation, so m2 and sqrt(m2/adjusted) are BYTE-IDENTICAL (the result is
// compared exactly, logicalSpec() — empirically the SBE path does not block-parallelize the
// Welford here, so there is no ULP divergence). $stdDevPop of an empty group and $stdDevSamp of <2 values
// are null; non-numeric inputs are skipped. The leading $sort fixes the accumulation order. ---

func genStdDevDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "sdg"))))
	switch rapid.IntRange(0, 8).Draw(t, "sdxk") {
	case 0:
		// x missing → skipped
	case 1:
		d.Set("x", value.Null{}) // non-numeric → skipped
	case 2, 3:
		d.Set("x", value.Int32(int32(rapid.IntRange(-50, 50).Draw(t, "sdx32"))))
	case 4:
		d.Set("x", value.Int64(int64(rapid.IntRange(-50, 50).Draw(t, "sdx64"))))
	case 5: // a large int64 (>2^53): $group's Welford coerces to double immediately, so still byte-exact
		d.Set("x", value.Int64(rapid.SampledFrom([]int64{int64(1) << 60, -(int64(1) << 60), math.MaxInt64, math.MinInt64}).Draw(t, "sdx64b")))
	case 6:
		d.Set("x", value.Double(float64(rapid.IntRange(-1000, 1000).Draw(t, "sdxf"))/7.0)) // a fractional double
	case 7:
		d.Set("x", value.Double(float64(rapid.IntRange(-500, 500).Draw(t, "sdxd"))))
	default: // a non-finite double → NaN result (Welford)
		d.Set("x", value.Double(rapid.SampledFrom([]float64{math.NaN(), math.Inf(1), math.Inf(-1)}).Draw(t, "sdxnf")))
	}
	return mustRawDoc(d)
}

func genStdDevSpec(t *rapid.T) any {
	if rapid.IntRange(0, 7).Draw(t, "sdinvalid") == 0 {
		op := rapid.SampledFrom([]string{"$stdDevPop", "$stdDevSamp"}).Draw(t, "sdbadop")
		return bD(bE("_id", "$g"), bE("r", bD(bE(op, bson.A{"$x", "$x"})))) // array arg → unary operator (40237)
	}
	spec := bson.D{}
	if rapid.Bool().Draw(t, "sdsingleid") {
		spec = append(spec, bE("_id", nil))
	} else {
		spec = append(spec, bE("_id", "$g"))
	}
	spec = append(spec, bE("sp", bD(bE("$stdDevPop", "$x"))))
	spec = append(spec, bE("ss", bD(bE("$stdDevSamp", "$x"))))
	return spec
}

// TestDiffGroupStdDevRapid: random $stdDevPop/$stdDevSamp over a numeric corpus must agree with the
// oracle on the standard deviation (within a relative tolerance — the result is irrational) and on the
// null cases, and an array argument must fail with the same unary-operator code.
func TestDiffGroupStdDevRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 10).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genStdDevDoc(t, i)
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))), // fix the accumulation order
			bD(bE("$group", genStdDevSpec(t))),
			bD(bE("$sort", bD(bE("_id", 1)))), // order the groups for a deterministic compare
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- $percentile/$median differential. v8.0 uses the t-digest "approximate" method, but for the small
// groups a $group sees (far below the t-digest compaction delta) every value stays its own weight-1
// centroid, so the result is the EXACT nearest-rank percentile (sorted[ceil(n*p)-1], p<=0→min), and the
// selected value (coerced to double) is byte-identical to the oracle, so it is compared exactly
// (logicalSpec()). $percentile returns an array (one value per p; N nulls if the group has no
// numeric value); $median a scalar (null if empty). p stays strictly in [0, 1): the pinned mongo:8.0
// release computes percentiles via computeTrueRank without the p>=1.0 → n-1 guard added later on v8.0, so
// p==1.0 reads one past the end and returns DBL_MIN garbage — for $group too, not just window $percentile
// (the old relative-tolerance compare masked it, since DBL_MIN ≈ 0). moncko returns the spec-correct max;
// that single boundary is excluded from the differential. ---

func genPercentileDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "pcg"))))
	switch rapid.IntRange(0, 6).Draw(t, "pcxk") {
	case 0:
		// x missing → skipped
	case 1:
		d.Set("x", value.Null{}) // non-numeric → skipped
	case 2:
		d.Set("x", value.Double(float64(rapid.IntRange(-100000, 100000).Draw(t, "pcxf"))/7.0)) // fractional
	case 3: // a large int64 (>2^53): nearest-rank selects it, coerced to double on both sides
		d.Set("x", value.Int64(rapid.SampledFrom([]int64{int64(1) << 58, -(int64(1) << 58), (int64(1) << 53) + 5}).Draw(t, "pcxb")))
	default:
		d.Set("x", value.Int32(int32(rapid.IntRange(-20, 20).Draw(t, "pcx"))))
	}
	return mustRawDoc(d)
}

func genPercentileSpec(t *rapid.T) any {
	if rapid.IntRange(0, 4).Draw(t, "pcinvalid") == 0 {
		return rapid.SampledFrom([]any{
			bD(bE("_id", "$g"), bE("r", bD(bE("$percentile", bson.A{1, 2})))),                                                                           // array arg → 40237
			bD(bE("_id", "$g"), bE("r", bD(bE("$percentile", bD(bE("input", "$x"), bE("p", bson.A{1.5}), bE("method", "approximate")))))),               // p out of range → 7750303
			bD(bE("_id", "$g"), bE("r", bD(bE("$percentile", bD(bE("input", "$x"), bE("p", bson.A{}), bE("method", "approximate")))))),                  // p empty → 7750301
			bD(bE("_id", "$g"), bE("r", bD(bE("$percentile", bD(bE("input", "$x"), bE("p", 0.5), bE("method", "approximate")))))),                       // p not array → 7750301
			bD(bE("_id", "$g"), bE("r", bD(bE("$percentile", bD(bE("input", "$x"), bE("p", bson.A{"a"}), bE("method", "approximate")))))),               // p non-numeric → 7750302
			bD(bE("_id", "$g"), bE("r", bD(bE("$percentile", bD(bE("input", "$x"), bE("p", bson.A{0.5}), bE("method", "exact")))))),                     // bad method → 2
			bD(bE("_id", "$g"), bE("r", bD(bE("$percentile", bD(bE("input", "$x"), bE("p", bson.A{0.5}), bE("method", "approximate"), bE("bad", 1)))))), // unknown field → 40415
			bD(bE("_id", "$g"), bE("r", bD(bE("$percentile", bD(bE("p", bson.A{0.5}), bE("method", "approximate")))))),                                  // missing input → 40414
			bD(bE("_id", "$g"), bE("r", bD(bE("$percentile", bD(bE("input", "$x"), bE("method", "approximate")))))),                                     // missing p → 40414
			bD(bE("_id", "$g"), bE("r", bD(bE("$median", bD(bE("input", "$x"), bE("method", "approximate"), bE("p", bson.A{0.5})))))),                   // median: p is unknown → 40415
			bD(bE("_id", "$g"), bE("r", bD(bE("$median", bD(bE("input", "$x")))))),                                                                      // median: missing method → 40414
		}).Draw(t, "pcbad")
	}
	var id any = "$g"
	if rapid.Bool().Draw(t, "pcsingleid") {
		id = nil
	}
	if rapid.Bool().Draw(t, "pcmedian") {
		return bD(bE("_id", id), bE("r", bD(bE("$median", bD(bE("input", "$x"), bE("method", "approximate"))))))
	}
	p := rapid.SampledFrom([]bson.A{
		{0.5}, {0.25, 0.75}, {0.0, 0.5, 0.9}, {0.1, 0.9}, {0.99}, {0.0}, // p<1.0: p==1.0 is the mongo:8.0 DBL_MIN bug
	}).Draw(t, "pcp")
	return bD(bE("_id", id), bE("r", bD(bE("$percentile", bD(bE("input", "$x"), bE("p", p), bE("method", "approximate"))))))
}

// TestDiffGroupPercentileRapid: random $percentile/$median over a small numeric corpus must agree with
// the oracle on the nearest-rank percentile values (exact for these group sizes) and on the
// parse/validation error codes.
func TestDiffGroupPercentileRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 12).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genPercentileDoc(t, i)
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$group", genPercentileSpec(t))),
			bD(bE("$sort", bD(bE("_id", 1)))), // order the groups for a deterministic compare
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}
