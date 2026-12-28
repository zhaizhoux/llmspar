package spar

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Suite defines the declarative multi-model prompt benchmark configuration.
type Suite struct {
	Name        string        `json:"name"`
	Baseline    string        `json:"baseline,omitempty"`
	Concurrency int           `json:"concurrency,omitempty"`
	Models      []ModelConfig `json:"models"`
	Cases       []PromptCase  `json:"cases"`
}

// ModelConfig configures an OpenAI-compatible model endpoint.
type ModelConfig struct {
	Name        string  `json:"name"`
	BaseURL     string  `json:"base_url"`
	Model       string  `json:"model"`
	APIKeyEnv   string  `json:"api_key_env,omitempty"`
	APIKey      string  `json:"api_key,omitempty"`
	System      string  `json:"system,omitempty"`
	Temperature float64 `json:"temperature,omitempty"`
	MaxTokens   int     `json:"max_tokens,omitempty"`
	Stream      bool    `json:"stream,omitempty"`
	InputPer1M  float64 `json:"input_per_1m,omitempty"`
	OutputPer1M float64 `json:"output_per_1m,omitempty"`
}

// PromptCase defines a single prompt and its deterministic checks.
type PromptCase struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	System         string   `json:"system,omitempty"`
	Prompt         string   `json:"prompt"`
	MustContain    []string `json:"must_contain,omitempty"`
	MustNotContain []string `json:"must_not_contain,omitempty"`
	Regex          string   `json:"regex,omitempty"`
	ValidJSON      bool     `json:"valid_json,omitempty"`
	MaxTokens      int      `json:"max_tokens,omitempty"`
}

// CellResult stores one model's response and grading for one case.
type CellResult struct {
	CaseID          string   `json:"case_id"`
	CaseName        string   `json:"case_name"`
	ModelName       string   `json:"model_name"`
	Output          string   `json:"output"`
	Error           string   `json:"error,omitempty"`
	LatencyMS       float64  `json:"latency_ms"`
	TTFTMS          float64  `json:"ttft_ms"`
	PromptTokens    int      `json:"prompt_tokens"`
	OutputTokens    int      `json:"output_tokens"`
	TokensPerSec    float64  `json:"tokens_per_sec"`
	CostUSD         float64  `json:"cost_usd"`
	Passed          bool     `json:"passed"`
	Failures        []string `json:"failures,omitempty"`
	BaselineSimPct  float64  `json:"baseline_sim_pct"`
	DiffPreviewLine string   `json:"diff_preview_line,omitempty"`
}

// ModelSummary aggregates metrics for a single model across all cases.
type ModelSummary struct {
	ModelName      string  `json:"model_name"`
	ModelID        string  `json:"model_id"`
	Passed         int     `json:"passed"`
	Total          int     `json:"total"`
	PassRatePct    float64 `json:"pass_rate_pct"`
	AvgLatencyMS   float64 `json:"avg_latency_ms"`
	AvgTTFTMS      float64 `json:"avg_ttft_ms"`
	AvgTokPerSec   float64 `json:"avg_tok_per_sec"`
	AvgBaselineSim float64 `json:"avg_baseline_sim_pct"`
	TotalCostUSD   float64 `json:"total_cost_usd"`
	IsBaseline     bool    `json:"is_baseline"`
}

// Report is the complete multi-model arena output.
type Report struct {
	SuiteName   string         `json:"suite_name"`
	Baseline    string         `json:"baseline"`
	GeneratedAt string         `json:"generated_at"`
	Models      []ModelSummary `json:"models"`
	Cases       []PromptCase   `json:"cases"`
	Results     []CellResult   `json:"results"`
}

// RunOptions controls runtime concurrency and timeouts.
type RunOptions struct {
	Concurrency int
	Timeout     time.Duration
	Client      *http.Client
}

// LoadSuite parses a JSON suite file from disk.
func LoadSuite(path string) (*Suite, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read suite %s: %w", path, err)
	}
	var s Suite
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("parse suite %s: %w", path, err)
	}
	if err := ValidateSuite(&s); err != nil {
		return nil, err
	}
	return &s, nil
}

// ValidateSuite ensures models and cases are well-formed.
func ValidateSuite(s *Suite) error {
	if len(s.Models) == 0 {
		return fmt.Errorf("suite must define at least one model")
	}
	if len(s.Cases) == 0 {
		return fmt.Errorf("suite must define at least one prompt case")
	}
	seenModels := make(map[string]bool)
	for i := range s.Models {
		m := &s.Models[i]
		if strings.TrimSpace(m.Name) == "" {
			return fmt.Errorf("model[%d] missing name", i)
		}
		if seenModels[m.Name] {
			return fmt.Errorf("duplicate model name %q", m.Name)
		}
		seenModels[m.Name] = true
		if strings.TrimSpace(m.BaseURL) == "" {
			return fmt.Errorf("model %q missing base_url", m.Name)
		}
		if strings.TrimSpace(m.Model) == "" {
			m.Model = m.Name
		}
	}
	for i := range s.Cases {
		c := &s.Cases[i]
		if strings.TrimSpace(c.ID) == "" {
			c.ID = fmt.Sprintf("case-%02d", i+1)
		}
		if strings.TrimSpace(c.Name) == "" {
			c.Name = c.ID
		}
		if strings.TrimSpace(c.Prompt) == "" {
			return fmt.Errorf("case %q missing prompt", c.ID)
		}
		if c.Regex != "" {
			if _, err := regexp.Compile(c.Regex); err != nil {
				return fmt.Errorf("case %q invalid regex: %w", c.ID, err)
			}
		}
	}
	return nil
}

// Run executes every (case x model) pair concurrently and computes comparison metrics.
func Run(ctx context.Context, suite *Suite, opts RunOptions) (*Report, error) {
	if err := ValidateSuite(suite); err != nil {
		return nil, err
	}
	conc := opts.Concurrency
	if conc <= 0 {
		conc = suite.Concurrency
	}
	if conc <= 0 {
		conc = 4
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 45 * time.Second
	}
	client := opts.Client
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}

	baseline := suite.Baseline
	if baseline == "" {
		baseline = suite.Models[0].Name
	}

	type job struct {
		idx   int
		c     PromptCase
		model ModelConfig
	}
	totalJobs := len(suite.Cases) * len(suite.Models)
	results := make([]CellResult, totalJobs)
	jobs := make(chan job, totalJobs)

	idx := 0
	for _, c := range suite.Cases {
		for _, m := range suite.Models {
			jobs <- job{idx: idx, c: c, model: m}
			idx++
		}
	}
	close(jobs)

	var wg sync.WaitGroup
	if conc > totalJobs {
		conc = totalJobs
	}
	for w := 0; w < conc; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				results[j.idx] = executeCell(ctx, client, timeout, j.c, j.model)
			}
		}()
	}
	wg.Wait()

	// Compute baseline similarity & diff preview per case
	baseOut := make(map[string]string)
	for _, r := range results {
		if r.ModelName == baseline && r.Error == "" {
			baseOut[r.CaseID] = r.Output
		}
	}
	for i := range results {
		r := &results[i]
		bText, ok := baseOut[r.CaseID]
		if !ok || r.Error != "" {
			continue
		}
		if r.ModelName == baseline {
			r.BaselineSimPct = 100.0
			continue
		}
		r.BaselineSimPct = round1(tokenJaccard(bText, r.Output) * 100.0)
		r.DiffPreviewLine = firstDiffSummary(bText, r.Output)
	}

	// Aggregate per-model summaries
	summaryByModel := make(map[string]*ModelSummary, len(suite.Models))
	for _, m := range suite.Models {
		summaryByModel[m.Name] = &ModelSummary{
			ModelName:  m.Name,
			ModelID:    m.Model,
			IsBaseline: m.Name == baseline,
		}
	}
	for _, r := range results {
		s := summaryByModel[r.ModelName]
		s.Total++
		if r.Passed {
			s.Passed++
		}
		s.AvgLatencyMS += r.LatencyMS
		s.AvgTTFTMS += r.TTFTMS
		s.AvgTokPerSec += r.TokensPerSec
		s.AvgBaselineSim += r.BaselineSimPct
		s.TotalCostUSD += r.CostUSD
	}

	summaries := make([]ModelSummary, 0, len(suite.Models))
	for _, m := range suite.Models {
		s := summaryByModel[m.Name]
		if s.Total > 0 {
			n := float64(s.Total)
			s.PassRatePct = round1(float64(s.Passed) / n * 100.0)
			s.AvgLatencyMS = round1(s.AvgLatencyMS / n)
			s.AvgTTFTMS = round1(s.AvgTTFTMS / n)
			s.AvgTokPerSec = round1(s.AvgTokPerSec / n)
			s.AvgBaselineSim = round1(s.AvgBaselineSim / n)
			s.TotalCostUSD = round6(s.TotalCostUSD)
		}
		summaries = append(summaries, *s)
	}

	sort.Slice(summaries, func(i, j int) bool {
		if summaries[i].PassRatePct != summaries[j].PassRatePct {
			return summaries[i].PassRatePct > summaries[j].PassRatePct
		}
		if summaries[i].TotalCostUSD != summaries[j].TotalCostUSD {
			return summaries[i].TotalCostUSD < summaries[j].TotalCostUSD
		}
		return summaries[i].AvgLatencyMS < summaries[j].AvgLatencyMS
	})

	name := suite.Name
	if name == "" {
		name = "llmspar-suite"
	}

	return &Report{
		SuiteName:   name,
		Baseline:    baseline,
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Models:      summaries,
		Cases:       suite.Cases,
		Results:     results,
	}, nil
}

func executeCell(parentCtx context.Context, client *http.Client, timeout time.Duration, c PromptCase, m ModelConfig) CellResult {
	res := CellResult{
		CaseID:    c.ID,
		CaseName:  c.Name,
		ModelName: m.Name,
	}
	ctx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()

	var msgs []map[string]string
	sys := c.System
	if sys == "" {
		sys = m.System
	}
	if sys != "" {
		msgs = append(msgs, map[string]string{"role": "system", "content": sys})
	}
	msgs = append(msgs, map[string]string{"role": "user", "content": c.Prompt})

	reqBody := map[string]any{
		"model":    m.Model,
		"messages": msgs,
		"stream":   m.Stream,
	}
	if m.Temperature > 0 {
		reqBody["temperature"] = m.Temperature
	}
	if m.MaxTokens > 0 {
		reqBody["max_tokens"] = m.MaxTokens
	}
	payload, _ := json.Marshal(reqBody)

	endpoint := strings.TrimRight(m.BaseURL, "/")
	if !strings.HasSuffix(endpoint, "/chat/completions") {
		endpoint += "/chat/completions"
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		res.Error = err.Error()
		res.Failures = []string{"request build error: " + err.Error()}
		return res
	}
	req.Header.Set("Content-Type", "application/json")
	apiKey := m.APIKey
	if apiKey == "" && m.APIKeyEnv != "" {
		apiKey = os.Getenv(m.APIKeyEnv)
	}
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		res.Error = err.Error()
		res.LatencyMS = round1(float64(time.Since(start).Microseconds()) / 1000.0)
		res.Failures = []string{"http error: " + err.Error()}
		return res
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		res.Error = fmt.Sprintf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
		res.LatencyMS = round1(float64(time.Since(start).Microseconds()) / 1000.0)
		res.Failures = []string{res.Error}
		return res
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if m.Stream || strings.Contains(ct, "text/event-stream") {
		text, ttft, pTok, oTok, err := readSSEStream(resp.Body, start)
		total := time.Since(start)
		if err != nil {
			res.Error = err.Error()
			res.Failures = []string{"stream error: " + err.Error()}
			return res
		}
		res.Output = text
		res.TTFTMS = round1(float64(ttft.Microseconds()) / 1000.0)
		res.LatencyMS = round1(float64(total.Microseconds()) / 1000.0)
		res.PromptTokens = pTok
		res.OutputTokens = oTok
	} else {
		body, err := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
		total := time.Since(start)
		if err != nil {
			res.Error = err.Error()
			res.Failures = []string{"read error: " + err.Error()}
			return res
		}
		text, pTok, oTok, err := parseJSONCompletion(body)
		if err != nil {
			res.Error = err.Error()
			res.Failures = []string{"parse error: " + err.Error()}
			return res
		}
		res.Output = text
		res.LatencyMS = round1(float64(total.Microseconds()) / 1000.0)
		res.TTFTMS = res.LatencyMS
		res.PromptTokens = pTok
		res.OutputTokens = oTok
	}

	if res.PromptTokens == 0 {
		res.PromptTokens = estimateTokens(sys + " " + c.Prompt)
	}
	if res.OutputTokens == 0 {
		res.OutputTokens = estimateTokens(res.Output)
	}
	if res.LatencyMS > 0 {
		res.TokensPerSec = round1(float64(res.OutputTokens) / (res.LatencyMS / 1000.0))
	}
	res.CostUSD = round6(float64(res.PromptTokens)/1_000_000.0*m.InputPer1M + float64(res.OutputTokens)/1_000_000.0*m.OutputPer1M)

	res.Failures = gradeOutput(c, res.Output, res.OutputTokens)
	res.Passed = len(res.Failures) == 0
	return res
}

func readSSEStream(r io.Reader, start time.Time) (text string, ttft time.Duration, promptTok, outTok int, err error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	var out strings.Builder
	gotFirst := false

	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			break
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
			Usage *struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
			} `json:"usage"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}
		if chunk.Usage != nil {
			if chunk.Usage.PromptTokens > 0 {
				promptTok = chunk.Usage.PromptTokens
			}
			if chunk.Usage.CompletionTokens > 0 {
				outTok = chunk.Usage.CompletionTokens
			}
		}
		for _, ch := range chunk.Choices {
			if ch.Delta.Content != "" {
				if !gotFirst {
					ttft = time.Since(start)
					gotFirst = true
				}
				out.WriteString(ch.Delta.Content)
			}
		}
	}
	if err := sc.Err(); err != nil {
		return "", 0, 0, 0, err
	}
	if !gotFirst {
		ttft = time.Since(start)
	}
	return out.String(), ttft, promptTok, outTok, nil
}

func parseJSONCompletion(body []byte) (text string, promptTok, outTok int, err error) {
	var resp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", 0, 0, err
	}
	if len(resp.Choices) == 0 {
		return "", 0, 0, fmt.Errorf("response contained 0 choices")
	}
	return resp.Choices[0].Message.Content, resp.Usage.PromptTokens, resp.Usage.CompletionTokens, nil
}

func gradeOutput(c PromptCase, output string, outTokens int) []string {
	var fails []string
	lower := strings.ToLower(output)
	for _, needle := range c.MustContain {
		if !strings.Contains(lower, strings.ToLower(needle)) {
			fails = append(fails, fmt.Sprintf("missing required substring %q", needle))
		}
	}
	for _, forbidden := range c.MustNotContain {
		if strings.Contains(lower, strings.ToLower(forbidden)) {
			fails = append(fails, fmt.Sprintf("matched forbidden substring %q", forbidden))
		}
	}
	if c.Regex != "" {
		re := regexp.MustCompile(c.Regex)
		if !re.MatchString(output) {
			fails = append(fails, fmt.Sprintf("output did not match regex /%s/", c.Regex))
		}
	}
	if c.ValidJSON {
		trimmed := strings.TrimSpace(output)
		if !json.Valid([]byte(trimmed)) {
			fails = append(fails, "output is not valid raw JSON")
		}
	}
	if c.MaxTokens > 0 && outTokens > c.MaxTokens {
		fails = append(fails, fmt.Sprintf("output tokens %d exceeded max_tokens %d", outTokens, c.MaxTokens))
	}
	return fails
}

func tokenJaccard(a, b string) float64 {
	sa := tokenize(a)
	sb := tokenize(b)
	if len(sa) == 0 && len(sb) == 0 {
		return 1.0
	}
	if len(sa) == 0 || len(sb) == 0 {
		return 0.0
	}
	inter := 0
	for k := range sa {
		if _, ok := sb[k]; ok {
			inter++
		}
	}
	union := len(sa) + len(sb) - inter
	return float64(inter) / float64(union)
}

func tokenize(s string) map[string]struct{} {
	out := make(map[string]struct{})
	var cur strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur.WriteRune(r)
		} else if cur.Len() > 0 {
			out[cur.String()] = struct{}{}
			cur.Reset()
		}
	}
	if cur.Len() > 0 {
		out[cur.String()] = struct{}{}
	}
	return out
}

func firstDiffSummary(base, cand string) string {
	bl := strings.Split(strings.TrimSpace(base), "\n")
	cl := strings.Split(strings.TrimSpace(cand), "\n")
	maxL := len(bl)
	if len(cl) > maxL {
		maxL = len(cl)
	}
	for i := 0; i < maxL; i++ {
		var a, b string
		if i < len(bl) {
			a = strings.TrimSpace(bl[i])
		}
		if i < len(cl) {
			b = strings.TrimSpace(cl[i])
		}
		if a != b {
			return fmt.Sprintf("L%d: -%q +%q", i+1, clip(a, 36), clip(b, 36))
		}
	}
	return "exact match"
}

func estimateTokens(s string) int {
	if s == "" {
		return 0
	}
	n := int(math.Ceil(float64(len(s)) / 3.8))
	if n < 1 {
		return 1
	}
	return n
}

func clip(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max-3] + "..."
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }
func round6(v float64) float64 { return math.Round(v*1_000_000) / 1_000_000 }
