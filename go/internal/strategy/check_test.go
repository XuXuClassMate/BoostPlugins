package strategy

import (
	"reflect"
	"testing"
)

func kinds(cons []Constraint) []string {
	out := []string{}
	for _, c := range cons {
		out = append(out, c.Kind)
	}
	return out
}

func TestFindConstraints(t *testing.T) {
	cases := []struct {
		prompt string
		want   []Constraint
	}{
		{"Write at least 100 words about cats", []Constraint{{Kind: "min_words", N: 100}}},
		{"Write more than fifty words", nil}, // word numbers only go to ten, like Python
		{"Write more than ten words", []Constraint{{Kind: "min_words", N: 11}}},
		{"Answer in less than 50 words", []Constraint{{Kind: "max_words", N: 49}}},
		{"Answer in at most five words", []Constraint{{Kind: "max_words", N: 5}}},
		{"Do not use commas", []Constraint{{Kind: "no_comma"}}},
		{"no commas please", []Constraint{{Kind: "no_comma"}}},
		{"Write the entire response in lowercase", []Constraint{{Kind: "lowercase"}}},
		{"no capital letters", []Constraint{{Kind: "lowercase"}}},
		{"Write in all caps", []Constraint{{Kind: "uppercase"}}},
		{`End your response with the exact phrase "Is there anything else I can help with?"`,
			[]Constraint{{Kind: "ends_with", Phrase: "Is there anything else I can help with?"}}},
		{"Wrap your entire response with double quotation marks", []Constraint{{Kind: "quoted"}}},
		{"Respond in JSON format", []Constraint{{Kind: "json"}}},
		{"Give exactly 3 bullet points", []Constraint{{Kind: "bullets", N: 3}}},
		{"Add a P.S. at the end", []Constraint{{Kind: "postscript"}}},
		{"Include a title wrapped in <<double angular brackets>>", []Constraint{{Kind: "title"}}},
		{"Write 3 paragraphs separated by ***", []Constraint{{Kind: "paragraphs", N: 3}}},
		{"Highlight at least 2 sections with markdown", []Constraint{{Kind: "highlights", N: 2}}},
		{"Include the keywords ocean and breeze", []Constraint{{Kind: "keywords", Keywords: []string{"ocean", "breeze"}}}},
		{"Tell me a story about a cat", nil},
		{"Write at least 20 words, do not use commas, in lowercase letters",
			[]Constraint{{Kind: "min_words", N: 20}, {Kind: "no_comma"}, {Kind: "lowercase"}}},
	}
	for _, tc := range cases {
		got := FindConstraints(tc.prompt)
		if len(tc.want) == 0 {
			if len(got) != 0 {
				t.Errorf("FindConstraints(%q) = %v, want none", tc.prompt, got)
			}
			continue
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("FindConstraints(%q) = %+v, want %+v", tc.prompt, got, tc.want)
		}
	}
}

func TestViolations(t *testing.T) {
	cases := []struct {
		text string
		cons []Constraint
		want []string
	}{
		{"one two three", []Constraint{{Kind: "min_words", N: 5}},
			[]string{"it has 3 words but must have at least 5"}},
		{"one two three four", []Constraint{{Kind: "max_words", N: 2}},
			[]string{"it has 4 words but must have at most 2"}},
		{"hello, world", []Constraint{{Kind: "no_comma"}},
			[]string{"it contains commas, which are not allowed"}},
		{"Hello", []Constraint{{Kind: "lowercase"}},
			[]string{"it must be entirely lowercase"}},
		{"hello", []Constraint{{Kind: "uppercase"}},
			[]string{"it must be entirely in capital letters"}},
		{"HELLO WORLD", []Constraint{{Kind: "uppercase"}}, nil},
		{"thanks. goodbye", []Constraint{{Kind: "ends_with", Phrase: "see you soon"}},
			[]string{"it must end with exactly: see you soon"}},
		{"thanks. SEE YOU SOON", []Constraint{{Kind: "ends_with", Phrase: "see you soon"}}, nil},
		{"not quoted", []Constraint{{Kind: "quoted"}},
			[]string{"the whole response must be wrapped in double quotes"}},
		{`"quoted"`, []Constraint{{Kind: "quoted"}}, nil},
		{`{"a": 1}`, []Constraint{{Kind: "json"}}, nil},
		{"```json\n{\"a\": 1}\n```", []Constraint{{Kind: "json"}}, nil},
		{"not json", []Constraint{{Kind: "json"}},
			[]string{"the whole response must be valid JSON"}},
		{"* one\n* two", []Constraint{{Kind: "bullets", N: 3}},
			[]string{"it has 2 bullet points but must have exactly 3"}},
		{"- one\n- two\n- three", []Constraint{{Kind: "bullets", N: 3}}, nil},
		{"dear friend, hello", []Constraint{{Kind: "postscript"}},
			[]string{"it must end with a postscript starting with P.S."}},
		{"hello\nP.S. write back", []Constraint{{Kind: "postscript"}}, nil},
		{"no title here", []Constraint{{Kind: "title"}},
			[]string{"it must include a title wrapped in double angular brackets, like <<title>>"}},
		{"<<My Title>>\nbody", []Constraint{{Kind: "title"}}, nil},
		{"para one *** para two", []Constraint{{Kind: "paragraphs", N: 3}},
			[]string{"it has 2 paragraphs separated by *** but must have exactly 3"}},
		{"a *** b *** c", []Constraint{{Kind: "paragraphs", N: 3}}, nil},
		{"only *one* highlight", []Constraint{{Kind: "highlights", N: 2}},
			[]string{"it highlights 1 sections with *markdown* but needs at least 2"}},
		{"the ocean is calm", []Constraint{{Kind: "keywords", Keywords: []string{"ocean", "breeze"}}},
			[]string{"it is missing these required keywords: breeze"}},
		{"<think>hidden, commas</think>clean text", []Constraint{{Kind: "no_comma"}}, nil},
	}
	for _, tc := range cases {
		got := Violations(tc.text, tc.cons)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("Violations(%q, %v) = %v, want %v", tc.text, kinds(tc.cons), got, tc.want)
		}
	}
}

func TestRoute(t *testing.T) {
	cases := []struct{ prompt, want string }{
		{"Write at least 100 words about cats", "check"},
		{"Write a function to sort a list", "code"},
		{"Fix this python code: ```print(1)```", "code"},
		{"Calculate 17 * 24", "math"},
		{"How many apples if 3 bags have 12 each?", "math"},
		{"What is the probability of rolling a 6 with 2 dice?", "math"},
		{"Why is the sky blue?", "cot"},
		{"Explain photosynthesis", "cot"},
		// check beats code and math
		{"Write a function in at least 50 words of comments", "check"},
		// code beats math
		{"Write code to calculate 2 + 2", "code"},
		// math hint but fewer than two numbers -> cot
		{"Calculate the area of a circle", "cot"},
		{"", "cot"},
	}
	for _, tc := range cases {
		if got := Route(tc.prompt); got != tc.want {
			t.Errorf("Route(%q) = %q, want %q", tc.prompt, got, tc.want)
		}
	}
}
