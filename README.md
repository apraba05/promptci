# PromptCI

PromptCI is a small Go CLI for regression-testing LLM prompts in CI. A YAML spec defines a prompt template, model, inputs, and assertions; PromptCI calls an OpenAI-compatible API and exits nonzero when the output regresses.

## Capabilities

- Strict, versioned YAML specs with unknown-field rejection
- Go-template input interpolation with missing-key errors
- OpenAI-compatible `/v1/chat/completions` client
- Assertions:
  - `contains`
  - `regex`
  - `json-schema-valid`
  - `max-latency`
  - `judge` — a second model grades the output against a rubric from 1–5
- CI-friendly exit codes: `0` pass, `1` assertion failure, `2` configuration or execution error
- Human-readable results with per-assertion diagnostics
- Optional SQLite run history and baseline regression diffs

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
  - type: judge
    judge_model: gpt-4o-mini
    rubric: "Score factual correctness, relevance, and clarity."
    min_score: 4
```

Prompt templates use Go `text/template` syntax. Missing inputs, malformed judge settings, and invalid schemas are rejected before a model call. JSON Schemas must be self-contained; external `$ref` targets are rejected. The `max-latency` assertion measures the complete model HTTP round trip through bounded response-body reading and successful output parsing.

### LLM-as-judge assertions

A `judge` assertion makes a second request using `judge_model`. The judge receives the rendered task prompt, candidate output, and rubric, and must return a single JSON object with an integer `score` from 1–5 and non-empty `reasoning`. The assertion passes when `score >= min_score`.

Judge configuration is strict: `rubric`, `judge_model`, and `min_score` are required; `min_score` must be between 1 and 5; unrelated fields are rejected. Malformed, incomplete, out-of-range, or ambiguous judge responses fail the assertion rather than being guessed from free-form text. Provider failures remain execution errors. See `examples/judge.yaml`.

## Output

```text
PASS capital-check (gpt-4o-mini) 412ms
  [PASS] contains
  [PASS] regex
  [PASS] max-latency
  [PASS] judge: score 5/5: Correct, relevant, and concise.

Output:
Paris
```

Assertion failures are reported without being treated as execution errors, so CI can distinguish a regression (`1`) from invalid configuration or provider failure (`2`).

## Baselines and regression diffs

Pass `--db` to persist a completed run and print its numeric ID. PromptCI stores only comparison metadata: test name, model, pass state, latency, provider-reported cost when available, assertion types/results/scores, and a timestamp. Prompts, model output, API keys, and judge reasoning are not stored.

```bash
go run ./cmd/promptci run --db .promptci/runs.db examples/capital.yaml
# ...
# Run ID: 1

go run ./cmd/promptci run --db .promptci/runs.db examples/capital.yaml
# ...
# Run ID: 2

go run ./cmd/promptci diff \
  --db .promptci/runs.db \
  --baseline 1 \
  --current 2
```

`diff` compares runs of the same named test and model. It reports the average delta across comparable judge scores, newly failing assertions, latency delta, and cost delta. Cost is reported as unavailable unless both runs contain a valid non-negative `usage.cost` from the provider; PromptCI never guesses model pricing. Latency and cost changes are informational. A new assertion failure or lower comparable judge score is a regression.

Both `run` and `diff` return `0` for pass, `1` for an assertion/diff regression, and `2` for usage, configuration, provider, or database errors. Run IDs must be distinct positive integers. Missing or incompatible runs are errors.

The database uses WAL mode, a five-second busy timeout, parameterized statements, and a transaction per stored run. Keep the database on a local filesystem; SQLite locking semantics on network filesystems vary. Add the database and its `-wal`/`-shm` sidecars to `.gitignore` if you place it inside a repository.

## Security

- Supply credentials only through environment variables.
- Do not commit `.env` files or API keys.
- Model responses are bounded to 4 MiB before parsing.
- API and template errors are returned with context; credentials are not printed.
- SQLite history excludes prompts, outputs, keys, and judge reasoning.

## License

A license will be added as part of the v0.1 release milestone.
