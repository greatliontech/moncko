//go:build conformance

package mongotest

import (
	"math"
	"testing"

	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"pgregory.net/rapid"
)

// --- arithmetic ($add/$subtract/$multiply/$divide/$mod) differential ---
//
// A dedicated corpus + generator spanning the full numeric surface: int32/int64/double (overflow and
// Int->Long->Double promotion), decimal128 (incl. NaN/±Inf), and dates (date arithmetic in $add/
// $subtract), plus non-numeric (string/bool) and null operands to pin type-mismatch and null-
// propagation parity. The arithmetic result TYPE/representation is not yet observable (no $project), so
// this drives the arithmetic through $expr comparisons (value + error parity); the int/long/double
// result-type rendering and the decimal value are additionally pinned by the value-layer unit tests.

// genArithScalar draws an arithmetic corpus field value: full-range int32/int64/double (rich overflow
// and Int->Long->Double promotion), decimal128 (incl. NaN/±Inf via decimalSamples) and dates (date
// arithmetic), plus occasional non-numeric (string/bool) and null operands.
func genArithScalar(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 12).Draw(t, "akind") {
	case 0, 1, 2:
		return value.Int32(rapid.Int32().Draw(t, "ai32"))
	case 3, 4:
		return value.Int64(rapid.Int64().Draw(t, "ai64"))
	case 5, 6:
		return value.Double(genFloat(t))
	case 7, 8:
		return rapid.SampledFrom(decimalSamples).Draw(t, "adec")
	case 9:
		return value.Datetime(rapid.Int64Range(-1<<40, 1<<40).Draw(t, "adate"))
	case 10:
		return value.Str(rapid.SampledFrom([]string{"x", "5", ""}).Draw(t, "astr"))
	case 11:
		return value.Bool(rapid.Bool().Draw(t, "abool"))
	default:
		return value.Null{}
	}
}

func genArithDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b", "c"} {
		if rapid.IntRange(0, 9).Draw(t, "ap_"+f) != 0 { // ~90% present, exercises missing-operand null too
			d.Set(f, genArithScalar(t))
		}
	}
	return mustRawDoc(d)
}

// genArithConst draws a numeric constant operand; 0 appears so $divide/$mod-by-zero is exercised
// (constant-folded at optimize → parse-time error; both backends must agree), and decimal constants
// drive constant-folded decimal arithmetic.
func genArithConst(t *rapid.T) any {
	switch rapid.IntRange(0, 5).Draw(t, "aconst") {
	case 0:
		return rapid.Int32().Draw(t, "ci32")
	case 1:
		return int64(rapid.Int64().Draw(t, "ci64"))
	case 2:
		return genFloat(t)
	case 3:
		return int32(0)
	case 4:
		d := rapid.SampledFrom(decimalSamples).Draw(t, "cdec").(value.Decimal)
		return bson.NewDecimal128(d.H, d.L)
	default:
		return rapid.SampledFrom([]int32{0, 1, 2, -1, 7}).Draw(t, "csmall")
	}
}

func genArithArr(t *rapid.T, depth, lo, hi int) bson.A {
	n := rapid.IntRange(lo, hi).Draw(t, "an")
	a := make(bson.A, n)
	for i := range a {
		a[i] = genArith(t, depth)
	}
	return a
}

// genArith generates a structurally-valid arithmetic expression over EXACTLY the implemented operators
// ($add/$multiply variadic; $subtract/$divide/$mod binary), with leaves of field paths ($a/$b/$c) or
// numeric constants. It can error at eval (divide/mod by zero, a non-numeric field) — that error parity
// is part of the contract.
func genArith(t *rapid.T, depth int) any {
	if depth <= 0 || rapid.IntRange(0, 2).Draw(t, "aleaf") == 0 {
		if rapid.Bool().Draw(t, "afield") {
			return rapid.SampledFrom([]string{"$a", "$b", "$c"}).Draw(t, "afp")
		}
		return genArithConst(t)
	}
	switch rapid.IntRange(0, 4).Draw(t, "aop") {
	case 0:
		return bD(bE("$add", genArithArr(t, depth-1, 1, 3)))
	case 1:
		return bD(bE("$multiply", genArithArr(t, depth-1, 1, 3)))
	case 2:
		return bD(bE("$subtract", genArithArr(t, depth-1, 2, 2)))
	case 3:
		return bD(bE("$divide", genArithArr(t, depth-1, 2, 2)))
	default:
		return bD(bE("$mod", genArithArr(t, depth-1, 2, 2)))
	}
}

// TestDiffArithmeticRapid: random arithmetic expressions compared via $expr over a random numeric corpus
// must select identical documents on moncko and the oracle (value parity), and when an operand makes the
// arithmetic raise (divide/mod by zero → BadValue/16610, non-numeric → TypeMismatch/16611) both backends
// must fail with the same code (error parity). rapid shrinks any divergence to a minimal corpus + expr.
func TestDiffArithmeticRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	byID := options.Find().SetSort(bson.D{{Key: "_id", Value: 1}})
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genArithDoc(t, i)
		}
		cmp := rapid.SampledFrom([]string{"$eq", "$ne", "$lt", "$lte", "$gt", "$gte"}).Draw(t, "cmp")
		filter := exprD(bD(bE(cmp, bson.A{genArith(t, 3), genArith(t, 3)})))
		seedAndCompareIn(t, b, coll, docs, filter, byID)
	})
}

// --- decimal arithmetic BYTE-fidelity differential ($add/$subtract/$multiply/$divide over decimals) ---

// genDecArithNum draws a decimal128 (incl. decimal NaN/±Inf, which encode canonically) or an int/long
// (exact coercion). Doubles are deliberately EXCLUDED from the byte test: mongod's double→decimal
// coercion assigns a non-contractual NaN payload (Intel BID) and uses a 15-digit cohort, so double⊕
// decimal byte-fidelity isn't a clean contract — its VALUE is covered by TestDiffArithmeticRapid.
func genDecArithNum(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 4).Draw(t, "dk") {
	case 0, 1, 2:
		return rapid.SampledFrom(decimalSamples).Draw(t, "dad")
	case 3:
		return value.Int32(int32(rapid.IntRange(-1000, 1000).Draw(t, "dai")))
	default:
		return value.Int64(int64(rapid.IntRange(-100000, 100000).Draw(t, "dal")))
	}
}

// TestDiffDecimalArithBytesRapid: a $project computing $add/$subtract/$multiply/$divide/$mod where at least
// one operand is a decimal must produce a BYTE-IDENTICAL decimal result on moncko and the oracle — the
// IEEE cohort (coefficient AND exponent), not just the value. This is the decimal-update-bytes win from
// the ericlagergren backend (which preserves mongod's Intel-BID result cohort for +,-,*,/) plus the
// source-grounded bid128_fmod cohort encoder for $mod. A leading $sort fixes the stream so a divide/mod
// by zero error code is deterministic.
func TestDiffDecimalArithBytesRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			d.Set("a", genDecArithNum(t))
			// b is always a decimal, so every op promotes to a decimal result (byte-comparable).
			d.Set("b", rapid.SampledFrom(decimalSamples).Draw(t, "bdec"))
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)
		op := rapid.SampledFrom([]string{"$add", "$subtract", "$multiply", "$divide", "$mod"}).Draw(t, "dop")
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", bD(bE(op, bson.A{"$a", "$b"})))))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
}

// --- math operators ($abs/$ceil/$floor/$sqrt/$exp/$ln/$log10/$log/$pow) differential ---

// genMathNum draws an int32/int64/double for a math operand (NO decimal — decimal math is loud-
// unimplemented, docs/issues/decimal-math-ops.md). It spans the edges: int32/int64 min/max (int64 min
// trips $abs's 28680), NaN/±Inf/-0/fractional doubles, and small positive values (a clean $ln/$log
// domain) plus negatives (which trip $sqrt 28714 / the log positivity codes).
func genMathNum(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 8).Draw(t, "mk") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-100, 100).Draw(t, "mi")))
	case 1:
		return value.Int32(math.MinInt32)
	case 2:
		return value.Int64(int64(rapid.IntRange(-100, 100).Draw(t, "ml")))
	case 3:
		return value.Int64(math.MinInt64) // $abs → 28680
	case 4:
		return value.Int64(math.MaxInt64)
	case 5:
		return value.Double(genFloat(t)) // incl NaN/±Inf/-0
	case 6:
		return value.Double(float64(rapid.IntRange(-50, 50).Draw(t, "mf")) + 0.5)
	case 7:
		return value.Double(float64(rapid.IntRange(1, 20).Draw(t, "mp"))) // positive
	default:
		return value.Int32(int32(rapid.IntRange(-3, 3).Draw(t, "ms")))
	}
}

// genMathField draws a math-corpus field: numeric, null, missing, or a non-numeric string (→ 28765).
func genMathField(t *rapid.T, label string) (value.Value, bool) {
	switch rapid.IntRange(0, 7).Draw(t, label) {
	case 0:
		return nil, false // missing
	case 1:
		return value.Null{}, true
	case 2:
		return value.Str(rapid.SampledFrom([]string{"x", "5"}).Draw(t, label+"s")), true // non-numeric
	default:
		return genMathNum(t), true
	}
}

func genMathDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	if v, ok := genMathField(t, "n"); ok {
		d.Set("n", v)
	}
	if v, ok := genMathField(t, "m"); ok {
		d.Set("m", v)
	}
	return mustRawDoc(d)
}

// genMathSpecExact draws an EXACT math op: $abs/$ceil/$floor (type-preserving, no rounding) or $sqrt
// (IEEE correctly-rounded, same on Go and C++). Results are byte-identical, compared with logicalSpec().
func genMathSpecExact(t *rapid.T) bson.D {
	switch rapid.IntRange(0, 3).Draw(t, "meop") {
	case 0:
		return bD(bE("r", bD(bE("$abs", "$n"))))
	case 1:
		return bD(bE("r", bD(bE("$ceil", "$n"))))
	case 2:
		return bD(bE("r", bD(bE("$floor", "$n"))))
	default:
		return bD(bE("r", bD(bE("$sqrt", "$n"))))
	}
}

// genMathSpecTranscendental draws a libm transcendental: $exp/$ln/$log10/$log/$pow. These are NOT
// correctly-rounded by IEEE, so Go's math and C++'s libm can differ in the last ULP — compared within a
// relative tolerance.
func genMathSpecTranscendental(t *rapid.T) bson.D {
	switch rapid.IntRange(0, 4).Draw(t, "mtop") {
	case 0:
		return bD(bE("r", bD(bE("$exp", "$n"))))
	case 1:
		return bD(bE("r", bD(bE("$ln", "$n"))))
	case 2:
		return bD(bE("r", bD(bE("$log10", "$n"))))
	case 3:
		return bD(bE("r", bD(bE("$log", bson.A{"$n", "$m"}))))
	default:
		return bD(bE("r", bD(bE("$pow", bson.A{"$n", "$m"}))))
	}
}

// TestDiffMathRapid: a random TRANSCENDENTAL math expression ($exp/$ln/$log10/$log/$pow) over
// int/long/double operands must agree with the oracle on the result within a double tolerance (libm vs Go
// math are not correctly-rounded, so the last ULP can differ), or on the argument/domain error code
// (28765/28766/28761/28762-28764). A leading $sort fixes the stream so a content-dependent error code is
// deterministic. Decimal is excluded (decimal-math-ops.md). The exact ops ($abs/$ceil/$floor/$sqrt) are
// byte-exact and split into TestDiffMathExactRapid.
func TestDiffMathRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genMathDoc(t, i)
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", genMathSpecTranscendental(t))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), approxSpec())
	})
}

// TestDiffMathExactRapid: $abs/$ceil/$floor (type-preserving, no rounding) and $sqrt (IEEE
// correctly-rounded) must agree with the oracle BYTE-EXACTLY (logicalSpec()), or on the
// argument/domain error code ($abs's 28680 on INT_MIN/LLONG_MIN, $sqrt's 28714 on a negative,
// $abs/$ceil/$floor/$sqrt's 28765 on a non-numeric). The corpus and error structure are shared with
// TestDiffMathRapid.
func TestDiffMathExactRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genMathDoc(t, i)
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", genMathSpecExact(t))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- trigonometric operators differential ---

// genTrigField draws a trig-corpus field. Doubles are CURATED (domain boundaries ±1/1, ±Inf, NaN, -0,
// and a few moderate values) rather than arbitrary: arbitrary large doubles diverge between libm and
// Go math via argument reduction (sin/cos) or near asymptotes (tan), which is not a correctness gap.
// Decimal is excluded (decimal-math-ops.md). null/missing/non-numeric exercise the null and 28765 paths.
func genTrigField(t *rapid.T, label string) (value.Value, bool) {
	switch rapid.IntRange(0, 6).Draw(t, label) {
	case 0:
		return nil, false // missing
	case 1:
		return value.Null{}, true
	case 2:
		return value.Str("x"), true // non-numeric → 28765
	case 3:
		return value.Double(rapid.SampledFrom([]float64{
			math.Inf(1), math.Inf(-1), math.NaN(), math.Copysign(0, -1),
			-2.5, -1.5, -1, -0.5, 0, 0.5, 1, 1.5, 2.5, 10,
		}).Draw(t, label+"d")), true
	case 4:
		return value.Int32(int32(rapid.IntRange(-3, 3).Draw(t, label+"i"))), true
	default:
		return value.Int64(int64(rapid.IntRange(-3, 3).Draw(t, label+"l"))), true
	}
}

func genTrigDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	if v, ok := genTrigField(t, "n"); ok {
		d.Set("n", v)
	}
	if v, ok := genTrigField(t, "m"); ok {
		d.Set("m", v)
	}
	return mustRawDoc(d)
}

func genTrigSpec(t *rapid.T) bson.D {
	if rapid.IntRange(0, 9).Draw(t, "isatan2") == 0 {
		return bD(bE("r", bD(bE("$atan2", bson.A{"$n", "$m"}))))
	}
	op := rapid.SampledFrom([]string{
		"$sin", "$cos", "$tan", "$asin", "$acos", "$atan", "$atanh", "$acosh",
		"$sinh", "$cosh", "$tanh", "$asinh", "$degreesToRadians", "$radiansToDegrees",
	}).Draw(t, "top")
	return bD(bE("r", bD(bE(op, "$n"))))
}

// TestDiffTrigRapid: a random trig expression over int/long/double operands must agree with the oracle
// on the result within a double tolerance, or on the domain/type error code (50989 out-of-bounds,
// 28765 non-numeric, 51044/51045 for $atan2). NaN passes through the bound check; ±Inf is out of
// bounds for $sin/$cos/$tan. A leading $sort fixes the stream for deterministic error codes.
func TestDiffTrigRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genTrigDoc(t, i)
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", genTrigSpec(t))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), approxSpec())
	})
}

// --- decimal MATH-operator BYTE-fidelity differential ($abs/$ceil/$floor/$exp/$ln/$log10/$sqrt/$pow) ---

func dmDec(s string) value.Value {
	d, err := bson.ParseDecimal128(s)
	if err != nil {
		panic("dmDec " + s)
	}
	h, l := d.GetBytes()
	return value.Decimal{H: h, L: l}
}

// genDecMathNum draws a decimal operand spanning perfect squares (sqrt exactness), positives (ln/log10
// domain), negatives/zero (domain errors), and the curated decimalSamples (incl. NaN/±Inf).
func genDecMathNum(t *rapid.T) value.Value {
	fixed := []value.Value{
		dmDec("0"), dmDec("1"), dmDec("2"), dmDec("3"), dmDec("4"), dmDec("16.00"), dmDec("2.25"),
		dmDec("1.44"), dmDec("100"), dmDec("0.25"), dmDec("10"), dmDec("2.5"), dmDec("0.5"),
		dmDec("-1"), dmDec("-2.5"), dmDec("625.0000"), dmDec("1.5"), dmDec("1000"),
	}
	if rapid.IntRange(0, 2).Draw(t, "dmsrc") == 0 {
		return rapid.SampledFrom(decimalSamples).Draw(t, "dms")
	}
	return rapid.SampledFrom(fixed).Draw(t, "dmf")
}

// genDecMathSpec applies a decimal-supported math op to $n. Only the EXACT ops ($abs/$ceil/$floor) and
// correctly-rounded $sqrt are byte-exact; the transcendentals ($exp/$ln/$log10/$pow/$log) and trig are
// loud-unimplemented for decimal (ericlagergren is 1 ULP off mongod — decimal-math-ops.md), so they
// never appear here.
func genDecMathSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom([]string{"$abs", "$ceil", "$floor", "$sqrt"}).Draw(t, "dmop")
	return bD(bE("r", bD(bE(op, "$n"))))
}

// TestDiffDecimalMathRapid: a decimal $abs/$ceil/$floor/$sqrt must produce a BYTE-IDENTICAL decimal
// result (cohort and all) on moncko and the oracle, or the same domain-error code (sqrt of a negative
// → 28714). abs/ceil/floor are exact; sqrt is correctly-rounded and re-quantized to mongod's cohort for
// exact roots. A leading $sort fixes the stream.
func TestDiffDecimalMathRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			d.Set("n", genDecMathNum(t))
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", genDecMathSpec(t))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
}

// --- $round / $trunc differential (int/long/double/decimal, with precision) ---

// genRoundNum draws a value for $round/$trunc: a numeric int/long/double (genMathNum) or a decimal
// (genDecMathNum), plus an occasional non-numeric/null to exercise the 51081/null paths.
func genRoundNum(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 9).Draw(t, "rnk") {
	case 0:
		return value.Str("x") // non-numeric → 51081
	case 1:
		return value.Null{} // → null
	case 2, 3, 4:
		return genDecMathNum(t)
	default:
		return genMathNum(t)
	}
}

// genRoundPrecision draws the optional precision argument: omitted, a valid value, an out-of-range
// value (51083), a non-integral double (51082), a >int32 long (51082), or a non-numeric (16004).
func genRoundPrecision(t *rapid.T) (any, bool) {
	switch rapid.IntRange(0, 8).Draw(t, "rp") {
	case 0, 1:
		return nil, false // omit (1-arg form)
	case 2, 3, 4:
		// Valid precision. Kept modest: an extreme precision makes a DECIMAL input's quantize over-extend
		// past 34 significant digits, where the eric and Intel-BID backends disagree on the
		// trailing-zero exponent (e.g. round(NumberDecimal("1"), 34) → "1.000…0" on mongod vs "1" here) —
		// the same backend boundary as decimal-math-ops.md. (A double result doesn't carry the exponent,
		// so doubles — drawn at the full float64 range via genMathNum/genFloat — are byte-exact at any
		// precision; the boundary is decimal-only.)
		return int32(rapid.IntRange(-12, 12).Draw(t, "rpv")), true
	case 5:
		return rapid.SampledFrom([]int32{-21, 101, -100, 200}).Draw(t, "rpoor"), true // 51083
	case 6:
		return 2.5, true // non-integral → 51082
	case 7:
		return int64(5000000000), true // > int32 → 51082
	default:
		return "x", true // non-numeric precision → 16004
	}
}

// TestDiffRoundTruncRapid: $round/$trunc over int/long/double/decimal with an optional precision must
// produce a BYTE-IDENTICAL result (logicalSpec()) or the same error code (28667 arity / 51081
// non-numeric value / 51082 precision not 32-bit-integral / 51083 precision out of [-20,100] / 16004
// non-numeric precision). Doubles too: mongod rounds a double as Decimal128(double, 34 digits).quantize().
// toDouble(), and moncko mirrors that (SetFloat64 → Quantize → Float64) — quantize and the decimal↔double
// conversions are correctly-rounded, so the eric and Intel-BID backends agree exactly (the 1-ULP
// divergence in decimal-math-ops.md is only for decimal transcendentals). A leading $sort fixes the
// stream so a content-dependent error code is deterministic.
func TestDiffRoundTruncRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			if v := genRoundNum(t); !value.IsMissing(v) {
				d.Set("n", v)
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)
		op := rapid.SampledFrom([]string{"$round", "$trunc"}).Draw(t, "rtop")
		var inner any = "$n"
		if prec, has := genRoundPrecision(t); has {
			inner = bson.A{"$n", prec}
		}
		// occasional wrong arity → 28667
		if rapid.IntRange(0, 9).Draw(t, "rtarity") == 0 {
			inner = bson.A{"$n", 1, 2}
		}
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", bD(bE(op, inner)))))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- set operators ($setUnion/$setIntersection/$setDifference/$setEquals/$setIsSubset) differential ---

// genSetScalarV draws a small scalar in a tiny cross-type domain (-2..2 as int32/int64/double, plus a
// few strings/bools/null) so value-equal elements collide ACROSS number types — exercising the value
// comparator's cross-type dedup (1 == 1.0 == NumberLong(1)) that mongod's ordered ValueSet uses, and
// pinning which representation survives.
func genSetScalarV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 6).Draw(t, "ssv") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-2, 2).Draw(t, "ssvi")))
	case 1:
		return value.Int64(int64(rapid.IntRange(-2, 2).Draw(t, "ssvl")))
	case 2:
		return value.Double(float64(rapid.IntRange(-2, 2).Draw(t, "ssvd")))
	case 3:
		return value.Str(rapid.SampledFrom([]string{"a", "b", "c"}).Draw(t, "ssvs"))
	case 4:
		return value.Bool(rapid.Bool().Draw(t, "ssvb"))
	default:
		return value.Null{}
	}
}

// genSetFieldV draws a corpus field value: usually an array of small scalars, but sometimes a bare
// scalar / null / absent field to exercise the non-array (17043/17044/17047/17048/17049/17046/17042) and
// null-propagation paths.
func genSetFieldV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 9).Draw(t, "sfv") {
	case 0:
		return value.Null{}
	case 1:
		return genSetScalarV(t) // non-array scalar
	case 2:
		return value.Missing{} // field absent
	default:
		n := rapid.IntRange(0, 4).Draw(t, "sfn")
		a := make(value.Array, n)
		for i := range a {
			a[i] = genSetScalarV(t)
		}
		return a
	}
}

// genSetScalarB mirrors genSetScalarV in the BSON domain, for inline constant operands.
func genSetScalarB(t *rapid.T) any {
	switch rapid.IntRange(0, 6).Draw(t, "ssb") {
	case 0:
		return int32(rapid.IntRange(-2, 2).Draw(t, "ssbi"))
	case 1:
		return int64(rapid.IntRange(-2, 2).Draw(t, "ssbl"))
	case 2:
		return float64(rapid.IntRange(-2, 2).Draw(t, "ssbd"))
	case 3:
		return rapid.SampledFrom([]string{"a", "b", "c"}).Draw(t, "ssbs")
	case 4:
		return rapid.Bool().Draw(t, "ssbb")
	default:
		return nil
	}
}

// genSetOperand draws one operand for a set expression: a field path into the corpus (resolves to its
// array/non-array/null/missing value at runtime — the runtime error and null paths) or an inline
// constant (an array literal, or a bare scalar/null — the constant-operand paths, incl. $setEquals's
// optimize-time 5887502).
func genSetOperand(t *rapid.T) any {
	switch rapid.IntRange(0, 6).Draw(t, "sop") {
	case 0, 1, 2, 3:
		return rapid.SampledFrom([]any{"$a", "$b", "$c"}).Draw(t, "sfp")
	case 4:
		return genSetScalarB(t) // constant non-array
	default:
		n := rapid.IntRange(0, 4).Draw(t, "scn")
		a := make(bson.A, n)
		for i := range a {
			a[i] = genSetScalarB(t)
		}
		return a // constant array
	}
}

// TestDiffSetOpsRapid: the set expressions must agree with the oracle byte-for-byte on the result —
// $setUnion/$setIntersection return a SORTED, value-deduped array (mongod's ordered ValueSet, dedup
// keeping the first-inserted representation among value-equal cross-type elements), $setDifference an
// lhs-ordered deduped array, $setEquals/$setIsSubset a bool — or on the same error/null. A leading $sort
// makes a content-dependent error code deterministic.
func TestDiffSetOpsRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			for _, f := range []string{"a", "b", "c"} {
				if v := genSetFieldV(t); !value.IsMissing(v) {
					d.Set(f, v)
				}
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		op := rapid.SampledFrom([]string{"$setUnion", "$setIntersection", "$setDifference", "$setEquals", "$setIsSubset"}).Draw(t, "setop")
		var nops int
		switch op {
		case "$setDifference", "$setIsSubset":
			nops = 2 // fixed arity
		case "$setEquals":
			nops = rapid.IntRange(2, 3).Draw(t, "nops") // >= 2
		default:
			nops = rapid.IntRange(1, 3).Draw(t, "nops") // variadic
		}
		operands := make(bson.A, nops)
		for i := range operands {
			operands[i] = genSetOperand(t)
		}
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", bD(bE(op, operands)))))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
}

// --- string operators ($concat/$strLenBytes/$strLenCP) differential ---

// genStrFieldV draws a string-op corpus value: ASCII / multibyte / empty strings (the success path and
// the byte-vs-codepoint length distinction) plus a number / bool / null / missing (the type-error
// 16702/34473/34471 and the $concat null-propagation paths).
func genStrFieldV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 9).Draw(t, "sfv") {
	case 0:
		return value.Missing{}
	case 1:
		return value.Null{}
	case 2:
		return value.Int32(int32(rapid.IntRange(-5, 5).Draw(t, "sfi")))
	case 3:
		return value.Bool(rapid.Bool().Draw(t, "sfb"))
	default:
		return value.Str(rapid.SampledFrom([]string{"", "a", "abc", "ABC", "héllo", "naïve", "日本語", "  x  "}).Draw(t, "sfs"))
	}
}

// genStrOperand draws a $concat/$strLen operand: a corpus field path, an inline constant (string /
// number / null — exercising the constant-fold paths at Optimize), or a $literal (a verbatim string).
func genStrOperand(t *rapid.T) any {
	switch rapid.IntRange(0, 4).Draw(t, "sop") {
	case 0, 1, 2:
		return rapid.SampledFrom([]any{"$a", "$b", "$c"}).Draw(t, "sfp")
	case 3:
		return rapid.SampledFrom([]any{"x", "", "héllo", int32(3), nil}).Draw(t, "sconst")
	default:
		return bD(bE("$literal", rapid.SampledFrom([]any{"lit", "$x"}).Draw(t, "slit")))
	}
}

// TestDiffStringLenConcatRapid: $concat (nullish arg → null; non-string → 16702) and $strLenBytes/
// $strLenCP (a non-string argument, nullish included, errors 34473/34471; byte vs code-point length)
// over a string/number/null corpus must agree with the oracle byte-for-byte (value + error code).
func TestDiffStringLenConcatRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			for _, f := range []string{"a", "b", "c"} {
				if v := genStrFieldV(t); !value.IsMissing(v) {
					d.Set(f, v)
				}
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		op := rapid.SampledFrom([]string{"$strLenBytes", "$strLenCP", "$concat"}).Draw(t, "strop")
		var expr any
		if op == "$concat" {
			n := rapid.IntRange(0, 3).Draw(t, "nops")
			operands := make(bson.A, n)
			for i := range operands {
				operands[i] = genStrOperand(t)
			}
			expr = bD(bE(op, operands))
		} else {
			expr = bD(bE(op, genStrOperand(t)))
		}
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", expr)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
}

// genCaseFieldV draws a corpus value for the coercing case operators: strings (mixed case + multibyte,
// to pin ASCII-only folding), the full numeric span (int/long/double incl. the %g-precision-6 corners
// and random doubles, decimal), null/missing (→ ""), and a bool (→ the 16007 no-coercion error). Dates
// and timestamps are excluded — their string coercion rides with the date subsystem.
func genCaseFieldV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 12).Draw(t, "cfv") {
	case 0:
		return value.Missing{}
	case 1:
		return value.Null{}
	case 2:
		return value.Bool(rapid.Bool().Draw(t, "cfb")) // → 16007 (no string coercion)
	case 3:
		return value.Int32(int32(rapid.IntRange(-1000, 1000).Draw(t, "cfi")))
	case 4:
		return value.Int64(rapid.Int64().Draw(t, "cfl"))
	case 5, 6:
		return value.Double(rapid.SampledFrom([]float64{0, 5.0, 5.5, -2.5, 0.1, 1.0 / 3.0, 1e20, 1e-7, 123456789012345.0, math.Copysign(0, -1), -0.000123456789, 99999.9}).Draw(t, "cfd"))
	case 7:
		return value.Double(genFloat(t)) // random double → stress %g rounding
	case 8:
		return dmDec(rapid.SampledFrom([]string{"5.00", "1.5", "-3.14", "0", "10", "100.000", "0.001"}).Draw(t, "cfdec"))
	default:
		return value.Str(rapid.SampledFrom([]string{"", "a", "ABC", "Héllo", "NAÏVE", "Mixed123", "日本ABC", "  Trim  ", "z9"}).Draw(t, "cfs"))
	}
}

// TestDiffStringCaseRapid: $toLower/$toUpper (coerce the argument to a string — numbers via %g, decimal
// via its canonical string, null/missing → "" — then ASCII-fold case; a non-coercible type errors 16007)
// and $strcasecmp (coerce both, ASCII-uppercase, compare → -1/0/1) over a string/number/decimal/null
// corpus must agree with the oracle byte-for-byte (value + error code).
func TestDiffStringCaseRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			for _, f := range []string{"a", "b", "c"} {
				if v := genCaseFieldV(t); !value.IsMissing(v) {
					d.Set(f, v)
				}
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		op := rapid.SampledFrom([]string{"$toLower", "$toUpper", "$strcasecmp"}).Draw(t, "caseop")
		var expr any
		if op == "$strcasecmp" {
			expr = bD(bE(op, bson.A{genStrOperand(t), genStrOperand(t)}))
		} else {
			expr = bD(bE(op, genStrOperand(t)))
		}
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", expr)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
}

// genSubstrStr draws the substring input field: ASCII / multibyte strings (so byte indices can split a
// UTF-8 character — 28656/28657 — while code-point indices do not), a number (coerced to its string),
// null/missing (→ ""), and a bool (→ the 16007 no-coercion error).
func genSubstrStr(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 7).Draw(t, "sss") {
	case 0:
		return value.Missing{}
	case 1:
		return value.Null{}
	case 2:
		return value.Int32(int32(rapid.IntRange(-5, 500).Draw(t, "ssi")))
	case 3:
		return value.Bool(true)
	default:
		return value.Str(rapid.SampledFrom([]string{"", "a", "abcdef", "héllo", "naïve café", "日本語AB", "Z"}).Draw(t, "sssv"))
	}
}

// genSubstrIdx draws a substr index/length operand: small in-range ints/longs, doubles (incl. fractional
// — truncated by $substrBytes but rejected 34451/34453 by $substrCP — and 1e19, out of int64 range →
// $substrBytes 31109 / out of int32 → $substrCP integral error), and non-numeric (16034/16035 vs
// 34450/34452).
func genSubstrIdx(t *rapid.T) any {
	switch rapid.IntRange(0, 7).Draw(t, "sidx") {
	case 0:
		return int32(rapid.IntRange(-3, 12).Draw(t, "sii"))
	case 1:
		return int64(rapid.IntRange(-3, 12).Draw(t, "sil"))
	case 2, 3:
		return rapid.SampledFrom([]float64{0, 1, 2, 3, 2.5, -1.5, 3.9, 1e19}).Draw(t, "sid")
	case 4:
		return rapid.SampledFrom([]any{"x", nil, true}).Draw(t, "sinn")
	default:
		return int32(rapid.IntRange(0, 8).Draw(t, "sin"))
	}
}

// TestDiffSubstrRapid: $substrBytes/$substr (byte offsets; coerceToLong index/length; negative length →
// rest; 28656/28657 mid-character; 16034/16035 non-numeric) and $substrCP (code-point offsets; index/
// length must be int32-integral, 34450-34455; negative length errors) over a string/multibyte/number
// corpus must agree with the oracle byte-for-byte (value + error code).
func TestDiffSubstrRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			if v := genSubstrStr(t); !value.IsMissing(v) {
				d.Set("s", v)
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		op := rapid.SampledFrom([]string{"$substrBytes", "$substr", "$substrCP"}).Draw(t, "subop")
		strOperand := rapid.SampledFrom([]any{"$s", "héllo", "abcdef", int32(123)}).Draw(t, "sstr")
		expr := bD(bE(op, bson.A{strOperand, genSubstrIdx(t), genSubstrIdx(t)}))
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", expr)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
}

// TestDiffSplitRapid: $split (byte-wise split on a non-empty separator → array of pieces; either nullish
// arg → null; non-string input/separator → 40085/40086; empty separator → 40087) must agree with the
// oracle byte-for-byte (array value + error code). The corpus mixes strings with/without the separator,
// multibyte strings (byte-wise split), trailing/leading/empty pieces, numbers (→ 40085/40086), and null.
func TestDiffSplitRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			if v := genStrFieldV(t); !value.IsMissing(v) {
				d.Set("a", v)
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		input := rapid.SampledFrom([]any{"$a", "a,b,c", "a,,b", ",x,", "héllo", "noSep", ""}).Draw(t, "spin")
		sep := rapid.SampledFrom([]any{",", "l", "x", "", "$a", int32(3), nil}).Draw(t, "spsep")
		expr := bD(bE("$split", bson.A{input, sep}))
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", expr)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
}

// TestDiffTrimRapid: $trim/$ltrim/$rtrim must agree with the oracle byte-for-byte (value + error code).
// The object form is exercised over: the default whitespace set (ASCII run, NBSP, the Unicode spaces) vs
// an explicit 'chars' code-point set (ASCII + multibyte), nullish input/chars (→ null), a non-string
// input/chars (→ 50699/50700), a missing 'input' (→ 50695), and an unknown argument (→ 50694).
func TestDiffTrimRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			if v := genStrFieldV(t); !value.IsMissing(v) {
				d.Set("a", v)
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		op := rapid.SampledFrom([]string{"$trim", "$ltrim", "$rtrim"}).Draw(t, "trimop")
		// input: a corpus field path or a constant with surrounding whitespace / trim chars.
		input := rapid.SampledFrom([]any{"$a", "  hi  ", "\t\n x \x00", "  pad  ", "xyaxyx", "ééxéé", "nopad", ""}).Draw(t, "trin")
		// build the {input, chars?} spec, sometimes with an unknown field or a missing input.
		var spec bson.D
		switch rapid.IntRange(0, 6).Draw(t, "trshape") {
		case 0:
			spec = bD(bE("input", input)) // default whitespace
		case 1:
			spec = bD(bE("input", input), bE("chars", rapid.SampledFrom([]any{"xy", "é", " ", "", "$a", int32(3), nil}).Draw(t, "trchars")))
		case 2:
			spec = bD(bE("chars", "x")) // missing input → 50695
		case 3:
			spec = bD(bE("input", input), bE("bogus", int32(1))) // unknown arg → 50694
		default:
			spec = bD(bE("input", input))
		}
		expr := bD(bE(op, spec))
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", expr)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
}

// TestDiffIndexOfRapid: $indexOfBytes (byte index) and $indexOfCP (code-point index) of a token within
// input[start:end), or -1 — over ASCII/multibyte strings with optional start/end bounds. Must agree with
// the oracle byte-for-byte (int result or error code): nullish input → null; non-string input/token →
// 40091/40092 (bytes) or 40093/40094 (CP); a non-integral/negative bound → 40096/40097.
func TestDiffIndexOfRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			if v := genStrFieldV(t); !value.IsMissing(v) {
				d.Set("a", v)
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		op := rapid.SampledFrom([]string{"$indexOfBytes", "$indexOfCP"}).Draw(t, "ioop")
		input := rapid.SampledFrom([]any{"$a", "héllo", "abcabc", "日本語ab", "", "naïve"}).Draw(t, "ioin")
		token := rapid.SampledFrom([]any{"l", "b", "é", "ab", "", "x", "$a", int32(3)}).Draw(t, "iotok")
		operands := bson.A{input, token}
		// optionally append a start (and end) bound
		nbounds := rapid.IntRange(0, 2).Draw(t, "ionb")
		for k := 0; k < nbounds; k++ {
			operands = append(operands, rapid.SampledFrom([]any{int32(0), int32(1), int32(3), int32(10), int32(-1), 2.5}).Draw(t, "iob"))
		}
		expr := bD(bE(op, operands))
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", expr)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
}

// TestDiffReplaceRapid: $replaceOne/$replaceAll (object form {input, find, replacement}; byte-wise
// replace; any nullish arg → null; a non-string non-nullish arg → 51746/51745/51744; missing fields →
// 51749/51748/51747; unknown arg → 51750) must agree with the oracle byte-for-byte (value + error code).
// An empty 'find' (byte-wise insertion around every byte for $replaceAll) over multibyte input is
// included.
func TestDiffReplaceRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			if v := genStrFieldV(t); !value.IsMissing(v) {
				d.Set("a", v)
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		op := rapid.SampledFrom([]string{"$replaceOne", "$replaceAll"}).Draw(t, "rpop")
		input := rapid.SampledFrom([]any{"$a", "héllo", "aXaXa", "日本", "abcabc", ""}).Draw(t, "rpin")
		find := rapid.SampledFrom([]any{"a", "X", "", "é", "abc", "$a", int32(3), nil}).Draw(t, "rpfind")
		repl := rapid.SampledFrom([]any{"-", "[r]", "", "$a", nil}).Draw(t, "rprep")
		var spec bson.D
		switch rapid.IntRange(0, 6).Draw(t, "rpshape") {
		case 0:
			spec = bD(bE("find", find), bE("replacement", repl)) // missing input → 51749
		case 1:
			spec = bD(bE("input", input), bE("replacement", repl)) // missing find → 51748
		case 2:
			spec = bD(bE("input", input), bE("find", find)) // missing replacement → 51747
		case 3:
			spec = bD(bE("input", input), bE("find", find), bE("replacement", repl), bE("bogus", int32(1))) // unknown → 51750
		default:
			spec = bD(bE("input", input), bE("find", find), bE("replacement", repl))
		}
		expr := bD(bE(op, spec))
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", expr)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
}

// safeFindPatterns are RE2-compatible, NON-ANCHORED patterns (no ^/$/\b) for $regexFind/$regexFindAll —
// the suffix-slice iteration anchors ^ to the slice, so anchored patterns are excluded — including some
// with capture groups, plus the two uncompilable patterns "(" and "[" (51111). They were verified to
// agree with mongod's PCRE on match positions and captures (probe).
var safeFindPatterns = []string{"b", "[0-9]", "x.*", "ell", "abc", ".*", "[a-z]+", "a", "a.c", "(a)(b)", "([0-9]+)", "(x.)", "l", "[a-z]", "", "(", "["}

// TestDiffRegexFindRapid: $regexFind (first match document {match, idx, captures} or null) and
// $regexFindAll (the array of them) must agree with the oracle — match substring, code-point idx, and
// capture groups (null for an unmatched group) — over RE2-safe non-anchored patterns and ASCII/multibyte
// inputs, or on the argument-error code. Compared field-order-insensitively (the match docs are
// server-constructed) but array-order-sensitively (match order is contractual).
func TestDiffRegexFindRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(0, 8).Draw(t, "ndocs")
		if n > 0 {
			docs := make([]bson.Raw, n)
			for i := range docs {
				d := value.NewDocument()
				d.Set("_id", value.Int32(int32(i)))
				switch rapid.IntRange(0, 4).Draw(t, "sk") {
				case 0:
					// s missing
				case 1:
					d.Set("s", value.Null{})
				case 2:
					d.Set("s", value.Int32(int32(rapid.IntRange(0, 9).Draw(t, "sint")))) // non-string → 51104
				default:
					d.Set("s", value.Str(rapid.SampledFrom([]string{"hello", "abc123", "axbxc", "aaa", "héllo", "naïve", "", "a1b2c3", "xyz"}).Draw(t, "sstr")))
				}
				raw, err := d.ToRaw()
				if err != nil {
					panic(err)
				}
				docs[i] = raw
			}
			insertBoth(t, b, coll, docs)
		}

		op := rapid.SampledFrom([]string{"$regexFind", "$regexFindAll"}).Draw(t, "rfop")
		input := rapid.SampledFrom([]any{"$s", "hello", "abc123", "axbxc", "aaa", "héllo", ""}).Draw(t, "rfin")
		inner := bD(bE("input", input))
		switch rapid.IntRange(0, 4).Draw(t, "rfregexkind") {
		case 0, 1:
			inner = append(inner, bE("regex", rapid.SampledFrom(safeFindPatterns).Draw(t, "rfpat")))
			if o := rapid.SampledFrom([]string{"", "", "i", "s"}).Draw(t, "rfopt"); o != "" {
				inner = append(inner, bE("options", o))
			}
		case 2:
			inner = append(inner, bE("regex", bson.Regex{Pattern: rapid.SampledFrom(safeFindPatterns).Draw(t, "rflpat"), Options: rapid.SampledFrom([]string{"", "i", "s"}).Draw(t, "rflflag")}))
		default:
			inner = append(inner, bE("regex", nil)) // nullish regex → null / []
		}
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", bD(bE(op, inner)))))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// genBitFieldV draws a bitwise-op corpus value: int/long (the operable types, exercising the int∘int→int
// vs any-long→long result rule and sign-extension), a double (→ TypeMismatch), a string/bool (→
// TypeMismatch for the variadic ops; 28765 for $bitNot's numeric() check), and null/missing (→ null).
func genBitFieldV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 8).Draw(t, "bfv") {
	case 0:
		return value.Missing{}
	case 1:
		return value.Null{}
	case 2, 3:
		return value.Int32(rapid.Int32().Draw(t, "bfi"))
	case 4, 5:
		return value.Int64(rapid.Int64().Draw(t, "bfl"))
	case 6:
		return value.Double(genFloat(t))
	case 7:
		return value.Str("x")
	default:
		return value.Bool(true)
	}
}

// genBitOperand draws a bitwise operand: a corpus field path; an inline int/long constant (a Go int32
// marshals to NumberInt, int64 to NumberLong — pinning the result-type rule); or, occasionally, an inline
// non-integer constant (double/string) — these exercise the associative/commutative constant-merge at
// optimize, which surfaces a TypeMismatch at parse from a constant run even when a dynamic operand would
// be nullish at runtime.
func genBitOperand(t *rapid.T) any {
	switch rapid.IntRange(0, 5).Draw(t, "bop") {
	case 0, 1, 2:
		return rapid.SampledFrom([]any{"$a", "$b", "$c"}).Draw(t, "bfp")
	case 3:
		return rapid.SampledFrom([]any{int32(0), int32(-1), int32(12), int32(5), int32(255)}).Draw(t, "bci")
	case 4:
		return rapid.SampledFrom([]any{int64(0), int64(-1), int64(7), int64(255), int64(4294967295)}).Draw(t, "bcl")
	default:
		return rapid.SampledFrom([]any{1.5, "x", true}).Draw(t, "bcbad") // non-integer constant → merge-time TypeMismatch
	}
}

// TestDiffBitwiseRapid: $bitAnd/$bitOr/$bitXor (variadic, fold from -1/0/0; nullish → null; non-int/long →
// TypeMismatch 14; NumberLong iff any operand is long) and $bitNot (single int/long; non-numeric → 28765,
// double/decimal → 14) over an int/long/double/null corpus must agree with the oracle byte-for-byte
// (NumberInt/NumberLong value + error code).
func TestDiffBitwiseRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			for _, f := range []string{"a", "b", "c"} {
				if v := genBitFieldV(t); !value.IsMissing(v) {
					d.Set(f, v)
				}
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		op := rapid.SampledFrom([]string{"$bitAnd", "$bitOr", "$bitXor", "$bitNot"}).Draw(t, "bitop")
		var expr any
		if op == "$bitNot" {
			expr = bD(bE(op, genBitOperand(t)))
		} else {
			n := rapid.IntRange(0, 3).Draw(t, "nops")
			operands := make(bson.A, n)
			for i := range operands {
				operands[i] = genBitOperand(t)
			}
			expr = bD(bE(op, operands))
		}
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", expr)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
}

// TestDiffTypeOpsRapid: $type (BSON type name; missing → "missing"), $isArray, $isNumber, $binarySize
// (string/BinData byte length, nullish → null, else 51276), and $bsonSize (document objsize, nullish →
// null, else 31393) over a corpus of arbitrary-typed fields (the full genValue space, incl. subdocuments,
// arrays, BinData) must agree with the oracle byte-for-byte (value + error code). $$ROOT and a missing
// field path are included.
func TestDiffTypeOpsRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			for _, f := range []string{"a", "b", "c", "d"} {
				if rapid.IntRange(0, 5).Draw(t, "p_"+f) != 0 { // ~83% present (so "missing" is exercised)
					d.Set(f, genValue(2).Draw(t, "v_"+f))
				}
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		op := rapid.SampledFrom([]string{"$type", "$isArray", "$isNumber", "$binarySize", "$bsonSize"}).Draw(t, "top")
		operand := rapid.SampledFrom([]any{"$a", "$b", "$c", "$d", "$nope", "$$ROOT"}).Draw(t, "toperand")
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", bD(bE(op, operand)))))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
}

// genFieldArg draws the 'field' operand for $getField/$setField/$unsetField: a bare constant name (a
// literal field name), a {$literal: name} (incl. dotted/$-prefixed, which is still a literal name), a
// field-path "$fn" (dynamic — valid for $getField, rejected 4161108 by $setField), a non-string constant
// (3041704 for $getField / 4161107 for $setField), or a non-constant expression ($concat — 4161106 for
// $setField; evaluates to a string for $getField).
func genFieldArg(t *rapid.T) any {
	switch rapid.IntRange(0, 5).Draw(t, "fa") {
	case 0, 1:
		return rapid.SampledFrom([]any{"a", "b", "c", "z"}).Draw(t, "fabare")
	case 2:
		return bD(bE("$literal", rapid.SampledFrom([]any{"a", "a.b", "$weird"}).Draw(t, "falit")))
	case 3:
		return "$fn"
	case 4:
		return int32(5)
	default:
		return bD(bE("$concat", bson.A{"a", "b"}))
	}
}

// TestDiffGetSetFieldRapid: $getField (literal field read; field may be dynamic, 3041704 if non-string;
// input missing→missing/null→null/non-object→missing), $setField (constant-string field set/append,
// $$REMOVE removes, input nullish→null/non-object→4161105, field validation 4161106-4161108), and
// $unsetField must agree with the oracle byte-for-byte (value/document + error code). $setField output
// preserves field order (in-place update, append, remove), so the comparison is byte-exact.
func TestDiffGetSetFieldRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			sub := value.NewDocument()
			for _, k := range []string{"a", "b", "c"} {
				if rapid.IntRange(0, 3).Draw(t, "sp_"+k) != 0 {
					sub.Set(k, genValue(1).Draw(t, "sv_"+k))
				}
			}
			d.Set("dd", sub)
			d.Set("fn", value.Str(rapid.SampledFrom([]string{"a", "b", "c", "z"}).Draw(t, "fn")))
			d.Set("x", genValue(0).Draw(t, "x")) // a scalar (used as a non-object input / a set value)
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		input := rapid.SampledFrom([]any{"$dd", nil, "$nope", "$x", "$$ROOT"}).Draw(t, "inp")
		var expr any
		switch rapid.SampledFrom([]string{"$getField", "$setField", "$unsetField"}).Draw(t, "fop") {
		case "$getField":
			if rapid.Bool().Draw(t, "shorthand") {
				expr = bD(bE("$getField", genFieldArg(t)))
			} else {
				expr = bD(bE("$getField", bD(bE("field", genFieldArg(t)), bE("input", input))))
			}
		case "$setField":
			val := rapid.SampledFrom([]any{int32(9), "hello", "$$REMOVE", "$x", "$dd", nil}).Draw(t, "sval")
			expr = bD(bE("$setField", bD(bE("field", genFieldArg(t)), bE("input", input), bE("value", val))))
		default:
			expr = bD(bE("$unsetField", bD(bE("field", genFieldArg(t)), bE("input", input))))
		}
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", expr)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
}

// --- array manipulation/search ($reverseArray/$slice/$indexOfArray) differential ---

// genArrayOperandB draws an operand that should be an array: a field path into the corpus (resolving to
// an array / non-array / null / missing) or an inline constant (array literal, or a bare scalar/null to
// exercise the non-array and constant-fold paths).
func genArrayOperandB(t *rapid.T) any {
	switch rapid.IntRange(0, 5).Draw(t, "aop") {
	case 0, 1, 2:
		return rapid.SampledFrom([]any{"$a", "$b", "$c"}).Draw(t, "afp")
	case 3:
		return genSetScalarB(t) // constant non-array / null
	default:
		n := rapid.IntRange(0, 4).Draw(t, "acn")
		a := make(bson.A, n)
		for i := range a {
			a[i] = genSetScalarB(t)
		}
		return a
	}
}

// genSliceIntArg draws a $slice position/count argument: usually a small integer (negative is valid for
// the 2-arg count and 3-arg start; non-positive in the 3-arg count is the 28729 path) and occasionally a
// non-numeric (28725/28727) or non-integral (28726/28728) value.
func genSliceIntArg(t *rapid.T) any {
	switch rapid.IntRange(0, 7).Draw(t, "sia") {
	case 0:
		return "x"
	case 1:
		return 1.5
	default:
		return int32(rapid.IntRange(-4, 4).Draw(t, "siav"))
	}
}

// genIdxArg draws a $indexOfArray start/end index: usually a small non-negative integer, occasionally a
// negative (40097) or non-integral (40096) value.
func genIdxArg(t *rapid.T) any {
	switch rapid.IntRange(0, 5).Draw(t, "idxa") {
	case 0:
		return 1.5
	case 1:
		return int32(rapid.IntRange(-3, -1).Draw(t, "idxn"))
	default:
		return int32(rapid.IntRange(0, 4).Draw(t, "idxv"))
	}
}

// TestDiffArrayOpsRapid: $reverseArray/$slice/$indexOfArray must agree with the oracle byte-for-byte on
// the result (reversed/sliced array, or the int index / -1) or on the same error/null. $indexOfArray's
// search uses the value comparator (cross-type numeric), so a small scalar domain makes matches frequent.
// A leading $sort makes a content-dependent error code deterministic.
func TestDiffArrayOpsRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			for _, f := range []string{"a", "b", "c"} {
				if v := genSetFieldV(t); !value.IsMissing(v) {
					d.Set(f, v)
				}
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		var expr bson.D
		switch rapid.SampledFrom([]string{"$reverseArray", "$slice", "$indexOfArray"}).Draw(t, "aop") {
		case "$reverseArray":
			expr = bD(bE("$reverseArray", genArrayOperandB(t)))
		case "$slice":
			args := bson.A{genArrayOperandB(t), genSliceIntArg(t)}
			if rapid.Bool().Draw(t, "slice3") {
				args = append(args, genSliceIntArg(t))
			}
			expr = bD(bE("$slice", args))
		default: // $indexOfArray
			args := bson.A{genArrayOperandB(t), genSetScalarB(t)}
			if rapid.Bool().Draw(t, "idxStart") {
				args = append(args, genIdxArg(t))
				if rapid.Bool().Draw(t, "idxEnd") {
					args = append(args, genIdxArg(t))
				}
			}
			expr = bD(bE("$indexOfArray", args))
		}
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", expr)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
}

// --- $range differential ---

// genRangeField draws a $range corpus field: a small number, or a string/null/absent value to exercise
// the non-numeric (34443/34445/34447) path via a field-path argument.
func genRangeField(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 5).Draw(t, "rf") {
	case 0:
		return value.Null{}
	case 1:
		return value.Missing{}
	case 2:
		return value.Str("x")
	case 3:
		return value.Double(float64(rapid.IntRange(-8, 8).Draw(t, "rfd")))
	case 4:
		return value.Int64(int64(rapid.IntRange(-8, 8).Draw(t, "rfl")))
	default:
		return value.Int32(int32(rapid.IntRange(-8, 8).Draw(t, "rfi")))
	}
}

// genRangeArg draws a $range argument: a field path, a small integer (the common case), a large ±2e9
// magnitude (so the over-large-result ExceededMemoryLimit guard fires — mongod errors before allocating),
// or a non-numeric / non-integral constant (the 3444x paths). A small integer can be 0, exercising the
// non-zero-step check (34449) when drawn for the step argument.
func genRangeArg(t *rapid.T) any {
	switch rapid.IntRange(0, 11).Draw(t, "ra") {
	case 0:
		return "$a"
	case 1:
		return "$b"
	case 2:
		return "x" // non-numeric
	case 3:
		return 1.5 // non-integral
	case 4:
		return rapid.SampledFrom([]int32{-2000000000, 2000000000}).Draw(t, "rabig")
	default:
		return int32(rapid.IntRange(-8, 8).Draw(t, "rav"))
	}
}

// TestDiffRangeRapid: $range must agree with the oracle byte-for-byte on the generated int32 array, or on
// the same error — numeric/32-bit-integral start/end/step (34443-34448), non-zero step (34449), and the
// ExceededMemoryLimit guard for an over-large result.
func TestDiffRangeRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 4).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			for _, f := range []string{"a", "b"} {
				if v := genRangeField(t); !value.IsMissing(v) {
					d.Set(f, v)
				}
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		args := bson.A{genRangeArg(t), genRangeArg(t)}
		if rapid.Bool().Draw(t, "range3") {
			args = append(args, genRangeArg(t))
		}
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", bD(bE("$range", args)))))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
}

// --- $reduce differential ---

// genReduceElem draws a small $reduce input element (int/double/string/null) — a tight domain so $add /
// $cond folds stay in range and cross-type-number behaviour is exercised.
func genReduceElem(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 4).Draw(t, "re") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-3, 3).Draw(t, "rei")))
	case 1:
		return value.Int64(int64(rapid.IntRange(-3, 3).Draw(t, "rel")))
	case 2:
		return value.Double(float64(rapid.IntRange(-3, 3).Draw(t, "red")))
	case 3:
		return value.Str(rapid.SampledFrom([]string{"a", "b"}).Draw(t, "res"))
	default:
		return value.Null{}
	}
}

// genReduceField draws a $reduce corpus field: usually an array of small elements, sometimes a
// non-array / null / absent value (the 40080 and null paths).
func genReduceField(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 7).Draw(t, "rfld") {
	case 0:
		return value.Null{}
	case 1:
		return value.Missing{}
	case 2:
		return genReduceElem(t)
	default:
		n := rapid.IntRange(0, 4).Draw(t, "rfn")
		a := make(value.Array, n)
		for i := range a {
			a[i] = genReduceElem(t)
		}
		return a
	}
}

// genReduceIn draws the 'in' expression, combining $$value (accumulator) and $$this (element): identity,
// last element, sum, collect-into-array, or running max — covering total folds and ones that error on a
// type clash (both engines error identically).
func genReduceIn(t *rapid.T) any {
	switch rapid.IntRange(0, 4).Draw(t, "rin") {
	case 0:
		return "$$value"
	case 1:
		return "$$this"
	case 2:
		return bD(bE("$add", bson.A{"$$value", "$$this"}))
	case 3:
		return bD(bE("$concatArrays", bson.A{"$$value", bson.A{"$$this"}}))
	default:
		return bD(bE("$cond", bson.A{bD(bE("$gt", bson.A{"$$this", "$$value"})), "$$this", "$$value"}))
	}
}

// TestDiffReduceRapid: $reduce must agree with the oracle byte-for-byte on the fold result, or on the
// same error/null — exercising $$this/$$value binding, the empty-input (returns initialValue) and
// nullish-input (null) / non-array (40080) paths.
func TestDiffReduceRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 5).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			if v := genReduceField(t); !value.IsMissing(v) {
				d.Set("a", v)
			}
			d.Set("b", genReduceElem(t))
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		// input operand: usually the array field, sometimes an inline constant array / non-array.
		var input any = "$a"
		switch rapid.IntRange(0, 4).Draw(t, "rinput") {
		case 0:
			input = genSetScalarB(t) // constant non-array / null
		case 1:
			n := rapid.IntRange(0, 4).Draw(t, "ricn")
			a := make(bson.A, n)
			for i := range a {
				a[i] = genSetScalarB(t)
			}
			input = a
		}
		// initialValue: 0, 1, [], a small scalar, or the $b field.
		initial := rapid.SampledFrom([]any{int32(0), int32(1), bson.A{}, "$b"}).Draw(t, "rinit")
		expr := bD(bE("$reduce", bD(bE("input", input), bE("initialValue", initial), bE("in", genReduceIn(t)))))
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", expr)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
}

// --- $sortArray differential ---

// genSortArrayElem draws a $sortArray element: a small scalar or a small document {x?, y?} (so by-field
// sorts exercise present/absent/non-document keys, which extract to null).
func genSortArrayElem(t *rapid.T) value.Value {
	if rapid.Bool().Draw(t, "saScalar") {
		return genSetScalarV(t)
	}
	d := value.NewDocument()
	if rapid.Bool().Draw(t, "saHasX") {
		d.Set("x", genSortKeyVal(t))
	}
	if rapid.Bool().Draw(t, "saHasY") {
		d.Set("y", genSortKeyVal(t))
	}
	return d
}

// genSortKeyVal draws a $sortArray by-field key value: usually a scalar, sometimes a small array — so the
// differential confirms $sortArray compares the WHOLE field value (no multikey min/max, unlike find/sort).
func genSortKeyVal(t *rapid.T) value.Value {
	if rapid.IntRange(0, 3).Draw(t, "skvArr") == 0 {
		n := rapid.IntRange(0, 3).Draw(t, "skvN")
		a := make(value.Array, n)
		for i := range a {
			a[i] = genSetScalarV(t)
		}
		return a
	}
	return genSetScalarV(t)
}

// genSortArrayFieldV draws the $sortArray corpus field: usually a small array of mixed scalar/document
// elements, sometimes a non-array / null / absent value (the 2942504 and null paths).
func genSortArrayFieldV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 7).Draw(t, "saf") {
	case 0:
		return value.Null{}
	case 1:
		return value.Missing{}
	case 2:
		return genSetScalarV(t)
	default:
		n := rapid.IntRange(0, 6).Draw(t, "san")
		a := make(value.Array, n)
		for i := range a {
			a[i] = genSortArrayElem(t)
		}
		return a
	}
}

// genSortBy draws a sortBy: whole-element 1/-1, a one- or two-field {field: ±1} spec, or an invalid spec
// (number not ±1 → 2942506, wrong type → 2942507, empty/non-±1 field → 2942505).
func genSortBy(t *rapid.T) any {
	switch rapid.IntRange(0, 9).Draw(t, "sb") {
	case 0:
		return 1
	case 1:
		return -1
	case 2:
		return bD(bE("x", 1))
	case 3:
		return bD(bE("x", -1))
	case 4:
		return bD(bE("y", 1))
	case 5:
		return bD(bE("x", 1), bE("y", -1))
	case 6:
		return 2 // 2942506
	case 7:
		return "x" // 2942507
	case 8:
		return bD() // empty → 2942505
	default:
		return bD(bE("x", 2)) // field not ±1 → 2942505
	}
}

// TestDiffSortArrayRapid: $sortArray must agree with the oracle byte-for-byte on the sorted array, or on
// the same error/null. Arrays stay small (<=6) so mongod's std::sort runs as a stable insertion sort,
// matching moncko's stable sort even for value-equal cross-type elements.
func TestDiffSortArrayRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 5).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			if v := genSortArrayFieldV(t); !value.IsMissing(v) {
				d.Set("a", v)
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		expr := bD(bE("$sortArray", bD(bE("input", "$a"), bE("sortBy", genSortBy(t)))))
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", expr)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
}

// --- $zip differential ---

// genZipInput draws a $zip input operand: a field path into the corpus (array / non-array / null /
// missing), an inline constant array, or a constant non-array/null (the 34468 and null paths).
func genZipInput(t *rapid.T) any {
	switch rapid.IntRange(0, 7).Draw(t, "zi") {
	case 0, 1, 2, 3:
		return rapid.SampledFrom([]any{"$a", "$b", "$c"}).Draw(t, "zfp")
	case 4:
		return genSetScalarB(t) // constant non-array / null
	default:
		n := rapid.IntRange(0, 4).Draw(t, "zcn")
		a := make(bson.A, n)
		for i := range a {
			a[i] = genSetScalarB(t)
		}
		return a
	}
}

// TestDiffZipRapid: $zip must agree with the oracle byte-for-byte on the transposed array, or on the same
// error/null — exercising useLongestLength, defaults (incl. the 34466/34467 misuse paths), and the
// nullish-input (null) / non-array-input (34468) runtime paths.
func TestDiffZipRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 5).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			for _, f := range []string{"a", "b", "c"} {
				if v := genSetFieldV(t); !value.IsMissing(v) {
					d.Set(f, v)
				}
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		ninputs := rapid.IntRange(1, 3).Draw(t, "ninputs")
		inputs := make(bson.A, ninputs)
		for i := range inputs {
			inputs[i] = genZipInput(t)
		}
		spec := bson.D{bE("inputs", inputs)}
		if rapid.Bool().Draw(t, "zHaveLongest") {
			spec = append(spec, bE("useLongestLength", rapid.Bool().Draw(t, "zLongest")))
		}
		// defaults: matching length, wrong length (34467 / 34466), or none.
		switch rapid.IntRange(0, 4).Draw(t, "zdef") {
		case 0:
			defs := make(bson.A, ninputs)
			for i := range defs {
				defs[i] = rapid.SampledFrom([]any{int32(0), nil, "d", int64(7)}).Draw(t, "zd")
			}
			spec = append(spec, bE("defaults", defs))
		case 1:
			defs := make(bson.A, ninputs+1) // wrong length
			for i := range defs {
				defs[i] = int32(0)
			}
			spec = append(spec, bE("defaults", defs))
		}
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", bD(bE("$zip", spec)))))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
}

// --- find/sort over a multikey (array) sort field differential ---

// genFindSortElem draws an element of the sort-field array: a small scalar or a {x: <scalar|array>}
// document (so a dotted "a.x" sort exercises multikey expansion and present/absent sub-keys).
func genFindSortElem(t *rapid.T) value.Value {
	if rapid.Bool().Draw(t, "fseScalar") {
		return genSetScalarV(t)
	}
	d := value.NewDocument()
	if rapid.Bool().Draw(t, "fseHasX") {
		d.Set("x", genSetScalarV(t))
	}
	return d
}

// genFindSortA draws the sort-field value: a small array of mixed scalar/document elements, an empty
// array (undefined), a scalar, null, or absent (the missing→null and empty→undefined sort-key rules).
func genFindSortA(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 8).Draw(t, "fsa") {
	case 0:
		return value.Null{}
	case 1:
		return value.Missing{}
	case 2:
		return value.Array{} // empty array → undefined
	case 3:
		return genSetScalarV(t)
	default:
		n := rapid.IntRange(0, 4).Draw(t, "fsn")
		a := make(value.Array, n)
		for i := range a {
			a[i] = genFindSortElem(t)
		}
		return a
	}
}

// genSortNestedC draws the find-sort corpus's nested field `c`: absent, a scalar (c.x/c.y miss → null),
// an array of {x?, y?} subdocuments (c.x and c.y share the single array `c` → correlated multikey, NOT
// parallel), or an object {x?, y?} whose members may themselves be arrays (c.x and c.y are then DISTINCT
// arrays → parallel arrays). So a {c.x, c.y} sort exercises both the correlated and the parallel branch.
func genSortNestedC(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 4).Draw(t, "cshape") {
	case 0:
		return value.Missing{}
	case 1:
		return genSetScalarV(t)
	case 2: // object with possibly-array members → c.x, c.y are distinct arrays (parallel) or scalars
		d := value.NewDocument()
		if v := genFindSortA(t); !value.IsMissing(v) {
			d.Set("x", v)
		}
		if v := genFindSortA(t); !value.IsMissing(v) {
			d.Set("y", v)
		}
		return d
	default: // array of {x?, y?} subdocs → c.x, c.y share array c → correlated, not parallel
		n := rapid.IntRange(0, 3).Draw(t, "cn")
		a := make(value.Array, n)
		for i := range a {
			sd := value.NewDocument()
			if rapid.Bool().Draw(t, "cex") {
				sd.Set("x", genSetScalarV(t))
			}
			if rapid.Bool().Draw(t, "cey") {
				sd.Set("y", genSetScalarV(t))
			}
			a[i] = sd
		}
		return a
	}
}

// genSortSpec draws a find sort over array-capable fields, always ending in _id:1 so a successful order
// is total (tie-break is a lib choice — testing.md §9): a single field, a dotted field, two top-level
// fields (parallel when both are arrays), a shared/divergent dotted pair (c.x, c.y), or a mixed pair.
func genSortSpec(t *rapid.T) bson.D {
	dir := func(name string) int32 { return rapid.SampledFrom([]int32{1, -1}).Draw(t, name) }
	switch rapid.IntRange(0, 4).Draw(t, "ssort") {
	case 0:
		return bD(bE("a", dir("d0")), bE("_id", 1))
	case 1:
		return bD(bE("a.x", dir("d1")), bE("_id", 1))
	case 2:
		return bD(bE("a", dir("d2a")), bE("b", dir("d2b")), bE("_id", 1))
	case 3:
		return bD(bE("c.x", dir("d3x")), bE("c.y", dir("d3y")), bE("_id", 1))
	default:
		return bD(bE("a", dir("d4a")), bE("c.x", dir("d4c")), bE("_id", 1))
	}
}

// TestDiffFindSortArrayRapid: find with a sort over array-valued fields must agree with mongod's
// SortKeyGenerator — the minimum multikey key (min element ascending / max descending), correlated
// across fields sharing one array prefix, empty array as undefined (below null), missing field as null —
// OR, when a document's sort fields reach two distinct arrays, the same "parallel arrays" BadValue. A
// trailing _id:1 (a unique scalar) makes any successful order total.
func TestDiffFindSortArrayRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			if v := genFindSortA(t); !value.IsMissing(v) {
				d.Set("a", v)
			}
			if v := genFindSortA(t); !value.IsMissing(v) {
				d.Set("b", v)
			}
			if v := genSortNestedC(t); !value.IsMissing(v) {
				d.Set("c", v)
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)
		sortD := genSortSpec(t)
		of := runFind(t, b.oracle, coll, bD(), options.Find().SetSort(sortD))
		mf := runFind(t, b.moncko, coll, bD(), options.Find().SetSort(sortD))
		compareResults(t, of, mf, byteExactSpec())
	})
}

// TestDiffSortParallelArrays pins the parallel-array sort rejection (BadValue "cannot sort with keys that
// are parallel arrays") at all three sort call sites — find, aggregate $sort, and findAndModify — which
// share one pre-check (find.go sortLess). A document with two distinct top-level arrays under a compound
// sort {a:1,b:1} must error identically on both backends (findAndModify generates the sort key for every
// matched document, so it rejects even though the chosen document is not the parallel one); the control
// (one array + a scalar) is not parallel and orders by the multikey minimum.
func TestDiffSortParallelArrays(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	mk := func(id int, a, bv any) bson.Raw {
		raw, err := bson.Marshal(bD(bE("_id", int32(id)), bE("a", a), bE("b", bv)))
		if err != nil {
			panic(err)
		}
		return raw
	}
	sortAB := bson.D{{Key: "a", Value: 1}, {Key: "b", Value: 1}, {Key: "_id", Value: 1}}

	clearColl(t, b, coll)
	insertBoth(t, b, coll, []bson.Raw{
		mk(0, int32(1), int32(2)),
		mk(1, bson.A{1, 2}, bson.A{3, 4}), // two distinct arrays → parallel
		mk(2, int32(5), int32(6)),
	})
	compareResults(t,
		runFind(t, b.oracle, coll, bD(), options.Find().SetSort(sortAB)),
		runFind(t, b.moncko, coll, bD(), options.Find().SetSort(sortAB)),
		byteExactSpec(),
	)

	agg := bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$sort", sortAB))}), bE("cursor", bD()))
	compareResults(t, runAggregate(t, b.oracle, agg), runAggregate(t, b.moncko, agg), byteExactSpec())
	fam := bD(bE("findAndModify", coll), bE("query", bD()), bE("sort", sortAB), bE("remove", true))
	compareFAM(t, runFindAndModify(t, b.oracle, fam), runFindAndModify(t, b.moncko, fam))

	// Control: one array + a scalar is NOT parallel — the multikey minimum orders the documents.
	clearColl(t, b, coll)
	insertBoth(t, b, coll, []bson.Raw{
		mk(0, bson.A{3, 1}, int32(9)), // min element 1 (ascending)
		mk(1, bson.A{2}, int32(8)),
		mk(2, int32(5), int32(7)),
	})
	compareResults(t,
		runFind(t, b.oracle, coll, bD(), options.Find().SetSort(sortAB)),
		runFind(t, b.moncko, coll, bD(), options.Find().SetSort(sortAB)),
		byteExactSpec(),
	)

}
