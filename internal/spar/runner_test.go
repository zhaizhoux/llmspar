package spar

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRunConcurrentSSEAndJSONModels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model    string `json:"model"`
			Stream   bool   `json:"stream"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		last := req.Messages[len(req.Messages)-1].Content

		if req.Model == "broken-model" {
			http.Error(w, "rate limited", http.StatusTooManyRequests)
			return
		}

		var content string
		switch {
		case strings.Contains(last, "Extract JSON"):
			if req.Model == "mini-stream" {
				content = `{"status":"ok","retryable":true}`
			} else if req.Model == "bad-json" {
				content = "Sure! Here is your JSON: {status: ok}"
			} else {
				content = `{"status":"ok","retryable":true,"code":429}`
			}
		default:
			content = "Use parameterized SQL queries with placeholders to stop SQL injection."
		}

		if req.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			parts := strings.Split(content, " ")
			for i, p := range parts {
				if i > 0 {
					p = " " + p
				}
				time.Sleep(3 * time.Millisecond)
				chunk, _ := json.Marshal(map[string]any{
					"choices": []map[string]any{{"delta": map[string]string{"content": p}}},
				})
				fmt.Fprintf(w, "data: %s\n\n", chunk)
				if flusher != nil {
					flusher.Flush()
				}
			}
			fmt.Fprintf(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":30,\"completion_tokens\":16}}\n\n")
			fmt.Fprintf(w, "data: [DONE]\n\n")
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]string{"content": content}}},
			"usage":   map[string]int{"prompt_tokens": 30, "completion_tokens": 18},
		})
	}))
	defer srv.Close()

	suite := &Suite{
		Name:     "unit-test-arena",
		Baseline: "flagship",
		Models: []ModelConfig{
			{Name: "flagship", BaseURL: srv.URL + "/v1", Model: "flagship-v1", Stream: false, InputPer1M: 5.0, OutputPer1M: 15.0},
			{Name: "mini-stream", BaseURL: srv.URL + "/v1", Model: "mini-stream", Stream: true, InputPer1M: 0.15, OutputPer1M: 0.60},
			{Name: "bad-json", BaseURL: srv.URL + "/v1", Model: "bad-json", Stream: false},
			{Name: "broken", BaseURL: srv.URL + "/v1", Model: "broken-model", Stream: false},
		},
		Cases: []PromptCase{
			{
				ID:             "json-extract",
				Name:           "JSON Extraction",
				Prompt:         "Extract JSON from 429 error",
				ValidJSON:      true,
				MustContain:    []string{"ok"},
				MustNotContain: []string{"Sure!"},
				Regex:          `"retryable"\s*:\s*true`,
				MaxTokens:      60,
			},
			{
				ID:          "sql-fix",
				Name:        "SQL Injection Fix",
				Prompt:      "How do I prevent SQL injection?",
				MustContain: []string{"parameterized"},
			},
		},
	}

	rep, err := Run(context.Background(), suite, RunOptions{Concurrency: 4, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if len(rep.Models) != 4 || len(rep.Results) != 8 {
		t.Fatalf("unexpected counts: models=%d results=%d", len(rep.Models), len(rep.Results))
	}

	// mini-stream is cheaper and 100% pass, so it should rank above flagship!
	if rep.Models[0].ModelName != "mini-stream" || rep.Models[0].PassRatePct != 100.0 {
		t.Fatalf("expected mini-stream #1 with 100%% pass rate, got %+v", rep.Models[0])
	}
	if rep.Models[0].AvgTTFTMS <= 0 {
		t.Fatalf("expected positive SSE TTFT, got %f", rep.Models[0].AvgTTFTMS)
	}

	// Renderers
	tbl := FormatTable(rep)
	if !strings.Contains(tbl, "Model Leaderboard") || !strings.Contains(tbl, "mini-stream") {
		t.Fatalf("unexpected table output:\n%s", tbl)
	}
	md := FormatMarkdown(rep)
	if !strings.Contains(md, "## llmspar Model Comparison") || !strings.Contains(md, "FAIL") {
		t.Fatalf("unexpected markdown:\n%s", md)
	}
	js, err := FormatJSON(rep)
	if err != nil || !json.Valid(js) {
		t.Fatalf("invalid JSON output: %v", err)
	}
	htmlOut := FormatHTML(rep)
	if !strings.Contains(htmlOut, "Enable Blind Arena Mode") || !strings.Contains(htmlOut, "Contender A") {
		t.Fatalf("unexpected HTML output")
	}
}

func TestLoadAndValidateSuite(t *testing.T) {
	p := filepath.Join(t.TempDir(), "suite.json")
	if err := os.WriteFile(p, []byte(`{"models":[{"name":"a","base_url":"http://localhost:11434/v1"}],"cases":[{"prompt":"hi"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := LoadSuite(p)
	if err != nil {
		t.Fatalf("LoadSuite failed: %v", err)
	}
	if s.Cases[0].ID != "case-01" || s.Models[0].Model != "a" {
		t.Fatalf("expected defaults populated, got %+v", s)
	}
	if err := ValidateSuite(&Suite{}); err == nil {
		t.Fatalf("expected validation error on empty suite")
	}
	if err := ValidateSuite(&Suite{
		Models: []ModelConfig{{Name: "a", BaseURL: "http://x"}},
		Cases:  []PromptCase{{Prompt: "hi", Regex: "["}},
	}); err == nil {
		t.Fatalf("expected validation error on invalid regex")
	}
}
