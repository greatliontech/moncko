package expr

import (
	"slices"
	"sort"
	"strings"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// $sortArray ({input, sortBy}), grounded in expression.cpp r8.0.23. sortBy is 1/-1 (sort whole elements by
// the value comparator) or {field: ±1, ...} (sort by extracted fields). An absent field or a non-document
// element extracts to NULL (mongod's extractNullForAllFields / extractElements with nullForMissing), so a
// missing field sorts equal to a present null. The sort is STABLE: mongod uses std::sort, which for ≤16
// elements is a stable insertion sort, so byte-for-byte agreement holds for the small arrays the
// differential covers. For >16 elements that contain value-equal-but-byte-distinct entries (e.g. 1 and
// NumberLong(1)) the surviving order is mongod-implementation-defined (libstdc++ introsort, not a
// documented contract); moncko's stable choice is deterministic and not a divergence from any spec.

type sortArrayKey struct {
	path []string // empty → the whole element (useWholeValue)
	desc bool
}

type sortArrayExpr struct {
	input Expr
	keys  []sortArrayKey // a single empty-path key is the whole-value sort
}

func (*sortArrayExpr) isExpr() {}

func (e *sortArrayExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	inputVal, err := e.input.Eval(ctx)
	if err != nil {
		return nil, err
	}
	if isNullish(inputVal) {
		return value.Null{}, nil
	}
	arr, ok := inputVal.(value.Array)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeSortArrayInputNotArray,
			"The input argument to $sortArray must be an array, but was of type: %s", typeName(inputVal))
	}
	if len(arr) < 2 {
		return arr, nil // mongod returns an array of length < 2 unchanged
	}
	out := make(value.Array, len(arr))
	copy(out, arr)
	sort.SliceStable(out, func(i, j int) bool {
		for _, k := range e.keys {
			c := value.Compare(sortArrayKeyVal(out[i], k.path), sortArrayKeyVal(out[j], k.path))
			if c == 0 {
				continue
			}
			if k.desc {
				return c > 0
			}
			return c < 0
		}
		return false
	})
	return out, nil
}

// sortArrayKeyVal extracts the sort key at a dotted path; an empty path is the whole element. A non-
// document encountered mid-path or an absent field extracts to null (mongod's null-for-missing), so a
// missing field sorts equal to a present null.
func sortArrayKeyVal(elem value.Value, path []string) value.Value {
	cur := elem
	for _, seg := range path {
		d, ok := cur.(*value.Document)
		if !ok {
			return value.Null{}
		}
		v, found := d.Get(seg)
		if !found {
			return value.Null{}
		}
		cur = v
	}
	return cur
}

func (e *sortArrayExpr) Optimize() (Expr, error) {
	in, err := e.input.Optimize()
	if err != nil {
		return nil, err
	}
	e.input = in
	return e, nil
}

func parseSortArray(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	if rv.Type != bson.TypeEmbeddedDocument {
		return nil, mongoerr.Newf(mongoerr.CodeSortArrayNotObject,
			"$sortArray requires an object as an argument, found: %s", rv.Type.String())
	}
	doc, _ := rv.DocumentOK()
	elems, err := bson.Raw(doc).Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $sortArray object")
	}
	var inputRV, sortByRV bson.RawValue
	var haveInput, haveSortBy bool
	for _, el := range elems {
		switch el.Key() {
		case "input":
			inputRV, haveInput = el.Value(), true
		case "sortBy":
			sortByRV, haveSortBy = el.Value(), true
		default:
			return nil, mongoerr.Newf(mongoerr.CodeSortArrayUnknownArg, "$sortArray found an unknown argument: %s", el.Key())
		}
	}
	if !haveInput {
		return nil, mongoerr.New(mongoerr.CodeSortArrayMissingInput, "$sortArray requires 'input' to be specified")
	}
	if !haveSortBy {
		return nil, mongoerr.New(mongoerr.CodeSortArrayMissingSortBy, "$sortArray requires 'sortBy' to be specified")
	}
	input, err := parseOperand(inputRV, pc)
	if err != nil {
		return nil, err
	}
	keys, err := parseSortBySpec(sortByRV)
	if err != nil {
		return nil, err
	}
	return &sortArrayExpr{input: input, keys: keys}, nil
}

// parseSortBySpec parses $sortArray's sortBy (mongod's createSortSpecObject + checkSortClause): an object
// of {field: ±1} keys (any field not ±1, or an empty field/part, is 2942505), the numbers 1/-1 for a
// whole-element sort (other numbers are 2942506), or any other type (2942507).
func parseSortBySpec(rv bson.RawValue) ([]sortArrayKey, error) {
	if doc, ok := rv.DocumentOK(); ok {
		elems, err := bson.Raw(doc).Elements()
		if err != nil || len(elems) == 0 {
			return nil, mongoerr.New(mongoerr.CodeSortArrayBadSortByObj,
				"The sort pattern is empty when it should be a set of fields.")
		}
		keys := make([]sortArrayKey, 0, len(elems))
		for _, el := range elems {
			n, ok := sortDir(el.Value())
			if !ok || (n != 1 && n != -1) {
				return nil, mongoerr.New(mongoerr.CodeSortArrayBadSortByObj, "The sort element value must be either 1 or -1")
			}
			parts := strings.Split(el.Key(), ".")
			if slices.Contains(parts, "") { // empty field name, or a dotted path with an empty part
				return nil, mongoerr.New(mongoerr.CodeSortArrayBadSortByObj, "The sort field cannot be empty or have an empty part")
			}
			keys = append(keys, sortArrayKey{path: parts, desc: n == -1})
		}
		return keys, nil
	}
	if n, ok := sortDir(rv); ok {
		if n != 1 && n != -1 {
			return nil, mongoerr.New(mongoerr.CodeSortArrayBadSortByNum, "The $sort element value must be either 1 or -1")
		}
		return []sortArrayKey{{path: nil, desc: n == -1}}, nil // whole-element sort
	}
	return nil, mongoerr.New(mongoerr.CodeSortArrayBadSortByType,
		"The $sort is invalid: use 1/-1 to sort the whole element, or {field:1/-1} to sort embedded fields")
}

// sortDir reads a numeric sort direction (mongod's BSONElement::Number for the isNumber() case).
func sortDir(rv bson.RawValue) (float64, bool) {
	switch rv.Type {
	case bson.TypeInt32:
		return float64(rv.Int32()), true
	case bson.TypeInt64:
		return float64(rv.Int64()), true
	case bson.TypeDouble:
		return rv.Double(), true
	default:
		return 0, false
	}
}
