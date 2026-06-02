package expr

import (
	"errors"
	"regexp"
	"strings"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/mongoregex"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// regex.go — the $regex* aggregation expressions (expression.cpp ExpressionRegex family). $regexMatch
// returns a bool; $regexFind returns a single match document {match, idx, captures} (or null); $regexFindAll
// returns the array of such documents. They share one parse (CommonRegexParse: {input, regex, options?} —
// 51103/31022/31023/31024), one input/regex/options validation (51104-51111), and one engine: RE2
// (internal/mongoregex), shared with the $regex matcher. A PCRE-only construct or the 'x' flag is moncko's
// opted-partial (loud, never a wrong match). The argument-error codes hold on both the classic and SBE
// aggregate paths (probe). idx is a CODE-POINT index; captures hold null for an unmatched group.
//
// $regexFind/$regexFindAll reproduce mongod's iteration with a suffix-slice search plus its exact
// zero-width advancement (advance one code point past an empty match; a non-empty match advances past its
// bytes). Because Go's regexp anchors ^ to the slice start, the differential stays on non-anchored
// patterns — the same RE2-expressible discipline $regexMatch already follows.

type regexKind int

const (
	regexMatchKind regexKind = iota
	regexFindKind
	regexFindAllKind
)

type regexExpr struct {
	op      string
	kind    regexKind
	input   Expr
	regex   Expr
	options Expr // nil when absent

	// A constant regex (+constant/absent options) is validated and compiled once at Optimize, exactly
	// as ExpressionRegex::optimize precompiles _initialExecStateForConstantRegex — so an invalid
	// constant pattern/flag fails at parse (and thus on an empty collection), matching mongod.
	constReady bool
	preRE      *regexp.Regexp // nil when the constant pattern is absent (nullish regex → no match)
	prePresent bool           // whether a constant pattern was present
}

func (*regexExpr) isExpr() {}

func (e *regexExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	inputVal, err := e.input.Eval(ctx)
	if err != nil {
		return nil, err
	}
	var re *regexp.Regexp
	var patternPresent bool
	inputStr, inputIsStr, err := validateRegexInput(e.op, inputVal)
	if err != nil {
		return nil, err
	}
	if e.constReady {
		re, patternPresent = e.preRE, e.prePresent
	} else {
		// mongod evaluates input, regex, options (in that order) before validating any of them.
		regexVal, err := e.regex.Eval(ctx)
		if err != nil {
			return nil, err
		}
		var optionsVal value.Value = value.Null{}
		if e.options != nil {
			if optionsVal, err = e.options.Eval(ctx); err != nil {
				return nil, err
			}
		}
		if re, patternPresent, err = resolveRegex(e.op, regexVal, optionsVal); err != nil {
			return nil, err
		}
	}
	// A nullish input or a nullish regex makes the whole operation "no match" — false / null / [].
	matchable := inputIsStr && patternPresent
	switch e.kind {
	case regexFindKind:
		if !matchable {
			return value.Null{}, nil
		}
		return regexFindOne(re, inputStr), nil
	case regexFindAllKind:
		if !matchable {
			return value.Array{}, nil
		}
		return regexFindAllValue(re, inputStr), nil
	default: // regexMatchKind
		if !matchable {
			return value.Bool(false), nil
		}
		return value.Bool(re.MatchString(inputStr)), nil
	}
}

func (e *regexExpr) Optimize() (Expr, error) {
	in, err := e.input.Optimize()
	if err != nil {
		return nil, err
	}
	e.input = in
	rx, err := e.regex.Optimize()
	if err != nil {
		return nil, err
	}
	e.regex = rx
	if e.options != nil {
		opt, err := e.options.Optimize()
		if err != nil {
			return nil, err
		}
		e.options = opt
	}
	// Precompile a constant regex (+constant/absent options), surfacing a constant pattern/flag/type
	// error at parse — ExpressionRegex::optimize. Input is never validated here (mongod checks it only
	// at evaluate), so a constant bad-type input does not fail an empty collection.
	if rc, ok := e.regex.(*constant); ok && (e.options == nil || isConst(e.options)) {
		var optionsVal value.Value = value.Null{}
		if e.options != nil {
			optionsVal = e.options.(*constant).v
		}
		re, present, err := resolveRegex(e.op, rc.v, optionsVal)
		if err != nil {
			return nil, err
		}
		e.constReady, e.preRE, e.prePresent = true, re, present
	}
	return e, nil
}

// regexMatchDoc builds the {match, idx, captures} result for a match at slice offset base, where loc is
// the FindStringSubmatchIndex result relative to input[base:]. idx is the code-point index of the match
// start in the full input; an unmatched capture group is null.
func regexMatchDoc(input string, base int, loc []int) value.Value {
	mStart, mEnd := base+loc[0], base+loc[1]
	d := value.NewDocument()
	d.Set("match", value.Str(input[mStart:mEnd]))
	d.Set("idx", value.Int32(int32(codePointLen(input[:mStart]))))
	caps := value.Array{}
	for i := 1; 2*i < len(loc); i++ {
		s, e := loc[2*i], loc[2*i+1]
		if s < 0 {
			caps = append(caps, value.Null{}) // unmatched group → null
		} else {
			caps = append(caps, value.Str(input[base+s:base+e]))
		}
	}
	d.Set("captures", caps)
	return d
}

// regexFindOne is ExpressionRegexFind: the first match document, or null when there is no match.
func regexFindOne(re *regexp.Regexp, input string) value.Value {
	loc := re.FindStringSubmatchIndex(input)
	if loc == nil {
		return value.Null{}
	}
	return regexMatchDoc(input, 0, loc)
}

// regexFindAllValue is ExpressionRegexFindAll: every non-overlapping match document. It mirrors mongod's
// iteration — emit the match, then advance past it (one code point past an empty match, or past the
// matched bytes) — so an empty pattern yields one match per code point up to (not including) the end.
func regexFindAllValue(re *regexp.Regexp, input string) value.Value {
	out := value.Array{}
	searchStart := 0
	for {
		loc := re.FindStringSubmatchIndex(input[searchStart:])
		if loc == nil {
			break
		}
		out = append(out, regexMatchDoc(input, searchStart, loc))
		mStart, mEnd := searchStart+loc[0], searchStart+loc[1]
		if mEnd == mStart { // empty match
			if mStart >= len(input) {
				break
			}
			searchStart = mStart + codePointBytes(input[mStart])
		} else {
			searchStart = mEnd
		}
		if searchStart >= len(input) {
			break
		}
	}
	return out
}

// validateRegexInput applies the 'input' type check (51104): a string is the match subject, a nullish
// value makes the operation a no-match, any other type is the error.
func validateRegexInput(op string, inputVal value.Value) (string, bool, error) {
	if s, ok := inputVal.(value.Str); ok {
		return string(s), true, nil
	}
	if !isNullish(inputVal) {
		return "", false, mongoerr.Newf(mongoerr.CodeRegexInputType, "%s needs 'input' to be of type string", op)
	}
	return "", false, nil // nullish input → not a string → no match
}

// resolveRegex validates the regex/options values and compiles the pattern (51105/51106/51107/51109/
// 51110/51108/51111), mirroring ExpressionRegex::_extractRegexAndOptions + _compile. It returns the
// compiled regex and whether a pattern was present; a nullish regex yields (nil, false, nil) — the
// operation is then a no-match.
func resolveRegex(op string, regexVal, optionsVal value.Value) (*regexp.Regexp, bool, error) {
	// 51105: 'regex' must be a string or regex (or nullish).
	switch regexVal.(type) {
	case value.Str, value.Regex:
	default:
		if !isNullish(regexVal) {
			return nil, false, mongoerr.Newf(mongoerr.CodeRegexRegexType, "%s needs 'regex' to be of type string or regex", op)
		}
	}
	// 51106: 'options' must be a string (or nullish). Checked before the regex literal is resolved.
	optionsIsStr := false
	var separateOpts string
	if !isNullish(optionsVal) {
		os, ok := optionsVal.(value.Str)
		if !ok {
			return nil, false, mongoerr.Newf(mongoerr.CodeRegexOptionsType, "%s needs 'options' to be of type string", op)
		}
		separateOpts, optionsIsStr = string(os), true
	}
	var pattern, flags string
	patternPresent, optionsSet := false, false
	switch r := regexVal.(type) {
	case value.Str:
		pattern, patternPresent = string(r), true
	case value.Regex:
		pattern, patternPresent = r.Pattern, true
		if r.Options != "" {
			// 51107: flags given in both the regex literal and a separate 'options'.
			if optionsIsStr {
				return nil, false, mongoerr.Newf(mongoerr.CodeRegexOptionsBoth,
					"%s: found regex option(s) specified in both 'regex' and 'option' fields", op)
			}
			flags, optionsSet = r.Options, true
		}
	}
	if optionsIsStr {
		flags, optionsSet = separateOpts, true
	}
	// 51109/51110: embedded null bytes (checked before compiling, even when the pattern is absent).
	if patternPresent && strings.IndexByte(pattern, 0) >= 0 {
		return nil, false, mongoerr.Newf(mongoerr.CodeRegexPatternNul, "%s: regular expression cannot contain an embedded null byte", op)
	}
	if optionsSet && strings.IndexByte(flags, 0) >= 0 {
		return nil, false, mongoerr.Newf(mongoerr.CodeRegexOptionsNul, "%s: regular expression options cannot contain an embedded null byte", op)
	}
	if !patternPresent {
		return nil, false, nil // nullish regex → no pattern
	}
	re, err := compileRegex(op, pattern, flags)
	return re, true, err
}

// compileRegex compiles via the shared RE2 engine, mapping its typed failure to the $regex* codes: a bad
// flag → 51108, an uncompilable pattern → 51111. The 'x' (extended) flag has no RE2 equivalent — mongod
// (PCRE) accepts it, so moncko loud-fails (CommandNotSupported) rather than match wrong; the differential
// stays on RE2-expressible patterns/flags.
func compileRegex(op, pattern, flags string) (*regexp.Regexp, error) {
	re, err := mongoregex.Compile(pattern, flags)
	if err == nil {
		return re, nil
	}
	var re2 *mongoregex.Error
	if errors.As(err, &re2) {
		switch re2.Kind {
		case mongoregex.FailBadFlag:
			return nil, mongoerr.Newf(mongoerr.CodeRegexBadFlag, "%s invalid flag in regex options: %c", op, re2.Flag)
		case mongoregex.FailUnsupported:
			return nil, mongoerr.Newf(mongoerr.CodeCommandNotSupported,
				"moncko: %s with the 'x' (extended) regex flag is not supported (RE2; architecture.md §6)", op)
		default:
			return nil, mongoerr.Newf(mongoerr.CodeRegexInvalid, "Invalid Regex in %s: %s", op, re2.Detail)
		}
	}
	return nil, mongoerr.Newf(mongoerr.CodeRegexInvalid, "Invalid Regex in %s: %v", op, err)
}

// parseRegexExpr parses {input, regex, options?} for a $regex* operator (CommonRegexParse: 51103/31022/
// 31023/31024).
func parseRegexExpr(op string, kind regexKind) func(bson.RawValue, *parseCtx) (Expr, error) {
	return func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
		if rv.Type != bson.TypeEmbeddedDocument {
			return nil, mongoerr.Newf(mongoerr.CodeRegexNotObject,
				"%s expects an object of named arguments but found: %s", op, rv.Type.String())
		}
		doc, _ := rv.DocumentOK()
		elems, err := bson.Raw(doc).Elements()
		if err != nil {
			return nil, mongoerr.Newf(mongoerr.CodeBadValue, "malformed %s object", op)
		}
		var inputRV, regexRV, optionsRV bson.RawValue
		var haveInput, haveRegex, haveOptions bool
		for _, el := range elems {
			switch el.Key() {
			case "input":
				inputRV, haveInput = el.Value(), true
			case "regex":
				regexRV, haveRegex = el.Value(), true
			case "options":
				optionsRV, haveOptions = el.Value(), true
			default:
				return nil, mongoerr.Newf(mongoerr.CodeRegexUnknownArg, "%s found an unknown argument: %s", op, el.Key())
			}
		}
		if !haveInput {
			return nil, mongoerr.Newf(mongoerr.CodeRegexMissingInput, "%s requires 'input' parameter", op)
		}
		if !haveRegex {
			return nil, mongoerr.Newf(mongoerr.CodeRegexMissingRegex, "%s requires 'regex' parameter", op)
		}
		input, err := parseOperand(inputRV, pc)
		if err != nil {
			return nil, err
		}
		rx, err := parseOperand(regexRV, pc)
		if err != nil {
			return nil, err
		}
		m := &regexExpr{op: op, kind: kind, input: input, regex: rx}
		if haveOptions {
			if m.options, err = parseOperand(optionsRV, pc); err != nil {
				return nil, err
			}
		}
		return m, nil
	}
}
