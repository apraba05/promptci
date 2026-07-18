package cli_test

import (
	"bytes"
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

func TestRunCommandShowsUsageForUnknownCommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cli.Run([]string{"unknown"}, &stdout, &stderr)
	if code != 2 || !strings.Contains(stderr.String(), "Usage:") {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
}
