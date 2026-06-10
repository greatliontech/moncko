//go:build conformance

package conformance

import (
	"github.com/greatliontech/moncko/internal/bsoncompare"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// convertTrial is the coupled lowering of $convert + the $to* shorthands (differential-core.md §6 class ii;
// docs/design/surface.md §12.7 agreement exception): the single "convertible" region is the regions-⊥-agreement
// collapse — byteExact COMPARE STRENGTH paired with the outcome-aware compareResults below, NOT a per-outcome
// success region, since the (input×target×onError) outcome is value-within-cell, not kind-splittable. `in` is drawn
// ONCE and the converted expr is built from it — convDeferred(in, to) couples the input to the target, which
// the independent genDoc/genSpec shape cannot express (separate closures cannot share the draw) — then one
// [$project {r: expr}] aggregate over the single seeded doc is compared by the spine's spec. It folds the
// former bespoke convert driver onto the typed core (chunk 2.3), reusing genConvInput / convDeferred: the matrix
// (numeric/bool/date/objectId/timestamp inputs → double/int/long/decimal/string/bool/date/objectId targets)
// must agree byte-for-byte: converted values, the overflow/NaN/Inf ConversionFailure (241), onError/onNull,
// the 'to' forms (alias / numeric code / {type} / missing / invalid / null), and the parse errors. The
// issue-deferred cells (string→date/binData, double-NaN→decimal) are skipped by convDeferred (the byteExact
// widening edge) — a skipped probe over the still-seeded corpus, exactly as the old driver returned.
func convertTrial(spec bsoncompare.Spec) Trial {
	aliases := []string{"double", "int", "long", "decimal", "string", "bool", "date", "objectId"}
	return func(t *rapid.T, coll string) ([]bson.Raw, []Check) {
		in := genConvInput(t)
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("v", in)
		raw, err := d.ToRaw()
		if err != nil {
			panic(err)
		}
		corpus := []bson.Raw{raw}
		var expr bson.D
		switch rapid.IntRange(0, 8).Draw(t, "shape") {
		case 0, 1, 2, 3: // $convert with an alias 'to' (+ optional onError/onNull)
			to := rapid.SampledFrom(aliases).Draw(t, "to")
			if convDeferred(in, to) {
				return corpus, nil // a still-deferred cell — seed the corpus, skip the probe (as the old driver returned)
			}
			args := bson.D{bE("input", "$v"), bE("to", to)}
			if rapid.Bool().Draw(t, "hoe") {
				args = append(args, bE("onError", rapid.SampledFrom([]any{"ERR", int32(-1), nil}).Draw(t, "oe")))
			}
			if rapid.Bool().Draw(t, "hon") {
				args = append(args, bE("onNull", rapid.SampledFrom([]any{"NULL", int32(0), nil}).Draw(t, "on")))
			}
			expr = bD(bE("$convert", args))
		case 4: // 'to' as a numeric code / 2.5 / 99 / {type} / missing / invalid / null
			tov := rapid.SampledFrom([]any{int32(1), int32(2), int32(16), int32(18), int32(19), int32(7), int32(8), int32(9),
				int32(99), 2.0, 2.5, bson.D{bE("type", "string")}, "missing", "bogusType", "object", nil}).Draw(t, "tov")
			if c, ok := tov.(int32); ok {
				codeAlias := map[int32]string{1: "double", 2: "string", 16: "int", 18: "long", 19: "decimal", 7: "objectId", 8: "bool", 9: "date"}
				if a := codeAlias[c]; a != "" && convDeferred(in, a) {
					return corpus, nil // a still-deferred cell reached via a numeric type code
				}
			}
			expr = bD(bE("$convert", bson.D{bE("input", "$v"), bE("to", tov)}))
		case 5: // format present (validation; ignored by non-BinData cells)
			to := rapid.SampledFrom(aliases).Draw(t, "to")
			if convDeferred(in, to) {
				return corpus, nil
			}
			f := rapid.SampledFrom([]any{"auto", "base64", "hex", "nope", int32(5), nil}).Draw(t, "fmt")
			expr = bD(bE("$convert", bson.D{bE("input", "$v"), bE("to", to), bE("format", f)}))
		case 6: // parse-error shapes
			expr = bD(bE("$convert", rapid.SampledFrom([]any{
				"x", bson.D{bE("to", "int")}, bson.D{bE("input", int32(5))}, bson.D{bE("input", int32(5)), bE("to", "int"), bE("bogus", 1)},
			}).Draw(t, "perr")))
		default: // $to* aliases
			al := rapid.SampledFrom([]string{"$toString", "$toInt", "$toLong", "$toDouble", "$toDecimal", "$toBool", "$toDate", "$toObjectId"}).Draw(t, "al")
			aliasTarget := map[string]string{"$toString": "string", "$toInt": "int", "$toLong": "long",
				"$toDouble": "double", "$toDecimal": "decimal", "$toBool": "bool", "$toDate": "date", "$toObjectId": "objectId"}
			if convDeferred(in, aliasTarget[al]) {
				return corpus, nil // string→date (free-form) or double-NaN→decimal (non-contractual)
			}
			if rapid.Bool().Draw(t, "arr") {
				expr = bD(bE(al, bson.A{"$v"}))
			} else {
				expr = bD(bE(al, "$v"))
			}
		}
		return corpus, []Check{aggProbe(coll, bson.A{bD(bE("$project", bD(bE("r", expr))))}, spec)}
	}
}

// convertBinTrial is the coupled lowering of the BinData $convert cells + $toUUID (differential-core.md §6
// class ii; surface.md §11.5): $toUUID is the region-bound atom (the byteExact "convertible" region over the
// string operand), and the trial supplementarily exercises $convert's BinData matrix (whose anyTypeKinds
// region is owned by convertTrial — BinData is an OperandOther input, already claimed). It folds the former
// bespoke BinData/$toUUID driver onto the typed core (chunk 2.3) — string→BinData and BinData→string (base64/base64url/hex/utf8/uuid/auto)
// and BinData→BinData (subtype change) plus $toUUID must agree byte-for-byte: the encoded/decoded value, the
// format-required error (4341115), the subtype validation (4341106/4341107/4341108), the uuid/subtype
// mismatch and decode failures (241), and onError.
func convertBinTrial(spec bsoncompare.Spec) Trial {
	return func(t *rapid.T, coll string) ([]bson.Raw, []Check) {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("bin", value.Binary{Subtype: byte(rapid.SampledFrom([]int{0, 128, 255}).Draw(t, "binsub")), Data: rapid.SliceOfN(rapid.Byte(), 0, 18).Draw(t, "bindata")})
		d.Set("uuid", value.Binary{Subtype: 4, Data: rapid.SliceOfN(rapid.Byte(), 16, 16).Draw(t, "uuiddata")})
		d.Set("s", value.Str(rapid.SampledFrom(convBinStrings).Draw(t, "s")))
		raw, err := d.ToRaw()
		if err != nil {
			panic(err)
		}
		var expr bson.D
		switch rapid.IntRange(0, 4).Draw(t, "shape") {
		case 0: // string → BinData {type, subtype} with format
			to := bson.D{bE("type", "binData"), bE("subtype", rapid.SampledFrom(convBinStrSubtypes).Draw(t, "st"))}
			args := bson.D{bE("input", "$s"), bE("to", to)}
			if rapid.Bool().Draw(t, "hf") {
				args = append(args, bE("format", rapid.SampledFrom(convBinFormats).Draw(t, "f")))
			}
			if rapid.Bool().Draw(t, "hoe") {
				args = append(args, bE("onError", "ERR"))
			}
			expr = bD(bE("$convert", args))
		case 1: // BinData → string with format
			args := bson.D{bE("input", rapid.SampledFrom([]string{"$bin", "$uuid"}).Draw(t, "bi")), bE("to", "string")}
			if rapid.Bool().Draw(t, "hf") {
				args = append(args, bE("format", rapid.SampledFrom(convBinFormats).Draw(t, "f")))
			}
			if rapid.Bool().Draw(t, "hoe") {
				args = append(args, bE("onError", "ERR"))
			}
			expr = bD(bE("$convert", args))
		case 2: // BinData → BinData (subtype change)
			to := bson.D{bE("type", "binData"), bE("subtype", rapid.SampledFrom(convBinBinSubtypes).Draw(t, "st"))}
			expr = bD(bE("$convert", bson.D{bE("input", rapid.SampledFrom([]string{"$bin", "$uuid"}).Draw(t, "bi")), bE("to", to)}))
		case 3: // $toUUID
			if rapid.Bool().Draw(t, "arr") {
				expr = bD(bE("$toUUID", bson.A{"$s"}))
			} else {
				expr = bD(bE("$toUUID", "$s"))
			}
		default: // BinData → bool / numeric code targets
			expr = bD(bE("$convert", bson.D{bE("input", "$bin"), bE("to", rapid.SampledFrom([]any{"bool", "int", "string", int32(5)}).Draw(t, "tt"))}))
		}
		return []bson.Raw{raw}, []Check{aggProbe(coll, bson.A{bD(bE("$project", bD(bE("r", expr))))}, spec)}
	}
}
