//go:build conformance

package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// The byteExact string-cluster corpus + spec generators that regionRunGens binds to the "string" family runs
// (substr/split/trim/indexOf/replace) of TestDiffRegions. genStrCorpusDoc is the shared {_id, a?} corpus; each
// op has its own spec generator.

func genStrCorpusDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	if v := genStrFieldV(t); !value.IsMissing(v) {
		d.Set("a", v)
	}
	return mustRawDoc(d)
}

// --- $substr* ---
func genSubstrDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	if v := genSubstrStr(t); !value.IsMissing(v) {
		d.Set("s", v)
	}
	return mustRawDoc(d)
}
func genSubstrSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom([]string{"$substrBytes", "$substr", "$substrCP"}).Draw(t, "subop")
	strOperand := rapid.SampledFrom([]any{"$s", "héllo", "abcdef", int32(123)}).Draw(t, "sstr")
	return bD(bE("r", bD(bE(op, bson.A{strOperand, genSubstrIdx(t), genSubstrIdx(t)}))))
}

// --- $split ---
func genSplitSpec(t *rapid.T) bson.D {
	input := rapid.SampledFrom([]any{"$a", "a,b,c", "a,,b", ",x,", "héllo", "noSep", ""}).Draw(t, "spin")
	sep := rapid.SampledFrom([]any{",", "l", "x", "", "$a", int32(3), nil}).Draw(t, "spsep")
	return bD(bE("r", bD(bE("$split", bson.A{input, sep}))))
}

// --- $trim/$ltrim/$rtrim ---
func genTrimSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom([]string{"$trim", "$ltrim", "$rtrim"}).Draw(t, "trimop")
	input := rapid.SampledFrom([]any{"$a", "  hi  ", "\t\n x \x00", "  pad  ", "xyaxyx", "ééxéé", "nopad", ""}).Draw(t, "trin")
	var spec bson.D
	switch rapid.IntRange(0, 6).Draw(t, "trshape") {
	case 0:
		spec = bD(bE("input", input))
	case 1:
		spec = bD(bE("input", input), bE("chars", rapid.SampledFrom([]any{"xy", "é", " ", "", "$a", int32(3), nil}).Draw(t, "trchars")))
	case 2:
		spec = bD(bE("chars", "x")) // missing input → 50695
	case 3:
		spec = bD(bE("input", input), bE("bogus", int32(1))) // unknown arg → 50694
	default:
		spec = bD(bE("input", input))
	}
	return bD(bE("r", bD(bE(op, spec))))
}

// --- $indexOfBytes/$indexOfCP ---
func genIndexOfSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom([]string{"$indexOfBytes", "$indexOfCP"}).Draw(t, "ioop")
	input := rapid.SampledFrom([]any{"$a", "héllo", "abcabc", "日本語ab", "", "naïve"}).Draw(t, "ioin")
	token := rapid.SampledFrom([]any{"l", "b", "é", "ab", "", "x", "$a", int32(3)}).Draw(t, "iotok")
	operands := bson.A{input, token}
	for k := 0; k < rapid.IntRange(0, 2).Draw(t, "ionb"); k++ {
		operands = append(operands, rapid.SampledFrom([]any{int32(0), int32(1), int32(3), int32(10), int32(-1), 2.5}).Draw(t, "iob"))
	}
	return bD(bE("r", bD(bE(op, operands))))
}

// --- $replaceOne/$replaceAll ---
func genReplaceSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom([]string{"$replaceOne", "$replaceAll"}).Draw(t, "rpop")
	input := rapid.SampledFrom([]any{"$a", "héllo", "aXaXa", "日本", "abcabc", ""}).Draw(t, "rpin")
	find := rapid.SampledFrom([]any{"a", "X", "", "é", "abc", "$a", int32(3), nil}).Draw(t, "rpfind")
	repl := rapid.SampledFrom([]any{"-", "[r]", "", "$a", nil}).Draw(t, "rprep")
	var spec bson.D
	switch rapid.IntRange(0, 6).Draw(t, "rpshape") {
	case 0:
		spec = bD(bE("find", find), bE("replacement", repl)) // missing input → 51749
	case 1:
		spec = bD(bE("input", input), bE("replacement", repl)) // missing find → 51748
	case 2:
		spec = bD(bE("input", input), bE("find", find)) // missing replacement → 51747
	case 3:
		spec = bD(bE("input", input), bE("find", find), bE("replacement", repl), bE("bogus", int32(1))) // unknown → 51750
	default:
		spec = bD(bE("input", input), bE("find", find), bE("replacement", repl))
	}
	return bD(bE("r", bD(bE(op, spec))))
}
