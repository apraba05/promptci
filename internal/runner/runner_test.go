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
