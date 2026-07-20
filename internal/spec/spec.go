package spec

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	AssertionContains   = "contains"
	AssertionRegex      = "regex"
	AssertionJSONSchema = "json-schema-valid"
	AssertionMaxLatency = "max-latency"
	AssertionJudge      = "judge"

	judgeMinScoreFloor = 1
	judgeMinScoreCeil  = 5
)

type TestSpec struct {
	Version    string         `yaml:"version"`
	Name       string         `yaml:"name"`
	Prompt     string         `yaml:"prompt"`
	Model      string         `yaml:"model"`
	Inputs     map[string]any `yaml:"inputs"`
	Assertions []Assertion    `yaml:"assertions"`
}

type Assertion struct {
	Type       string         `yaml:"type"`
	Value      string         `yaml:"value,omitempty"`
	Pattern    string         `yaml:"pattern,omitempty"`
	Schema     map[string]any `yaml:"schema,omitempty"`
	MaxMS      int64          `yaml:"max_ms,omitempty"`
	Rubric     string         `yaml:"rubric,omitempty"`
	MinScore   int            `yaml:"min_score,omitempty"`
	JudgeModel string         `yaml:"judge_model,omitempty"`
	present    map[string]bool
}

func (a *Assertion) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("assertion must be a mapping")
	}
	known := map[string]bool{
		"type": true, "value": true, "pattern": true, "schema": true, "max_ms": true,
		"rubric": true, "min_score": true, "judge_model": true,
	}
	present := make(map[string]bool, len(node.Content)/2)
	for index := 0; index < len(node.Content); index += 2 {
		field := node.Content[index].Value
		if !known[field] {
			return fmt.Errorf("field %s not found in type spec.Assertion", field)
		}
		present[field] = true
	}
	type plainAssertion Assertion
	var decoded plainAssertion
	if err := node.Decode(&decoded); err != nil {
		return err
	}
	*a = Assertion(decoded)
	a.present = present
	return nil
}

func Load(path string) (TestSpec, error) {
	file, err := os.Open(path)
	if err != nil {
		return TestSpec{}, fmt.Errorf("open spec: %w", err)
	}
	defer file.Close()

	var result TestSpec
	decoder := yaml.NewDecoder(file)
	decoder.KnownFields(true)
	if err := decoder.Decode(&result); err != nil {
		return TestSpec{}, fmt.Errorf("decode spec: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return TestSpec{}, fmt.Errorf("decode spec: multiple YAML documents are not allowed")
		}
		return TestSpec{}, fmt.Errorf("decode spec: %w", err)
	}
	if err := result.Validate(); err != nil {
		return TestSpec{}, err
	}
	if result.Inputs == nil {
		result.Inputs = map[string]any{}
	}
	return result, nil
}

func (s TestSpec) Validate() error {
	if s.Version == "" {
		return fmt.Errorf("version is required")
	}
	if s.Version != "1" {
		return fmt.Errorf("unsupported spec version %q", s.Version)
	}
	if s.Prompt == "" {
		return fmt.Errorf("prompt is required")
	}
	if s.Model == "" {
		return fmt.Errorf("model is required")
	}
	if len(s.Assertions) == 0 {
		return fmt.Errorf("at least one assertion is required")
	}
	for index, assertion := range s.Assertions {
		if err := assertion.Validate(); err != nil {
			return fmt.Errorf("assertion %d: %w", index+1, err)
		}
	}
	return nil
}

func (a Assertion) has(field string) bool {
	return a.present != nil && a.present[field]
}

func (a Assertion) hasJudgeFields() bool {
	return a.has("rubric") || a.has("min_score") || a.has("judge_model") ||
		a.Rubric != "" || a.MinScore != 0 || a.JudgeModel != ""
}

func (a Assertion) Validate() error {
	switch a.Type {
	case AssertionContains:
		if a.Value == "" {
			return fmt.Errorf("value is required for contains assertion")
		}
		if a.has("pattern") || a.has("schema") || a.has("max_ms") || a.Pattern != "" || len(a.Schema) != 0 || a.MaxMS != 0 || a.hasJudgeFields() {
			return fmt.Errorf("contains assertion does not support pattern, schema, max_ms, rubric, min_score, or judge_model fields")
		}
	case AssertionRegex:
		if a.Pattern == "" {
			return fmt.Errorf("pattern is required for regex assertion")
		}
		if _, err := regexp.Compile(a.Pattern); err != nil {
			return fmt.Errorf("invalid pattern: %w", err)
		}
		if a.has("value") || a.has("schema") || a.has("max_ms") || a.Value != "" || len(a.Schema) != 0 || a.MaxMS != 0 || a.hasJudgeFields() {
			return fmt.Errorf("regex assertion does not support value, schema, max_ms, rubric, min_score, or judge_model fields")
		}
	case AssertionJSONSchema:
		if len(a.Schema) == 0 {
			return fmt.Errorf("schema is required for json-schema-valid assertion")
		}
		if a.has("value") || a.has("pattern") || a.has("max_ms") || a.Value != "" || a.Pattern != "" || a.MaxMS != 0 || a.hasJudgeFields() {
			return fmt.Errorf("json-schema-valid assertion does not support value, pattern, max_ms, rubric, min_score, or judge_model fields")
		}
	case AssertionMaxLatency:
		if a.MaxMS <= 0 {
			return fmt.Errorf("max_ms must be greater than zero")
		}
		if a.has("value") || a.has("pattern") || a.has("schema") || a.Value != "" || a.Pattern != "" || len(a.Schema) != 0 || a.hasJudgeFields() {
			return fmt.Errorf("max-latency assertion does not support value, pattern, schema, rubric, min_score, or judge_model fields")
		}
	case AssertionJudge:
		if strings.TrimSpace(a.Rubric) == "" {
			return fmt.Errorf("rubric is required for judge assertion")
		}
		if strings.TrimSpace(a.JudgeModel) == "" {
			return fmt.Errorf("judge_model is required for judge assertion")
		}
		if a.MinScore < judgeMinScoreFloor || a.MinScore > judgeMinScoreCeil {
			return fmt.Errorf("min_score must be between %d and %d for judge assertion", judgeMinScoreFloor, judgeMinScoreCeil)
		}
		if a.has("value") || a.has("pattern") || a.has("schema") || a.has("max_ms") || a.Value != "" || a.Pattern != "" || len(a.Schema) != 0 || a.MaxMS != 0 {
			return fmt.Errorf("judge assertion does not support value, pattern, schema, or max_ms fields")
		}
	default:
		return fmt.Errorf("unsupported assertion type %q", a.Type)
	}
	return nil
}
