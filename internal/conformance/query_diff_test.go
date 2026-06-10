//go:build conformance

package conformance

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"pgregory.net/rapid"
)

// --- rapid matcher generator (architecture §5.3): a filter over the corpus fields, spanning the
// implemented match operators + an occasional invalid one (error parity by differential agreement). ---

func genConstArray(t *rapid.T) bson.A {
	return bson.A(rapid.SliceOfN(rapid.Custom(genConst), 0, 3).Draw(t, "narr"))
}

// matcherRegexPatterns: RE2-valid patterns biased to hit the corpus strings (genStr = [a-zA-Z0-9 ]).
// Kept valid-only so the matcher differential stays on the match channel (invalid-regex error-code
// parity is exercised separately).
var matcherRegexPatterns = []string{"^a", "b", "[0-9]", "x.*", "5", "a.c", "[a-z]+", "", ".*", "z$"}

// genRegexLiteral draws a BSON regex literal (the /pat/opts form) for the $in/$all/$not paths.
func genRegexLiteral(t *rapid.T) bson.Regex {
	return bson.Regex{
		Pattern: rapid.SampledFrom(matcherRegexPatterns).Draw(t, "relit"),
		Options: rapid.SampledFrom([]string{"", "i", "m", "s"}).Draw(t, "relitopts"),
	}
}

// genInArray draws an $in/$nin list whose elements are constants and (occasionally) regex literals —
// a regex element matches string elements by pattern (mongo: InMatchExpression::_regexes).
func genInArray(t *rapid.T) bson.A {
	return bson.A(rapid.SliceOfN(rapid.Custom(func(t *rapid.T) any {
		if rapid.IntRange(0, 2).Draw(t, "inregex") == 0 {
			return genRegexLiteral(t)
		}
		return genConst(t)
	}), 0, 3).Draw(t, "ninarr"))
}

// genElemMatchBody draws a $elemMatch argument: object form (a sub-predicate on an element field x/y,
// exercising document descent) or value form (operators applied to the element directly).
func genElemMatchBody(t *rapid.T) bson.D {
	if rapid.Bool().Draw(t, "emobj") {
		f := rapid.SampledFrom([]string{"x", "y"}).Draw(t, "emfield")
		if rapid.Bool().Draw(t, "emeq") {
			return bD(bE(f, genConst(t)))
		}
		op := rapid.SampledFrom([]string{"$gt", "$lt", "$gte", "$lte", "$eq", "$ne"}).Draw(t, "emsubop")
		return bD(bE(f, bD(bE(op, genConst(t)))))
	}
	return genElemValueBody(t)
}

// genAllArray draws a $all argument array, spanning the three faithful shapes (MongoDB 8.0):
// the $elemMatch-keyed mode (every element {$elemMatch:…}); the value/regex mode (constants,
// regex literals, bare {k:v} objects → equality); and two invalid shapes for error-code parity — a
// $elemMatch element mixed with a non-$elemMatch one ("$all/$elemMatch has to be consistent"), and a
// $-operator object element ("no $ expressions in $all").
func genAllArray(t *rapid.T) bson.A {
	switch rapid.IntRange(0, 4).Draw(t, "allmode") {
	case 0:
		return bson.A(rapid.SliceOfN(rapid.Custom(func(t *rapid.T) any {
			return bD(bE("$elemMatch", genElemMatchBody(t)))
		}), 1, 2).Draw(t, "allemn"))
	case 1:
		// inconsistent: a leading $elemMatch element followed by a non-$elemMatch one.
		return bson.A{bD(bE("$elemMatch", genElemMatchBody(t))), genConst(t)}
	case 2:
		// a path-accepting-keyword object element → "no $ expressions in $all".
		switch rapid.IntRange(0, 2).Draw(t, "allbad") {
		case 0:
			op := rapid.SampledFrom([]string{"$gt", "$lt", "$eq", "$gte", "$lte"}).Draw(t, "allbadcmp")
			return bson.A{bD(bE(op, genConst(t)))}
		case 1:
			return bson.A{bD(bE("$in", genConstArray(t)))}
		default:
			// $elemMatch NOT first (a leading scalar selects value/regex mode), so it is read as a
			// forbidden operator object, not as $elemMatch mode.
			return bson.A{genConst(t), bD(bE("$elemMatch", genElemMatchBody(t)))}
		}
	default:
		// value/regex mode: constants, regex literals, and bare {k:v} objects (equality).
		return bson.A(rapid.SliceOfN(rapid.Custom(func(t *rapid.T) any {
			switch rapid.IntRange(0, 3).Draw(t, "allelem") {
			case 0:
				return genRegexLiteral(t)
			case 1:
				return bD(bE(rapid.SampledFrom([]string{"x", "y"}).Draw(t, "allbk"), genConst(t)))
			default:
				return genConst(t)
			}
		}), 0, 3).Draw(t, "allvn"))
	}
}

// genElemValueBody builds a $elemMatch value-form body — operators applied directly to each array
// element. Spans comparisons plus the per-element forms $exists and $not (object body, multi-op body,
// and regex literal), occasionally ANDing a comparison with one of them (distinct keys) to exercise
// the per-element conjunction.
func genElemValueBody(t *rapid.T) bson.D {
	pred := func() bson.E {
		switch rapid.IntRange(0, 5).Draw(t, "emvkind") {
		case 0:
			op := rapid.SampledFrom([]string{"$gt", "$lt", "$gte", "$lte", "$eq", "$ne"}).Draw(t, "emvcmp")
			return bE(op, genConst(t))
		case 1:
			return bE("$exists", rapid.Bool().Draw(t, "emvexists"))
		case 2:
			op := rapid.SampledFrom([]string{"$gt", "$lt", "$gte", "$lte", "$eq"}).Draw(t, "emvnotop")
			return bE("$not", bD(bE(op, genConst(t)))) // $not: {$op: c} per element
		case 3:
			// $not with a two-operator body → NOT(AND(...)) per element.
			return bE("$not", bD(
				bE("$gte", genConst(t)),
				bE("$lte", genConst(t))))
		case 4:
			return bE("$not", genRegexLiteral(t)) // $not: /re/ per element
		default:
			return bE("$regex", rapid.SampledFrom(matcherRegexPatterns).Draw(t, "emvre"))
		}
	}
	if rapid.Bool().Draw(t, "emvcombo") {
		// A comparison ANDed with $exists or $not — guaranteed-distinct keys.
		cmp := rapid.SampledFrom([]string{"$gt", "$lt", "$gte", "$lte"}).Draw(t, "emvcombocmp")
		if rapid.Bool().Draw(t, "emvcomboexists") {
			return bD(bE(cmp, genConst(t)), bE("$exists", rapid.Bool().Draw(t, "emvcomboex")))
		}
		nop := rapid.SampledFrom([]string{"$gt", "$lt", "$eq"}).Draw(t, "emvcombonot")
		return bD(bE(cmp, genConst(t)), bE("$not", bD(bE(nop, genConst(t)))))
	}
	return bD(pred())
}

// genFieldPredicate generates the right-hand side of a {field: …} clause: an equality value or one of
// the path/array operators.
func genFieldPredicate(t *rapid.T) any {
	switch rapid.IntRange(0, 14).Draw(t, "pred") {
	case 0:
		return genConst(t) // equality
	case 1:
		op := rapid.SampledFrom([]string{"$eq", "$ne", "$gt", "$gte", "$lt", "$lte"}).Draw(t, "cmpop")
		return bD(bE(op, genConst(t)))
	case 2:
		return bD(bE("$in", genInArray(t)))
	case 3:
		return bD(bE("$nin", genInArray(t)))
	case 4:
		return bD(bE("$exists", rapid.Bool().Draw(t, "exists")))
	case 5:
		return bD(bE("$type", genTypeArg(t)))
	case 6:
		return bD(bE("$size", rapid.IntRange(0, 5).Draw(t, "size")))
	case 7:
		switch rapid.IntRange(0, 5).Draw(t, "modkind") {
		case 0:
			return bD(bE("$mod", bson.A{int32(0), int32(1)})) // zero divisor → "divisor cannot be 0" (BadValue)
		case 1:
			return bD(bE("$mod", bson.A{int32(3)})) // too few elements (BadValue)
		case 2:
			return bD(bE("$mod", bson.A{int32(2), int32(1), int32(0)})) // too many elements (BadValue)
		case 3:
			return bD(bE("$mod", bson.A{"x", int32(1)})) // non-numeric divisor (BadValue)
		case 4:
			// a fractional divisor/remainder truncates toward zero (mongod tryCoerce static_cast == moncko
			// asInt64Trunc): {$mod:[2.5,0.5]} is the valid matcher `x % 2 == 0` on both — a selection-parity case.
			return bD(bE("$mod", bson.A{2.5, 0.5}))
		default:
			return bD(bE("$mod", bson.A{rapid.IntRange(1, 5).Draw(t, "modd"), rapid.IntRange(0, 4).Draw(t, "modr")}))
		}
	case 8:
		return bD(bE("$all", genAllArray(t)))
	case 9:
		return bD(bE("$elemMatch", genElemMatchBody(t)))
	case 10:
		// $not negates a single field operator (or a /re/ literal). Span the comparison, membership,
		// element, and structural operators MongoDB 8.0 allows inside $not — not just $gt/$lt/$eq/$in.
		switch rapid.IntRange(0, 4).Draw(t, "notkind") {
		case 0:
			return bD(bE("$not", genRegexLiteral(t))) // {$not: /re/}
		case 1:
			op := rapid.SampledFrom([]string{"$gt", "$lt", "$gte", "$lte", "$eq", "$ne"}).Draw(t, "notcmp")
			return bD(bE("$not", bD(bE(op, genConst(t)))))
		case 2:
			op := rapid.SampledFrom([]string{"$in", "$nin"}).Draw(t, "notin")
			return bD(bE("$not", bD(bE(op, genInArray(t)))))
		case 3:
			switch rapid.IntRange(0, 3).Draw(t, "notfield") {
			case 0:
				return bD(bE("$not", bD(bE("$exists", rapid.Bool().Draw(t, "notexists")))))
			case 1:
				return bD(bE("$not", bD(bE("$type", genTypeArg(t)))))
			default:
				return bD(bE("$not", bD(bE("$size", rapid.IntRange(0, 4).Draw(t, "notsize")))))
			}
		default:
			return bD(bE("$not", bD(bE("$mod", bson.A{int32(2), int32(0)})))) // negate a $mod predicate
		}
	case 11:
		re := bD(bE("$regex", rapid.SampledFrom([]any{"^a", "b", "[0-9]", "x.*", "5"}).Draw(t, "re")))
		if opts := rapid.SampledFrom([]string{"", "i", "m", "s"}).Draw(t, "reopts"); opts != "" {
			re = append(re, bE("$options", opts))
		}
		return re
	case 12:
		op := rapid.SampledFrom([]string{"$bitsAllSet", "$bitsAnySet", "$bitsAllClear", "$bitsAnyClear"}).Draw(t, "bitsop")
		if rapid.Bool().Draw(t, "bitsmask") {
			return bD(bE(op, rapid.IntRange(0, 255).Draw(t, "bitsmaskv"))) // numeric bitmask
		}
		pos := bson.A(rapid.SliceOfN(rapid.Custom(func(t *rapid.T) any {
			return rapid.IntRange(0, 63).Draw(t, "bitpos") // bit positions in [0,63]
		}), 0, 4).Draw(t, "nbits"))
		return bD(bE(op, pos))
	case 13:
		// equality to an array or document — whole-array equality and field-order-sensitive document
		// equality, bare or under $eq/$ne/$in (paths a scalar RHS never reaches).
		v := genEqArrayDoc(t)
		switch rapid.IntRange(0, 3).Draw(t, "eqadkind") {
		case 0:
			return bD(bE("$eq", v))
		case 1:
			return bD(bE("$ne", v))
		case 2:
			return bD(bE("$in", bson.A{v, genConst(t)}))
		default:
			return v
		}
	default:
		return bD(bE("$nosuchop", 1)) // invalid operator → both backends must error with the same code
	}
}

// genEqArrayDoc draws an array or a small {x?,y?} document as an equality right-hand side — the x/y keys
// and corpus-sized scalars give it a real chance of equalling a corpus array/sub-document (field-order
// sensitive), not just exercising the no-match path.
func genEqArrayDoc(t *rapid.T) any {
	if rapid.Bool().Draw(t, "eqarr") {
		return genConstArray(t)
	}
	d := bD()
	for _, k := range []string{"x", "y"} {
		if rapid.Bool().Draw(t, "eqdk_"+k) {
			d = append(d, bE(k, genConst(t)))
		}
	}
	return d
}

// typeAliases / typeCodes are the BSON type forms a $type predicate accepts in MongoDB 8.0 (a "number"
// alias matches any numeric, MinKey is -1 and MaxKey is 127). Deprecated types (undefined/dbPointer/
// symbol/code) are omitted — the driver cannot store them, so they would only ever match nothing.
var (
	typeAliases = []string{"double", "string", "object", "array", "binData", "objectId", "bool", "date", "null", "regex", "int", "timestamp", "long", "decimal", "minKey", "maxKey", "number"}
	typeCodes   = []int{1, 2, 3, 4, 5, 7, 8, 9, 10, 11, 16, 17, 18, 19, -1, 127}
)

// genTypeArg draws a $type argument in any of MongoDB 8.0's three accepted forms: a single alias string, a
// single numeric type code, or a (non-empty) array mixing aliases and codes.
func genTypeArg(t *rapid.T) any {
	switch rapid.IntRange(0, 4).Draw(t, "typeargkind") {
	case 0:
		return int32(rapid.SampledFrom(typeCodes).Draw(t, "typecode"))
	case 1, 2:
		return rapid.SampledFrom(typeAliases).Draw(t, "typealias")
	default:
		return bson.A(rapid.SliceOfN(rapid.Custom(func(t *rapid.T) any {
			if rapid.Bool().Draw(t, "taa") {
				return rapid.SampledFrom(typeAliases).Draw(t, "tav")
			}
			return int32(rapid.SampledFrom(typeCodes).Draw(t, "tcv"))
		}), 1, 3).Draw(t, "typearr"))
	}
}

// genAlwaysBool draws a constant predicate {$alwaysTrue|$alwaysFalse: arg}: mostly the sole valid
// argument 1 ($alwaysTrue matches all, $alwaysFalse none), occasionally an invalid argument (0, 2, a
// non-integral double, a non-numeric) so the differential checks the FailedToParse error-code parity by
// agreement too. Emitted at any depth, so its acceptance nested inside $and/$or/$nor is exercised.
func genAlwaysBool(t *rapid.T) bson.D {
	op := rapid.SampledFrom([]string{"$alwaysTrue", "$alwaysFalse"}).Draw(t, "alwaysop")
	var arg any
	switch rapid.IntRange(0, 6).Draw(t, "alwaysarg") {
	case 0:
		arg = int32(0) // valid integer, != 1 → FailedToParse
	case 1:
		arg = int32(2)
	case 2:
		arg = 1.5 // non-integral double → FailedToParse
	case 3:
		arg = "x" // non-numeric → FailedToParse
	default:
		arg = int32(1) // the sole valid argument
	}
	return bD(bE(op, arg))
}

// genFilter generates a match filter over the corpus fields (a/b/c/a.x), spanning logical operators,
// $expr, the constant predicates, and the field predicates. vars depth bounds the nesting.
func genFilter(t *rapid.T, depth int) bson.D {
	if depth > 0 && rapid.IntRange(0, 3).Draw(t, "logical") == 0 {
		op := rapid.SampledFrom([]string{"$and", "$or", "$nor"}).Draw(t, "logop")
		clauses := bson.A(rapid.SliceOfN(rapid.Custom(func(t *rapid.T) any {
			return genFilter(t, depth-1)
		}), 1, 3).Draw(t, "nclauses"))
		return bD(bE(op, clauses))
	}
	if rapid.IntRange(0, 6).Draw(t, "exprclause") == 0 {
		return bD(bE("$expr", genExpr(t, 2, nil)))
	}
	if rapid.IntRange(0, 7).Draw(t, "alwaysbool") == 0 {
		return genAlwaysBool(t)
	}
	// Plain fields, a nested key (a.x), and numeric array-offset paths — a terminal offset (a.0) yields the
	// element as-is (no leaf-array expansion), a non-terminal offset (a.0.x) descends into the element, and
	// "01" is not a canonical offset so it reads as a (non-matching) field name.
	field := rapid.SampledFrom([]string{"a", "b", "c", "a.x", "a.0", "a.1", "a.0.x", "b.0", "a.01"}).Draw(t, "field")
	return bD(bE(field, genFieldPredicate(t)))
}

// genTopFilter wraps genFilter for the top-level find matcher differential, occasionally attaching a
// top-level $comment — a no-op metadata operator (matchAll on both backends, accepted beside any other
// clause) — so TestDiffFindRapid exercises the $comment query-tree atom (catalogue.QueryPathlessTreeAtoms),
// keeping its EvidenceQueryTree evidence non-vacuous (the genFilterOps mirror in query_tree_regions_test.go
// lists $comment). It is emitted only here at the top level, never inside $and/$or/$nor where its
// acceptance beside other clauses is not guaranteed.
func genTopFilter(t *rapid.T, depth int) bson.D {
	f := genFilter(t, depth)
	if rapid.IntRange(0, 4).Draw(t, "topcomment") == 0 {
		f = append(f, bE("$comment", rapid.SampledFrom([]string{"c", "note", "trace"}).Draw(t, "topcommentv")))
	}
	return f
}

// TestDiffFindRapid: random match filters over random corpora must select identical documents on
// moncko and the oracle — the property-based differential for the matcher (M.1/M.2). The generator
// spans the operator surface and occasionally emits an invalid operator, so byte-exact result parity
// AND error-code parity are both checked by agreement. rapid shrinks any divergence.
func TestDiffFindRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(0, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genExprDoc(t, i)
		}
		runSeq(t, b, coll, docs, []Check{findProbe(coll, genTopFilter(t, 3), bson.D{}, bsoncompare.ByteExact())})
	})
}

// TestDiffCountRapid: the count command must agree with the oracle on the matching-document count for a
// random filter over a random corpus, across random skip/limit (incl. negative limit, which mongod
// treats by absolute value — countParseLimit). Reuses genFilter, so the matcher surface (and its
// invalid-operator error parity) rides the count path; the {n} reply field is compared by BSON type +
// bytes so the int32-when-it-fits reply type is pinned, not just the magnitude.
func TestDiffCountRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(0, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genExprDoc(t, i)
		}
		insertBoth(t, b, coll, docs)
		q := genFilter(t, 3)
		skip := rapid.IntRange(0, 3).Draw(t, "skip")
		// Mostly a valid int32 limit (negative exercises the abs-value rule); occasionally a malformed value
		// MongoDB 8.0 rejects: a non-number is BadValue(2), a non-integral number is FailedToParse(40); an
		// integral NumberDecimal is accepted.
		var limit any
		switch rapid.IntRange(0, 7).Draw(t, "limkind") {
		case 0:
			limit = "x" // non-number → BadValue(2)
		case 1:
			limit = 1.5 // non-integral double → FailedToParse(40)
		case 2:
			dec, _ := bson.ParseDecimal128("3") // integral NumberDecimal → accepted (limit 3)
			limit = dec
		default:
			limit = int32(rapid.IntRange(-3, 3).Draw(t, "limv"))
		}
		cmd := bD(bE("count", coll), bE("query", q), bE("skip", skip), bE("limit", limit))
		oRes, oc, ook := runCmd(t, b.oracle, cmd)
		mRes, mc, mok := runCmd(t, b.moncko, cmd)
		if ook != mok || oc != mc {
			t.Fatalf("count success/code differs: filter=%v skip=%d limit=%v oracle ok=%v code=%d, moncko ok=%v code=%d",
				q, skip, limit, ook, oc, mok, mc)
		}
		if !ook {
			return
		}
		on, mn := oRes.Lookup("n"), mRes.Lookup("n")
		if on.Type != mn.Type || !bytes.Equal(on.Value, mn.Value) {
			t.Errorf("count n differs: filter=%v skip=%d limit=%v oracle=(type %d, %v) moncko=(type %d, %v)",
				q, skip, limit, on.Type, on, mn.Type, mn)
		}
	})
}

// runDistinct runs the distinct command and projects it: the decoded distinct values on success, or the
// command-error code on failure.
func runDistinct(t failer, c *mongo.Client, coll, key string, q bson.D) (failed bool, code int32, vals []value.Value) {
	t.Helper()
	res, code, ok := runCmd(t, c, bD(bE("distinct", coll), bE("key", key), bE("query", q)))
	if !ok {
		return true, code, nil
	}
	arr, _ := res.Lookup("values").ArrayOK()
	elems, _ := bson.Raw(arr).Elements()
	vals = make([]value.Value, 0, len(elems))
	for _, e := range elems {
		v, err := value.Decode(e.Value())
		if err != nil {
			t.Fatalf("decode distinct value: %v", err)
		}
		vals = append(vals, v)
	}
	return false, 0, vals
}

// TestDiffDistinctRapid: the distinct command must agree with the oracle on the set of distinct values
// of a key path over the documents matching a random filter — across scalar, array (expanded), and
// dotted-into-array (a.x/b.y) keys. The values are compared as a SET under value equality (each side
// sorted by the canonical order, then element-wise value.Compare==0): mongod's distinct deduplicates by
// value (1 and 1.0 collapse) and the specific numeric REPRESENTATION it keeps is collection-scan-order
// dependent (a documented non-contract), so the contractual projection is the value set, not the bytes.
// Reuses genFilter, so the matcher's error parity rides the distinct path too.
func TestDiffDistinctRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(0, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genExprDoc(t, i)
		}
		insertBoth(t, b, coll, docs)
		// Well-formed keys plus the malformed forms MongoDB 8.0 rejects (the key is validated as a FieldPath):
		// "" → 40352, trailing dot → 40353, empty component → 15998, embedded NUL → 31032, $-prefix → 16410.
		key := rapid.SampledFrom([]string{"a", "b", "c", "a.x", "b.y", "_id", "", "a.", ".a", "a..b", "a\x00b", "$a", "a.$b"}).Draw(t, "key")
		var q bson.D
		if rapid.Bool().Draw(t, "filtered") {
			q = genFilter(t, 2)
		} else {
			q = bD()
		}
		of, oc, ov := runDistinct(t, b.oracle, coll, key, q)
		mf, mc, mv := runDistinct(t, b.moncko, coll, key, q)
		if of != mf || (of && oc != mc) {
			t.Fatalf("distinct key=%q filter=%v success/code differs: oracle failed=%v(code=%d) moncko failed=%v(code=%d)",
				key, q, of, oc, mf, mc)
		}
		if of {
			return
		}
		slices.SortStableFunc(ov, value.Compare)
		slices.SortStableFunc(mv, value.Compare)
		if len(ov) != len(mv) {
			t.Errorf("distinct key=%q filter=%v value count differs: oracle=%d %v moncko=%d %v", key, q, len(ov), ov, len(mv), mv)
			return
		}
		for i := range ov {
			if value.Compare(ov[i], mv[i]) != 0 {
				t.Errorf("distinct key=%q filter=%v value %d differs: oracle=%v moncko=%v", key, q, i, ov[i], mv[i])
			}
		}
	})
}

// --- driver-shape parity ($count via CountDocuments, ReplaceOne, Distinct, index helpers) ---

// runCountDocuments drives the driver's CountDocuments helper — which is an aggregation
// [{$match}, {$skip?}, {$limit?}, {$group:{_id:1, n:{$sum:1}}}] pipeline, NOT the count command — and
// projects the count, or the command-error code on failure.
func runCountDocuments(t failer, c *mongo.Client, coll string, filter bson.D, skip, limit int64) (failed bool, code int32, n int64) {
	t.Helper()
	guardOracle(t)
	opt := options.Count()
	if skip > 0 {
		opt.SetSkip(skip)
	}
	if limit > 0 {
		opt.SetLimit(limit)
	}
	n, err := c.Database("d").Collection(coll).CountDocuments(context.Background(), filter, opt)
	if err != nil {
		var ce mongo.CommandError
		if errors.As(err, &ce) {
			return true, ce.Code, 0
		}
		fatalOp(t, "countDocuments", err)
	}
	return false, 0, n
}

// TestDiffCountDocumentsRapid: the driver's CountDocuments (an aggregate $match→$group{_id:1,
// n:{$sum:1}} shape, with optional $skip/$limit) must agree with the oracle on the count, or on the
// command-error code for an invalid filter. This exercises the aggregate count path the driver emits,
// distinct from the raw count command (TestDiffCountRapid), including mongod's SBE missing-vs-MinKey
// comparison quirk on this shape.
func TestDiffCountDocumentsRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(0, 8).Draw(t, "ndocs")
		if n > 0 {
			docs := make([]bson.Raw, n)
			for i := range docs {
				docs[i] = genExprDoc(t, i)
			}
			insertBoth(t, b, coll, docs)
		}
		q := genFilter(t, 3)
		skip := int64(rapid.IntRange(0, 4).Draw(t, "skip"))
		limit := int64(rapid.IntRange(0, 6).Draw(t, "limit")) // 0 → no limit
		of, oc, on := runCountDocuments(t, b.oracle, coll, q, skip, limit)
		mf, mc, mn := runCountDocuments(t, b.moncko, coll, q, skip, limit)
		if of != mf || (of && oc != mc) {
			t.Fatalf("countDocuments success/code differs: filter=%v skip=%d limit=%v oracle=(failed=%v,code=%d) moncko=(failed=%v,code=%d)",
				q, skip, limit, of, oc, mf, mc)
		}
		if !of && on != mn {
			t.Errorf("countDocuments n differs: filter=%v skip=%d limit=%v oracle=%d moncko=%d", q, skip, limit, on, mn)
		}
	})
}

func TestDiffCountDocumentsSBEMissingMinKey(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	d := value.NewDocument()
	d.Set("_id", value.Int32(0))
	d.Set("m", value.MinKey{})
	raw, err := d.ToRaw()
	if err != nil {
		t.Fatal(err)
	}
	insertBoth(t, b, coll, []bson.Raw{raw})
	filter := bD(bE("$expr", bD(bE("$lt", bson.A{"$a", "$m"}))))
	of, oc, on := runCountDocuments(t, b.oracle, coll, filter, 0, 0)
	mf, mc, mn := runCountDocuments(t, b.moncko, coll, filter, 0, 0)
	if of != mf || oc != mc || on != mn || on != 1 {
		t.Fatalf("countDocuments SBE missing/MinKey differs: oracle=(failed=%v,code=%d,n=%d) moncko=(failed=%v,code=%d,n=%d)", of, oc, on, mf, mc, mn)
	}
}

// replaceResult is the contract-relevant projection of a driver ReplaceOne reply.
type replaceResult struct {
	failed                      bool
	code                        int32
	matched, modified, upserted int64
	upsertedID                  string
}

// driverReplaceOne drives the driver's ReplaceOne helper (a single-document replacement update — the
// wire shape the driver emits for ReplaceOne, with optional upsert) and projects the UpdateResult.
func driverReplaceOne(t failer, c *mongo.Client, coll string, filter, replacement bson.D, upsert bool) replaceResult {
	t.Helper()
	guardOracle(t)
	opt := options.Replace()
	if upsert {
		opt.SetUpsert(true)
	}
	res, err := c.Database("d").Collection(coll).ReplaceOne(context.Background(), filter, replacement, opt)
	if err != nil {
		var ce mongo.CommandError
		if errors.As(err, &ce) {
			return replaceResult{failed: true, code: ce.Code}
		}
		var we mongo.WriteException
		if errors.As(err, &we) && len(we.WriteErrors) > 0 {
			return replaceResult{failed: true, code: int32(we.WriteErrors[0].Code)}
		}
		fatalOp(t, "replaceOne", err)
	}
	out := replaceResult{matched: res.MatchedCount, modified: res.ModifiedCount, upserted: res.UpsertedCount}
	if res.UpsertedID != nil {
		out.upsertedID = fmt.Sprintf("%v", res.UpsertedID)
	}
	return out
}

// driverDistinctSet drives the driver's Distinct helper and returns the value set (canonical-sorted).
func driverDistinctSet(t failer, c *mongo.Client, coll, key string) []value.Value {
	t.Helper()
	guardOracle(t)
	raw, err := c.Database("d").Collection(coll).Distinct(context.Background(), key, bD()).Raw()
	if err != nil {
		fatalOp(t, "distinct", err)
	}
	elems, _ := bson.Raw(raw).Elements()
	out := make([]value.Value, 0, len(elems))
	for _, e := range elems {
		v, derr := value.Decode(e.Value())
		if derr != nil {
			t.Fatalf("decode distinct value: %v", derr)
		}
		out = append(out, v)
	}
	slices.SortStableFunc(out, value.Compare)
	return out
}

// TestDiffDriverShapes confirms the exact command shapes the Go driver's high-level helpers emit —
// ReplaceOne (replacement update), Distinct (over nested/array fields), and the index helpers
// (CreateOne incl. unique / List / DropOne) — produce identical results on moncko and the oracle.
// The underlying semantics are also covered by the raw-command differentials; this pins the driver
// encodings end-to-end. The index subtest reuses one collection (DDL churn — testing.md §7).
func TestDiffDriverShapes(t *testing.T) {
	b := dialBackends(t)
	ctx := context.Background()

	t.Run("ReplaceOne", func(t *testing.T) {
		coll := seedBoth(t, b, []bson.Raw{
			abDoc(1, value.Int32(10), value.Str("x")),
			abDoc(2, value.Int32(20), value.Str("y")),
		})
		defer dropColl(b, coll)
		cases := []struct {
			name        string
			filter, rep bson.D
			upsert      bool
		}{
			{"match", bD(bE("_id", int32(1))), bD(bE("a", int32(99))), false},
			{"nomatch", bD(bE("_id", int32(77))), bD(bE("a", int32(1))), false},
			{"upsert-insert", bD(bE("_id", int32(5))), bD(bE("a", int32(7))), true},
			{"upsert-match", bD(bE("_id", int32(2))), bD(bE("a", int32(8))), true},
		}
		for _, c := range cases {
			o := driverReplaceOne(t, b.oracle, coll, c.filter, c.rep, c.upsert)
			m := driverReplaceOne(t, b.moncko, coll, c.filter, c.rep, c.upsert)
			if o != m {
				t.Errorf("%s: ReplaceOne result differs: oracle=%+v moncko=%+v", c.name, o, m)
			}
		}
		runChecks(t, b, []Check{findProbe(coll, bD(), bD(), bsoncompare.ByteExact())})
	})

	t.Run("Distinct", func(t *testing.T) {
		mk := func(id int, a value.Value, arr value.Array) bson.Raw {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(id)))
			d.Set("a", a)
			d.Set("arr", arr)
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			return raw
		}
		sub := func(x int32) *value.Document { d := value.NewDocument(); d.Set("x", value.Int32(x)); return d }
		coll := seedBoth(t, b, []bson.Raw{
			mk(1, sub(1), value.Array{value.Int32(1), value.Int32(2)}),
			mk(2, sub(2), value.Array{value.Int32(2), value.Int32(3)}),
			mk(3, sub(1), value.Array{value.Int32(1)}),
		})
		defer dropColl(b, coll)
		for _, key := range []string{"a", "a.x", "arr", "_id"} {
			ov, mv := driverDistinctSet(t, b.oracle, coll, key), driverDistinctSet(t, b.moncko, coll, key)
			if len(ov) != len(mv) {
				t.Errorf("Distinct key=%q count differs: oracle=%v moncko=%v", key, ov, mv)
				continue
			}
			for i := range ov {
				if value.Compare(ov[i], mv[i]) != 0 {
					t.Errorf("Distinct key=%q value %d differs: oracle=%v moncko=%v", key, i, ov[i], mv[i])
				}
			}
		}
	})

	t.Run("Indexes", func(t *testing.T) {
		coll := freshColl()
		insertBoth(t, b, coll, []bson.Raw{abDoc(1, value.Int32(1), value.Int32(2))})
		defer dropColl(b, coll)
		models := []mongo.IndexModel{
			{Keys: bson.D{{Key: "a", Value: 1}}},
			{Keys: bson.D{{Key: "a", Value: 1}, {Key: "b", Value: -1}}},
			{Keys: bson.D{{Key: "u", Value: 1}}, Options: options.Index().SetUnique(true)},
		}
		// CreateOne: the generated index names must match.
		for _, mdl := range models {
			on, oerr := b.oracle.Database("d").Collection(coll).Indexes().CreateOne(ctx, mdl)
			mn, merr := b.moncko.Database("d").Collection(coll).Indexes().CreateOne(ctx, mdl)
			if (oerr == nil) != (merr == nil) {
				t.Fatalf("CreateOne %v: error parity differs: oracle=%v moncko=%v", mdl.Keys, oerr, merr)
			}
			if on != mn {
				t.Errorf("CreateOne %v: name differs: oracle=%q moncko=%q", mdl.Keys, on, mn)
			}
		}
		// List: the index spec set (name → spec) must match.
		listSpecs := func(c *mongo.Client) map[string]bson.Raw {
			cur, err := c.Database("d").Collection(coll).Indexes().List(ctx)
			if err != nil {
				fatalOp(t, "listIndexes", err)
			}
			var specs []bson.Raw
			if err := cur.All(ctx, &specs); err != nil {
				fatalOp(t, "listIndexes cursor", err)
			}
			m := make(map[string]bson.Raw, len(specs))
			for _, s := range specs {
				name, _ := s.Lookup("name").StringValueOK()
				m[name] = s
			}
			return m
		}
		om, mm := listSpecs(b.oracle), listSpecs(b.moncko)
		if len(om) != len(mm) {
			t.Errorf("List: index count differs: oracle=%d moncko=%d", len(om), len(mm))
		}
		for name, os := range om {
			ms, ok := mm[name]
			if !ok {
				t.Errorf("List: index %q on oracle, absent on moncko", name)
				continue
			}
			if !bsoncompare.DocsEqual(os, ms, bsoncompare.ByteExact()) {
				t.Errorf("List: spec %q differs:\n oracle: %s\n moncko: %s", name, os.String(), ms.String())
			}
		}
		// DropOne: dropping by name must succeed on both.
		for _, name := range []string{"a_1", "u_1"} {
			oerr := b.oracle.Database("d").Collection(coll).Indexes().DropOne(ctx, name)
			merr := b.moncko.Database("d").Collection(coll).Indexes().DropOne(ctx, name)
			if (oerr == nil) != (merr == nil) {
				t.Errorf("DropOne %q: error parity differs: oracle=%v moncko=%v", name, oerr, merr)
			}
		}
		if len(listSpecs(b.oracle)) != len(listSpecs(b.moncko)) {
			t.Errorf("post-drop index count differs")
		}
	})
}
