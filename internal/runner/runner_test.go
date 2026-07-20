package runner_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/apraba05/promptci/internal/runner"
	"github.com/apraba05/promptci/internal/spec"
)

type fakeGenerator struct {
	output  string
	latency time.Duration
	err     error
	model   string
	prompt  string
	calls   int
}

func (fake *fakeGenerator) Generate(_ context.Context, model, prompt string) (string, time.Duration, error) {
	fake.calls++
	fake.model = model
	fake.prompt = prompt
	return fake.output, fake.latency, fake.err
}

type sequentialGenerator struct {
	outputs []string
	models  []string
	prompts []string
	errs    []error
}

func (fake *sequentialGenerator) Generate(_ context.Context, model, prompt string) (string, time.Duration, error) {
	index := len(fake.models)
	fake.models = append(fake.models, model)
	fake.prompts = append(fake.prompts, prompt)
	var err error
	if index < len(fake.errs) {
		err = fake.errs[index]
	}
	var output string
	if index < len(fake.outputs) {
		output = fake.outputs[index]
	}
	return output, 10 * time.Millisecond, err
}

func TestRunRendersPromptAndEvaluatesAllAssertions(t *testing.T) {
	generator := &fakeGenerator{output: `{"capital":"Paris"}`, latency: 100 * time.Millisecond}
	testSpec := spec.TestSpec{
		Version: "1",
		Name:    "capital",
		Model:   "gpt-test",
		Prompt:  "Return JSON for {{.country}}",
		Inputs:  map[string]any{"country": "France"},
		Assertions: []spec.Assertion{
			{Type: spec.AssertionContains, Value: "Paris"},
			{Type: spec.AssertionRegex, Pattern: `^\{`},
			{Type: spec.AssertionJSONSchema, Schema: map[string]any{
				"type": "object", "required": []any{"capital"},
			}},
			{Type: spec.AssertionMaxLatency, MaxMS: 200},
		},
	}

	result, err := runner.Run(context.Background(), testSpec, generator)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !result.Passed || len(result.Assertions) != 4 {
		t.Fatalf("result = %#v", result)
	}
	if generator.calls != 1 || generator.model != "gpt-test" || generator.prompt != "Return JSON for France" {
		t.Fatalf("generator call: calls=%d model=%q prompt=%q", generator.calls, generator.model, generator.prompt)
	}
}

func TestRunReturnsFailedResultWithoutExecutionError(t *testing.T) {
	generator := &fakeGenerator{output: "Lyon", latency: 300 * time.Millisecond}
	testSpec := spec.TestSpec{
		Version: "1", Name: "capital", Model: "gpt-test", Prompt: "answer",
		Assertions: []spec.Assertion{
			{Type: spec.AssertionContains, Value: "Paris"},
			{Type: spec.AssertionMaxLatency, MaxMS: 200},
		},
	}
	result, err := runner.Run(context.Background(), testSpec, generator)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.Passed || len(result.Assertions) != 2 || result.Assertions[0].Passed || result.Assertions[1].Passed {
		t.Fatalf("result = %#v", result)
	}
}

func TestRunRejectsMissingTemplateInputBeforeModelCall(t *testing.T) {
	generator := &fakeGenerator{output: "unused"}
	testSpec := spec.TestSpec{
		Version: "1", Model: "gpt-test", Prompt: "{{.missing}}", Inputs: map[string]any{},
		Assertions: []spec.Assertion{{Type: spec.AssertionContains, Value: "unused"}},
	}
	_, err := runner.Run(context.Background(), testSpec, generator)
	if err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("Run() error = %v", err)
	}
	if generator.calls != 0 {
		t.Fatalf("model called %d times", generator.calls)
	}
}

func TestRunRejectsInvalidJSONSchemaBeforeModelCall(t *testing.T) {
	generator := &fakeGenerator{output: "unused"}
	testSpec := spec.TestSpec{
		Version: "1", Model: "gpt-test", Prompt: "hi",
		Assertions: []spec.Assertion{
			{Type: spec.AssertionJSONSchema, Schema: map[string]any{
				"$schema": "not a valid uri",
				"type":    "object",
			}},
		},
	}
	_, err := runner.Run(context.Background(), testSpec, generator)
	if err == nil {
		t.Fatalf("Run() expected error for invalid schema")
	}
	if generator.calls != 0 {
		t.Fatalf("model called %d times, want 0", generator.calls)
	}
}

func TestRunPropagatesModelErrors(t *testing.T) {
	generator := &fakeGenerator{err: errors.New("provider unavailable")}
	_, err := runner.Run(context.Background(), spec.TestSpec{
		Version: "1", Model: "gpt-test", Prompt: "hi",
		Assertions: []spec.Assertion{{Type: spec.AssertionContains, Value: "unused"}},
	}, generator)
	if err == nil || !strings.Contains(err.Error(), "provider unavailable") {
		t.Fatalf("Run() error = %v", err)
	}
}

func TestRunEvaluatesJudgeWithSecondModelCall(t *testing.T) {
	generator := &sequentialGenerator{outputs: []string{
		"Paris",
		`{"score": 5, "reasoning": "The response is correct and concise."}`,
	}}
	result, err := runner.Run(context.Background(), spec.TestSpec{
		Version: "1", Name: "capital", Model: "answer-model", Prompt: "Capital of {{.country}}?",
		Inputs: map[string]any{"country": "France"},
		Assertions: []spec.Assertion{{
			Type: spec.AssertionJudge, JudgeModel: "judge-model",
			Rubric: "Correctly name the capital.", MinScore: 4,
		}},
	}, generator)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !result.Passed || len(result.Assertions) != 1 {
		t.Fatalf("result = %#v", result)
	}
	got := result.Assertions[0]
	if got.Score == nil || *got.Score != 5 || got.Reasoning == "" {
		t.Fatalf("judge result = %#v", got)
	}
	if len(generator.models) != 2 || generator.models[0] != "answer-model" || generator.models[1] != "judge-model" {
		t.Fatalf("models = %#v", generator.models)
	}
	if !strings.Contains(generator.prompts[1], "Capital of France?") || !strings.Contains(generator.prompts[1], "Paris") {
		t.Fatalf("judge prompt = %q", generator.prompts[1])
	}
}

func TestRunJudgeBelowMinimumIsAssertionFailure(t *testing.T) {
	generator := &sequentialGenerator{outputs: []string{
		"Lyon",
		`{"score": 1, "reasoning": "The response is incorrect."}`,
	}}
	result, err := runner.Run(context.Background(), spec.TestSpec{
		Version: "1", Model: "answer-model", Prompt: "Capital of France?",
		Assertions: []spec.Assertion{{
			Type: spec.AssertionJudge, JudgeModel: "judge-model", Rubric: "Correct capital.", MinScore: 4,
		}},
	}, generator)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.Passed || result.Assertions[0].Passed {
		t.Fatalf("result = %#v", result)
	}
}

func TestRunPropagatesJudgeProviderError(t *testing.T) {
	generator := &sequentialGenerator{
		outputs: []string{"Paris", ""},
		errs:    []error{nil, errors.New("judge provider unavailable")},
	}
	_, err := runner.Run(context.Background(), spec.TestSpec{
		Version: "1", Model: "answer-model", Prompt: "Capital of France?",
		Assertions: []spec.Assertion{{
			Type: spec.AssertionJudge, JudgeModel: "judge-model", Rubric: "Correct capital.", MinScore: 4,
		}},
	}, generator)
	if err == nil || !strings.Contains(err.Error(), "judge provider unavailable") {
		t.Fatalf("Run() error = %v", err)
	}
}

func TestRunCapturesTotalProviderCostAcrossAnswerAndJudgeCalls(t *testing.T) {
	generator := &costGenerator{
		outputs: []string{"Paris", `{"score":5,"reasoning":"Correct."}`},
		costs:   []*float64{float64Pointer(0.01), float64Pointer(0.02)},
	}
	result, err := runner.Run(context.Background(), spec.TestSpec{
		Version: "1", Name: "capital", Model: "answer-model", Prompt: "Capital?",
		Assertions: []spec.Assertion{{Type: spec.AssertionJudge, JudgeModel: "judge-model", Rubric: "Correctness", MinScore: 4}},
	}, generator)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.CostUSD == nil || *result.CostUSD != 0.03 || generator.calls != 2 {
		t.Fatalf("result cost = %v, calls = %d", result.CostUSD, generator.calls)
	}
}

type costGenerator struct {
	outputs []string
	costs   []*float64
	calls   int
}

func (generator *costGenerator) Generate(ctx context.Context, model, prompt string) (string, time.Duration, error) {
	output, latency, _, err := generator.GenerateWithCost(ctx, model, prompt)
	return output, latency, err
}

func (generator *costGenerator) GenerateWithCost(_ context.Context, _, _ string) (string, time.Duration, *float64, error) {
	index := generator.calls
	generator.calls++
	return generator.outputs[index], time.Millisecond, generator.costs[index], nil
}

func float64Pointer(value float64) *float64 { return &value }

func TestRunRejectsWhitespaceJudgeConfigurationBeforeModelCall(t *testing.T) {
	for _, assertion := range []spec.Assertion{
		{Type: spec.AssertionJudge, JudgeModel: "judge-model", Rubric: "   ", MinScore: 4},
		{Type: spec.AssertionJudge, JudgeModel: "	", Rubric: "Correctness", MinScore: 4},
	} {
		generator := &fakeGenerator{output: "unused"}
		_, err := runner.Run(context.Background(), spec.TestSpec{
			Version: "1", Model: "answer-model", Prompt: "answer",
			Assertions: []spec.Assertion{assertion},
		}, generator)
		if err == nil {
			t.Fatalf("Run() expected preflight error for %#v", assertion)
		}
		if generator.calls != 0 {
			t.Fatalf("model called %d times for %#v", generator.calls, assertion)
		}
	}
}
