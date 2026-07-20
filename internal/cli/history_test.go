package cli_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/apraba05/promptci/internal/cli"
)

func TestRunPersistsResultsAndDiffDetectsNewFailure(t *testing.T) {
	outputs := []string{"Paris", "Lyon"}
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":` + strconvQuote(outputs[calls]) + `}}]}`))
		calls++
	}))
	defer server.Close()
	t.Setenv("PROMPTCI_TEST_KEY", "cli-key")
	specPath := writeCLIFile(t, "version: '1'\nname: capital\nprompt: hi\nmodel: gpt-test\nassertions:\n  - {type: contains, value: Paris}\n")
	dbPath := filepath.Join(t.TempDir(), "runs.db")

	var firstOut, firstErr bytes.Buffer
	if code := cli.Run([]string{"run", "--db", dbPath, "--base-url", server.URL, "--api-key-env", "PROMPTCI_TEST_KEY", specPath}, &firstOut, &firstErr); code != 0 || !strings.Contains(firstOut.String(), "Run ID: 1") {
		t.Fatalf("first run code/output/error = %d / %q / %q", code, firstOut.String(), firstErr.String())
	}
	var secondOut, secondErr bytes.Buffer
	if code := cli.Run([]string{"run", "--db", dbPath, "--base-url", server.URL, "--api-key-env", "PROMPTCI_TEST_KEY", specPath}, &secondOut, &secondErr); code != 1 || !strings.Contains(secondOut.String(), "Run ID: 2") {
		t.Fatalf("second run code/output/error = %d / %q / %q", code, secondOut.String(), secondErr.String())
	}

	var diffOut, diffErr bytes.Buffer
	code := cli.Run([]string{"diff", "--db", dbPath, "--baseline", "1", "--current", "2"}, &diffOut, &diffErr)
	if code != 1 || !strings.Contains(diffOut.String(), "REGRESSION") || !strings.Contains(diffOut.String(), "contains #1") || !strings.Contains(diffOut.String(), "Score delta: unavailable") || !strings.Contains(diffOut.String(), "Cost delta: unavailable") || !strings.Contains(diffOut.String(), "Latency delta:") {
		t.Fatalf("diff code/output/error = %d / %q / %q", code, diffOut.String(), diffErr.String())
	}
}

func TestDiffRejectsInvalidAndIdenticalRunIDs(t *testing.T) {
	for _, args := range [][]string{
		{"diff", "--db", filepath.Join(t.TempDir(), "runs.db"), "--baseline", "nope", "--current", "2"},
		{"diff", "--db", filepath.Join(t.TempDir(), "runs.db"), "--baseline", "1", "--current", "1"},
	} {
		var stdout, stderr bytes.Buffer
		if code := cli.Run(args, &stdout, &stderr); code != 2 || stderr.Len() == 0 {
			t.Fatalf("Run(%v) = %d, stdout=%q stderr=%q", args, code, stdout.String(), stderr.String())
		}
	}
}
