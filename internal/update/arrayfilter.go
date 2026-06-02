package update

import (
	"strings"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/query"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// arrayFilterSet maps an array-filter identifier — the placeholder a $[<id>] path segment references,
// e.g. "x" for $[x] — to the compiled match expression that selects the array elements the update
// applies to (parsed_update_array_filters.cpp). nil when the command declares no arrayFilters.
type arrayFilterSet map[string]query.MatchExpr

// ParseArrayFilters compiles a command's arrayFilters array. Each filter is a match expression whose
// single top-level field name is its identifier (the placeholder a $[<id>] references). A filter with
// no top-level field, a duplicate identifier, or a placeholder that is not an alphanumeric string
// beginning with a lowercase letter is rejected (FailedToParse / BadValue, mirroring
// expression_with_placeholder.cpp + parsed_update_array_filters.cpp). The result is nil for none.
func ParseArrayFilters(raws []bson.Raw) (arrayFilterSet, error) {
	if len(raws) == 0 {
		return nil, nil
	}
	out := make(arrayFilterSet, len(raws))
	for _, raw := range raws {
		m, err := query.Parse(raw)
		if err != nil {
			return nil, err
		}
		id, terr := topLevelField(raw)
		if terr != nil {
			return nil, terr
		}
		if id == "" {
			return nil, mongoerr.New(mongoerr.CodeFailedToParse,
				"Cannot use an expression without a top-level field name in arrayFilters")
		}
		if !validPlaceholder(id) {
			return nil, mongoerr.Newf(mongoerr.CodeBadValue,
				"The top-level field name must be an alphanumeric string beginning with a lowercase letter, found '%s'", id)
		}
		if _, dup := out[id]; dup {
			return nil, mongoerr.Newf(mongoerr.CodeFailedToParse,
				"Found multiple array filters with the same top-level field name %s", id)
		}
		out[id] = m
	}
	return out, nil
}

// validPlaceholder reports whether s matches ^[a-z][a-zA-Z0-9]*$ (expression_with_placeholder.cpp's
// matchesPlaceholderPattern).
func validPlaceholder(s string) bool {
	if s == "" || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// topLevelField extracts the single top-level field name a filter is over (its placeholder), mirroring
// expression_with_placeholder.cpp's parseTopLevelFieldName: a path predicate contributes the field
// before its first '.'; $and/$or/$nor recurse into their sub-filters; any other top-level $-operator
// contributes no field. Returns ("", nil) when the filter has no top-level field, or an error when two
// predicates disagree on the field.
func topLevelField(raw bson.Raw) (string, error) {
	elems, err := raw.Elements()
	if err != nil {
		return "", mongoerr.New(mongoerr.CodeBadValue, "malformed array filter")
	}
	found := ""
	merge := func(id string) error {
		if id == "" {
			return nil
		}
		if found == "" {
			found = id
		} else if found != id {
			return mongoerr.Newf(mongoerr.CodeFailedToParse,
				"Expected a single top-level field name, found '%s' and '%s'", found, id)
		}
		return nil
	}
	for _, e := range elems {
		key := e.Key()
		switch {
		case key == "$and" || key == "$or" || key == "$nor":
			arr, ok := e.Value().ArrayOK()
			if !ok {
				return "", mongoerr.Newf(mongoerr.CodeBadValue, "%s needs an array", key)
			}
			subs, _ := bson.Raw(arr).Elements()
			for _, s := range subs {
				sd, ok := s.Value().DocumentOK()
				if !ok {
					return "", mongoerr.Newf(mongoerr.CodeBadValue, "%s entries need to be full objects", key)
				}
				id, serr := topLevelField(bson.Raw(sd))
				if serr != nil {
					return "", serr
				}
				if merr := merge(id); merr != nil {
					return "", merr
				}
			}
		case strings.HasPrefix(key, "$"):
			// a top-level operator with no path (e.g. $expr) contributes no field name
		default:
			id := key
			if dot := strings.IndexByte(key, '.'); dot >= 0 {
				id = key[:dot]
			}
			if merr := merge(id); merr != nil {
				return "", merr
			}
		}
	}
	return found, nil
}

// isArrayFilterSeg reports whether a path segment is an array-filter placeholder — the all-positional
// $[] or a named $[<id>] (field_checker.cpp's isArrayFilterIdentifier).
func isArrayFilterSeg(seg string) bool {
	return len(seg) >= 3 && seg[0] == '$' && seg[1] == '[' && seg[len(seg)-1] == ']'
}

// filterID returns the identifier inside a $[<id>] segment ("" for the all-positional $[]).
func filterID(seg string) string { return seg[2 : len(seg)-1] }

// unusedFilterErr is the FailedToParse error for a declared array filter that no update path uses
// (update_driver.cpp).
func unusedFilterErr(id string) error {
	return mongoerr.Newf(mongoerr.CodeFailedToParse,
		"The array filter for identifier '%s' was not used in the update", id)
}
