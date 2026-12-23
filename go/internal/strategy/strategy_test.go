package strategy

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/XuXuClassMate/BoostPlugins/go/internal/upstream"
)

type fakeCall struct {
	body      map[string]any
	messages  []upstream.Message
	overrides map[string]any
}

type fakeCompleter struct {
	mu     sync.Mutex
	calls  []fakeCall
	script func(call int, msgs []upstream.Message) (string, upstream.Usage)
}

func (f *fakeCompleter) Complete(_ context.Context, body map[string]any, messages []upstream.Message, overrides map[string]any) (string, upstream.Usage, error) {
	f.mu.Lock()
	n := len(f.calls)
	f.calls = append(f.calls, fakeCall{body, messages, overrides})
	f.mu.Unlock()
	text, usage := f.script(n, messages)
	return text, usage, nil
}

func body(model, prompt string) map[string]any {
	return map[string]any{
		"model": model,
		"messages": []any{
			map[string]any{"role": "user", "content": prompt},
		},
	}
}

func engine(f *fakeCompleter) *Engine { return &Engine{Client: f, Parallel: 4} }

func TestCotAddsSystemPrompt(t *testing.T) {
	f := &fakeCompleter{script: func(int, []upstream.Message) (string, upstream.Usage) {
		return "step by step\nFinal answer: 4", upstream.Usage{"total_tokens": 10}
	}}
	text, usage, err := engine(f).Run(context.Background(), "cot", body("m", "2+2?"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "Final answer: 4") || usage["total_tokens"] != 10 {
		t.Fatalf("text=%q usage=%v", text, usage)
	}
	msgs := f.calls[0].messages
	if len(msgs) != 2 || msgs[0].Role != "system" || msgs[0].Content != COTSystem {
		t.Fatalf("messages = %+v", msgs)
	}
}

func TestCotAppendsToExistingSystem(t *testing.T) {
	f := &fakeCompleter{script: func(int, []upstream.Message) (string, upstream.Usage) {
		return "ok", upstream.Usage{}
	}}
	b := body("m", "hi")
	b["messages"] = []any{
		map[string]any{"role": "system", "content": "be terse"},
		map[string]any{"role": "user", "content": "hi"},
	}
	if _, _, err := engine(f).Run(context.Background(), "cot", b); err != nil {
		t.Fatal(err)
	}
	msgs := f.calls[0].messages
	if len(msgs) != 2 || msgs[0].Content != "be terse\n\n"+COTSystem {
		t.Fatalf("messages = %+v", msgs)
	}
}

func TestVerifyTwoCallsAndStripsThinkFromDraft(t *testing.T) {
	f := &fakeCompleter{script: func(call int, _ []upstream.Message) (string, upstream.Usage) {
		if call == 0 {
			return "<think>secret reasoning</think>draft answer", upstream.Usage{"total_tokens": 5}
		}
		return "corrected\nFinal answer: B", upstream.Usage{"total_tokens": 7}
	}}
	text, usage, err := engine(f).Run(context.Background(), "verify", body("m", "q?"))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 2 {
		t.Fatalf("calls = %d", len(f.calls))
	}
	second := f.calls[1].messages
	last, _ := second[len(second)-1].ContentString()
	if !strings.Contains(last, "<draft>\ndraft answer\n</draft>") || strings.Contains(last, "secret reasoning") {
		t.Fatalf("verify prompt = %q", last)
	}
	if !strings.Contains(text, "corrected") || usage["total_tokens"] != 12 {
		t.Fatalf("text=%q usage=%v", text, usage)
	}
}

func TestSCVotingMajority(t *testing.T) {
	answers := []string{
		"reasoning one\nFinal answer: B",
		"reasoning two\nFinal answer: A",
		"reasoning three\nFinal answer: B",
	}
	var mu sync.Mutex
	i := 0
	f := &fakeCompleter{script: func(int, []upstream.Message) (string, upstream.Usage) {
		mu.Lock()
		defer mu.Unlock()
		a := answers[i%len(answers)]
		i++
		return a, upstream.Usage{"total_tokens": 3}
	}}
	e := &Engine{Client: f, Parallel: 1}
	text, usage, err := e.Run(context.Background(), "sc3", body("m", "pick one"))
	if err != nil {
		t.Fatal(err)
	}
	// Samples run concurrently, so either B sample may be the pick.
	if text != answers[0] && text != answers[2] {
		t.Fatalf("voted text = %q, want a B sample", text)
	}
	if usage["total_tokens"] != 9 {
		t.Fatalf("usage = %v", usage)
	}
	if len(f.calls) != 3 {
		t.Fatalf("calls = %d, want 3 (no pick call)", len(f.calls))
	}
	if f.calls[0].overrides["temperature"] != 0.7 {
		t.Fatalf("temperature override = %v", f.calls[0].overrides)
	}
}

func TestSCOpenEndedPickCall(t *testing.T) {
	f := &fakeCompleter{script: func(call int, msgs []upstream.Message) (string, upstream.Usage) {
		last, _ := msgs[len(msgs)-1].ContentString()
		if strings.Contains(last, "Several independent answers") {
			if !strings.Contains(last, "<answer 1>") || !strings.Contains(last, "<answer 2>") {
				t.Errorf("pick prompt missing answers: %q", last)
			}
			return "the picked answer", upstream.Usage{"total_tokens": 4}
		}
		return "an open ended take", upstream.Usage{"total_tokens": 2}
	}}
	text, usage, err := engine(f).Run(context.Background(), "sc2", body("m", "discuss"))
	if err != nil {
		t.Fatal(err)
	}
	if text != "the picked answer" || usage["total_tokens"] != 8 {
		t.Fatalf("text=%q usage=%v", text, usage)
	}
	if len(f.calls) != 3 {
		t.Fatalf("calls = %d, want 2 samples + 1 pick", len(f.calls))
	}
}

func TestSCNumericVoting(t *testing.T) {
	answers := []string{"Final answer: 1,000", "Final answer: 999", "answer: 1000"}
	var mu sync.Mutex
	i := 0
	f := &fakeCompleter{script: func(int, []upstream.Message) (string, upstream.Usage) {
		mu.Lock()
		defer mu.Unlock()
		a := answers[i]
		i++
		return a, upstream.Usage{}
	}}
	e := &Engine{Client: f, Parallel: 1}
	text, _, err := e.Run(context.Background(), "sc3", body("m", "how many?"))
	if err != nil {
		t.Fatal(err)
	}
	if text != answers[0] && text != answers[2] {
		t.Fatalf("text = %q, want a 1000 sample", text)
	}
}

func TestThinkGemma(t *testing.T) {
	f := &fakeCompleter{script: func(int, []upstream.Message) (string, upstream.Usage) {
		return "thought", upstream.Usage{}
	}}
	if _, _, err := engine(f).Run(context.Background(), "think", body("gemma-4-e4b", "hi")); err != nil {
		t.Fatal(err)
	}
	msgs := f.calls[0].messages
	if msgs[0].Role != "system" || msgs[0].Content != "<|think|>" {
		t.Fatalf("messages = %+v", msgs)
	}
	if f.calls[0].body["max_tokens"] != 4096 {
		t.Fatalf("max_tokens = %v", f.calls[0].body["max_tokens"])
	}
}

func TestThinkGemmaExistingSystem(t *testing.T) {
	msgs, ok := NativeThink("google/gemma-4", []upstream.Message{
		{Role: "system", Content: "be nice"},
		{Role: "user", Content: "hi"},
	})
	if !ok || msgs[0].Content != "<|think|>\nbe nice" {
		t.Fatalf("msgs=%+v ok=%v", msgs, ok)
	}
}

func TestThinkQwen(t *testing.T) {
	msgs, ok := NativeThink("qwen3-8b", []upstream.Message{
		{Role: "user", Content: "first"},
		{Role: "assistant", Content: "ok"},
		{Role: "user", Content: "second"},
	})
	if !ok || msgs[2].Content != "second /think" || msgs[0].Content != "first" {
		t.Fatalf("msgs=%+v ok=%v", msgs, ok)
	}
}

func TestThinkFallbackToCot(t *testing.T) {
	f := &fakeCompleter{script: func(int, []upstream.Message) (string, upstream.Usage) {
		return "ok", upstream.Usage{}
	}}
	if _, _, err := engine(f).Run(context.Background(), "think", body("llama-3", "hi")); err != nil {
		t.Fatal(err)
	}
	if f.calls[0].messages[0].Content != COTSystem {
		t.Fatalf("expected cot fallback, got %+v", f.calls[0].messages)
	}
}

func TestThinkComboWithSC(t *testing.T) {
	f := &fakeCompleter{script: func(int, []upstream.Message) (string, upstream.Usage) {
		return "Final answer: A", upstream.Usage{"total_tokens": 1}
	}}
	if _, _, err := engine(f).Run(context.Background(), "think-sc3", body("gemma-4", "q")); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 3 {
		t.Fatalf("calls = %d", len(f.calls))
	}
	// Native think switch is on, and no COT system prompt was added on top.
	sys, _ := f.calls[0].messages[0].ContentString()
	if !strings.HasPrefix(sys, "<|think|>") {
		t.Fatalf("system = %q", sys)
	}
}

func TestThinkUnknownModelComboRunsRest(t *testing.T) {
	f := &fakeCompleter{script: func(call int, _ []upstream.Message) (string, upstream.Usage) {
		return "ok", upstream.Usage{}
	}}
	if _, _, err := engine(f).Run(context.Background(), "think-verify", body("llama-3", "q")); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 2 { // verify = draft + check
		t.Fatalf("calls = %d", len(f.calls))
	}
}

func TestMathAndCodeNotImplemented(t *testing.T) {
	f := &fakeCompleter{script: func(int, []upstream.Message) (string, upstream.Usage) {
		t.Error("upstream must not be called for math/code")
		return "", nil
	}}
	for _, strat := range []string{"math", "code", "code3", "code8", "code-quick", "code3-quick"} {
		_, _, err := engine(f).Run(context.Background(), strat, body("m", "q"))
		if !errors.Is(err, ErrNotImplemented) {
			t.Errorf("%s: err = %v, want ErrNotImplemented", strat, err)
		}
	}
}

func TestAutoRoutesToMath501(t *testing.T) {
	f := &fakeCompleter{script: func(int, []upstream.Message) (string, upstream.Usage) {
		t.Error("upstream must not be called")
		return "", nil
	}}
	_, _, err := engine(f).Run(context.Background(), "auto",
		body("m", "Calculate 17 * 24 + 5"))
	if !errors.Is(err, ErrNotImplemented) {
		t.Fatalf("err = %v, want ErrNotImplemented (auto->math)", err)
	}
}

func TestAutoRoutesToCode501(t *testing.T) {
	f := &fakeCompleter{script: func(int, []upstream.Message) (string, upstream.Usage) {
		return "", nil
	}}
	_, _, err := engine(f).Run(context.Background(), "auto",
		body("m", "Write a function that reverses a string"))
	if !errors.Is(err, ErrNotImplemented) {
		t.Fatalf("err = %v, want ErrNotImplemented (auto->code)", err)
	}
}

func TestAutoRoutesToCot(t *testing.T) {
	f := &fakeCompleter{script: func(int, []upstream.Message) (string, upstream.Usage) {
		return "ok", upstream.Usage{}
	}}
	if _, _, err := engine(f).Run(context.Background(), "auto", body("m", "Why is the sky blue?")); err != nil {
		t.Fatal(err)
	}
	if f.calls[0].messages[0].Content != COTSystem {
		t.Fatalf("expected cot, got %+v", f.calls[0].messages)
	}
}

func TestUnknownStrategy(t *testing.T) {
	f := &fakeCompleter{script: func(int, []upstream.Message) (string, upstream.Usage) { return "", nil }}
	_, _, err := engine(f).Run(context.Background(), "bogus", body("m", "q"))
	if !errors.Is(err, ErrUnknownStrategy) {
		t.Fatalf("err = %v", err)
	}
}

func TestCheckRepairKeepsBetterDraft(t *testing.T) {
	f := &fakeCompleter{script: func(call int, msgs []upstream.Message) (string, upstream.Usage) {
		if call == 0 {
			return "Hello, World", upstream.Usage{"total_tokens": 3} // comma + capitals
		}
		last, _ := msgs[len(msgs)-1].ContentString()
		if !strings.Contains(last, "it contains commas") {
			t.Errorf("repair prompt = %q", last)
		}
		return "hello world", upstream.Usage{"total_tokens": 3}
	}}
	text, usage, err := engine(f).Run(context.Background(), "check",
		body("m", "Say hi. Do not use commas. Write in lowercase letters."))
	if err != nil {
		t.Fatal(err)
	}
	if text != "hello world" || usage["total_tokens"] != 6 || len(f.calls) != 2 {
		t.Fatalf("text=%q usage=%v calls=%d", text, usage, len(f.calls))
	}
}

func TestCheckRepairKeepsOriginalWhenWorse(t *testing.T) {
	// Original breaks 1 constraint, every rewrite breaks 2: keep original.
	f := &fakeCompleter{script: func(call int, _ []upstream.Message) (string, upstream.Usage) {
		if call == 0 {
			return "hello, world", upstream.Usage{} // 1 violation (comma)
		}
		return "HELLO, WORLD", upstream.Usage{} // 2 violations (comma+case)
	}}
	text, _, err := engine(f).Run(context.Background(), "check",
		body("m", "Say hi without commas, in lowercase letters."))
	if err != nil {
		t.Fatal(err)
	}
	if text != "hello, world" {
		t.Fatalf("text = %q, want original kept", text)
	}
	if len(f.calls) != 3 { // draft + 2 repair rounds
		t.Fatalf("calls = %d", len(f.calls))
	}
}

func TestCheckNoConstraintsSingleCall(t *testing.T) {
	f := &fakeCompleter{script: func(int, []upstream.Message) (string, upstream.Usage) {
		return "plain answer", upstream.Usage{}
	}}
	text, _, err := engine(f).Run(context.Background(), "check", body("m", "Tell me a story"))
	if err != nil {
		t.Fatal(err)
	}
	if text != "plain answer" || len(f.calls) != 1 {
		t.Fatalf("text=%q calls=%d", text, len(f.calls))
	}
}

func TestFinalOf(t *testing.T) {
	cases := []struct{ in, want string }{
		{"reasoning\nFinal answer: B", "B"},
		{"The answer is (c).", "C"},
		{"Final answer: 1,234.5", "1234.5"},
		{"answer: $42", "42"},
		{"Final answer: -7", "-7"},
		{"<think>Final answer: A</think>Final answer: D", "D"},
		{"no closed form here", ""},
		{"Final answer: the mitochondria", ""},
		{"first Final answer: A\nthen Final answer: B", "B"},
	}
	for _, tc := range cases {
		if got := FinalOf(tc.in); got != tc.want {
			t.Errorf("FinalOf(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestVisible(t *testing.T) {
	cases := []struct{ in, want string }{
		{"<think>hidden</think>shown", "shown"},
		{"<|channel|>analysis<|message|>hidden<|end|><|channel|>final<|message|>shown<|end|>", "shown"},
		{"  plain  ", "plain"},
		{"<think>multi\nline</think>\nanswer", "answer"},
	}
	for _, tc := range cases {
		if got := Visible(tc.in); got != tc.want {
			t.Errorf("Visible(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
