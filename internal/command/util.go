package command

import "go.mongodb.org/mongo-driver/v2/bson"

// nsOf builds the "db.coll" namespace from a command body: the $db field and the command's
// collection argument (the value of the command-name field, e.g. find: "coll").
func nsOf(body bson.Raw, cmdField string) string {
	return strVal(body, "$db") + "." + strVal(body, cmdField)
}

func strVal(body bson.Raw, key string) string {
	if s, ok := body.Lookup(key).StringValueOK(); ok {
		return s
	}
	return ""
}

// subDoc returns the embedded document at key, or nil if absent / not a document.
func subDoc(body bson.Raw, key string) bson.Raw {
	rv := body.Lookup(key)
	if rv.Type == bson.TypeEmbeddedDocument {
		if d, ok := rv.DocumentOK(); ok {
			return bson.Raw(d)
		}
	}
	return nil
}

// present reports whether key exists in body.
func present(body bson.Raw, key string) bool {
	_, err := body.LookupErr(key)
	return err == nil
}

// rawArray reads rv as a BSON array and returns its elements as raw documents (each element decoded as
// bson.Raw); nil when rv is not an array. The caller validates element shape.
func rawArray(rv bson.RawValue) []bson.Raw {
	arr, ok := rv.ArrayOK()
	if !ok {
		return nil
	}
	elems, err := bson.Raw(arr).Elements()
	if err != nil {
		return nil
	}
	out := make([]bson.Raw, 0, len(elems))
	for _, e := range elems {
		if d, ok := e.Value().DocumentOK(); ok {
			out = append(out, bson.Raw(d))
		}
	}
	return out
}

// intVal reads key as an int64, accepting int32/int64/double; missing or non-numeric → 0.
func intVal(body bson.Raw, key string) int64 {
	switch rv := body.Lookup(key); rv.Type {
	case bson.TypeInt32:
		return int64(rv.Int32())
	case bson.TypeInt64:
		return rv.Int64()
	case bson.TypeDouble:
		return int64(rv.Double())
	default:
		return 0
	}
}

// boolDefault reads key as a bool, returning def if absent.
func boolDefault(body bson.Raw, key string, def bool) bool {
	if b, ok := body.Lookup(key).BooleanOK(); ok {
		return b
	}
	return def
}

// int64Slice reads key as an array of int64 cursor ids (int64/int32), skipping non-numeric elements.
func int64Slice(body bson.Raw, key string) []int64 {
	arr, ok := body.Lookup(key).ArrayOK()
	if !ok {
		return nil
	}
	elems, err := bson.Raw(arr).Elements()
	if err != nil {
		return nil
	}
	out := make([]int64, 0, len(elems))
	for _, e := range elems {
		switch v := e.Value(); v.Type {
		case bson.TypeInt64:
			out = append(out, v.Int64())
		case bson.TypeInt32:
			out = append(out, int64(v.Int32()))
		}
	}
	return out
}
