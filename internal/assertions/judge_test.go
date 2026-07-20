package assertions_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/apraba05/promptci/internal/assertions"
	"github.com/apraba05/promptci/internal/spec"
)

type fakeJudgeGenerator struct {
	output       string
	err          error
	calledModel  string
	calledPrompt string
	calls        int
}

func (fake *fakeJudgeGenerator) Generate(_ context.Context, model, prompt string) (string, time.Duration, error) {
	fake.calls++
	fake.calledModel = model
	fake.calledPrompt = prompt
	return fake.output, 5 * time.Millisecond, fake.err
}

func judgeAssertion(minScore int) spec.Assertion {
	return spec.Assertion{
		Type:       spec.AssertionJudge,
		JudgeModel: "gpt-judge",
		Rubric:     "Score 5 if the response names the correct capital city, 1 if it does not.",
		MinScore:   minScore,
	}
}

func TestEvaluateJudgeHighQualityPasses(t *testing.T) {
	generator := &fakeJudgeGenerator{output: `{"score": 5, "reasoning": "Correctly identifies Paris as the capital of France."}`}
	got := assertions.EvaluateJudge(context.Background(), judgeAssertion(4), assertions.Context{Prompt: "Capital of France?", Output: "Paris"}, generator)

	if !got.Passed {
		t.Fatalf("expected pass, got %#v", got)
	}
	if got.Score == nil || *got.Score != 5 {
		t.Fatalf("expected score 5, got %#v", got.Score)
	}
	if got.Reasoning == "" || !strings.Contains(got.Message, got.Reasoning) {
		t.Fatalf("expected message to include reasoning, got %#v", got)
	}
	if generator.calledModel != "gpt-judge" {
		t.Fatalf("judge model = %q, want gpt-judge", generator.calledModel)
	}
	if !strings.Contains(generator.calledPrompt, "Score 5 if the response names") || !strings.Contains(generator.calledPrompt, "Paris") {
		t.Fatalf("grading prompt missing rubric or output: %q", generator.calledPrompt)
	}
}

func TestEvaluateJudgeLowQualityFails(t *testing.T) {
	generator := &fakeJudgeGenerator{output: `{"score": 1, "reasoning": "Response names Lyon, which is not the capital of France."}`}
	got := assertions.EvaluateJudge(context.Background(), judgeAssertion(4), assertions.Context{Prompt: "Capital of France?", Output: "Lyon"}, generator)

	if got.Passed {
		t.Fatalf("expected failure, got %#v", got)
	}
	if got.Score == nil || *got.Score != 1 {
		t.Fatalf("expected score 1, got %#v", got.Score)
	}
	if !strings.Contains(got.Message, "Lyon") {
		t.Fatalf("expected message to include reasoning, got %#v", got)
	}
}

func TestEvaluateJudgeBoundaryScoreMeetsMinimumPasses(t *testing.T) {
	generator := &fakeJudgeGenerator{output: `{"score": 3, "reasoning": "Partially correct."}`}
	got := assertions.EvaluateJudge(context.Background(), judgeAssertion(3), assertions.Context{Output: "answer"}, generator)
	if !got.Passed {
		t.Fatalf("expected score equal to minimum to pass, got %#v", got)
	}
}

func TestEvaluateJudgeBoundaryScoreBelowMinimumFails(t *testing.T) {
	generator := &fakeJudgeGenerator{output: `{"score": 2, "reasoning": "Partially correct."}`}
	got := assertions.EvaluateJudge(context.Background(), judgeAssertion(3), assertions.Context{Output: "answer"}, generator)
	if got.Passed {
		t.Fatalf("expected score below minimum to fail, got %#v", got)
	}
}

func TestEvaluateJudgeStripsMarkdownCodeFence(t *testing.T) {
	generator := &fakeJudgeGenerator{output: "```json\n{\"score\": 4, \"reasoning\": \"Good enough.\"}\n```"}
	got := assertions.EvaluateJudge(context.Background(), judgeAssertion(4), assertions.Context{Output: "answer"}, generator)
	if !got.Passed || got.Score == nil || *got.Score != 4 {
		t.Fatalf("expected fenced JSON to parse, got %#v", got)
	}
}

func TestEvaluateJudgeRejectsMalformedJSON(t *testing.T) {
	generator := &fakeJudgeGenerator{output: "I think this response is pretty good, I'd say a 5/5."}
	got := assertions.EvaluateJudge(context.Background(), judgeAssertion(4), assertions.Context{Output: "answer"}, generator)
	if got.Passed {
		t.Fatalf("expected malformed judge response to fail, got %#v", got)
	}
	if got.Score != nil {
		t.Fatalf("expected no score for malformed response, got %#v", got.Score)
	}
	if got.Message == "" {
		t.Fatalf("expected a diagnostic message")
	}
}

func TestEvaluateJudgeRejectsOutOfRangeScore(t *testing.T) {
	for _, output := range []string{
		`{"score": 0, "reasoning": "bad"}`,
		`{"score": 6, "reasoning": "too high"}`,
		`{"score": -1, "reasoning": "negative"}`,
	} {
		t.Run(output, func(t *testing.T) {
			generator := &fakeJudgeGenerator{output: output}
			got := assertions.EvaluateJudge(context.Background(), judgeAssertion(4), assertions.Context{Output: "answer"}, generator)
			if got.Passed || got.Score != nil {
				t.Fatalf("expected out-of-range score to be rejected, got %#v", got)
			}
		})
	}
}

func TestEvaluateJudgeRejectsNonIntegerScore(t *testing.T) {
	generator := &fakeJudgeGenerator{output: `{"score": 4.5, "reasoning": "close"}`}
	got := assertions.EvaluateJudge(context.Background(), judgeAssertion(4), assertions.Context{Output: "answer"}, generator)
	if got.Passed || got.Score != nil {
		t.Fatalf("expected non-integer score to be rejected, got %#v", got)
	}
}

func TestEvaluateJudgeRejectsMissingReasoning(t *testing.T) {
	generator := &fakeJudgeGenerator{output: `{"score": 4, "reasoning": ""}`}
	got := assertions.EvaluateJudge(context.Background(), judgeAssertion(4), assertions.Context{Output: "answer"}, generator)
	if got.Passed || got.Score != nil {
		t.Fatalf("expected empty reasoning to be rejected, got %#v", got)
	}
}

func TestEvaluateJudgeReasoningLengthBoundary(t *testing.T) {
	for _, testCase := range []struct {
		name   string
		length int
		passed bool
	}{
		{name: "2000 bytes accepted", length: 2000, passed: true},
		{name: "2001 bytes rejected", length: 2001, passed: false},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			generator := &fakeJudgeGenerator{output: `{"score": 4, "reasoning": "` + strings.Repeat("x", testCase.length) + `"}`}
			got := assertions.EvaluateJudge(context.Background(), judgeAssertion(4), assertions.Context{Output: "answer"}, generator)
			if got.Passed != testCase.passed {
				t.Fatalf("Passed = %v, want %v; result = %#v", got.Passed, testCase.passed, got)
			}
			if testCase.passed && (got.Score == nil || len(got.Reasoning) != testCase.length) {
				t.Fatalf("accepted boundary result = %#v", got)
			}
			if !testCase.passed && got.Score != nil {
				t.Fatalf("rejected boundary retained score: %#v", got)
			}
		})
	}
}

func TestEvaluateJudgeRejectsMissingScore(t *testing.T) {
	generator := &fakeJudgeGenerator{output: `{"reasoning": "no score provided"}`}
	got := assertions.EvaluateJudge(context.Background(), judgeAssertion(4), assertions.Context{Output: "answer"}, generator)
	if got.Passed || got.Score != nil {
		t.Fatalf("expected missing score to be rejected, got %#v", got)
	}
}

func TestEvaluateJudgeRejectsUnknownFields(t *testing.T) {
	generator := &fakeJudgeGenerator{output: `{"score": 4, "reasoning": "fine", "confidence": 0.9}`}
	got := assertions.EvaluateJudge(context.Background(), judgeAssertion(4), assertions.Context{Output: "answer"}, generator)
	if got.Passed || got.Score != nil {
		t.Fatalf("expected unknown fields to be rejected, got %#v", got)
	}
}

func TestEvaluateJudgeRejectsDuplicateFields(t *testing.T) {
	generator := &fakeJudgeGenerator{output: `{"score": 1, "score": 5, "reasoning": "ambiguous"}`}
	got := assertions.EvaluateJudge(context.Background(), judgeAssertion(4), assertions.Context{Output: "answer"}, generator)
	if got.Passed || got.Score != nil {
		t.Fatalf("expected duplicate fields to be rejected, got %#v", got)
	}
}

func TestEvaluateJudgeRejectsTrailingContentAfterJSON(t *testing.T) {
	generator := &fakeJudgeGenerator{output: `{"score": 4, "reasoning": "fine"} and that's my final answer`}
	got := assertions.EvaluateJudge(context.Background(), judgeAssertion(4), assertions.Context{Output: "answer"}, generator)
	if got.Passed || got.Score != nil {
		t.Fatalf("expected trailing content after JSON to be rejected, got %#v", got)
	}
}

func TestEvaluateJudgeSurfacesSanitizedGeneratorError(t *testing.T) {
	generator := &fakeJudgeGenerator{err: errStub("model API returned HTTP 401: [REDACTED]")}
	got := assertions.EvaluateJudge(context.Background(), judgeAssertion(4), assertions.Context{Output: "answer"}, generator)
	if got.Passed || got.Score != nil {
		t.Fatalf("expected generator error to fail the assertion, got %#v", got)
	}
	if !strings.Contains(got.Message, "REDACTED") {
		t.Fatalf("expected sanitized generator error to be surfaced, got %#v", got)
	}
}

func TestEvaluateJudgeTruncatesLongMalformedResponseInMessage(t *testing.T) {
	generator := &fakeJudgeGenerator{output: strings.Repeat("not json ", 200)}
	got := assertions.EvaluateJudge(context.Background(), judgeAssertion(4), assertions.Context{Output: "answer"}, generator)
	if got.Passed {
		t.Fatalf("expected failure, got %#v", got)
	}
	if len(got.Message) > 512 {
		t.Fatalf("expected bounded message, got %d bytes", len(got.Message))
	}
}

type errStub string

func (e errStub) Error() string { return string(e) }
