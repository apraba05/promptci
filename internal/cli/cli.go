package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/apraba05/promptci/internal/model"
	"github.com/apraba05/promptci/internal/runner"
	"github.com/apraba05/promptci/internal/spec"
)

const defaultBaseURL = "https://api.openai.com"

func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "run" {
		printUsage(stderr)
		return 2
	}
	flags := flag.NewFlagSet("promptci run", flag.ContinueOnError)
	flags.SetOutput(stderr)
	baseURL := flags.String("base-url", envOrDefault("OPENAI_BASE_URL", defaultBaseURL), "OpenAI-compatible API base URL")
	apiKeyEnv := flags.String("api-key-env", "OPENAI_API_KEY", "environment variable containing the API key")
	timeout := flags.Duration("timeout", 60*time.Second, "model request timeout")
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
	printResult(stdout, result)
	if !result.Passed {
		return 1
	}
	return 0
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
}

func envOrDefault(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
