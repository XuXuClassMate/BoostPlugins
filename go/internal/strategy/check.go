package strategy

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/XuXuClassMate/BoostPlugins/go/internal/upstream"
)

// CheckFix is _core.py CHECK_FIX, byte-identical.
const CheckFix = "Your response breaks these requirements of the request:\n{v}\n\nRewrite the complete response so it " +
	"meets ALL requirements of the original request. Output only the rewritten response."

// Constraint is one verifiable requirement found in the request
// (_core.py find_constraints returns (kind, args) tuples).
type Constraint struct {
	Kind     string
	N        int
	Phrase   string
	Keywords []string
}

const numPat = `(\d+|one|two|three|four|five|six|seven|eight|nine|ten)`

var wordNum = map[string]int{
	"one": 1, "two": 2, "three": 3, "four": 4, "five": 5,
	"six": 6, "seven": 7, "eight": 8, "nine": 9, "ten": 10,
}

func parseNum(s string) int {
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	return wordNum[strings.ToLower(s)]
}

var (
	minWordsRe   = regexp.MustCompile(`(at least|more than|no less than|minimum of)\s+` + numPat + `\s+words`)
	maxWordsRe   = regexp.MustCompile(`(less than|fewer than|at most|no more than|maximum of|under)\s+` + numPat + `\s+words`)
	noCommaRe    = regexp.MustCompile(`(do not|don't|without|avoid)( use| using)? (any )?commas?`)
	lowercaseRe  = regexp.MustCompile(`(all|entire|whole)[^.]{0,40}(lowercase|lower case)|in lowercase letters`)
	uppercaseRe  = regexp.MustCompile(`(all|entire|whole)[^.]{0,40}(capital letters|uppercase|upper case)|in all caps`)
	endsWithRe   = regexp.MustCompile(`(?i)(?:end|finish) (?:your (?:response|answer|email|letter)|it) with (?:the )?(?:exact )?(?:phrase )?["“']([^"”']+)["”']`)
	quotedRe     = regexp.MustCompile(`wrap (your )?(entire )?(response|answer|output) (with|in) double quot`)
	jsonRe       = regexp.MustCompile(`(entire )?(output|response|answer) (should|must) be (wrapped in |in )?json|in json format|valid json`)
	bulletsRe    = regexp.MustCompile(`exactly ` + numPat + ` bullet points`)
	postscriptRe = regexp.MustCompile(`(?:p\.s\.|postscript)`)
	postscriptAt = regexp.MustCompile(`(add|include|end with|at the end)[^.]{0,40}(p\.s\.|postscript)`)
	paragraphsRe = regexp.MustCompile(numPat + ` paragraphs`)
	highlightsRe = regexp.MustCompile(`(?:highlight|use markdown to highlight) at least ` + numPat + ` sections`)
	keywordsRe   = regexp.MustCompile(`include (?:the )?keywords? ([^.\n]+)`)
	keywordSplit = regexp.MustCompile(`,| and `)
)

// FindConstraints reads verifiable constraints from the user's request
// (common English phrasings). Faithful port of _core.py find_constraints,
// including check order.
func FindConstraints(prompt string) []Constraint {
	p := strings.ToLower(prompt)
	var found []Constraint
	if m := minWordsRe.FindStringSubmatch(p); m != nil {
		n := parseNum(m[2])
		if m[1] == "more than" {
			n++
		}
		found = append(found, Constraint{Kind: "min_words", N: n})
	}
	if m := maxWordsRe.FindStringSubmatch(p); m != nil {
		n := parseNum(m[2])
		if m[1] == "less than" || m[1] == "fewer than" || m[1] == "under" {
			n--
		}
		found = append(found, Constraint{Kind: "max_words", N: n})
	}
	if noCommaRe.MatchString(p) || strings.Contains(p, "no commas") {
		found = append(found, Constraint{Kind: "no_comma"})
	}
	if lowercaseRe.MatchString(p) || strings.Contains(p, "no capital letters") {
		found = append(found, Constraint{Kind: "lowercase"})
	}
	if uppercaseRe.MatchString(p) {
		found = append(found, Constraint{Kind: "uppercase"})
	}
	if m := endsWithRe.FindStringSubmatch(prompt); m != nil {
		found = append(found, Constraint{Kind: "ends_with", Phrase: strings.TrimSpace(m[1])})
	}
	if quotedRe.MatchString(p) {
		found = append(found, Constraint{Kind: "quoted"})
	}
	if jsonRe.MatchString(p) {
		found = append(found, Constraint{Kind: "json"})
	}
	if m := bulletsRe.FindStringSubmatch(p); m != nil {
		found = append(found, Constraint{Kind: "bullets", N: parseNum(m[1])})
	}
	if postscriptRe.MatchString(p) && postscriptAt.MatchString(p) {
		found = append(found, Constraint{Kind: "postscript"})
	}
	if strings.Contains(prompt, "<<") && strings.Contains(prompt, ">>") && strings.Contains(p, "title") {
		found = append(found, Constraint{Kind: "title"})
	}
	if m := paragraphsRe.FindStringSubmatch(p); m != nil && strings.Contains(prompt, "***") {
		found = append(found, Constraint{Kind: "paragraphs", N: parseNum(m[1])})
	}
	if m := highlightsRe.FindStringSubmatch(p); m != nil {
		found = append(found, Constraint{Kind: "highlights", N: parseNum(m[1])})
	}
	for _, m := range keywordsRe.FindAllStringSubmatch(p, -1) {
		var kws []string
		for _, k := range keywordSplit.Split(m[1], -1) {
			if k = strings.Trim(k, " \"'“”"); k != "" {
				kws = append(kws, k)
			}
		}
		if len(kws) > 0 {
			if len(kws) > 6 {
				kws = kws[:6]
			}
			found = append(found, Constraint{Kind: "keywords", Keywords: kws})
		}
	}
	return found
}

var (
	// Python \b\w+\b counts Unicode word runs; RE2 \w is ASCII-only, so
	// spell the class out.
	wordRe       = regexp.MustCompile(`[\p{L}\p{N}_]+`)
	jsonFenceRe  = regexp.MustCompile("(?i)^```(?:json)?\\s*|\\s*```$")
	bulletLineRe = regexp.MustCompile(`(?m)^\s*[\*\-]\s`)
	paraSplitRe  = regexp.MustCompile(`\s?\*\*\*\s?`)
	highlightRe  = regexp.MustCompile(`\*[^\n\*]+\*`)
	postscriptIn = regexp.MustCompile(`p\.\s?s\.`)
	titleInRe    = regexp.MustCompile(`<<[^\n]+>>`)
)

// Violations lists how text breaks cons, in _core.py's wording (the
// strings are fed back to the model in the repair prompt).
func Violations(text string, cons []Constraint) []string {
	t := Visible(text)
	low := strings.ToLower(t)
	words := len(wordRe.FindAllString(t, -1))
	var out []string
	for _, c := range cons {
		switch c.Kind {
		case "min_words":
			if words < c.N {
				out = append(out, fmt.Sprintf("it has %d words but must have at least %d", words, c.N))
			}
		case "max_words":
			if words > c.N {
				out = append(out, fmt.Sprintf("it has %d words but must have at most %d", words, c.N))
			}
		case "no_comma":
			if strings.Contains(t, ",") {
				out = append(out, "it contains commas, which are not allowed")
			}
		case "lowercase":
			if t != strings.ToLower(t) {
				out = append(out, "it must be entirely lowercase")
			}
		case "uppercase":
			if t != strings.ToUpper(t) {
				out = append(out, "it must be entirely in capital letters")
			}
		case "ends_with":
			if !strings.HasSuffix(strings.TrimRight(low, " \t\r\n"), strings.ToLower(c.Phrase)) {
				out = append(out, fmt.Sprintf("it must end with exactly: %s", c.Phrase))
			}
		case "quoted":
			if !(strings.HasPrefix(t, `"`) && strings.HasSuffix(t, `"`)) {
				out = append(out, "the whole response must be wrapped in double quotes")
			}
		case "json":
			body := strings.TrimSpace(jsonFenceRe.ReplaceAllString(t, ""))
			if !json.Valid([]byte(body)) {
				out = append(out, "the whole response must be valid JSON")
			}
		case "bullets":
			if n := len(bulletLineRe.FindAllString(t, -1)); n != c.N {
				out = append(out, fmt.Sprintf("it has %d bullet points but must have exactly %d", n, c.N))
			}
		case "postscript":
			if !postscriptIn.MatchString(low) {
				out = append(out, "it must end with a postscript starting with P.S.")
			}
		case "title":
			if !titleInRe.MatchString(t) {
				out = append(out, "it must include a title wrapped in double angular brackets, like <<title>>")
			}
		case "paragraphs":
			n := 0
			for _, x := range paraSplitRe.Split(t, -1) {
				if strings.TrimSpace(x) != "" {
					n++
				}
			}
			if n != c.N {
				out = append(out, fmt.Sprintf("it has %d paragraphs separated by *** but must have exactly %d", n, c.N))
			}
		case "highlights":
			if n := len(highlightRe.FindAllString(t, -1)); n < c.N {
				out = append(out, fmt.Sprintf("it highlights %d sections with *markdown* but needs at least %d", n, c.N))
			}
		case "keywords":
			var miss []string
			for _, k := range c.Keywords {
				if k != "" && !strings.Contains(low, k) {
					miss = append(miss, k)
				}
			}
			if len(miss) > 0 {
				out = append(out, "it is missing these required keywords: "+strings.Join(miss, ", "))
			}
		}
	}
	return out
}

// check is _core.py plugin_check with rounds=2: draft, then repair while
// constraints are violated, keeping a rewrite only if it is no worse.
func (e *Engine) check(ctx context.Context, body map[string]any, msgs []upstream.Message) (string, upstream.Usage, error) {
	cons := FindConstraints(lastUserText(msgs))
	text, u, err := e.Client.Complete(ctx, body, msgs, nil)
	if err != nil {
		return "", nil, err
	}
	usages := []upstream.Usage{u}
	rounds := 0
	if len(cons) > 0 {
		rounds = 2
	}
	for i := 0; i < rounds; i++ {
		v := Violations(text, cons)
		if len(v) == 0 {
			break
		}
		lines := make([]string, len(v))
		for j, x := range v {
			lines[j] = "- " + x
		}
		repair := append(cloneMsgs(msgs),
			upstream.Message{Role: "assistant", Content: text},
			upstream.Message{Role: "user", Content: strings.Replace(CheckFix, "{v}", strings.Join(lines, "\n"), 1)},
		)
		fixed, u, err := e.Client.Complete(ctx, body, repair, nil)
		if err != nil {
			return "", nil, err
		}
		usages = append(usages, u)
		if len(Violations(fixed, cons)) <= len(v) {
			text = fixed
		}
	}
	return text, upstream.Sum(usages...), nil
}
