package model_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/apraba05/promptci/internal/model"
)

func TestOpenAIClientGenerate(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || request.URL.Path != "/v1/chat/completions" {
			t.Errorf("request = %s %s", request.Method, request.URL.Path)
		}
		if request.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("authorization = %q", request.Header.Get("Authorization"))
		}
		var body struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if body.Model != "gpt-test" || len(body.Messages) != 1 || body.Messages[0].Content != "hello" {
			t.Errorf("unexpected body: %#v", body)
		}
		time.Sleep(5 * time.Millisecond)
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":"world"}}]}`))
	}))
	defer server.Close()

	client, err := model.NewOpenAIClient(server.URL, "test-key", time.Second)
	if err != nil {
		t.Fatalf("NewOpenAIClient() error = %v", err)
	}
	output, latency, err := client.Generate(context.Background(), "gpt-test", "hello")
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	if output != "world" || latency < 5*time.Millisecond {
		t.Fatalf("output = %q, latency = %s", output, latency)
	}
}

func TestOpenAIClientLatencyIncludesBodyReadAndParsing(t *testing.T) {
	const bodyDelay = 50 * time.Millisecond
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(http.StatusOK)
		if flusher, ok := writer.(http.Flusher); ok {
			flusher.Flush()
		}
		time.Sleep(bodyDelay)
		_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":"world"}}]}`))
	}))
	defer server.Close()

	client, err := model.NewOpenAIClient(server.URL, "test-key", time.Second)
	if err != nil {
		t.Fatalf("NewOpenAIClient() error = %v", err)
	}
	output, latency, err := client.Generate(context.Background(), "gpt-test", "hello")
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	if output != "world" {
		t.Fatalf("output = %q", output)
	}
	if latency < bodyDelay {
		t.Fatalf("latency = %s, want >= %s (delayed body must be counted)", latency, bodyDelay)
	}
}

func TestOpenAIClientRequiresConfiguration(t *testing.T) {
	for _, test := range []struct {
		baseURL string
		apiKey  string
	}{
		{"", "key"},
		{"https://example.com", ""},
		{"://bad", "key"},
	} {
		if _, err := model.NewOpenAIClient(test.baseURL, test.apiKey, time.Second); err == nil {
			t.Fatalf("NewOpenAIClient(%q, key=%t) expected error", test.baseURL, test.apiKey != "")
		}
	}
}

func TestOpenAIClientReportsAPIError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusTooManyRequests)
		_, _ = writer.Write([]byte(`{"error":{"message":"rate limited"}}`))
	}))
	defer server.Close()
	client, _ := model.NewOpenAIClient(server.URL, "test-key", time.Second)
	_, _, err := client.Generate(context.Background(), "gpt-test", "hello")
	if err == nil || !strings.Contains(err.Error(), "429") || !strings.Contains(err.Error(), "rate limited") {
		t.Fatalf("Generate() error = %v", err)
	}
}

func TestOpenAIClientRedactsAPIKeyFromErrorBody(t *testing.T) {
	const secretKey = "sk-super-secret-test-key-123"
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.WriteHeader(http.StatusUnauthorized)
		// simulate a provider that reflects the offending Authorization header
		// back in its diagnostic error body
		_, _ = writer.Write([]byte(`{"error":{"message":"invalid credentials for header ` + request.Header.Get("Authorization") + `"}}`))
	}))
	defer server.Close()

	client, err := model.NewOpenAIClient(server.URL, secretKey, time.Second)
	if err != nil {
		t.Fatalf("NewOpenAIClient() error = %v", err)
	}
	_, _, genErr := client.Generate(context.Background(), "gpt-test", "hello")
	if genErr == nil {
		t.Fatal("Generate() expected error")
	}
	if strings.Contains(genErr.Error(), secretKey) {
		t.Fatalf("error leaked API key: %v", genErr)
	}
	if !strings.Contains(genErr.Error(), "REDACTED") {
		t.Fatalf("expected redaction marker in error, got %v", genErr)
	}
}

func TestOpenAIClientGenerateWithCostParsesUsageCost(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":"world"}}],"usage":{"cost":0.00123}}`))
	}))
	defer server.Close()
	client, err := model.NewOpenAIClient(server.URL, "test-key", time.Second)
	if err != nil {
		t.Fatalf("NewOpenAIClient() error = %v", err)
	}
	output, _, cost, err := client.GenerateWithCost(context.Background(), "gpt-test", "hello")
	if err != nil {
		t.Fatalf("GenerateWithCost() error = %v", err)
	}
	if output != "world" {
		t.Fatalf("output = %q", output)
	}
	if cost == nil || *cost != 0.00123 {
		t.Fatalf("cost = %v, want 0.00123", cost)
	}
}

func TestOpenAIClientGenerateWithCostUnavailableWhenUsageAbsent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":"world"}}]}`))
	}))
	defer server.Close()
	client, _ := model.NewOpenAIClient(server.URL, "test-key", time.Second)
	_, _, cost, err := client.GenerateWithCost(context.Background(), "gpt-test", "hello")
	if err != nil {
		t.Fatalf("GenerateWithCost() error = %v", err)
	}
	if cost != nil {
		t.Fatalf("cost = %v, want nil", *cost)
	}
}

func TestOpenAIClientGenerateWithCostTreatsNegativeOrNonFiniteCostAsUnavailable(t *testing.T) {
	for _, body := range []string{
		`{"choices":[{"message":{"content":"world"}}],"usage":{"cost":-0.5}}`,
		`{"choices":[{"message":{"content":"world"}}],"usage":{"cost":1e400}}`,
	} {
		t.Run(body, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
				writer.Header().Set("Content-Type", "application/json")
				_, _ = writer.Write([]byte(body))
			}))
			defer server.Close()
			client, _ := model.NewOpenAIClient(server.URL, "test-key", time.Second)
			_, _, cost, err := client.GenerateWithCost(context.Background(), "gpt-test", "hello")
			if err != nil {
				t.Fatalf("GenerateWithCost() error = %v", err)
			}
			if cost != nil {
				t.Fatalf("cost = %v, want nil for invalid cost", *cost)
			}
		})
	}
}

func TestOpenAIClientGenerateUnaffectedByUsageCost(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":"world"}}],"usage":{"cost":0.01}}`))
	}))
	defer server.Close()
	client, _ := model.NewOpenAIClient(server.URL, "test-key", time.Second)
	output, _, err := client.Generate(context.Background(), "gpt-test", "hello")
	if err != nil || output != "world" {
		t.Fatalf("Generate() output = %q, err = %v", output, err)
	}
}

func TestOpenAIClientRejectsMalformedOrEmptyResponses(t *testing.T) {
	for _, response := range []string{"not json", `{"choices":[]}`, `{"choices":[{"message":{"content":""}}]}`} {
		t.Run(response, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
				_, _ = writer.Write([]byte(response))
			}))
			defer server.Close()
			client, _ := model.NewOpenAIClient(server.URL, "test-key", time.Second)
			if _, _, err := client.Generate(context.Background(), "gpt-test", "hello"); err == nil {
				t.Fatal("Generate() expected error")
			}
		})
	}
}
