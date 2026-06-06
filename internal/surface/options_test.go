package surface

import "testing"

func rowKey(g Guarantee) string { return string(g.Atom.Family) + "|" + g.Atom.Name + "|" + g.Region }

func TestCommandMetaDerivation(t *testing.T) {
	meta := CommandMeta{Options: []OptionDecl{
		{Name: "filter"}, // own implemented field, no rows
		{Name: "collation", Loud: "simple collation"}, // own opted-partial field (loud + row)
		{Name: "tailable", Unimplemented: true},       // own unimplemented-backlog field (loud, no row)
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

	// FieldNames: own (non-generic) fields, in order; maxTimeMS excluded; tailable (unimplemented) kept.
	wantFields := []string{"filter", "collation", "tailable", "batchSize", "cursor", "updates", "indexes"}
	if got := meta.FieldNames(); len(got) != len(wantFields) {
		t.Fatalf("FieldNames() = %v; want %v", got, wantFields)
	} else {
		for i := range wantFields {
			if got[i] != wantFields[i] {
				t.Fatalf("FieldNames() = %v; want %v", got, wantFields)
			}
		}
	}

	// Unsupported: both the opted-partial (collation) and the unimplemented-backlog (tailable) own
	// fields loud-fail; the generic arg and the accepted field do not.
	wantUnsupported := []string{"collation", "tailable"}
	if got := meta.Unsupported(); len(got) != len(wantUnsupported) {
		t.Fatalf("Unsupported() = %v; want %v", got, wantUnsupported)
	} else {
		for i := range wantUnsupported {
			if got[i] != wantUnsupported[i] {
				t.Fatalf("Unsupported() = %v; want %v", got, wantUnsupported)
			}
		}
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

func TestCommandMetaValidate(t *testing.T) {
	ok := []struct {
		name string
		meta CommandMeta
	}{
		{"accepted", CommandMeta{Options: []OptionDecl{{Name: "filter"}}}},
		{"opted-partial", CommandMeta{Options: []OptionDecl{{Name: "collation", Loud: "simple collation"}}}},
		{"unimplemented", CommandMeta{Options: []OptionDecl{{Name: "tailable", Unimplemented: true}}}},
		{"generic with contract", CommandMeta{Options: []OptionDecl{{Name: "maxTimeMS", Generic: true, Contracts: []OptionContract{{Kind: OptionErrorCode, Region: "negative"}}}}}},
		{"nested opted-partial", CommandMeta{Options: []OptionDecl{{Name: "updates", Group: &OptionGroup{Family: FamilyNestedOption, Path: "[]", Options: []OptionDecl{{Name: "collation", Loud: "statement collation"}}}}}}},
	}
	for _, tc := range ok {
		if err := tc.meta.Validate(); err != nil {
			t.Errorf("%s: Validate() = %v; want nil", tc.name, err)
		}
	}

	bad := []struct {
		name string
		meta CommandMeta
	}{
		{"loud and unimplemented", CommandMeta{Options: []OptionDecl{{Name: "x", Loud: "r", Unimplemented: true}}}},
		{"generic and loud", CommandMeta{Options: []OptionDecl{{Name: "x", Generic: true, Loud: "r"}}}},
		{"generic and unimplemented", CommandMeta{Options: []OptionDecl{{Name: "x", Generic: true, Unimplemented: true}}}},
		{"generic with group", CommandMeta{Options: []OptionDecl{{Name: "g", Generic: true, Group: &OptionGroup{Family: FamilyOption, Options: []OptionDecl{{Name: "x"}}}}}}},
		{"loud with contracts", CommandMeta{Options: []OptionDecl{{Name: "x", Loud: "r", Contracts: []OptionContract{{Kind: OptionErrorCode, Region: "neg"}}}}}},
		{"loud with group", CommandMeta{Options: []OptionDecl{{Name: "x", Loud: "r", Group: &OptionGroup{Family: FamilyOption, Options: []OptionDecl{{Name: "y"}}}}}}},
		{"unimplemented with contracts", CommandMeta{Options: []OptionDecl{{Name: "x", Unimplemented: true, Contracts: []OptionContract{{Kind: OptionErrorCode, Region: "neg"}}}}}},
		{"unimplemented with group", CommandMeta{Options: []OptionDecl{{Name: "x", Unimplemented: true, Group: &OptionGroup{Family: FamilyOption, Options: []OptionDecl{{Name: "y"}}}}}}},
		{"nested loud and unimplemented", CommandMeta{Options: []OptionDecl{{Name: "g", Group: &OptionGroup{Family: FamilyNestedOption, Path: "[]", Options: []OptionDecl{{Name: "x", Loud: "r", Unimplemented: true}}}}}}},
	}
	for _, tc := range bad {
		if err := tc.meta.Validate(); err == nil {
			t.Errorf("%s: Validate() = nil; want error", tc.name)
		}
	}
}
