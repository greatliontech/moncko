package pipeline

import (
	"math"
	"sort"
	"strings"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// SortLess compiles a sort spec ({field: ±1, …}) into a less-comparator over raw documents and a
// parallel-array pre-check. Comparison is value.Compare; an absent sort field is Missing (ordered per
// the canonical rank); ties keep insertion order via the caller's stable sort (sort tie-break is a
// documented lib choice). The check (value.KeyTuples) rejects a document whose sort fields reach two
// distinct arrays before any comparison — a bool comparator cannot raise, so it is a separate pass run
// by every caller over the documents being sorted.
func SortLess(sortSpec bson.Raw) (func(a, b bson.Raw) bool, func([]bson.Raw) *mongoerr.CommandError, error) {
	return sortLess(sortSpec)
}

func sortLess(sortSpec bson.Raw) (func(a, b bson.Raw) bool, func([]bson.Raw) *mongoerr.CommandError, error) {
	elems, err := sortSpec.Elements()
	if err != nil {
		return nil, nil, mongoerr.New(mongoerr.CodeBadValue, "malformed sort")
	}
	paths := make([][]string, 0, len(elems))
	desc := make([]bool, 0, len(elems))
	seen := map[string]bool{}
	for _, e := range elems {
		dir, err := integralSortValue(e.Value(), e.Key())
		if err != nil {
			return nil, nil, err
		}
		if dir != 1 && dir != -1 {
			return nil, nil, mongoerr.Newf(mongoerr.CodeBadValue, "bad sort direction for %q; only 1 and -1 are supported", e.Key())
		}
		if seen[e.Key()] {
			return nil, nil, mongoerr.Newf(mongoerr.CodeSortKeyDuplicate, "$sort key must not contain duplicate keys (duplicate: '%s')", e.Key())
		}
		seen[e.Key()] = true
		paths = append(paths, strings.Split(e.Key(), "."))
		desc = append(desc, dir == -1)
	}
	less := func(a, b bson.Raw) bool {
		return lessTuple(sortKeyTuple(a, paths, desc), sortKeyTuple(b, paths, desc), desc)
	}
	check := func(docs []bson.Raw) *mongoerr.CommandError {
		if len(paths) < 2 { // a single sort field can never conflict with itself
			return nil
		}
		for _, raw := range docs {
			doc, derr := value.FromRaw(raw)
			if derr != nil {
				continue
			}
			if _, parallel := value.KeyTuples(doc, paths); parallel {
				return mongoerr.New(mongoerr.CodeBadValue, "cannot sort with keys that are parallel arrays")
			}
		}
		return nil
	}
	return less, check, nil
}

func validateSortStageNonEmpty(sortSpec bson.Raw) error {
	elems, err := sortSpec.Elements()
	if err != nil {
		return mongoerr.New(mongoerr.CodeBadValue, "malformed sort")
	}
	if len(elems) == 0 {
		return mongoerr.New(mongoerr.CodeSortStageEmpty, "$sort stage must have at least one sort key")
	}
	return nil
}

func integralSortValue(rv bson.RawValue, key string) (int64, error) {
	switch rv.Type {
	case bson.TypeInt32:
		return int64(rv.Int32()), nil
	case bson.TypeInt64:
		return rv.Int64(), nil
	case bson.TypeDouble:
		d := rv.Double()
		const maxInt64PlusOne = 9223372036854775808.0
		if math.IsNaN(d) || math.IsInf(d, 0) || math.Trunc(d) != d || d < float64(math.MinInt64) || d >= maxInt64PlusOne {
			return 0, mongoerr.Newf(mongoerr.CodeTypeMismatch, "BSON field '%s' must be an integral 64-bit value", key)
		}
		return int64(d), nil
	default:
		return 0, mongoerr.Newf(mongoerr.CodeTypeMismatch, "BSON field '%s' must be an integral 64-bit value", key)
	}
}

// sortKeyTuple computes a document's sort key under mongod's SortKeyGenerator: the MINIMUM multikey index
// key for the sort pattern, ordered by each field's direction. Ascending picks the smallest element of an
// array-valued field, descending the largest; fields sharing one array prefix are correlated (the key is
// a whole tuple from one array element, not per-field minima — value.KeyTuples). A missing field is null;
// an empty array is undefined (rank 0, below null). A parallel-array document is rejected by sortLess's
// pre-check before any comparison, so the parallel/empty fallback to an all-null key is never reached.
func sortKeyTuple(raw bson.Raw, paths [][]string, desc []bool) []value.Value {
	doc, err := value.FromRaw(raw)
	if err != nil {
		return nullTuple(len(paths))
	}
	tuples, parallel := value.KeyTuples(doc, paths)
	if parallel || len(tuples) == 0 {
		return nullTuple(len(paths))
	}
	best := tuples[0]
	for _, t := range tuples[1:] {
		if lessTuple(t, best, desc) {
			best = t
		}
	}
	return best
}

func nullTuple(n int) []value.Value {
	t := make([]value.Value, n)
	for i := range t {
		t[i] = value.Null{}
	}
	return t
}

// lessTuple reports whether sort key a sorts before b under the per-field directions: the first differing
// component decides (ascending value.Compare < 0, descending > 0).
func lessTuple(a, b []value.Value, desc []bool) bool {
	for i := range a {
		c := value.Compare(a[i], b[i])
		if c == 0 {
			continue
		}
		if desc[i] {
			return c > 0
		}
		return c < 0
	}
	return false
}

// SortDocs stably sorts docs in place by the sort spec; a parallel-array document errors before sorting.
func SortDocs(docs []bson.Raw, sortSpec bson.Raw) error {
	less, check, err := sortLess(sortSpec)
	if err != nil {
		return err
	}
	if ce := check(docs); ce != nil {
		return ce
	}
	sort.SliceStable(docs, func(i, j int) bool { return less(docs[i], docs[j]) })
	return nil
}
