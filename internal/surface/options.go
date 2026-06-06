package surface

// CommandMeta is a command's structured option surface (docs/design/surface.md §13): the single
// declaration from which a command's accepted-field set, its unsupported-option list, and its
// option/nested/index guarantee rows all derive. Value-validation logic stays in internal/command (the
// Exec analog); CommandMeta owns only the data.
type CommandMeta struct {
	Options []OptionDecl
}

// OptionDecl is one command option.
//
//   - An own field (Generic == false) contributes its Name to the command's accepted-field set.
//   - Loud != "" marks a recognized-but-unimplemented own field: it is in the field set, in the
//     unsupported-option list, and carries a fail-loud row with region Loud.
//   - Generic == true marks a generic argument (shared across all commands): it is NOT a field-set
//     entry and never unsupported, but may still carry per-command Contracts (e.g. find.maxTimeMS).
//   - Contracts are the option's errorCode / cursor-parity guarantee rows.
//   - Group nests a sub-option set (a sub-document or array element).
//
// Loud and Generic are mutually exclusive (a generic arg is never an unimplemented own field).
type OptionDecl struct {
	Name      string
	Loud      string
	Generic   bool
	Contracts []OptionContract
	Group     *OptionGroup
}

// OptionContractKind selects the guarantee-row shape an option contract generates.
type OptionContractKind string

const (
	// OptionErrorCode: a value-region the command rejects.
	OptionErrorCode OptionContractKind = "errorCode"
	// OptionCursorParity: a cursor-reply behaviour proven byte-exact.
	OptionCursorParity OptionContractKind = "cursorParity"
)

// OptionContract is one guarantee row an option carries beyond its loud-fail disposition. Family
// overrides the row family for an irregular row (the createIndexes index "key" has a FamilyIndexOption
// "missing" row and a FamilyIndexKey "empty key pattern" row); "" inherits the enclosing group family.
type OptionContract struct {
	Kind   OptionContractKind
	Region string
	Family Family
}

// OptionGroup is a nested sub-option set: a sub-document (Path == "", e.g. aggregate.cursor) or an array
// element (Path == "[]", e.g. update.updates[]). Family is the row family its sub-options take.
type OptionGroup struct {
	Family  Family
	Path    string
	Options []OptionDecl
}

// Valid reports whether k is a declared option-contract kind.
func (k OptionContractKind) Valid() bool {
	switch k {
	case OptionErrorCode, OptionCursorParity:
		return true
	default:
		return false
	}
}

// FieldNames returns the command's own accepted top-level field names (generic args excluded), in
// declaration order, for the command's strict field-set validation.
func (m CommandMeta) FieldNames() []string {
	var out []string
	for _, o := range m.Options {
		if !o.Generic {
			out = append(out, o.Name)
		}
	}
	return out
}

// Unsupported returns the command's recognized-but-unimplemented own option names, in declaration order.
func (m CommandMeta) Unsupported() []string {
	var out []string
	for _, o := range m.Options {
		if o.Loud != "" {
			out = append(out, o.Name)
		}
	}
	return out
}

// Rows returns the option/nested/index guarantee rows for this command. prefix is the command's DISPLAY
// name (the row-name prefix, which may differ in case from the wire dispatch name — e.g. "findAndModify",
// "getMore", "createIndexes"). Top-level options take FamilyOption; nested groups take their own family.
func (m CommandMeta) Rows(prefix string) []Guarantee {
	var rows []Guarantee
	appendOptionRows(&rows, prefix, FamilyOption, m.Options)
	return rows
}

func appendOptionRows(rows *[]Guarantee, base string, family Family, opts []OptionDecl) {
	for _, o := range opts {
		name := base + "." + o.Name
		if o.Loud != "" {
			*rows = append(*rows, optGuarantee(family, name, o.Loud, ExpectationFailLoud, CompareOracleOKMonckoUnsupported, OracleStandaloneOK, PlacementCommandError, EvidenceFailLoud))
		}
		for _, c := range o.Contracts {
			fam := family
			if c.Family != "" {
				fam = c.Family
			}
			*rows = append(*rows, optContractRow(fam, name, c))
		}
		if o.Group != nil {
			appendOptionRows(rows, name+o.Group.Path, o.Group.Family, o.Group.Options)
		}
	}
}

func optContractRow(family Family, name string, c OptionContract) Guarantee {
	switch c.Kind {
	case OptionCursorParity:
		return optGuarantee(family, name, c.Region, ExpectationParity, CompareByteExact, OracleStandaloneOK, PlacementCursorReply, EvidenceCursorBatch)
	default: // OptionErrorCode
		return optGuarantee(family, name, c.Region, ExpectationError, CompareErrorCode, OracleStandaloneRejects, PlacementCommandError, EvidenceCommandError)
	}
}

func optGuarantee(family Family, name, region string, exp Expectation, cmp Compare, oracle Oracle, placement Placement, runner EvidenceRunner) Guarantee {
	return Guarantee{
		Atom:        Atom{Family: family, Name: name},
		Region:      region,
		Expectation: exp,
		Compare:     cmp,
		Oracle:      oracle,
		Placement:   placement,
		Evidence:    Evidence{Runner: runner},
	}
}
