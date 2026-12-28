# llmspar

> **Race multiple LLMs side-by-side on your real prompts — measure SSE TTFT, tok/s, USD cost, deterministic assertions, baseline similarity, and run a zero-CDN Blind Arena in one CLI.**

Before migrating a production workflow from an expensive flagship model (`gpt-4o`, `claude-sonnet`) to a fast budget model (`gpt-4o-mini`, `gemini-2.5-flash`) or local `Ollama` / `vLLM`, developers usually hack together throwaway scripts to compare outputs.

**`llmspar`** is a zero-dependency Go CLI that executes declarative JSON prompt suites concurrently across any OpenAI-compatible endpoints (streaming SSE or JSON), grades outputs deterministically, computes baseline output parity, and renders a terminal leaderboard, GitHub PR Markdown table, JSON report, or an interactive **Blind Arena HTML UI** where engineers can vote without model-name bias.

## Why `llmspar`?

| Pain Point | Throwaway Python Scripts | `llmspar` |
|---|---|---|
| Comparing 3+ models on real tasks | Sequential, brittle, missing TTFT | Concurrent worker pool with native SSE streaming TTFT & tok/s |
| Checking if a 30x cheaper model breaks JSON or rules | Manual eyeballing | Deterministic assertions (`valid_json`, `must_contain`, `must_not_contain`, `regex`, `max_tokens`) |
| Detecting output drift vs baseline model | Manual copy-paste diff | Token Jaccard similarity % & first-line diff summary against baseline |
| Human preference bias toward flagship names | Biased manual review | Built-in **Blind Arena Mode** toggle in zero-CDN single-file HTML output |
| Zero setup friction | Python venvs, SDK version conflicts | Single static Go binary, 0 external deps, 100% offline `demo` included |

## Install

```bash
go install github.com/zhaizhoux/llmspar/cmd/llmspar@latest
```

Or build from source:

```bash
git clone https://github.com/zhaizhoux/llmspar.git
cd llmspar
go build -o llmspar ./cmd/llmspar
```

## Quick Start

Run the built-in 100% offline 3-model SSE streaming demo (no API keys required):

```bash
llmspar demo
```

Real output:

```text
llmspar — Multi-Model Concurrent Prompt Arena & Diff Report
===========================================================
Suite    : offline-model-migration-arena (3 models x 3 cases)
Baseline : flagship-pro

Model Leaderboard
-----------------------------------------------------------
  MODEL             PASS RATE   AVG TTFT    AVG LAT     TOK/S  BASE SIM  TOTAL COST
  fast-mini            3/3        11.7ms     23.8ms     691.6     61.5%  $0.000056
  flagship-pro*        3/3        29.4ms     74.1ms     280.2    100.0%  $0.001860
  local-7b             2/3        17.5ms     36.4ms     363.1     60.0%  $0.000000

Per-Case Verdict Matrix
-----------------------------------------------------------

[extract-incident] Strict JSON Incident Extraction
  flagship-pro      PASS  ttft= 29.8ms  lat= 33.5ms  sim=100.0%  $0.000270
  fast-mini         PASS  ttft= 12.0ms  lat= 13.1ms  sim=100.0%  $0.000008
  local-7b          FAIL  ttft= 18.2ms  lat= 20.5ms  sim= 87.5%  $0.000000  (matched forbidden substring "```"; output is not valid raw JSON)
```

Export an interactive Blind Arena HTML report:

```bash
llmspar demo --format html --out arena.html
```

## Suite Configuration Example (`spar.json`)

```json
{
  "name": "checkout-classifier-migration",
  "baseline": "gpt-4o",
  "concurrency": 6,
  "models": [
    {
      "name": "gpt-4o",
      "base_url": "https://api.openai.com/v1",
      "model": "gpt-4o",
      "api_key_env": "OPENAI_API_KEY",
      "stream": true,
      "input_per_1m": 2.50,
      "output_per_1m": 10.00
    },
    {
      "name": "ollama-qwen2.5",
      "base_url": "http://localhost:11434/v1",
      "model": "qwen2.5:14b",
      "stream": true
    }
  ],
  "cases": [
    {
      "id": "extract-json",
      "name": "Strict Incident JSON",
      "prompt": "Return raw JSON with keys service and retryable for HTTP 503 on payments-api.",
      "valid_json": true,
      "must_contain": ["payments-api"],
      "must_not_contain": ["```"]
    }
  ]
}
```

Run against your endpoints and enforce a CI pass-rate gate:

```bash
llmspar run --config spar.json --format md --fail-below 95
```

## Architecture

```text
llmspar/
├── cmd/llmspar/          # CLI entrypoint, run/demo commands & mock SSE arena server
├── internal/spar/
│   ├── runner.go         # Concurrent OpenAI-compat SSE/JSON runner, assertions & Jaccard diff
│   ├── render.go         # Terminal leaderboard, PR Markdown, JSON & Blind Arena HTML UI
│   └── runner_test.go    # Unit tests (85.3% coverage, -race verified)
└── scripts/smoke.sh      # End-to-end compiled binary verification
```

## License

MIT — see [LICENSE](LICENSE).
