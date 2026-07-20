package runner

import (
	"bytes"
	"context"
	"fmt"
	"text/template"
	"time"

	"github.com/apraba05/promptci/internal/assertions"
	"github.com/apraba05/promptci/internal/spec"
)

type Generator interface {
	Generate(ctx context.Context, model, prompt string) (string, time.Duration, error)
}

type costGenerator interface {
	GenerateWithCost(ctx context.Context, model, prompt string) (string, time.Duration, *float64, error)
}

type costTracker struct {
	generator Generator
	total     float64
	known     bool
	calls     int
}

func (tracker *costTracker) Generate(ctx context.Context, model, prompt string) (string, time.Duration, error) {
	tracker.calls++
	withCost, ok := tracker.generator.(costGenerator)
	if !ok {
		return tracker.generator.Generate(ctx, model, prompt)
	}
	output, latency, cost, err := withCost.GenerateWithCost(ctx, model, prompt)
	if err == nil && cost != nil {
		if tracker.calls == 1 {
			tracker.known = true
		}
		if tracker.known {
			tracker.total += *cost
		}
	} else {
		tracker.known = false
	}
	return output, latency, err
}

type Result struct {
	Name       string              `json:"name,omitempty"`
	Model      string              `json:"model"`
	Output     string              `json:"output"`
	LatencyMS  int64               `json:"latency_ms"`
	Assertions []assertions.Result `json:"assertions"`
	Passed     bool                `json:"passed"`
	CostUSD    *float64            `json:"cost_usd,omitempty"`
}

func Run(ctx context.Context, testSpec spec.TestSpec, generator Generator) (Result, error) {
	if err := testSpec.Validate(); err != nil {
		return Result{}, fmt.Errorf("validate spec: %w", err)
	}
	if err := assertions.ValidateSchemas(testSpec.Assertions); err != nil {
		return Result{}, fmt.Errorf("validate spec: %w", err)
	}
	prompt, err := renderPrompt(testSpec.Prompt, testSpec.Inputs)
	if err != nil {
		return Result{}, err
	}
	trackedGenerator := &costTracker{generator: generator}
	output, latency, err := trackedGenerator.Generate(ctx, testSpec.Model, prompt)
	if err != nil {
		return Result{}, fmt.Errorf("generate output: %w", err)
	}
	result := Result{
		Name:       testSpec.Name,
		Model:      testSpec.Model,
		Output:     output,
		LatencyMS:  latency.Milliseconds(),
		Assertions: make([]assertions.Result, 0, len(testSpec.Assertions)),
		Passed:     true,
	}
	assertionContext := assertions.Context{Prompt: prompt, Output: output, Latency: latency}
	for index, assertion := range testSpec.Assertions {
		var assertionResult assertions.Result
		if assertion.Type == spec.AssertionJudge {
			assertionResult, err = assertions.EvaluateJudgeWithError(ctx, assertion, assertionContext, trackedGenerator)
			if err != nil {
				return Result{}, fmt.Errorf("evaluate assertion %d: %w", index+1, err)
			}
		} else {
			assertionResult = assertions.Evaluate(assertion, assertionContext)
		}
		result.Assertions = append(result.Assertions, assertionResult)
		if !assertionResult.Passed {
			result.Passed = false
		}
	}
	if trackedGenerator.known && trackedGenerator.calls > 0 {
		cost := trackedGenerator.total
		result.CostUSD = &cost
	}
	return result, nil
}

func renderPrompt(source string, inputs map[string]any) (string, error) {
	parsed, err := template.New("prompt").Option("missingkey=error").Parse(source)
	if err != nil {
		return "", fmt.Errorf("parse prompt template: %w", err)
	}
	var rendered bytes.Buffer
	if err := parsed.Execute(&rendered, inputs); err != nil {
		return "", fmt.Errorf("render prompt template: %w", err)
	}
	return rendered.String(), nil
}
