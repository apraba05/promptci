package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/apraba05/promptci/internal/history"
	"github.com/apraba05/promptci/internal/model"
	"github.com/apraba05/promptci/internal/runner"
	"github.com/apraba05/promptci/internal/spec"
)

const defaultBaseURL = "https://api.openai.com"

func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stderr)
		return 2
	}
	switch args[0] {
	case "run":
		return runCommand(args, stdout, stderr)
	case "diff":
		return diffCommand(args, stdout, stderr)
	default:
		printUsage(stderr)
		return 2
	}
}

func runCommand(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("promptci run", flag.ContinueOnError)
	flags.SetOutput(stderr)
	baseURL := flags.String("base-url", envOrDefault("OPENAI_BASE_URL", defaultBaseURL), "OpenAI-compatible API base URL")
	apiKeyEnv := flags.String("api-key-env", "OPENAI_API_KEY", "environment variable containing the API key")
	timeout := flags.Duration("timeout", 60*time.Second, "model request timeout")
	dbPath := flags.String("db", "", "SQLite database path for persisting this run")
	if err := flags.Parse(args[1:]); err != nil {
		return 2
	}
	if flags.NArg() != 1 {
		fmt.Fprintln(stderr, "error: exactly one YAML spec path is required")
		printUsage(stderr)
		return 2
	}
	path := flags.Arg(0)
	testSpec, err := spec.Load(path)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 2
	}
	apiKey := os.Getenv(*apiKeyEnv)
	if apiKey == "" {
		fmt.Fprintf(stderr, "error: environment variable %s is not set\n", *apiKeyEnv)
		return 2
	}
	client, err := model.NewOpenAIClient(*baseURL, apiKey, *timeout)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 2
	}
	result, err := runner.Run(context.Background(), testSpec, client)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 2
	}
	if result.Name == "" {
		result.Name = filepath.Base(path)
	}
	var runID int64
	if *dbPath != "" {
		store, err := history.Open(*dbPath)
		if err != nil {
			printBoundedError(stderr, err)
			return 2
		}
		defer store.Close()
		storedAssertions := make([]history.Assertion, len(result.Assertions))
		for index, assertion := range result.Assertions {
			storedAssertions[index] = history.Assertion{Position: index, Type: assertion.Type, Passed: assertion.Passed, Score: assertion.Score}
		}
		runID, err = store.Save(context.Background(), history.Run{Name: result.Name, Model: result.Model, Passed: result.Passed, LatencyMS: result.LatencyMS, CostUSD: result.CostUSD, Assertions: storedAssertions})
		if err != nil {
			printBoundedError(stderr, err)
			return 2
		}
	}
	printResult(stdout, result)
	if runID > 0 {
		fmt.Fprintf(stdout, "Run ID: %d\n", runID)
	}
	if !result.Passed {
		return 1
	}
	return 0
}

func diffCommand(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("promptci diff", flag.ContinueOnError)
	flags.SetOutput(stderr)
	dbPath := flags.String("db", "", "SQLite database path")
	baselineID := flags.Int64("baseline", 0, "baseline run ID")
	currentID := flags.Int64("current", 0, "current run ID")
	if err := flags.Parse(args[1:]); err != nil {
		return 2
	}
	if flags.NArg() != 0 || strings.TrimSpace(*dbPath) == "" || *baselineID <= 0 || *currentID <= 0 || *baselineID == *currentID {
		fmt.Fprintln(stderr, "error: --db and distinct positive --baseline/--current run IDs are required")
		return 2
	}
	store, err := history.Open(*dbPath)
	if err != nil {
		printBoundedError(stderr, err)
		return 2
	}
	defer store.Close()
	baseline, err := store.Load(context.Background(), *baselineID)
	if err != nil {
		printBoundedError(stderr, err)
		return 2
	}
	current, err := store.Load(context.Background(), *currentID)
	if err != nil {
		printBoundedError(stderr, err)
		return 2
	}
	diff, err := history.Compare(baseline, current)
	if err != nil {
		printBoundedError(stderr, err)
		return 2
	}
	printDiff(stdout, baseline, current, diff)
	if diff.Regression {
		return 1
	}
	return 0
}

func printDiff(writer io.Writer, baseline, current history.Run, diff history.Diff) {
	status := "PASS"
	if diff.Regression {
		status = "REGRESSION"
	}
	fmt.Fprintf(writer, "%s %s (%s): run %d -> %d\n", status, current.Name, current.Model, baseline.ID, current.ID)
	if diff.ScoreDelta == nil {
		fmt.Fprintln(writer, "Score delta: unavailable")
	} else {
		fmt.Fprintf(writer, "Score delta: %+.2f\n", *diff.ScoreDelta)
	}
	if len(diff.NewFailures) == 0 {
		fmt.Fprintln(writer, "New failures: none")
	} else {
		fmt.Fprintf(writer, "New failures: %s\n", strings.Join(diff.NewFailures, ", "))
	}
	fmt.Fprintf(writer, "Latency delta: %dms\n", diff.LatencyDeltaMS)
	if diff.CostDeltaUSD == nil {
		fmt.Fprintln(writer, "Cost delta: unavailable")
	} else {
		fmt.Fprintf(writer, "Cost delta: %+.6f USD\n", *diff.CostDeltaUSD)
	}
}

func printBoundedError(writer io.Writer, err error) {
	message := err.Error()
	if len(message) > 512 {
		message = message[:512] + "..."
	}
	fmt.Fprintf(writer, "error: %s\n", message)
}

func printResult(writer io.Writer, result runner.Result) {
	status := "PASS"
	if !result.Passed {
		status = "FAIL"
	}
	fmt.Fprintf(writer, "%s %s (%s) %dms\n", status, result.Name, result.Model, result.LatencyMS)
	for _, assertion := range result.Assertions {
		marker := "PASS"
		if !assertion.Passed {
			marker = "FAIL"
		}
		fmt.Fprintf(writer, "  [%s] %s", marker, assertion.Type)
		if assertion.Message != "" {
			fmt.Fprintf(writer, ": %s", assertion.Message)
		}
		fmt.Fprintln(writer)
	}
	fmt.Fprintf(writer, "\nOutput:\n%s\n", result.Output)
}

func printUsage(writer io.Writer) {
	fmt.Fprintln(writer, "Usage: promptci run [flags] <spec.yaml>")
	fmt.Fprintln(writer, "       promptci diff --db <path> --baseline <id> --current <id>")
}

func envOrDefault(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
