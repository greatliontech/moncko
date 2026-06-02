// Package mongoregex compiles MongoDB regular expressions to Go's RE2 engine (regexp), shared by the
// $regex query operator and the $regexMatch aggregation expression so both rest on one engine and
// cannot drift. RE2 cannot express PCRE-only constructs (backreferences, lookaround) or the
// x/extended flag; those are moncko's accepted opted-partial — loud, never a wrong match
// (architecture.md §6). The caller maps the typed failure to its context's error code (the query
// operator and $regexMatch use different MongoDB codes for the same failure).
package mongoregex

import "regexp"

// FailKind classifies a compile failure so each caller can map it to its own MongoDB error code.
type FailKind int

const (
	FailBadFlag      FailKind = iota // an unrecognized option character (e.g. 'z')
	FailUnsupported                  // a flag RE2 cannot represent (the 'x'/extended flag) — opted-partial
	FailUncompilable                 // RE2 rejected the pattern (genuinely invalid, or a PCRE-only construct)
)

// Error is a typed compile failure. Flag is the offending character for FailBadFlag/FailUnsupported;
// Detail is RE2's message for FailUncompilable.
type Error struct {
	Kind   FailKind
	Flag   byte
	Detail string
}

func (e *Error) Error() string {
	switch e.Kind {
	case FailBadFlag:
		return "invalid regex option: " + string(e.Flag)
	case FailUnsupported:
		return "unsupported regex flag (RE2): " + string(e.Flag)
	default:
		return "regex not compilable by RE2: " + e.Detail
	}
}

// Compile compiles a MongoDB regex pattern with its option flags into an RE2 *regexp.Regexp. The
// option characters mirror the $regex matcher: i (case-insensitive), m (multiline ^/$), s (dotall),
// u (Unicode — a no-op, RE2 is Unicode-aware by default). 'x' (extended) is FailUnsupported (RE2 has
// no equivalent), any other character is FailBadFlag, and a pattern RE2 cannot parse is
// FailUncompilable. The flags are applied via an inline (?ims) prefix.
func Compile(pattern, options string) (*regexp.Regexp, error) {
	var flags string
	for _, o := range options {
		switch o {
		case 'i', 'm', 's':
			flags += string(o)
		case 'u':
			// Unicode — RE2 is Unicode-aware by default; accept as a no-op.
		case 'x':
			return nil, &Error{Kind: FailUnsupported, Flag: 'x'}
		default:
			return nil, &Error{Kind: FailBadFlag, Flag: byte(o)}
		}
	}
	expr := pattern
	if flags != "" {
		expr = "(?" + flags + ")" + pattern
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return nil, &Error{Kind: FailUncompilable, Detail: err.Error()}
	}
	return re, nil
}
