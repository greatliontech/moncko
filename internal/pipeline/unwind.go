package pipeline

import (
	"strings"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// unwindStage is a compiled $unwind stage (document_source_unwind.cpp + unwind_processor.cpp). It
// flattens an array field: each input document is replaced by one output document per array element,
// with the field set to that element. A non-array, non-nullish value passes through unchanged; a
// nullish (null/missing) value or an empty array yields no output document unless
// preserveNullAndEmptyArrays is set (then one document is emitted, with the field left nullish or
// removed). includeArrayIndex adds a field holding each element's array index (Int64), or null when
// the value did not come from an array.
type unwindStage struct {
	path      []string
	preserve  bool
	indexPath []string // nil when includeArrayIndex was not requested
}

// parseUnwind compiles a $unwind spec: a "$path" string, or an object {path, preserveNullAndEmptyArrays,
// includeArrayIndex}.
func parseUnwind(rv bson.RawValue) (*unwindStage, error) {
	u := &unwindStage{}
	var pathStr string
	switch rv.Type {
	case bson.TypeString:
		pathStr, _ = rv.StringValueOK()
	case bson.TypeEmbeddedDocument:
		elems, _ := bson.Raw(rv.Document()).Elements()
		for _, e := range elems {
			switch e.Key() {
			case "path":
				s, ok := e.Value().StringValueOK()
				if !ok {
					return nil, mongoerr.New(mongoerr.CodeUnwindPathType, "expected a string as the path for $unwind stage")
				}
				pathStr = s
			case "preserveNullAndEmptyArrays":
				bv, ok := e.Value().BooleanOK()
				if !ok {
					return nil, mongoerr.New(mongoerr.CodeUnwindPreserveBad, "expected a boolean for the preserveNullAndEmptyArrays option to $unwind stage")
				}
				u.preserve = bv
			case "includeArrayIndex":
				s, ok := e.Value().StringValueOK()
				if !ok || s == "" {
					return nil, mongoerr.New(mongoerr.CodeUnwindIndexBad, "expected a non-empty string for the includeArrayIndex option to $unwind stage")
				}
				if strings.HasPrefix(s, "$") {
					return nil, mongoerr.New(mongoerr.CodeUnwindIndexDollar, "includeArrayIndex option to $unwind stage should not be prefixed with a '$'")
				}
				u.indexPath = strings.Split(s, ".")
			default:
				return nil, mongoerr.Newf(mongoerr.CodeUnwindUnknownOpt, "unrecognized option to $unwind stage: %s", e.Key())
			}
		}
	default:
		return nil, mongoerr.New(mongoerr.CodeUnwindSpecType, "expected a string or an object as specification for $unwind stage, got "+rv.Type.String())
	}
	if pathStr == "" {
		return nil, mongoerr.New(mongoerr.CodeUnwindNoPath, "no path specified to $unwind stage")
	}
	if !strings.HasPrefix(pathStr, "$") {
		return nil, mongoerr.Newf(mongoerr.CodeUnwindPathPrefix, "path option to $unwind stage should be prefixed with a '$': %s", pathStr)
	}
	u.path = strings.Split(pathStr[1:], ".")
	return u, nil
}

// stage flattens each input document, preserving stream (and array-element) order.
func (u *unwindStage) stage(docs []bson.Raw) ([]bson.Raw, error) {
	var out []bson.Raw
	for _, raw := range docs {
		doc, err := value.FromRaw(raw)
		if err != nil {
			return nil, mongoerr.Internal("decode stored document: " + err.Error())
		}
		for _, r := range u.unwind(doc) {
			rb, err := r.ToRaw()
			if err != nil {
				return nil, mongoerr.Internal("encode unwound document: " + err.Error())
			}
			out = append(out, rb)
		}
	}
	return out, nil
}

// unwind expands one document into its output documents.
func (u *unwindStage) unwind(doc *value.Document) []*value.Document {
	field := getNested(doc, u.path)
	var out []*value.Document
	withIndex := func(d *value.Document, idx value.Value) *value.Document {
		if u.indexPath != nil {
			return setNested(d, u.indexPath, idx)
		}
		return d
	}
	switch arr := field.(type) {
	case value.Array:
		if len(arr) == 0 {
			if u.preserve {
				out = append(out, withIndex(removeNested(doc, u.path), value.Null{}))
			}
			return out
		}
		for i, el := range arr {
			out = append(out, withIndex(setNested(doc, u.path, el), value.Int64(int64(i))))
		}
		return out
	default:
		if nullish(field) {
			if u.preserve {
				out = append(out, withIndex(doc, value.Null{}))
			}
			return out
		}
		// A non-array, non-nullish value passes through unchanged.
		out = append(out, withIndex(doc, value.Null{}))
		return out
	}
}

// getNested resolves a dotted path by plain document descent (matching mongo's Document::getNestedField
// — no implicit array traversal): a non-document mid-path or an absent field yields Missing.
func getNested(d *value.Document, path []string) value.Value {
	var cur value.Value = d
	for _, seg := range path {
		doc, ok := cur.(*value.Document)
		if !ok {
			return value.Missing{}
		}
		cur, _ = doc.Get(seg)
	}
	return cur
}

// setNested returns a clone of d with the value at path set to val, cloning each document along the
// path (mongo's partial deep clone, so the result shares no mutable state with d). A non-document
// value met along an intermediate component is replaced by a fresh document.
func setNested(d *value.Document, path []string, val value.Value) *value.Document {
	out := d.Clone()
	cur := out
	for _, seg := range path[:len(path)-1] {
		child, _ := cur.Get(seg)
		cd, ok := child.(*value.Document)
		if ok {
			cd = cd.Clone()
		} else {
			cd = value.NewDocument()
		}
		cur.Set(seg, cd)
		cur = cd
	}
	cur.Set(path[len(path)-1], val)
	return out
}

// removeNested returns a clone of d with the field at path removed, cloning each document along the
// path. If the path does not reach a document, d is returned unchanged (cloned).
func removeNested(d *value.Document, path []string) *value.Document {
	out := d.Clone()
	cur := out
	for _, seg := range path[:len(path)-1] {
		child, _ := cur.Get(seg)
		cd, ok := child.(*value.Document)
		if !ok {
			return out
		}
		cd = cd.Clone()
		cur.Set(seg, cd)
		cur = cd
	}
	cur.Remove(path[len(path)-1])
	return out
}
