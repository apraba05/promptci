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

type Result struct {
	Name       string              `json:"name,omitempty"`
	Model      string              `json:"model"`
	Output     string              `json:"output"`
	LatencyMS  int64               `json:"latency_ms"`
	Assertions []assertions.Result `json:"assertions"`
	Passed     bool                `json:"passed"`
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
	output, latency, err := generator.Generate(ctx, testSpec.Model, prompt)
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
			assertionResult, err = assertions.EvaluateJudgeWithError(ctx, assertion, assertionContext, generator)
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
