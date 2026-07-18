# PromptCI

PromptCI is a small Go CLI for regression-testing LLM prompts in CI. A YAML spec defines a prompt template, model, inputs, and assertions; PromptCI calls an OpenAI-compatible API and exits nonzero when the output regresses.

## Day 1 capabilities

- Strict, versioned YAML specs with unknown-field rejection
- Go-template input interpolation with missing-key errors
- OpenAI-compatible `/v1/chat/completions` client
- Assertions:
  - `contains`
  - `regex`
  - `json-schema-valid`
  - `max-latency`
- CI-friendly exit codes: `0` pass, `1` assertion failure, `2` configuration or execution error
- Human-readable results with per-assertion diagnostics

## Build and test

Requires Go 1.26 or newer.

```bash
go test ./...
go vet ./...
go build -o promptci ./cmd/promptci
```

## Quickstart

Set an API key in the environment; keys are never stored in the YAML spec.

```bash
export OPENAI_API_KEY="..."
go run ./cmd/promptci run examples/capital.yaml
```

For an OpenAI-compatible provider, set its base URL:

```bash
export OPENAI_BASE_URL="https://provider.example"
go run ./cmd/promptci run examples/capital.yaml
```

You can use a differently named key variable and an explicit timeout:

```bash
go run ./cmd/promptci run \
  --api-key-env PROVIDER_API_KEY \
  --base-url https://provider.example \
  --timeout 30s \
  examples/capital.yaml
```

## Spec format

```yaml
version: "1"
name: structured-capital-check
prompt: "Return JSON describing the capital of {{.country}}."
model: gpt-4o-mini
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
      additionalProperties: false
      properties:
        capital:
          type: string
  - type: max-latency
    max_ms: 5000
```

Prompt templates use Go `text/template` syntax. Missing inputs and invalid schemas are rejected before a model call. JSON Schemas must be self-contained; external `$ref` targets are rejected. The `max-latency` assertion measures the complete model HTTP round trip through bounded response-body reading and successful output parsing.

## Output

```text
PASS capital-check (gpt-4o-mini) 412ms
  [PASS] contains
  [PASS] regex
  [PASS] max-latency

Output:
Paris
```

Assertion failures are reported without being treated as execution errors, so CI can distinguish a regression (`1`) from invalid configuration or provider failure (`2`).

## Security

- Supply credentials only through environment variables.
- Do not commit `.env` files or API keys.
- Model responses are bounded to 4 MiB before parsing.
- API and template errors are returned with context; credentials are not printed.

## License

A license will be added as part of the v0.1 release milestone.
