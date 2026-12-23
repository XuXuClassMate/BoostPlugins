package strategy

import "regexp"

// _core.py CODE_HINT / MATH_HINT, ported to RE2 (no lookahead needed).
var (
	codeHintRe = regexp.MustCompile("(?i)\\b(write|implement|fix|debug|refactor|complete)\\b[^.\\n]{0,60}\\b(function|code|program|script|class|method)\\b" +
		"|```|\\bdef \\w+\\(|\\bpython\\b|\\bjavascript\\b|\\btypescript\\b")
	mathHintRe = regexp.MustCompile(`(?i)\b(calculate|compute|how many|how much|what is the (?:value|sum|product|probability|area|volume)` +
		`|solve|percent|probability|average|ratio|equation|interest|speed|distance)\b|\d+\s*[-+*/^=]\s*\d+`)
	numberRe = regexp.MustCompile(`\d+(?:\.\d+)?`)
)

// Route picks a strategy for a request: check (verifiable constraints) >
// code > math > cot. Faithful port of _core.py route().
func Route(prompt string) string {
	if len(FindConstraints(prompt)) > 0 {
		return "check"
	}
	if codeHintRe.MatchString(prompt) {
		return "code"
	}
	if mathHintRe.MatchString(prompt) && len(numberRe.FindAllString(prompt, -1)) >= 2 {
		return "math"
	}
	return "cot"
}
