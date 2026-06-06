package surface

import "fmt"

// CommandMeta is a command's structured option surface (docs/design/surface.md §13): the single
// declaration from which a command's accepted-field set, its unsupported-option list, and its
// option/nested/index guarantee rows all derive. Value-validation logic stays in internal/command (the
// Exec analog); CommandMeta owns only the data.
type CommandMeta struct {
	Options []OptionDecl
}

// OptionDecl is one command option. An own option (Generic == false) is in exactly one trichotomy state
// (docs/design/surface.md §3/§3.1 — an option is an input-region of its command, so the same trichotomy
// the atom dispatch carries (§6) applies per option):
//
//   - accepted/parity (Loud == "" && !Unimplemented): the command handles it (or ignores it as parity).
//     In the field set; not unsupported; no row.
//   - opted-partial (Loud != ""): a recognized-but-unimplemented own field whose loud-fail is PROVEN. In
//     the field set, in the unsupported-option list, and carries a fail-loud row with region Loud
//     (the §6 "declared + fail-loud contract" state).
//   - unimplemented (Unimplemented == true): a recognized-but-unimplemented own field whose loud-fail is
//     NOT yet proven — the en-route-to-parity backlog. In the field set and in the unsupported-option
//     list, but carries NO row (the §6 declared-but-unbound state, applied per option).
//
// Generic == true marks a generic argument (shared across all commands): it is NOT a field-set entry and
// never unsupported, but may still carry per-command Contracts (e.g. find.maxTimeMS). Contracts are the
// option's errorCode / cursor-parity guarantee rows. Group nests a sub-option set (a sub-document or
// array element).
//
// Contracts and Group describe reachable sub-structure, so they attach only to a reachable option — an
// accepted own field or (for Contracts) a generic arg. A loud-failing option (opted-partial or
// unimplemented) is rejected wholesale on presence, so it carries neither.
//
// Loud, Unimplemented, and Generic are pairwise exclusive — an own option is in exactly one state, and a
// generic arg carries none of the own-option dispositions. All of this is enforced by CommandMeta.Validate.
type OptionDecl struct {
	Name          string
	Loud          string
	Unimplemented bool
	Generic       bool
	Contracts     []OptionContract
	Group         *OptionGroup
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

// Unsupported returns the command's recognized-but-unimplemented own option names — both opted-partial
// (Loud) and unimplemented-backlog (Unimplemented), since both loud-fail — in declaration order. The
// command's loud-fail validation (rejectUnsupportedCommandOptions) derives from this; the proven subset
// (Loud) is what additionally carries a guarantee row (Rows).
func (m CommandMeta) Unsupported() []string {
	var out []string
	for _, o := range m.Options {
		if o.Loud != "" || o.Unimplemented {
			out = append(out, o.Name)
		}
	}
	return out
}

// Validate reports the first malformed option declaration, if any. It enforces the coherence invariant
// the derivation relies on: every derived field/unsupported entry and every derived row keys to an option
// the command can actually reach. Concretely:
//
//   - Loud, Unimplemented, and Generic are pairwise exclusive — an own option is in exactly one trichotomy
//     state, and a generic arg carries no own-option disposition.
//   - a generic arg nests no Group (it is a flat shared argument, never a sub-document we derive rows for).
//   - a loud-failing option (opted-partial Loud or unimplemented) carries neither Contracts nor a Group:
//     the option is rejected wholesale on presence, so any value-region contract or sub-option under it is
//     unreachable, and a row derived for it would be keyed to a path the command never accepts.
//
// It recurses into nested groups and returns the first malformed declaration (declaration order). The
// catalogue calls this at construction so an incoherent declaration fails loudly rather than silently
// deriving an unreachable guarantee row or unsupported entry.
func (m CommandMeta) Validate() error { return validateOptions(m.Options) }

func validateOptions(opts []OptionDecl) error {
	for _, o := range opts {
		loud := o.Loud != "" || o.Unimplemented
		switch {
		case o.Loud != "" && o.Unimplemented:
			return fmt.Errorf("surface: option %q is both opted-partial (Loud) and unimplemented", o.Name)
		case o.Generic && loud:
			return fmt.Errorf("surface: generic arg %q cannot carry a loud disposition", o.Name)
		case o.Generic && o.Group != nil:
			return fmt.Errorf("surface: generic arg %q cannot nest an option group", o.Name)
		case loud && (len(o.Contracts) > 0 || o.Group != nil):
			return fmt.Errorf("surface: loud-failing option %q cannot carry contracts or a nested group (its sub-structure is unreachable)", o.Name)
		}
		if o.Group != nil {
			if err := validateOptions(o.Group.Options); err != nil {
				return err
			}
		}
	}
	return nil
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
