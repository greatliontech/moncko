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

// $regexMatch ({input, regex, options?}) — expression.cpp ExpressionRegex/ExpressionRegexMatch (v8.0).
// It returns a bool: true iff the pattern matches the input. A nullish input or a nullish regex makes
// the whole operation nullish → false (not null). The pattern/flags engine is RE2 (internal/mongoregex,
// shared with the $regex matcher); a PCRE-only construct or the 'x' flag is moncko's opted-partial
// (loud, never a wrong match). Argument-error codes (51104-51111) are pinned by the differential and
// hold on both the classic and SBE aggregate paths (probe).

type regexMatchExpr struct {
	input   Expr
	regex   Expr
	options Expr // nil when absent

	// A constant regex (+constant/absent options) is validated and compiled once at Optimize, exactly
	// as ExpressionRegex::optimize precompiles _initialExecStateForConstantRegex — so an invalid
	// constant pattern/flag fails at parse (and thus on an empty collection), matching mongod.
	constReady bool
	preRE      *regexp.Regexp // nil when the constant pattern is absent (nullish regex → match false)
	prePresent bool           // whether a constant pattern was present
}

func (*regexMatchExpr) isExpr() {}

func (e *regexMatchExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	inputVal, err := e.input.Eval(ctx)
	if err != nil {
		return nil, err
	}
	if e.constReady {
		inputStr, inputIsStr, err := validateRegexInput(inputVal)
		if err != nil {
			return nil, err
		}
		if !inputIsStr || !e.prePresent {
			return value.Bool(false), nil
		}
		return value.Bool(e.preRE.MatchString(inputStr)), nil
	}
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
	inputStr, inputIsStr, err := validateRegexInput(inputVal)
	if err != nil {
		return nil, err
	}
	re, patternPresent, err := resolveRegex(regexVal, optionsVal)
	if err != nil {
		return nil, err
	}
	if !inputIsStr || !patternPresent {
		return value.Bool(false), nil
	}
	return value.Bool(re.MatchString(inputStr)), nil
}

func (e *regexMatchExpr) Optimize() (Expr, error) {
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
		re, present, err := resolveRegex(rc.v, optionsVal)
		if err != nil {
			return nil, err
		}
		e.constReady, e.preRE, e.prePresent = true, re, present
	}
	return e, nil
}

// validateRegexInput applies the 'input' type check (51104): a string is the match subject, a nullish
// value makes the match false, any other type is the error.
func validateRegexInput(inputVal value.Value) (string, bool, error) {
	if s, ok := inputVal.(value.Str); ok {
		return string(s), true, nil
	}
	if !isNullish(inputVal) {
		return "", false, mongoerr.New(mongoerr.CodeRegexInputType, "$regexMatch needs 'input' to be of type string")
	}
	return "", false, nil // nullish input → not a string → match false
}

// resolveRegex validates the regex/options values and compiles the pattern (51105/51106/51107/51109/
// 51110/51108/51111), mirroring ExpressionRegex::_extractRegexAndOptions + _compile. It returns the
// compiled regex and whether a pattern was present; a nullish regex yields (nil, false, nil) — the
// match is then nullish → false.
func resolveRegex(regexVal, optionsVal value.Value) (*regexp.Regexp, bool, error) {
	// 51105: 'regex' must be a string or regex (or nullish).
	switch regexVal.(type) {
	case value.Str, value.Regex:
	default:
		if !isNullish(regexVal) {
			return nil, false, mongoerr.New(mongoerr.CodeRegexRegexType, "$regexMatch needs 'regex' to be of type string or regex")
		}
	}
	// 51106: 'options' must be a string (or nullish). Checked before the regex literal is resolved.
	optionsIsStr := false
	var separateOpts string
	if !isNullish(optionsVal) {
		os, ok := optionsVal.(value.Str)
		if !ok {
			return nil, false, mongoerr.New(mongoerr.CodeRegexOptionsType, "$regexMatch needs 'options' to be of type string")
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
				return nil, false, mongoerr.New(mongoerr.CodeRegexOptionsBoth,
					"$regexMatch: found regex option(s) specified in both 'regex' and 'option' fields")
			}
			flags, optionsSet = r.Options, true
		}
	}
	if optionsIsStr {
		flags, optionsSet = separateOpts, true
	}
	// 51109/51110: embedded null bytes (checked before compiling, even when the pattern is absent).
	if patternPresent && strings.IndexByte(pattern, 0) >= 0 {
		return nil, false, mongoerr.New(mongoerr.CodeRegexPatternNul, "$regexMatch: regular expression cannot contain an embedded null byte")
	}
	if optionsSet && strings.IndexByte(flags, 0) >= 0 {
		return nil, false, mongoerr.New(mongoerr.CodeRegexOptionsNul, "$regexMatch: regular expression options cannot contain an embedded null byte")
	}
	if !patternPresent {
		return nil, false, nil // nullish regex → no pattern
	}
	re, err := compileRegexMatch(pattern, flags)
	return re, true, err
}

// compileRegexMatch compiles via the shared RE2 engine, mapping its typed failure to $regexMatch's
// codes: a bad flag → 51108, an uncompilable pattern → 51111. The 'x' (extended) flag has no RE2
// equivalent — mongod (PCRE) accepts it, so moncko loud-fails (CommandNotSupported) rather than match
// wrong; the differential stays on RE2-expressible patterns/flags.
func compileRegexMatch(pattern, flags string) (*regexp.Regexp, error) {
	re, err := mongoregex.Compile(pattern, flags)
	if err == nil {
		return re, nil
	}
	var re2 *mongoregex.Error
	if errors.As(err, &re2) {
		switch re2.Kind {
		case mongoregex.FailBadFlag:
			return nil, mongoerr.Newf(mongoerr.CodeRegexBadFlag, "$regexMatch invalid flag in regex options: %c", re2.Flag)
		case mongoregex.FailUnsupported:
			return nil, mongoerr.New(mongoerr.CodeCommandNotSupported,
				"moncko: $regexMatch with the 'x' (extended) regex flag is not supported (RE2; architecture.md §6)")
		default:
			return nil, mongoerr.Newf(mongoerr.CodeRegexInvalid, "Invalid Regex in $regexMatch: %s", re2.Detail)
		}
	}
	return nil, mongoerr.Newf(mongoerr.CodeRegexInvalid, "Invalid Regex in $regexMatch: %v", err)
}

// parseRegexMatch parses {input, regex, options?} (CommonRegexParse: 51103/31022/31023/31024).
func parseRegexMatch(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	if rv.Type != bson.TypeEmbeddedDocument {
		return nil, mongoerr.Newf(mongoerr.CodeRegexNotObject,
			"$regexMatch expects an object of named arguments but found: %s", rv.Type.String())
	}
	doc, _ := rv.DocumentOK()
	elems, err := bson.Raw(doc).Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $regexMatch object")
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
			return nil, mongoerr.Newf(mongoerr.CodeRegexUnknownArg, "$regexMatch found an unknown argument: %s", el.Key())
		}
	}
	if !haveInput {
		return nil, mongoerr.New(mongoerr.CodeRegexMissingInput, "$regexMatch requires 'input' parameter")
	}
	if !haveRegex {
		return nil, mongoerr.New(mongoerr.CodeRegexMissingRegex, "$regexMatch requires 'regex' parameter")
	}
	input, err := parseOperand(inputRV, pc)
	if err != nil {
		return nil, err
	}
	rx, err := parseOperand(regexRV, pc)
	if err != nil {
		return nil, err
	}
	m := &regexMatchExpr{input: input, regex: rx}
	if haveOptions {
		if m.options, err = parseOperand(optionsRV, pc); err != nil {
			return nil, err
		}
	}
	return m, nil
}
