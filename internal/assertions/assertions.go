package assertions

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/apraba05/promptci/internal/spec"
	"github.com/santhosh-tekuri/jsonschema/v5"
)

type Context struct {
	Prompt  string
	Output  string
	Latency time.Duration
}

type Result struct {
	Type      string `json:"type"`
	Passed    bool   `json:"passed"`
	Message   string `json:"message,omitempty"`
	Score     *int   `json:"score,omitempty"`
	Reasoning string `json:"reasoning,omitempty"`
}

func Evaluate(assertion spec.Assertion, context Context) Result {
	result := Result{Type: assertion.Type}
	switch assertion.Type {
	case spec.AssertionContains:
		result.Passed = strings.Contains(context.Output, assertion.Value)
		if !result.Passed {
			result.Message = fmt.Sprintf("output does not contain %q", assertion.Value)
		}
	case spec.AssertionRegex:
		pattern, err := regexp.Compile(assertion.Pattern)
		if err != nil {
			result.Message = fmt.Sprintf("invalid regex: %v", err)
			return result
		}
		result.Passed = pattern.MatchString(context.Output)
		if !result.Passed {
			result.Message = fmt.Sprintf("output does not match %q", assertion.Pattern)
		}
	case spec.AssertionJSONSchema:
		return evaluateJSONSchema(assertion, context.Output)
	case spec.AssertionMaxLatency:
		limit := time.Duration(assertion.MaxMS) * time.Millisecond
		result.Passed = context.Latency <= limit
		if !result.Passed {
			result.Message = fmt.Sprintf("latency %s exceeds %s", context.Latency.Round(time.Millisecond), limit)
		}
	default:
		result.Message = fmt.Sprintf("unsupported assertion type %q", assertion.Type)
	}
	return result
}

func evaluateJSONSchema(assertion spec.Assertion, output string) Result {
	result := Result{Type: assertion.Type}
	compiled, err := CompileSchema(assertion.Schema)
	if err != nil {
		result.Message = err.Error()
		return result
	}
	var document any
	if err := json.Unmarshal([]byte(output), &document); err != nil {
		result.Message = fmt.Sprintf("output is not valid JSON: %v", err)
		return result
	}
	if err := compiled.Validate(document); err != nil {
		result.Message = fmt.Sprintf("output does not satisfy schema: %v", err)
		return result
	}
	result.Passed = true
	return result
}

// CompileSchema compiles a JSON schema for use by the json-schema-valid
// assertion. It is the single place that configures the underlying
// jsonschema.Compiler so that every caller (pre-flight validation and
// per-assertion evaluation) shares identical, safe compiler behavior.
//
// External schema references ($ref to a file:// path or a remote URL) are
// rejected: PromptCI specs must be self-contained, and allowing external
// refs would let a spec read arbitrary local files or trigger outbound
// requests during schema compilation.
func CompileSchema(schema map[string]any) (*jsonschema.Schema, error) {
	schemaBytes, err := json.Marshal(schema)
	if err != nil {
		return nil, fmt.Errorf("encode schema: %w", err)
	}
	compiler := jsonschema.NewCompiler()
	compiler.LoadURL = rejectExternalSchemaRef
	if err := compiler.AddResource("schema.json", bytes.NewReader(schemaBytes)); err != nil {
		return nil, fmt.Errorf("load schema: %w", err)
	}
	compiled, err := compiler.Compile("schema.json")
	if err != nil {
		return nil, fmt.Errorf("compile schema: %w", err)
	}
	return compiled, nil
}

func rejectExternalSchemaRef(url string) (io.ReadCloser, error) {
	return nil, fmt.Errorf("external schema references are not allowed: %s", url)
}

// ValidateSchemas compiles every json-schema-valid assertion's schema so
// that a malformed schema is reported as a configuration error before any
// (paid) model call is made, rather than surfacing later as an assertion
// failure. It uses CompileSchema, so schema validation shares the same
// external-$ref rejection as evaluation.
func ValidateSchemas(assertionList []spec.Assertion) error {
	for index, assertion := range assertionList {
		if assertion.Type != spec.AssertionJSONSchema {
			continue
		}
		if _, err := CompileSchema(assertion.Schema); err != nil {
			return fmt.Errorf("assertion %d: %w", index+1, err)
		}
	}
	return nil
}
