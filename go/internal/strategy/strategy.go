// Package strategy implements the BoostPlugins virtual-model strategies
// in Go, aligned with the Python proxy (src/boostplugins/proxy.py) and
// _core.py: same prompts, same final-answer extraction, same auto routing,
// same check constraints.
//
// Parity gap (deliberate): math and code need the Python sandbox / test
// harness from _core.py and return ErrNotImplemented here; use the Python
// proxy for those, including when auto routes to them.
package strategy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/XuXuClassMate/BoostPlugins/go/internal/upstream"
)

// Prompts, byte-identical to proxy.py.
const (
	COTSystem = "Think through the problem step by step before answering. Check each step. " +
		"Finish with a line of the form: Final answer: <answer>"
	VerifyPrompt = "Here is a draft answer to the user's last message.\n\n<draft>\n{draft}\n</draft>\n\n" +
		"Check the draft carefully for mistakes in reasoning, facts, calculations or code. " +
		"Then write the complete, corrected final answer for the user. " +
		"Finish with a line of the form: Final answer: <answer>"
	PickPrompt = "Several independent answers to the user's last message follow.\n\n{answers}\n\n" +
		"Write the single best final answer: the one most consistent with the majority and best reasoned. " +
		"Finish with a line of the form: Final answer: <answer>"
)

// MaxSC caps sc<N> sample count. Python has no cap; this bounds the cost
// of a single request (documented deviation, see README).
const MaxSC = 64

// ErrUnknownStrategy is returned for a strategy name we do not know (400).
var ErrUnknownStrategy = errors.New("unknown strategy")

// ErrNotImplemented is returned for math/code in the Go proxy (501).
var ErrNotImplemented = errors.New("strategy not implemented in Go proxy")

var (
	// proxy.py FINAL_RE / NUM_RE. RE2 has no lookahead, so (?![a-z]) becomes
	// a consumed (?:[^a-zA-Z]|$) tail; matches are far enough apart that
	// consuming one character does not change which answers are found.
	finalRe = regexp.MustCompile(`(?i)(?:final answer|the answer is|answer)\s*[:：]?\s*\(?([A-J])\)?(?:[^a-zA-Z]|$)`)
	numRe   = regexp.MustCompile(`(?i)(?:final answer|answer)\s*[:：]?\s*\$?(-?[\d,]*\.?\d+)`)
	// proxy.py / _core.py THINK_RE: <think> blocks and Harmony non-final
	// channels, leaving only the visible answer.
	thinkRe = regexp.MustCompile(`(?s)<think>.*?</think>` +
		`|<\|channel\|>(?:analysis|commentary)<\|message\|>.*?<\|end\|>` +
		`|<\|start\|>\w*` +
		`|<\|channel\|>\w*<\|message\|>` +
		`|<\|channel\|>\w*` +
		`|<\|(?:end|message|return|call|constrain)\|>`)

	scRe   = regexp.MustCompile(`^sc(\d+)$`)
	codeRe = regexp.MustCompile(`^code(\d*)(-quick)?$`)
)

// Completer is the upstream completion call strategies depend on
// (upstream.Client satisfies it).
type Completer interface {
	Complete(ctx context.Context, body map[string]any, messages []upstream.Message, overrides map[string]any) (string, upstream.Usage, error)
}

// Engine runs strategies against an upstream completer.
type Engine struct {
	Client   Completer
	Parallel int // max concurrent upstream calls per question (BOOST_PARALLEL)
}

// Run executes one strategy. body["model"] must already be the base model.
// It returns the final answer text and summed usage.
func (e *Engine) Run(ctx context.Context, strategy string, body map[string]any) (string, upstream.Usage, error) {
	msgs, err := upstream.ParseMessages(body)
	if err != nil {
		return "", nil, err
	}
	return e.run(ctx, strategy, body, msgs)
}

func (e *Engine) run(ctx context.Context, strategy string, body map[string]any, msgs []upstream.Message) (string, upstream.Usage, error) {
	// think / think-<rest>: switch on native thinking, then optionally
	// continue with the rest of the strategy chain.
	if strategy == "think" || strings.HasPrefix(strategy, "think-") {
		rest := strings.TrimPrefix(strategy, "think-")
		if strategy == "think" {
			rest = ""
		}
		model, _ := body["model"].(string)
		thought, ok := NativeThink(model, msgs)
		if !ok { // unknown model: plain step-by-step reasoning instead
			if rest == "" {
				rest = "cot"
			}
			return e.run(ctx, rest, body, msgs)
		}
		body = cloneBody(body)
		if cur, ok := numeric(body["max_tokens"]); !ok || cur < 4096 {
			body["max_tokens"] = 4096
		}
		if rest == "" {
			return e.Client.Complete(ctx, body, thought, nil)
		}
		return e.run(ctx, rest, body, thought)
	}

	switch {
	case strategy == "auto":
		return e.run(ctx, Route(lastUserText(msgs)), body, msgs)
	case strategy == "math":
		return "", nil, fmt.Errorf("%w: %q", ErrNotImplemented, strategy)
	case codeRe.MatchString(strategy):
		return "", nil, fmt.Errorf("%w: %q", ErrNotImplemented, strategy)
	case strategy == "check":
		return e.check(ctx, body, msgs)
	case strategy == "cot":
		return e.Client.Complete(ctx, body, WithSystem(msgs, COTSystem), nil)
	case strategy == "verify":
		draft, u1, err := e.Client.Complete(ctx, body, WithSystem(msgs, COTSystem), nil)
		if err != nil {
			return "", nil, err
		}
		check := append(cloneMsgs(msgs), upstream.Message{
			Role:    "user",
			Content: strings.Replace(VerifyPrompt, "{draft}", Visible(draft), 1),
		})
		final, u2, err := e.Client.Complete(ctx, body, check, nil)
		if err != nil {
			return "", nil, err
		}
		return final, upstream.Sum(u1, u2), nil
	}

	if m := scRe.FindStringSubmatch(strategy); m != nil {
		n, _ := strconv.Atoi(m[1])
		if n < 2 {
			n = 2
		}
		if n > MaxSC {
			n = MaxSC
		}
		return e.selfConsistency(ctx, body, msgs, n)
	}
	return "", nil, fmt.Errorf("%w %s", ErrUnknownStrategy, strategy)
}

// selfConsistency is proxy.py's sc<N>: N independent reasoned answers,
// majority vote on the final answer; open-ended questions get a pick call.
func (e *Engine) selfConsistency(ctx context.Context, body map[string]any, msgs []upstream.Message, n int) (string, upstream.Usage, error) {
	cotMsgs := WithSystem(msgs, COTSystem)
	var overrides map[string]any
	if temp, ok := numeric(body["temperature"]); !ok || temp == 0 {
		overrides = map[string]any{"temperature": 0.7}
	}

	parallel := e.Parallel
	if parallel < 1 {
		parallel = 1
	}
	if parallel > n {
		parallel = n
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	texts := make([]string, n)
	usages := make([]upstream.Usage, n)
	errs := make([]error, n)
	sem := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				errs[i] = ctx.Err()
				return
			}
			texts[i], usages[i], errs[i] = e.Client.Complete(ctx, body, cotMsgs, overrides)
			if errs[i] != nil {
				cancel()
			}
		}(i)
	}
	wg.Wait()
	for _, err := range errs { // first error in sample order, like ex.map
		if err != nil {
			return "", nil, err
		}
	}
	usage := upstream.Sum(usages...)

	votes := map[string]int{}
	finals := make([]string, n)
	for i, t := range texts {
		finals[i] = FinalOf(t)
		if finals[i] != "" {
			votes[finals[i]]++
		}
	}
	if len(votes) > 0 { // closed-form answers: plain majority vote
		best, bestCount := "", -1
		for _, f := range finals { // earliest sample wins ties, like Counter.most_common
			if f != "" && votes[f] > bestCount {
				best, bestCount = f, votes[f]
			}
		}
		for i, f := range finals {
			if f == best {
				return texts[i], usage, nil
			}
		}
	}

	parts := make([]string, n)
	for i, t := range texts {
		parts[i] = fmt.Sprintf("<answer %d>\n%s\n</answer %d>", i+1, Visible(t), i+1)
	}
	pick := append(cloneMsgs(msgs), upstream.Message{
		Role:    "user",
		Content: strings.Replace(PickPrompt, "{answers}", strings.Join(parts, "\n\n"), 1),
	})
	final, u2, err := e.Client.Complete(ctx, body, pick, nil)
	if err != nil {
		return "", nil, err
	}
	return final, upstream.Sum(usage, u2), nil
}

// Visible strips reasoning channels so they are not mistaken for the answer.
func Visible(text string) string {
	return strings.TrimSpace(thinkRe.ReplaceAllString(text, ""))
}

// FinalOf extracts the closed-form final answer (choice letter or number),
// or "" if there is none. Mirrors proxy.py final_of.
func FinalOf(text string) string {
	v := Visible(text)
	if m := finalRe.FindAllStringSubmatch(v, -1); len(m) > 0 {
		return strings.ToUpper(m[len(m)-1][1])
	}
	if m := numRe.FindAllStringSubmatch(v, -1); len(m) > 0 {
		return strings.ReplaceAll(m[len(m)-1][1], ",", "")
	}
	return ""
}

// NativeThink returns messages that switch on the model's own reasoning
// channel, or ok=false if we do not know how (proxy.py native_think).
func NativeThink(model string, messages []upstream.Message) ([]upstream.Message, bool) {
	m := strings.ToLower(model)
	msgs := cloneMsgs(messages)
	switch {
	case strings.Contains(m, "gemma"): // Gemma 4: system turn starts with <|think|>
		if len(msgs) > 0 && msgs[0].Role == "system" {
			content, ok := msgs[0].ContentString()
			if !ok {
				return nil, false
			}
			msgs[0].Content = "<|think|>\n" + content
		} else {
			msgs = append([]upstream.Message{{Role: "system", Content: "<|think|>"}}, msgs...)
		}
		return msgs, true
	case strings.Contains(m, "qwen"): // Qwen3.x soft switch
		for i := len(msgs) - 1; i >= 0; i-- {
			if msgs[i].Role == "user" {
				content, ok := msgs[i].ContentString()
				if !ok {
					return nil, false
				}
				msgs[i].Content = content + " /think"
				break
			}
		}
		return msgs, true
	}
	return nil, false
}

// WithSystem appends extra to the system message, or inserts one
// (proxy.py with_system). A non-string system content gets a separate
// system message instead of Python's type error.
func WithSystem(messages []upstream.Message, extra string) []upstream.Message {
	msgs := cloneMsgs(messages)
	if len(msgs) > 0 && msgs[0].Role == "system" {
		if content, ok := msgs[0].ContentString(); ok {
			msgs[0].Content = content + "\n\n" + extra
			return msgs
		}
	}
	return append([]upstream.Message{{Role: "system", Content: extra}}, msgs...)
}

// lastUserText mirrors proxy.py auto: only the last message counts, and
// only if it is a user message with string content.
func lastUserText(msgs []upstream.Message) string {
	if len(msgs) == 0 {
		return ""
	}
	last := msgs[len(msgs)-1]
	if last.Role != "user" {
		return ""
	}
	s, _ := last.ContentString()
	return s
}

func cloneMsgs(msgs []upstream.Message) []upstream.Message {
	out := make([]upstream.Message, len(msgs))
	for i, m := range msgs {
		out[i] = m.Clone()
	}
	return out
}

func cloneBody(body map[string]any) map[string]any {
	out := make(map[string]any, len(body))
	for k, v := range body {
		out[k] = v
	}
	return out
}

func numeric(v any) (float64, bool) {
	switch n := v.(type) {
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	}
	return 0, false
}
