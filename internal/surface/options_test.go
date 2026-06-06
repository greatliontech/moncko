package surface

import "testing"

func rowKey(g Guarantee) string { return string(g.Atom.Family) + "|" + g.Atom.Name + "|" + g.Region }

func TestCommandMetaDerivation(t *testing.T) {
	meta := CommandMeta{Options: []OptionDecl{
		{Name: "filter"}, // own implemented field, no rows
		{Name: "collation", Loud: "simple collation"},                                                                // own unimplemented-loud field
		{Name: "maxTimeMS", Generic: true, Contracts: []OptionContract{{Kind: OptionErrorCode, Region: "negative"}}}, // generic arg: contract only
		{Name: "batchSize", Contracts: []OptionContract{ // own field with two contracts
			{Kind: OptionErrorCode, Region: "negative"},
			{Kind: OptionCursorParity, Region: "zero opens empty firstBatch"},
		}},
		{Name: "cursor", Contracts: []OptionContract{{Kind: OptionErrorCode, Region: "non-document"}}, // sub-document group
			Group: &OptionGroup{Family: FamilyOption, Path: "", Options: []OptionDecl{
				{Name: "batchSize", Contracts: []OptionContract{{Kind: OptionErrorCode, Region: "negative"}}},
			}}},
		{Name: "updates", Group: &OptionGroup{Family: FamilyNestedOption, Path: "[]", Options: []OptionDecl{ // array group
			{Name: "collation", Loud: "statement collation"},
		}}},
		{Name: "indexes", Group: &OptionGroup{Family: FamilyIndexOption, Path: "[]", Options: []OptionDecl{ // index group + key family override
			{Name: "key", Contracts: []OptionContract{
				{Kind: OptionErrorCode, Region: "missing"},
				{Kind: OptionErrorCode, Region: "empty key pattern", Family: FamilyIndexKey},
			}},
		}}},
	}}

	// FieldNames: own (non-generic) fields, in order; maxTimeMS excluded.
	wantFields := []string{"filter", "collation", "batchSize", "cursor", "updates", "indexes"}
	if got := meta.FieldNames(); len(got) != len(wantFields) {
		t.Fatalf("FieldNames() = %v; want %v", got, wantFields)
	} else {
		for i := range wantFields {
			if got[i] != wantFields[i] {
				t.Fatalf("FieldNames() = %v; want %v", got, wantFields)
			}
		}
	}

	// Unsupported: only the loud own field.
	if got := meta.Unsupported(); len(got) != 1 || got[0] != "collation" {
		t.Fatalf("Unsupported() = %v; want [collation]", got)
	}

	// Rows: derive every option/nested/index row with the right family, name path, and shape.
	want := map[string]struct {
		exp Expectation
		cmp Compare
		run EvidenceRunner
	}{
		"option|cmd.collation|simple collation":                     {ExpectationFailLoud, CompareOracleOKMonckoUnsupported, EvidenceFailLoud},
		"option|cmd.maxTimeMS|negative":                             {ExpectationError, CompareErrorCode, EvidenceCommandError},
		"option|cmd.batchSize|negative":                             {ExpectationError, CompareErrorCode, EvidenceCommandError},
		"option|cmd.batchSize|zero opens empty firstBatch":          {ExpectationParity, CompareByteExact, EvidenceCursorBatch},
		"option|cmd.cursor|non-document":                            {ExpectationError, CompareErrorCode, EvidenceCommandError},
		"option|cmd.cursor.batchSize|negative":                      {ExpectationError, CompareErrorCode, EvidenceCommandError},
		"nested-option|cmd.updates[].collation|statement collation": {ExpectationFailLoud, CompareOracleOKMonckoUnsupported, EvidenceFailLoud},
		"index-option|cmd.indexes[].key|missing":                    {ExpectationError, CompareErrorCode, EvidenceCommandError},
		"index-key|cmd.indexes[].key|empty key pattern":             {ExpectationError, CompareErrorCode, EvidenceCommandError},
	}
	got := map[string]Guarantee{}
	for _, g := range meta.Rows("cmd") {
		k := rowKey(g)
		if _, dup := got[k]; dup {
			t.Fatalf("duplicate derived row %q", k)
		}
		got[k] = g
	}
	if len(got) != len(want) {
		var keys []string
		for k := range got {
			keys = append(keys, k)
		}
		t.Fatalf("Rows() produced %d rows %v; want %d", len(got), keys, len(want))
	}
	for k, w := range want {
		g, ok := got[k]
		if !ok {
			t.Fatalf("missing derived row %q", k)
		}
		if g.Expectation != w.exp || g.Compare != w.cmp || g.Evidence.Runner != w.run {
			t.Fatalf("row %q = {%s,%s,%s}; want {%s,%s,%s}", k, g.Expectation, g.Compare, g.Evidence.Runner, w.exp, w.cmp, w.run)
		}
	}
}
