package cli_test

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/apraba05/promptci/internal/cli"
)

func writeCLIFile(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "promptci.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write spec: %v", err)
	}
	return path
}

func modelServer(t *testing.T, output string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer cli-key" {
			t.Errorf("authorization = %q", request.Header.Get("Authorization"))
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":` + strconvQuote(output) + `}}]}`))
	}))
}

func strconvQuote(value string) string {
	return strconv.Quote(value)
}

func TestRunCommandPasses(t *testing.T) {
	server := modelServer(t, "Paris")
	defer server.Close()
	t.Setenv("PROMPTCI_TEST_KEY", "cli-key")
	path := writeCLIFile(t, `
version: "1"
name: capital
prompt: "Capital of {{.country}}?"
model: gpt-test
inputs: {country: France}
assertions:
  - {type: contains, value: Paris}
  - {type: max-latency, max_ms: 1000}
`)
	var stdout, stderr bytes.Buffer
	code := cli.Run([]string{"run", "--base-url", server.URL, "--api-key-env", "PROMPTCI_TEST_KEY", path}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "PASS capital") || !strings.Contains(stdout.String(), "contains") || !strings.Contains(stdout.String(), "Paris") {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestRunCommandReturnsOneForAssertionFailure(t *testing.T) {
	server := modelServer(t, "Lyon")
	defer server.Close()
	t.Setenv("PROMPTCI_TEST_KEY", "cli-key")
	path := writeCLIFile(t, "version: '1'\nname: capital\nprompt: hi\nmodel: gpt-test\nassertions:\n  - {type: contains, value: Paris}\n")
	var stdout, stderr bytes.Buffer
	code := cli.Run([]string{"run", "--base-url", server.URL, "--api-key-env", "PROMPTCI_TEST_KEY", path}, &stdout, &stderr)
	if code != 1 || !strings.Contains(stdout.String(), "FAIL capital") || !strings.Contains(stdout.String(), "does not contain") {
		t.Fatalf("code = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
	}
}

func TestRunCommandReturnsTwoForConfigurationError(t *testing.T) {
	t.Setenv("MISSING_PROMPTCI_KEY", "")
	path := writeCLIFile(t, "version: '1'\nprompt: hi\nmodel: gpt-test\nassertions:\n  - {type: contains, value: hi}\n")
	var stdout, stderr bytes.Buffer
	code := cli.Run([]string{"run", "--api-key-env", "MISSING_PROMPTCI_KEY", path}, &stdout, &stderr)
	if code != 2 || !strings.Contains(stderr.String(), "MISSING_PROMPTCI_KEY") {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
}

func TestRunCommandReturnsTwoForModelAPIError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusInternalServerError)
		_, _ = writer.Write([]byte(`{"error":{"message":"boom"}}`))
	}))
	defer server.Close()
	t.Setenv("PROMPTCI_TEST_KEY", "cli-key")
	path := writeCLIFile(t, "version: '1'\nname: capital\nprompt: hi\nmodel: gpt-test\nassertions:\n  - {type: contains, value: Paris}\n")
	var stdout, stderr bytes.Buffer
	code := cli.Run([]string{"run", "--base-url", server.URL, "--api-key-env", "PROMPTCI_TEST_KEY", path}, &stdout, &stderr)
	if code != 2 || !strings.Contains(stderr.String(), "500") {
		t.Fatalf("code = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
	}
}

func TestRunCommandReturnsTwoForInvalidJSONSchemaBeforeModelCall(t *testing.T) {
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		called = true
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":"Paris"}}]}`))
	}))
	defer server.Close()
	t.Setenv("PROMPTCI_TEST_KEY", "cli-key")
	path := writeCLIFile(t, `
version: "1"
name: capital
prompt: "Capital of France?"
model: gpt-test
assertions:
  - type: json-schema-valid
    schema:
      "$schema": "not a valid uri"
      type: object
`)
	var stdout, stderr bytes.Buffer
	code := cli.Run([]string{"run", "--base-url", server.URL, "--api-key-env", "PROMPTCI_TEST_KEY", path}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("code = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
	}
	if called {
		t.Fatalf("model API should not be called for an invalid schema")
	}
}

func TestRunCommandEvaluatesJudgeAndPrintsScoreAndReasoning(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		calls++
		output := "Paris"
		if calls == 2 {
			output = `{"score":5,"reasoning":"Correct and concise."}`
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":` + strconvQuote(output) + `}}]}`))
	}))
	defer server.Close()
	t.Setenv("PROMPTCI_TEST_KEY", "cli-key")
	path := writeCLIFile(t, `
version: "1"
name: judged-capital
prompt: "Capital of France?"
model: answer-model
assertions:
  - type: judge
    judge_model: judge-model
    rubric: "Correctly name the capital."
    min_score: 4
`)
	var stdout, stderr bytes.Buffer
	code := cli.Run([]string{"run", "--base-url", server.URL, "--api-key-env", "PROMPTCI_TEST_KEY", path}, &stdout, &stderr)
	if code != 0 || calls != 2 {
		t.Fatalf("code = %d, calls = %d, stdout = %q, stderr = %q", code, calls, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "score 5/5") || !strings.Contains(stdout.String(), "Correct and concise") {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestRunCommandReturnsTwoAndRedactsKeyForJudgeProviderError(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		calls++
		if calls == 1 {
			writer.Header().Set("Content-Type", "application/json")
			_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":"Paris"}}]}`))
			return
		}
		writer.WriteHeader(http.StatusUnauthorized)
		_, _ = writer.Write([]byte(`{"error":"reflected cli-key"}`))
	}))
	defer server.Close()
	t.Setenv("PROMPTCI_TEST_KEY", "cli-key")
	path := writeCLIFile(t, `
version: "1"
prompt: "Capital of France?"
model: answer-model
assertions:
  - type: judge
    judge_model: judge-model
    rubric: "Correctly name the capital."
    min_score: 4
`)
	var stdout, stderr bytes.Buffer
	code := cli.Run([]string{"run", "--base-url", server.URL, "--api-key-env", "PROMPTCI_TEST_KEY", path}, &stdout, &stderr)
	if code != 2 || calls != 2 {
		t.Fatalf("code = %d, calls = %d, stdout = %q, stderr = %q", code, calls, stdout.String(), stderr.String())
	}
	if strings.Contains(stderr.String(), "cli-key") || !strings.Contains(stderr.String(), "[REDACTED]") {
		t.Fatalf("stderr was not safely redacted: %q", stderr.String())
	}
}

func TestRunCommandReturnsOneForLowOrMalformedJudgeResult(t *testing.T) {
	for _, judgeOutput := range []string{
		`{"score":1,"reasoning":"Incorrect."}`,
		"not-json",
	} {
		t.Run(judgeOutput, func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
				calls++
				output := "Paris"
				if calls == 2 {
					output = judgeOutput
				}
				writer.Header().Set("Content-Type", "application/json")
				_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":` + strconvQuote(output) + `}}]}`))
			}))
			defer server.Close()
			t.Setenv("PROMPTCI_TEST_KEY", "cli-key")
			path := writeCLIFile(t, `
version: "1"
prompt: "Capital of France?"
model: answer-model
assertions:
  - type: judge
    judge_model: judge-model
    rubric: "Correctly name the capital."
    min_score: 4
`)
			var stdout, stderr bytes.Buffer
			code := cli.Run([]string{"run", "--base-url", server.URL, "--api-key-env", "PROMPTCI_TEST_KEY", path}, &stdout, &stderr)
			if code != 1 || calls != 2 || !strings.Contains(stdout.String(), "FAIL") {
				t.Fatalf("code = %d, calls = %d, stdout = %q, stderr = %q", code, calls, stdout.String(), stderr.String())
			}
		})
	}
}

func TestRunCommandRejectsInvalidJudgeConfigBeforeHTTPCall(t *testing.T) {
	for _, testCase := range []struct {
		name       string
		judgeModel string
		rubric     string
	}{
		{name: "whitespace judge model", judgeModel: "   ", rubric: "Correctly name the capital."},
		{name: "whitespace rubric", judgeModel: "judge-model", rubric: "	"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			called := false
			server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
			defer server.Close()
			t.Setenv("PROMPTCI_TEST_KEY", "cli-key")
			path := writeCLIFile(t, fmt.Sprintf(`
version: "1"
prompt: "Capital of France?"
model: answer-model
assertions:
  - type: judge
    judge_model: %q
    rubric: %q
    min_score: 4
`, testCase.judgeModel, testCase.rubric))
			var stdout, stderr bytes.Buffer
			code := cli.Run([]string{"run", "--base-url", server.URL, "--api-key-env", "PROMPTCI_TEST_KEY", path}, &stdout, &stderr)
			if code != 2 || called {
				t.Fatalf("code = %d, called = %v, stdout = %q, stderr = %q", code, called, stdout.String(), stderr.String())
			}
		})
	}
}

func TestRunCommandShowsUsageForUnknownCommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cli.Run([]string{"unknown"}, &stdout, &stderr)
	if code != 2 || !strings.Contains(stderr.String(), "Usage:") {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
}
