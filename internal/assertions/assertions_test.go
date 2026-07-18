package assertions_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apraba05/promptci/internal/assertions"
	"github.com/apraba05/promptci/internal/spec"
)

func TestEvaluateContains(t *testing.T) {
	assertion := spec.Assertion{Type: spec.AssertionContains, Value: "Paris"}
	passed := assertions.Evaluate(assertion, assertions.Context{Output: "The capital is Paris."})
	if !passed.Passed {
		t.Fatalf("expected pass, got %#v", passed)
	}
	failed := assertions.Evaluate(assertion, assertions.Context{Output: "Lyon"})
	if failed.Passed || !strings.Contains(failed.Message, "Paris") {
		t.Fatalf("expected useful failure, got %#v", failed)
	}
}

func TestEvaluateRegex(t *testing.T) {
	assertion := spec.Assertion{Type: spec.AssertionRegex, Pattern: `(?i)^result:\s+\d+$`}
	if got := assertions.Evaluate(assertion, assertions.Context{Output: "Result: 42"}); !got.Passed {
		t.Fatalf("expected pass, got %#v", got)
	}
	if got := assertions.Evaluate(assertion, assertions.Context{Output: "forty-two"}); got.Passed {
		t.Fatalf("expected failure, got %#v", got)
	}
}

func TestEvaluateJSONSchema(t *testing.T) {
	assertion := spec.Assertion{
		Type: spec.AssertionJSONSchema,
		Schema: map[string]any{
			"type":     "object",
			"required": []any{"capital"},
			"properties": map[string]any{
				"capital": map[string]any{"type": "string"},
			},
			"additionalProperties": false,
		},
	}
	if got := assertions.Evaluate(assertion, assertions.Context{Output: `{"capital":"Paris"}`}); !got.Passed {
		t.Fatalf("expected pass, got %#v", got)
	}
	for _, output := range []string{`{"capital":42}`, `not json`, `{"capital":"Paris","extra":true}`} {
		if got := assertions.Evaluate(assertion, assertions.Context{Output: output}); got.Passed || got.Message == "" {
			t.Fatalf("output %q should fail with a message, got %#v", output, got)
		}
	}
}

func TestEvaluateJSONSchemaRejectsExternalFileRef(t *testing.T) {
	externalSchemaPath := filepath.Join(t.TempDir(), "external-schema.json")
	if err := os.WriteFile(externalSchemaPath, []byte(`{"type":"string"}`), 0o600); err != nil {
		t.Fatalf("write external schema: %v", err)
	}
	assertion := spec.Assertion{
		Type: spec.AssertionJSONSchema,
		Schema: map[string]any{
			"$ref": "file://" + externalSchemaPath,
		},
	}
	got := assertions.Evaluate(assertion, assertions.Context{Output: `{"capital":"Paris"}`})
	if got.Passed {
		t.Fatalf("expected external $ref schema to be rejected, got %#v", got)
	}
	if !strings.Contains(got.Message, "external") {
		t.Fatalf("expected message about external references, got %#v", got)
	}
}

func TestEvaluateJSONSchemaRejectsExternalHTTPRef(t *testing.T) {
	assertion := spec.Assertion{
		Type: spec.AssertionJSONSchema,
		Schema: map[string]any{
			"$ref": "https://example.com/malicious-schema.json",
		},
	}
	got := assertions.Evaluate(assertion, assertions.Context{Output: `{"capital":"Paris"}`})
	if got.Passed {
		t.Fatalf("expected external $ref schema to be rejected, got %#v", got)
	}
	if !strings.Contains(got.Message, "external") {
		t.Fatalf("expected message about external references, got %#v", got)
	}
}

func TestEvaluateMaxLatency(t *testing.T) {
	assertion := spec.Assertion{Type: spec.AssertionMaxLatency, MaxMS: 250}
	if got := assertions.Evaluate(assertion, assertions.Context{Latency: 249 * time.Millisecond}); !got.Passed {
		t.Fatalf("expected pass, got %#v", got)
	}
	got := assertions.Evaluate(assertion, assertions.Context{Latency: 251 * time.Millisecond})
	if got.Passed || !strings.Contains(got.Message, "251ms") {
		t.Fatalf("expected latency failure, got %#v", got)
	}
}
