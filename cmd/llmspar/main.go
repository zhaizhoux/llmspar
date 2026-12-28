package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"time"

	"github.com/zhaizhoux/llmspar/internal/spar"
)

const version = "0.1.0"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stderr)
		return 2
	}
	switch args[0] {
	case "run":
		return runSuiteCmd(args[1:], stdout, stderr)
	case "demo":
		return runDemo(args[1:], stdout, stderr)
	case "version", "-v", "--version":
		fmt.Fprintf(stdout, "llmspar v%s\n", version)
		return 0
	case "help", "-h", "--help":
		printUsage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "llmspar: unknown command %q\n\n", args[0])
		printUsage(stderr)
		return 2
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, `llmspar — Multi-Model Concurrent Prompt Arena, Diff & Blind Evaluation CLI

Usage:
  llmspar run --config <suite.json> [flags]   Run prompts concurrently across multiple LLM endpoints
  llmspar demo [flags]                        Run 100% offline 3-model SSE streaming demo
  llmspar version                             Print version

Run flags:
  --config <path>              Path to suite JSON file (required)
  --format table|md|json|html  Output format (default: table)
  --out <path>                 Write output to file instead of stdout
  --concurrency <N>            Concurrent requests (default: 4)
  --timeout <duration>         Per-request timeout (default: 45s)
  --fail-below <pct>           Exit code 1 if best contender pass rate < pct (0 = disabled)`)
}

func runSuiteCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(stderr)

	cfgPath := fs.String("config", "", "suite JSON file path")
	format := fs.String("format", "table", "output format: table|md|json|html")
	outPath := fs.String("out", "", "write rendered report to file")
	conc := fs.Int("concurrency", 4, "concurrent worker count")
	timeout := fs.Duration("timeout", 45*time.Second, "per-request timeout")
	failBelow := fs.Float64("fail-below", 0, "fail with exit code 1 if any contender pass rate < pct")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *cfgPath == "" {
		fmt.Fprintln(stderr, "llmspar: --config is required")
		return 2
	}

	suite, err := spar.LoadSuite(*cfgPath)
	if err != nil {
		fmt.Fprintf(stderr, "llmspar: %v\n", err)
		return 2
	}
	rep, err := spar.Run(context.Background(), suite, spar.RunOptions{
		Concurrency: *conc,
		Timeout:     *timeout,
	})
	if err != nil {
		fmt.Fprintf(stderr, "llmspar: %v\n", err)
		return 2
	}
	if code := emitReport(rep, *format, *outPath, stdout, stderr); code != 0 {
		return code
	}
	if *failBelow > 0 && len(rep.Models) > 0 && rep.Models[0].PassRatePct < *failBelow {
		return 1
	}
	return 0
}

func runDemo(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("demo", flag.ContinueOnError)
	fs.SetOutput(stderr)
	format := fs.String("format", "table", "output format: table|md|json|html")
	outPath := fs.String("out", "", "write rendered report to file")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	srv := startDemoMockServer()
	defer srv.Close()

	suite := &spar.Suite{
		Name:        "offline-model-migration-arena",
		Baseline:    "flagship-pro",
		Concurrency: 6,
		Models: []spar.ModelConfig{
			{Name: "flagship-pro", BaseURL: srv.URL + "/v1", Model: "flagship-pro", Stream: true, InputPer1M: 5.00, OutputPer1M: 15.00},
			{Name: "fast-mini", BaseURL: srv.URL + "/v1", Model: "fast-mini", Stream: true, InputPer1M: 0.15, OutputPer1M: 0.60},
			{Name: "local-7b", BaseURL: srv.URL + "/v1", Model: "local-7b", Stream: true, InputPer1M: 0.00, OutputPer1M: 0.00},
		},
		Cases: []spar.PromptCase{
			{
				ID:             "extract-incident",
				Name:           "Strict JSON Incident Extraction",
				Prompt:         "Extract JSON with keys service, severity, retryable from: payments-api returned HTTP 503 for 4m.",
				ValidJSON:      true,
				MustContain:    []string{"payments-api", "retryable"},
				MustNotContain: []string{"```"},
			},
			{
				ID:          "sql-review",
				Name:        "SQL Injection Remediation",
				Prompt:      "Fix: db.Query(\"SELECT * FROM users WHERE email='\" + email + \"'\") in Go.",
				MustContain: []string{"$1", "Query"},
			},
			{
				ID:          "go-race",
				Name:        "Go Map Concurrency Triage",
				Prompt:      "Why does concurrent read/write to a Go map crash with fatal error, and how do I fix it?",
				MustContain: []string{"sync.RWMutex"},
				MaxTokens:   80,
			},
		},
	}

	rep, err := spar.Run(context.Background(), suite, spar.RunOptions{Concurrency: 6, Timeout: 5 * time.Second})
	if err != nil {
		fmt.Fprintf(stderr, "llmspar: demo failed: %v\n", err)
		return 2
	}
	return emitReport(rep, *format, *outPath, stdout, stderr)
}

func emitReport(rep *spar.Report, format, outPath string, stdout, stderr io.Writer) int {
	var rendered string
	switch strings.ToLower(format) {
	case "table", "text":
		rendered = spar.FormatTable(rep)
	case "md", "markdown":
		rendered = spar.FormatMarkdown(rep)
	case "json":
		b, err := spar.FormatJSON(rep)
		if err != nil {
			fmt.Fprintf(stderr, "llmspar: %v\n", err)
			return 2
		}
		rendered = string(b) + "\n"
	case "html":
		rendered = spar.FormatHTML(rep)
	default:
		fmt.Fprintf(stderr, "llmspar: unsupported format %q (expected table|md|json|html)\n", format)
		return 2
	}

	if outPath != "" {
		if err := os.WriteFile(outPath, []byte(rendered), 0o644); err != nil {
			fmt.Fprintf(stderr, "llmspar: write %s: %v\n", outPath, err)
			return 2
		}
		fmt.Fprintf(stdout, "Wrote llmspar %s report to %s (%d models x %d cases)\n", format, outPath, len(rep.Models), len(rep.Cases))
		return 0
	}
	fmt.Fprint(stdout, rendered)
	return 0
}

func startDemoMockServer() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model    string `json:"model"`
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		prompt := ""
		if len(req.Messages) > 0 {
			prompt = req.Messages[len(req.Messages)-1].Content
		}

		var ttftDelay, tokenDelay time.Duration
		var out string
		switch req.Model {
		case "flagship-pro":
			ttftDelay, tokenDelay = 28*time.Millisecond, 3*time.Millisecond
			switch {
			case strings.Contains(prompt, "Extract JSON"):
				out = `{"service":"payments-api","severity":"high","retryable":true}`
			case strings.Contains(prompt, "SELECT * FROM users"):
				out = `Use parameterized queries: db.Query("SELECT * FROM users WHERE email = $1", email) to prevent SQL injection.`
			default:
				out = `Go maps are not goroutine-safe; concurrent writes trigger an unrecoverable runtime fatal throw. Protect reads and writes with sync.RWMutex or sync.Map.`
			}
		case "fast-mini":
			ttftDelay, tokenDelay = 10*time.Millisecond, 1*time.Millisecond
			switch {
			case strings.Contains(prompt, "Extract JSON"):
				out = `{"service":"payments-api","severity":"high","retryable":true}`
			case strings.Contains(prompt, "SELECT * FROM users"):
				out = `Switch to parameterized query: db.Query("SELECT * FROM users WHERE email = $1", email).`
			default:
				out = `Go maps crash on concurrent read/write because map buckets mutate unsafely. Wrap access with sync.RWMutex.`
			}
		default: // local-7b
			ttftDelay, tokenDelay = 16*time.Millisecond, 2*time.Millisecond
			switch {
			case strings.Contains(prompt, "Extract JSON"):
				out = "```json\n{\"service\":\"payments-api\",\"severity\":\"high\",\"retryable\":true}\n```"
			case strings.Contains(prompt, "SELECT * FROM users"):
				out = `Use parameterized db.Query("SELECT * FROM users WHERE email = $1", email).`
			default:
				out = `Go maps are unsafe for concurrent access; guard them with sync.RWMutex.`
			}
		}

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		time.Sleep(ttftDelay)
		words := strings.Split(out, " ")
		for i, word := range words {
			if i > 0 {
				word = " " + word
			}
			chunk, _ := json.Marshal(map[string]any{
				"choices": []map[string]any{{"delta": map[string]string{"content": word}}},
			})
			fmt.Fprintf(w, "data: %s\n\n", chunk)
			if flusher != nil {
				flusher.Flush()
			}
			time.Sleep(tokenDelay)
		}
		fmt.Fprintf(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":48,\"completion_tokens\":%d}}\n\n", len(words)*2)
		fmt.Fprintf(w, "data: [DONE]\n\n")
	}))
}
