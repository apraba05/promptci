package model

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const maxResponseBytes = 4 << 20

type OpenAIClient struct {
	baseURL    string
	apiKey     string
	httpClient *http.Client
}

func NewOpenAIClient(baseURL, apiKey string, timeout time.Duration) (*OpenAIClient, error) {
	if strings.TrimSpace(baseURL) == "" {
		return nil, fmt.Errorf("base URL is required")
	}
	if strings.TrimSpace(apiKey) == "" {
		return nil, fmt.Errorf("API key is required")
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, fmt.Errorf("invalid base URL %q", baseURL)
	}
	if timeout <= 0 {
		return nil, fmt.Errorf("timeout must be greater than zero")
	}
	return &OpenAIClient{
		baseURL:    strings.TrimRight(baseURL, "/"),
		apiKey:     apiKey,
		httpClient: &http.Client{Timeout: timeout},
	}, nil
}

// Generate calls the model and returns its output and latency. It is the
// Generator interface seam; behavior and signature are unchanged by cost
// capture below.
func (client *OpenAIClient) Generate(ctx context.Context, model, prompt string) (string, time.Duration, error) {
	content, latency, _, err := client.generate(ctx, model, prompt)
	return content, latency, err
}

// GenerateWithCost is the optional cost-reporting capability: it behaves
// exactly like Generate but also returns the provider's reported cost when
// present, valid (finite, non-negative), and unambiguous. It returns a nil
// cost rather than fabricating one when the provider omits or misreports it.
func (client *OpenAIClient) GenerateWithCost(ctx context.Context, model, prompt string) (string, time.Duration, *float64, error) {
	return client.generate(ctx, model, prompt)
}

func (client *OpenAIClient) generate(ctx context.Context, model, prompt string) (string, time.Duration, *float64, error) {
	body, err := json.Marshal(map[string]any{
		"model":    model,
		"messages": []map[string]string{{"role": "user", "content": prompt}},
	})
	if err != nil {
		return "", 0, nil, fmt.Errorf("encode request: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, client.baseURL+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", 0, nil, fmt.Errorf("create request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+client.apiKey)
	request.Header.Set("Content-Type", "application/json")

	started := time.Now()
	response, err := client.httpClient.Do(request)
	if err != nil {
		return "", time.Since(started), nil, fmt.Errorf("model request: %w", err)
	}
	defer response.Body.Close()
	responseBody, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return "", time.Since(started), nil, fmt.Errorf("read model response: %w", err)
	}
	if len(responseBody) > maxResponseBytes {
		return "", time.Since(started), nil, fmt.Errorf("model response exceeds %d bytes", maxResponseBytes)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		message := strings.ReplaceAll(strings.TrimSpace(string(responseBody)), client.apiKey, "[REDACTED]")
		if len(message) > 512 {
			message = message[:512] + "..."
		}
		return "", time.Since(started), nil, fmt.Errorf("model API returned HTTP %d: %s", response.StatusCode, message)
	}
	var decoded struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage *struct {
			Cost json.RawMessage `json:"cost"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(responseBody, &decoded); err != nil {
		return "", time.Since(started), nil, fmt.Errorf("decode model response: %w", err)
	}
	if len(decoded.Choices) == 0 || decoded.Choices[0].Message.Content == "" {
		return "", time.Since(started), nil, fmt.Errorf("model response contained no output")
	}
	var cost *float64
	if decoded.Usage != nil && len(decoded.Usage.Cost) > 0 {
		var reported float64
		if err := json.Unmarshal(decoded.Usage.Cost, &reported); err == nil && reported >= 0 && !math.IsNaN(reported) && !math.IsInf(reported, 0) {
			cost = &reported
		}
	}
	// latency covers the full round trip: headers, bounded body read, and
	// parsing through the validated output — not just time-to-headers.
	return decoded.Choices[0].Message.Content, time.Since(started), cost, nil
}
