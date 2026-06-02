package command

import (
	"math"
	"sort"
	"strings"

	"github.com/greatliontech/moncko/internal/expr"
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// groupExec is a compiled $group stage (document_source_group_base.cpp + the accumulator family). It
// partitions the input stream by a group-key expression (_id) and, per group, runs a set of
// accumulators. Group equality is the canonical value order (value.Compare == 0), so 1, 1L and 1.0
// share a group; the representative _id output is the first key seen. Output is one document per
// group, {_id: <key>, field: <accumulator result>, …}; a missing accumulator result becomes null
// (makeDocument's predictable-output rule). mongod's group output order is unspecified (hash order),
// so callers that need a deterministic order sort afterwards — moncko emits first-seen order.
type groupExec struct {
	id   expr.Expr
	accs []groupAcc
}

type groupAcc struct {
	name  string
	kind  accumKind
	arg   expr.Expr // the accumulator argument (the per-document expression); nil for $count
	nExpr expr.Expr // the per-group 'n' expression for the N-accumulators; nil otherwise
}

type accumKind int

const (
	accSum accumKind = iota
	accAvg
	accMin
	accMax
	accFirst
	accLast
	accPush
	accCount
	accAddToSet
	accMergeObjects
	accMinN
	accMaxN
	accFirstN
	accLastN
)

// isNAcc reports whether a kind is an N-accumulator (an {input, n} object spec).
func isNAcc(k accumKind) bool {
	return k == accMinN || k == accMaxN || k == accFirstN || k == accLastN
}

// accKinds maps an implemented accumulator name to its kind. knownAccs additionally names the real
// v8.0 accumulators moncko recognises but has not implemented (loud-failed as CommandNotSupported,
// distinct from mongod's 15952 for an unknown operator).
var accKinds = map[string]accumKind{
	"$sum": accSum, "$avg": accAvg, "$min": accMin, "$max": accMax,
	"$first": accFirst, "$last": accLast, "$push": accPush, "$count": accCount,
	"$addToSet": accAddToSet, "$mergeObjects": accMergeObjects,
	"$minN": accMinN, "$maxN": accMaxN, "$firstN": accFirstN, "$lastN": accLastN,
}

// knownAccs names the real v8.0 accumulators moncko recognises but has not implemented (loud-failed as
// CommandNotSupported, distinct from 15952 for a genuinely unknown operator). $concatArrays/$setUnion
// are deliberately absent: they are array EXPRESSIONS in v8.0, not accumulators (added as accumulators
// only in a later release), so as group operators they are unknown (15952), like any other non-operator.
var knownAccs = map[string]bool{
	"$stdDevPop": true, "$stdDevSamp": true,
	"$top": true, "$topN": true, "$bottom": true, "$bottomN": true,
	"$median": true, "$percentile": true, "$accumulator": true,
}

// parseGroup compiles a $group spec: a required _id group-key expression plus zero or more
// accumulator statements. Parse is validation (15947/15948/15955/17390 and the accumulator codes
// 40234/40235/40236/40237/40238/15952), and computed-field constant errors surface here via expr's
// parse-time Optimize.
func parseGroup(spec bson.Raw) (*groupExec, error) {
	elems, err := spec.Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $group specification")
	}
	g := &groupExec{}
	for _, e := range elems {
		if e.Key() == "_id" {
			if g.id != nil {
				return nil, mongoerr.New(mongoerr.CodeGroupIdOnce, "a group's _id may only be specified once")
			}
			id, err := parseGroupID(e.Value())
			if err != nil {
				return nil, err
			}
			g.id = id
			continue
		}
		acc, err := parseAccStatement(e.Key(), e.Value())
		if err != nil {
			return nil, err
		}
		g.accs = append(g.accs, acc)
	}
	if g.id == nil {
		return nil, mongoerr.New(mongoerr.CodeGroupNoId, "a group specification must include an _id")
	}
	return g, nil
}

// parseGroupID parses the _id group-key expression (parseIdExpression): an empty object groups on the
// constant {}; an object whose first field is $-prefixed is an operator expression; any other object
// is a document key (an ExpressionObject) that may not use inclusion-style number/bool fields (17390);
// anything else (field path, constant) is a plain operand.
func parseGroupID(rv bson.RawValue) (expr.Expr, error) {
	if doc, ok := rv.DocumentOK(); ok {
		sub := bson.Raw(doc)
		sel, _ := sub.Elements()
		if len(sel) > 0 && !strings.HasPrefix(sel[0].Key(), "$") {
			for _, e := range sel {
				if v, _ := value.Decode(e.Value()); isNumberOrBool(v) {
					return nil, mongoerr.New(mongoerr.CodeGroupIdInclusion, "$group does not support inclusion-style expressions")
				}
			}
		}
	}
	return expr.Parse(rv)
}

func isNumberOrBool(v value.Value) bool {
	if _, ok := v.(value.Bool); ok {
		return true
	}
	return value.IsNumeric(v)
}

// parseAccStatement parses one accumulator field {<field>: {<$acc>: <arg>}}
// (AccumulationStatement::parseAccumulationStatement).
func parseAccStatement(field string, val bson.RawValue) (groupAcc, error) {
	doc, ok := val.DocumentOK()
	sel, _ := bson.Raw(doc).Elements()
	if !ok || len(sel) == 0 || !strings.HasPrefix(sel[0].Key(), "$") {
		return groupAcc{}, mongoerr.Newf(mongoerr.CodeAccNotObject, "The field '%s' must be an accumulator object", field)
	}
	if strings.Contains(field, ".") {
		return groupAcc{}, mongoerr.Newf(mongoerr.CodeAccFieldDot, "The field name '%s' cannot contain '.'", field)
	}
	if strings.HasPrefix(field, "$") {
		return groupAcc{}, mongoerr.Newf(mongoerr.CodeAccFieldOperator, "The field name '%s' cannot be an operator name", field)
	}
	if len(sel) != 1 {
		return groupAcc{}, mongoerr.Newf(mongoerr.CodeAccOneField, "The field '%s' must specify one accumulator", field)
	}
	accName := sel[0].Key()
	argRV := sel[0].Value()
	if k, ok := accKinds[accName]; ok && isNAcc(k) {
		return parseNAcc(field, k, accName, argRV) // {input, n} object form, parsed before the array-unary check
	}
	if argRV.Type == bson.TypeArray {
		return groupAcc{}, mongoerr.Newf(mongoerr.CodeAccUnary, "The %s accumulator is a unary operator", accName)
	}
	kind, ok := accKinds[accName]
	if !ok {
		if knownAccs[accName] {
			return groupAcc{}, mongoerr.Unimplemented("accumulator " + accName)
		}
		return groupAcc{}, mongoerr.Newf(mongoerr.CodeGroupUnknownAcc, "unknown group operator '%s'", accName)
	}
	if kind == accCount { // $count takes no arguments, i.e. $count:{}
		if argRV.Type != bson.TypeEmbeddedDocument {
			return groupAcc{}, mongoerr.New(mongoerr.CodeTypeMismatch, "$count takes no arguments, i.e. $count:{}")
		}
		if e, _ := bson.Raw(argRV.Document()).Elements(); len(e) != 0 {
			return groupAcc{}, mongoerr.New(mongoerr.CodeTypeMismatch, "$count takes no arguments, i.e. $count:{}")
		}
		return groupAcc{name: field, kind: accCount}, nil
	}
	arg, err := expr.Parse(argRV)
	if err != nil {
		return groupAcc{}, err
	}
	return groupAcc{name: field, kind: kind, arg: arg}, nil
}

// parseNAcc parses an N-accumulator statement {<field>: {$minN|$maxN|$firstN|$lastN: {input, n}}}
// (accumulator_multi.cpp parseArgs): the spec must be an object with exactly the 'input' and 'n'
// fields. 'input' is the per-document argument and 'n' is the per-group count expression.
func parseNAcc(field string, kind accumKind, accName string, argRV bson.RawValue) (groupAcc, error) {
	specCode := mongoerr.CodeNAccMinMaxSpec
	if kind == accFirstN || kind == accLastN {
		specCode = mongoerr.CodeNAccFirstLastSpec
	}
	obj, ok := argRV.DocumentOK()
	if !ok {
		return groupAcc{}, mongoerr.Newf(specCode, "specification must be an object; found %s: %s", accName, argRV.String())
	}
	elems, _ := bson.Raw(obj).Elements()
	var inputRV, nRV bson.RawValue
	var haveInput, haveN bool
	for _, e := range elems {
		switch e.Key() {
		case "input":
			inputRV, haveInput = e.Value(), true
		case "n":
			nRV, haveN = e.Value(), true
		default:
			return groupAcc{}, mongoerr.Newf(mongoerr.CodeNAccUnknownArg, "Unknown argument for 'n' operator: %s", e.Key())
		}
	}
	if !haveN {
		return groupAcc{}, mongoerr.New(mongoerr.CodeNAccMissingN, "Missing value for 'n'")
	}
	if !haveInput {
		return groupAcc{}, mongoerr.New(mongoerr.CodeNAccMissingInput, "Missing value for 'input'")
	}
	arg, err := expr.Parse(inputRV)
	if err != nil {
		return groupAcc{}, err
	}
	nExpr, err := expr.Parse(nRV)
	if err != nil {
		return groupAcc{}, err
	}
	return groupAcc{name: field, kind: kind, arg: arg, nExpr: nExpr}, nil
}

// makeAcc builds a fresh accumulator for a new group. For the N-accumulators the per-group 'n' is
// evaluated against the group key and validated (numeric, integral, > 0) before constructing.
func (a groupAcc) makeAcc(keyCtx *expr.EvalCtx) (accumulator, error) {
	if !isNAcc(a.kind) {
		return newAccumulator(a.kind), nil
	}
	nv, err := a.nExpr.Eval(keyCtx)
	if err != nil {
		return nil, err
	}
	n, err := validateAccN(nv)
	if err != nil {
		return nil, err
	}
	switch a.kind {
	case accMinN:
		return &minMaxNAcc{n: n, sense: 1}, nil
	case accMaxN:
		return &minMaxNAcc{n: n, sense: -1}, nil
	case accFirstN:
		return &firstLastNAcc{n: n}, nil
	default: // accLastN
		return &firstLastNAcc{n: n, last: true}, nil
	}
}

// validateAccN coerces and validates an N-accumulator's 'n'. mongo 8.0 runs these accumulators through
// the SBE $group path, which requires 'n' to be losslessly coercible to a positive 64-bit integer and
// reports a single 7548606 for a constant 'n' that is non-numeric, fractional, or non-positive
// (sbe_stage_builder_accumulator.cpp) — not the classic interpreter's distinct codes.
func validateAccN(v value.Value) (int, error) {
	if value.IsNumeric(v) {
		f := numToFloat(v)
		if n := int64(f); float64(n) == f && n > 0 {
			return int(n), nil
		}
	}
	return 0, mongoerr.New(mongoerr.CodeNAccBadN, "parameter 'n' must be coercible to a positive 64-bit integer")
}

// stage executes the $group over the input stream and emits one document per group in first-seen
// order. Groups are matched by canonical value equality on the key.
func (g *groupExec) stage(docs []bson.Raw) ([]bson.Raw, error) {
	type group struct {
		key  value.Value
		accs []accumulator
	}
	var groups []*group
	for _, raw := range docs {
		doc, err := value.FromRaw(raw)
		if err != nil {
			return nil, mongoerr.Internal("decode stored document: " + err.Error())
		}
		ctx := &expr.EvalCtx{Root: doc}
		key, err := g.id.Eval(ctx)
		if err != nil {
			return nil, err
		}
		var gr *group
		for _, e := range groups {
			if value.Compare(e.key, key) == 0 {
				gr = e
				break
			}
		}
		if gr == nil {
			keyDoc := value.NewDocument()
			keyDoc.Set("_id", key)
			keyCtx := &expr.EvalCtx{Root: keyDoc} // the N-accumulators' 'n' is evaluated against the group _id
			accs := make([]accumulator, len(g.accs))
			for i, a := range g.accs {
				ac, err := a.makeAcc(keyCtx)
				if err != nil {
					return nil, err
				}
				accs[i] = ac
			}
			gr = &group{key: key, accs: accs}
			groups = append(groups, gr)
		}
		for i, a := range g.accs {
			if a.kind == accCount {
				_ = gr.accs[i].add(value.Missing{}) // count ignores its argument
				continue
			}
			av, err := a.arg.Eval(ctx)
			if err != nil {
				return nil, err
			}
			if err := gr.accs[i].add(av); err != nil {
				return nil, err
			}
		}
	}
	out := make([]bson.Raw, 0, len(groups))
	for _, gr := range groups {
		d := value.NewDocument()
		d.Set("_id", gr.key)
		for i, a := range g.accs {
			r := gr.accs[i].result()
			if value.IsMissing(r) {
				r = value.Null{} // makeDocument: a missing accumulator value outputs null
			}
			d.Set(a.name, r)
		}
		rb, err := d.ToRaw()
		if err != nil {
			return nil, mongoerr.Internal("encode group document: " + err.Error())
		}
		out = append(out, rb)
	}
	return out, nil
}

// --- accumulators ---

// accumulator is a per-group accumulation state. add returns an error only for accumulators that
// validate their input ($mergeObjects rejects a non-object, 40400).
type accumulator interface {
	add(v value.Value) error
	result() value.Value
}

func newAccumulator(k accumKind) accumulator {
	switch k {
	case accAvg:
		return &avgAcc{}
	case accMin:
		return &minMaxAcc{sense: 1}
	case accMax:
		return &minMaxAcc{sense: -1}
	case accFirst:
		return &firstAcc{}
	case accLast:
		return &lastAcc{}
	case accPush:
		return &pushAcc{}
	case accCount:
		return &countAcc{}
	case accAddToSet:
		return &addToSetAcc{}
	case accMergeObjects:
		return &mergeObjectsAcc{out: value.NewDocument()}
	default:
		return &sumAcc{}
	}
}

// sumAcc sums the numeric inputs (non-numeric ignored), with int→long→double widening
// (value.AddNumeric == AddState); an empty sum is Int32(0). Double/decimal inputs are excluded from
// the differential — byte-exact double/decimal summation needs mongo's DoubleDoubleSummation /
// decimal accumulation (docs/issues/group-sum-double-summation.md).
type sumAcc struct{ nums []value.Value }

func (a *sumAcc) add(v value.Value) error {
	if value.IsNumeric(v) {
		a.nums = append(a.nums, v)
	}
	return nil
}
func (a *sumAcc) result() value.Value { return value.AddNumeric(a.nums) }

// avgAcc averages the numeric inputs (non-numeric ignored); an empty group is null. The result is a
// double = sum/count (mongo's nonDecimalTotal.getDouble()/count for non-decimal inputs).
type avgAcc struct {
	nums  []value.Value
	count int64
}

func (a *avgAcc) add(v value.Value) error {
	if value.IsNumeric(v) {
		a.nums = append(a.nums, v)
		a.count++
	}
	return nil
}
func (a *avgAcc) result() value.Value {
	if a.count == 0 {
		return value.Null{}
	}
	return value.Double(numToFloat(value.AddNumeric(a.nums)) / float64(a.count))
}

// numToFloat converts an integral/double numeric value to float64. Decimal is part of the deferred
// double/decimal-summation gap and is not reached by the differential.
func numToFloat(v value.Value) float64 {
	switch x := v.(type) {
	case value.Int32:
		return float64(x)
	case value.Int64:
		return float64(x)
	case value.Double:
		return float64(x)
	default:
		return 0
	}
}

// minMaxAcc keeps the canonical min (sense=1) or max (sense=-1) of the non-nullish inputs; an empty
// group (no non-nullish value) is null. Among value-EQUAL inputs of different numeric type (e.g.
// Int32(0) and Double(0.0), which value.Compare ranks equal), the LAST one seen is kept — mongod's
// observed accumulator behaviour: a tie replaces the running value (verified differentially; the
// distinction is invisible for same-type ties and is otherwise non-contractual).
type minMaxAcc struct {
	sense int
	best  value.Value
	have  bool
}

func (a *minMaxAcc) add(v value.Value) error {
	if nullish(v) {
		return nil
	}
	if !a.have || value.Compare(a.best, v)*a.sense >= 0 {
		a.best = v
		a.have = true
	}
	return nil
}
func (a *minMaxAcc) result() value.Value {
	if !a.have {
		return value.Null{}
	}
	return a.best
}

func nullish(v value.Value) bool {
	switch v.(type) {
	case value.Null, value.Missing, value.Undefined:
		return true
	}
	return false
}

// firstAcc / lastAcc keep the first / last value seen (including missing — which the output converts
// to null).
type firstAcc struct {
	val  value.Value
	have bool
}

func (a *firstAcc) add(v value.Value) error {
	if !a.have {
		a.val = v
		a.have = true
	}
	return nil
}
func (a *firstAcc) result() value.Value {
	if !a.have {
		return value.Missing{}
	}
	return a.val
}

type lastAcc struct{ val value.Value }

func (a *lastAcc) add(v value.Value) error { a.val = v; return nil }
func (a *lastAcc) result() value.Value {
	if a.val == nil {
		return value.Missing{}
	}
	return a.val
}

// pushAcc collects the non-missing inputs into an array (null/undefined are kept; only missing is
// dropped, per accumulator_push.cpp).
type pushAcc struct{ arr value.Array }

func (a *pushAcc) add(v value.Value) error {
	if !value.IsMissing(v) {
		a.arr = append(a.arr, v)
	}
	return nil
}
func (a *pushAcc) result() value.Value {
	if a.arr == nil {
		return value.Array{}
	}
	return a.arr
}

// countAcc counts the documents in the group (= $sum of the constant 1): Int32 unless it overflows
// into Int64.
type countAcc struct{ n int64 }

func (a *countAcc) add(value.Value) error { a.n++; return nil }
func (a *countAcc) result() value.Value {
	if a.n <= math.MaxInt32 {
		return value.Int32(int32(a.n))
	}
	return value.Int64(a.n)
}

// addToSetAcc collects the distinct non-missing inputs (dedup by the canonical value order, so 1 and
// 1.0 are the same element; null/undefined are kept). mongod returns the set in an unspecified (hash)
// order, so the differential must compare it order-insensitively. moncko collects first-seen order.
type addToSetAcc struct{ arr value.Array }

func (a *addToSetAcc) add(v value.Value) error {
	if value.IsMissing(v) {
		return nil
	}
	for _, e := range a.arr {
		if value.Equal(e, v) {
			return nil
		}
	}
	a.arr = append(a.arr, v)
	return nil
}
func (a *addToSetAcc) result() value.Value {
	if a.arr == nil {
		return value.Array{}
	}
	return a.arr
}

// mergeObjectsAcc merges the input documents into one (later fields override earlier; a missing field
// is skipped, null/undefined kept). A nullish input is skipped; any other non-document input is 40400
// (accumulator_merge_objects.cpp).
type mergeObjectsAcc struct{ out *value.Document }

func (a *mergeObjectsAcc) add(v value.Value) error {
	if nullish(v) {
		return nil
	}
	doc, ok := v.(*value.Document)
	if !ok {
		return mongoerr.Newf(mongoerr.CodeMergeObjectsNonObject, "$mergeObjects requires object inputs, but input is of type %T", v)
	}
	for k, fv := range doc.All() {
		if value.IsMissing(fv) {
			continue
		}
		a.out.Set(k, fv)
	}
	return nil
}
func (a *mergeObjectsAcc) result() value.Value { return a.out }

// minMaxNAcc collects the n smallest ($minN, sense=+1) or n largest ($maxN, sense=-1) non-nullish
// inputs (accumulator_multi.cpp AccumulatorMinMaxN). $minN outputs them ascending, $maxN descending.
// Inputs are gathered and selected at result time; since the differential corpus uses values whose
// canonical equality implies byte equality, which tied instance is kept does not matter.
type minMaxNAcc struct {
	n     int
	sense int // +1 = min, -1 = max
	vals  []value.Value
}

func (a *minMaxNAcc) add(v value.Value) error {
	if !nullish(v) { // $minN/$maxN ignore nullish values
		a.vals = append(a.vals, v)
	}
	return nil
}

func (a *minMaxNAcc) result() value.Value {
	sorted := append(value.Array{}, a.vals...)
	sort.SliceStable(sorted, func(i, j int) bool { return value.Compare(sorted[i], sorted[j]) < 0 })
	out := value.Array{}
	if a.sense > 0 { // $minN: the first n, ascending
		for i := 0; i < a.n && i < len(sorted); i++ {
			out = append(out, sorted[i])
		}
	} else { // $maxN: the last n, descending
		for i := 0; i < a.n && i < len(sorted); i++ {
			out = append(out, sorted[len(sorted)-1-i])
		}
	}
	return out
}

// firstLastNAcc collects the first ($firstN) or last ($lastN) n inputs in group order
// (accumulator_multi.cpp AccumulatorFirstLastN); a missing input is stored as null. Output is in
// insertion order.
type firstLastNAcc struct {
	n    int
	last bool
	vals value.Array
}

func (a *firstLastNAcc) add(v value.Value) error {
	if value.IsMissing(v) {
		v = value.Null{} // $firstN/$lastN convert missing to null (and keep an explicit null)
	}
	if a.last {
		a.vals = append(a.vals, v)
		if len(a.vals) > a.n {
			a.vals = a.vals[len(a.vals)-a.n:]
		}
		return nil
	}
	if len(a.vals) < a.n { // $firstN stops once it has n
		a.vals = append(a.vals, v)
	}
	return nil
}

func (a *firstLastNAcc) result() value.Value { return append(value.Array{}, a.vals...) }
