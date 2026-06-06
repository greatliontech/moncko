//go:build conformance

package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// TestDiffConvertRegions drives $convert and the $to* shorthands per region from the spine
// (docs/design/surface.md §11.5): the single byteExact "convertible" region (anyTypeKinds). It replaces the
// deleted TestDiffConvertRapid (reusing genConvInput / convDeferred) — the implemented matrix
// (numeric/bool/date/objectId/timestamp inputs → double/int/long/decimal/string/bool/date/objectId targets)
// must agree byte-for-byte: converted values, the overflow/NaN/Inf ConversionFailure (241), onError/onNull,
// the 'to' forms (alias / numeric code / {type} / missing / invalid / null), and the parse errors. The
// issue-deferred cells (string→date/binData, double-NaN→decimal) are excluded by convDeferred (the byteExact
// widening edge).
func TestDiffConvertRegions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	region, ok := regionByName(catalogue.ConvertPartitions()["$convert"], "convertible")
	if !ok {
		t.Fatal("convert region \"convertible\" not declared")
	}
	spec := compareSpecForRegion(t, region)
	aliases := []string{"double", "int", "long", "decimal", "string", "bool", "date", "objectId"}
	t.Run("convertible", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			clearColl(t, b, coll)
			in := genConvInput(t)
			d := value.NewDocument()
			d.Set("_id", value.Int32(0))
			d.Set("v", in)
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			insertBoth(t, b, coll, []bson.Raw{raw})
			var expr bson.D
			switch rapid.IntRange(0, 8).Draw(t, "shape") {
			case 0, 1, 2, 3: // $convert with an alias 'to' (+ optional onError/onNull)
				to := rapid.SampledFrom(aliases).Draw(t, "to")
				if convDeferred(in, to) {
					return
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
						return // a still-deferred cell reached via a numeric type code
					}
				}
				expr = bD(bE("$convert", bson.D{bE("input", "$v"), bE("to", tov)}))
			case 5: // format present (validation; ignored by non-BinData cells)
				to := rapid.SampledFrom(aliases).Draw(t, "to")
				if convDeferred(in, to) {
					return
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
					return // string→date (free-form) or double-NaN→decimal (non-contractual)
				}
				if rapid.Bool().Draw(t, "arr") {
					expr = bD(bE(al, bson.A{"$v"}))
				} else {
					expr = bD(bE(al, "$v"))
				}
			}
			cmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$project", bD(bE("r", expr))))}), bE("cursor", bD()))
			compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), spec)
		})
	})
}

// TestDiffConvertBinRegions drives the BinData $convert cells + $toUUID per region from the spine (§11.5).
// $toUUID is the region-bound atom (the byteExact "convertible" region over the string operand domain); the
// driver also supplementarily exercises $convert's BinData matrix (whose anyTypeKinds region is owned by
// TestDiffConvertRegions — BinData is an OperandOther input, already claimed). It replaces the deleted
// TestDiffConvertBinRapid — string→BinData and BinData→string (base64/base64url/hex/utf8/uuid/auto) and
// BinData→BinData (subtype change) plus $toUUID must agree byte-for-byte: the encoded/decoded value, the
// format-required error (4341115), the subtype validation (4341106/4341107/4341108), the uuid/subtype
// mismatch and decode failures (241), and onError.
func TestDiffConvertBinRegions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	region, ok := regionByName(catalogue.ConvertUUIDPartitions()["$toUUID"], "convertible")
	if !ok {
		t.Fatal("convert region \"convertible\" not declared")
	}
	spec := compareSpecForRegion(t, region)
	t.Run("convertible", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			clearColl(t, b, coll)
			d := value.NewDocument()
			d.Set("_id", value.Int32(0))
			d.Set("bin", value.Binary{Subtype: byte(rapid.SampledFrom([]int{0, 128, 255}).Draw(t, "binsub")), Data: rapid.SliceOfN(rapid.Byte(), 0, 18).Draw(t, "bindata")})
			d.Set("uuid", value.Binary{Subtype: 4, Data: rapid.SliceOfN(rapid.Byte(), 16, 16).Draw(t, "uuiddata")})
			d.Set("s", value.Str(rapid.SampledFrom(convBinStrings).Draw(t, "s")))
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			insertBoth(t, b, coll, []bson.Raw{raw})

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
			cmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$project", bD(bE("r", expr))))}), bE("cursor", bD()))
			compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), spec)
		})
	})
}
