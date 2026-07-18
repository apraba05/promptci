package spec_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/apraba05/promptci/internal/spec"
)

func writeSpec(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "spec.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write spec: %v", err)
	}
	return path
}

func TestLoadValidSpec(t *testing.T) {
	path := writeSpec(t, `
version: "1"
name: capital-check
prompt: "What is the capital of {{.country}}?"
model: gpt-test
inputs:
  country: France
assertions:
  - type: contains
    value: Paris
  - type: regex
    pattern: "(?i)paris"
  - type: json-schema-valid
    schema:
      type: object
      required: [capital]
      properties:
        capital:
          type: string
  - type: max-latency
    max_ms: 1500
`)

	got, err := spec.Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got.Name != "capital-check" || got.Model != "gpt-test" {
		t.Fatalf("unexpected spec: %#v", got)
	}
	if got.Inputs["country"] != "France" {
		t.Fatalf("country input = %#v", got.Inputs["country"])
	}
	if len(got.Assertions) != 4 {
		t.Fatalf("assertions = %d, want 4", len(got.Assertions))
	}
}

func TestLoadRejectsInvalidSpecs(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{"missing version", "prompt: hi\nmodel: gpt-test\nassertions:\n  - {type: contains, value: hi}\n", "version is required"},
		{"unsupported version", "version: '2'\nprompt: hi\nmodel: gpt-test\nassertions:\n  - {type: contains, value: hi}\n", "unsupported spec version"},
		{"missing prompt", "version: '1'\nmodel: gpt-test\nassertions:\n  - {type: contains, value: hi}\n", "prompt is required"},
		{"missing model", "version: '1'\nprompt: hi\nassertions:\n  - {type: contains, value: hi}\n", "model is required"},
		{"missing assertions", "version: '1'\nprompt: hi\nmodel: test\nassertions: []\n", "at least one assertion is required"},
		{"unknown assertion", "version: '1'\nprompt: hi\nmodel: test\nassertions:\n  - type: magic\n", "unsupported assertion type"},
		{"contains without value", "version: '1'\nprompt: hi\nmodel: test\nassertions:\n  - type: contains\n", "value is required"},
		{"regex without pattern", "version: '1'\nprompt: hi\nmodel: test\nassertions:\n  - type: regex\n", "pattern is required"},
		{"invalid regex", "version: '1'\nprompt: hi\nmodel: test\nassertions:\n  - type: regex\n    pattern: '[unterminated'\n", "invalid pattern"},
		{"schema without schema", "version: '1'\nprompt: hi\nmodel: test\nassertions:\n  - type: json-schema-valid\n", "schema is required"},
		{"latency without positive limit", "version: '1'\nprompt: hi\nmodel: test\nassertions:\n  - type: max-latency\n    max_ms: 0\n", "max_ms must be greater than zero"},
		{"contains with irrelevant pattern field", "version: '1'\nprompt: hi\nmodel: test\nassertions:\n  - {type: contains, value: hi, pattern: 'x'}\n", "does not support"},
		{"contains with empty irrelevant pattern field", "version: '1'\nprompt: hi\nmodel: test\nassertions:\n  - {type: contains, value: hi, pattern: ''}\n", "does not support"},
		{"regex with irrelevant value field", "version: '1'\nprompt: hi\nmodel: test\nassertions:\n  - {type: regex, pattern: 'x', value: 'hi'}\n", "does not support"},
		{"json-schema-valid with irrelevant max_ms field", "version: '1'\nprompt: hi\nmodel: test\nassertions:\n  - type: json-schema-valid\n    schema: {type: string}\n    max_ms: 10\n", "does not support"},
		{"max-latency with irrelevant value field", "version: '1'\nprompt: hi\nmodel: test\nassertions:\n  - {type: max-latency, max_ms: 10, value: hi}\n", "does not support"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := spec.Load(writeSpec(t, tt.body))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Load() error = %v, want containing %q", err, tt.want)
			}
		})
	}
}

func TestLoadRejectsTrailingYAMLDocument(t *testing.T) {
	path := writeSpec(t, "version: '1'\nprompt: hi\nmodel: test\nassertions:\n  - {type: contains, value: hi}\n---\nversion: '1'\nprompt: sneaky\nmodel: test\nassertions:\n  - {type: contains, value: sneaky}\n")
	_, err := spec.Load(path)
	if err == nil || !strings.Contains(err.Error(), "multiple YAML documents") {
		t.Fatalf("Load() error = %v, want multiple document rejection", err)
	}
}

func TestLoadRejectsUnknownYAMLFields(t *testing.T) {
	path := writeSpec(t, "version: '1'\nprompt: hi\nmodel: test\nassertions: []\nunexpected: true\n")
	_, err := spec.Load(path)
	if err == nil || !strings.Contains(err.Error(), "field unexpected not found") {
		t.Fatalf("Load() error = %v, want strict YAML field error", err)
	}
}
