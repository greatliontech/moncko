package query

import (
	"sync"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/expr"
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/surface"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type pathlessParser func(bson.RawValue, *expr.Vars, bool) (MatchExpr, error)

var (
	pathOpRegistryOnce sync.Once
	pathOpRegistry     surface.Registry[pathParser]

	pathlessOpRegistryOnce sync.Once
	pathlessOpRegistry     surface.Registry[pathlessParser]
)

func pathRegistry() surface.Registry[pathParser] {
	pathOpRegistryOnce.Do(func() {
		pathOpRegistry = surface.Bind(catalogue.PathOps(), pathOpParsers())
	})
	return pathOpRegistry
}

func pathlessRegistry() surface.Registry[pathlessParser] {
	pathlessOpRegistryOnce.Do(func() {
		pathlessOpRegistry = surface.Bind(catalogue.PathlessOps(), pathlessOpParsers())
	})
	return pathlessOpRegistry
}

// pathOpParsers binds the implemented path operators. Every name must be a path operator the catalogue
// declares — surface.Bind enforces it; declared operators absent here dispatch to loud Unimplemented.
func pathOpParsers() map[string]pathParser {
	return map[string]pathParser{
		"$eq":           cmpParser(opEQ),
		"$gt":           cmpParser(opGT),
		"$gte":          cmpParser(opGTE),
		"$lt":           cmpParser(opLT),
		"$lte":          cmpParser(opLTE),
		"$ne":           neParser,
		"$in":           inParser(false),
		"$nin":          inParser(true),
		"$exists":       existsParser,
		"$not":          notParser,
		"$size":         parseSize,
		"$mod":          parseMod,
		"$type":         parseType,
		"$all":          parseAll,
		"$elemMatch":    parseElemMatch,
		"$bitsAllSet":   parseBits(bitsAllSet),
		"$bitsAnySet":   parseBits(bitsAnySet),
		"$bitsAllClear": parseBits(bitsAllClear),
		"$bitsAnyClear": parseBits(bitsAnyClear),
		"$regex":        func(path string, rv bson.RawValue) (MatchExpr, error) { return parseRegex(path, rv, bson.RawValue{}) },
		"$options": func(string, bson.RawValue) (MatchExpr, error) {
			return nil, mongoerr.New(mongoerr.CodeBadValue, "$options needs a $regex")
		},
	}
}

func pathlessOpParsers() map[string]pathlessParser {
	return map[string]pathlessParser{
		"$and": func(rv bson.RawValue, vars *expr.Vars, sbeExpr bool) (MatchExpr, error) {
			return listParser(kindAnd, rv, vars, sbeExpr)
		},
		"$or": func(rv bson.RawValue, vars *expr.Vars, sbeExpr bool) (MatchExpr, error) {
			return listParser(kindOr, rv, vars, sbeExpr)
		},
		"$nor": func(rv bson.RawValue, vars *expr.Vars, sbeExpr bool) (MatchExpr, error) {
			return listParser(kindNor, rv, vars, sbeExpr)
		},
		"$comment": func(bson.RawValue, *expr.Vars, bool) (MatchExpr, error) { return matchAll(), nil },
		"$expr": func(rv bson.RawValue, vars *expr.Vars, sbeExpr bool) (MatchExpr, error) {
			e, err := expr.ParseWith(rv, vars)
			if err != nil {
				return nil, err
			}
			return &exprMatch{e: e, vars: vars, sbeExpr: sbeExpr}, nil
		},
		"$alwaysTrue":  alwaysBoolParser("$alwaysTrue", true),
		"$alwaysFalse": alwaysBoolParser("$alwaysFalse", false),
		"$sampleRate":  parseSampleRate,
	}
}

// parseSampleRate binds $sampleRate, the probabilistic match predicate (mongod parseSampleRate). The
// argument must be a numeric in [0, 1]; mongod simplifies the boundaries and desugars the interior to an
// $expr over $rand, and this is a faithful collapse of that exact lowering:
//   - p == 0 → constMatch{false} (mongod: ExprMatchExpression(const false)) — matches no document;
//   - p == 1 → constMatch{true}  (mongod: ExprMatchExpression(const true))  — matches every document;
//   - 0 < p < 1 → exprMatch over {$lt: [{$rand: {}}, p]} (mongod's literal desugaring), reusing the
//     already-evidenced $rand so the per-document draw matches by construction.
//
// $sampleRate is top-level only in mongod (parseSampleRate rejects kUserSubDocument). moncko enforces
// that structurally: a pathless operator is dispatched only at the top level and inside $and/$or/$nor —
// the non-sub-document positions mongod accepts. At a sub-document position mongod also rejects with
// BadValue, whether as an unknown operator (a field sub-document {a:{$sampleRate}}) or via the
// kUserSubDocument guard ({a:{$elemMatch:{$sampleRate}}}); moncko's parseSub likewise rejects it as an
// unknown path operator (BadValue), so the code parity holds at every position.
//
// The numeric argument coerces via value.CoerceToDouble, which equals mongod's numberDouble() across
// int/long/double and is byte-exact for the decimal→double leg (big.Rat RTNE = Intel bid128_to_binary64),
// so a NumberDecimal argument coerces identically.
func parseSampleRate(rv bson.RawValue, vars *expr.Vars, sbeExpr bool) (MatchExpr, error) {
	v, err := decodeVal(rv)
	if err != nil || !v.Type().IsNumeric() {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "argument to $sampleRate must be a numeric type")
	}
	p := value.CoerceToDouble(v)
	// Negated comparison intentionally, so NaN (which fails every ordered comparison) is rejected — mongod
	// relies on the same De Morgan subtlety.
	if !(p >= 0 && p <= 1) {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "numeric argument to $sampleRate must be in [0, 1]")
	}
	switch p {
	case 0:
		return &constMatch{result: false}, nil
	case 1:
		return &constMatch{result: true}, nil
	}
	desugar, err := bson.Marshal(bson.D{{Key: "$lt", Value: bson.A{
		bson.D{{Key: "$rand", Value: bson.D{}}},
		p,
	}}})
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $sampleRate desugaring")
	}
	e, err := expr.ParseWith(bson.RawValue{Type: bson.TypeEmbeddedDocument, Value: desugar}, vars)
	if err != nil {
		return nil, err
	}
	return &exprMatch{e: e, vars: vars, sbeExpr: sbeExpr}, nil
}

// alwaysBoolParser binds $alwaysTrue/$alwaysFalse — constant predicates ($alwaysTrue matches every
// document, $alwaysFalse none; mongod's AlwaysTrue/AlwaysFalseMatchExpression). The argument must be a
// numeric equal to 1, else FailedToParse (isIntegerOne). mongod's parseAlwaysBoolean carries no
// kUserSubDocument restriction, so binding it here makes it valid wherever a pathless operator is
// dispatched (top level and inside $and/$or/$nor), matching mongod.
func alwaysBoolParser(name string, result bool) pathlessParser {
	return func(rv bson.RawValue, _ *expr.Vars, _ bool) (MatchExpr, error) {
		if !isIntegerOne(rv) {
			return nil, mongoerr.Newf(mongoerr.CodeFailedToParse, "%s must be an integer value of 1", name)
		}
		return &constMatch{result: result}, nil
	}
}
