package spar

import (
	"encoding/json"
	"fmt"
	"html"
	"strings"
)

// FormatTable renders a terminal leaderboard and per-case verdict matrix.
func FormatTable(r *Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "llmspar — Multi-Model Concurrent Prompt Arena & Diff Report\n")
	fmt.Fprintf(&b, "===========================================================\n")
	fmt.Fprintf(&b, "Suite    : %s (%d models x %d cases)\n", r.SuiteName, len(r.Models), len(r.Cases))
	fmt.Fprintf(&b, "Baseline : %s\n\n", r.Baseline)

	b.WriteString("Model Leaderboard\n")
	b.WriteString("-----------------------------------------------------------\n")
	fmt.Fprintf(&b, "  %-16s  %9s  %9s  %9s  %8s  %8s  %10s\n",
		"MODEL", "PASS RATE", "AVG TTFT", "AVG LAT", "TOK/S", "BASE SIM", "TOTAL COST")
	for _, m := range r.Models {
		tag := m.ModelName
		if m.IsBaseline {
			tag += "*"
		}
		fmt.Fprintf(&b, "  %-16s  %4d/%-4d  %7.1fms  %7.1fms  %8.1f  %7.1f%%  $%.6f\n",
			clip(tag, 16), m.Passed, m.Total, m.AvgTTFTMS, m.AvgLatencyMS, m.AvgTokPerSec, m.AvgBaselineSim, m.TotalCostUSD)
	}

	b.WriteString("\nPer-Case Verdict Matrix\n")
	b.WriteString("-----------------------------------------------------------\n")
	byCase := make(map[string][]CellResult)
	for _, cell := range r.Results {
		byCase[cell.CaseID] = append(byCase[cell.CaseID], cell)
	}
	for _, c := range r.Cases {
		fmt.Fprintf(&b, "\n[%s] %s\n", c.ID, c.Name)
		for _, cell := range byCase[c.ID] {
			status := "PASS"
			if !cell.Passed {
				status = "FAIL"
			}
			fmt.Fprintf(&b, "  %-16s  %-4s  ttft=%5.1fms  lat=%5.1fms  sim=%5.1f%%  $%.6f",
				clip(cell.ModelName, 16), status, cell.TTFTMS, cell.LatencyMS, cell.BaselineSimPct, cell.CostUSD)
			if len(cell.Failures) > 0 {
				fmt.Fprintf(&b, "  (%s)", strings.Join(cell.Failures, "; "))
			}
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// FormatMarkdown renders a GitHub PR comparison table.
func FormatMarkdown(r *Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## llmspar Model Comparison — `%s`\n\n", r.SuiteName)
	fmt.Fprintf(&b, "Baseline model: `%s`\n\n", r.Baseline)
	b.WriteString("| Model | Pass Rate | Avg TTFT | Avg Latency | Throughput | Baseline Sim | Total Cost |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---:|\n")
	for _, m := range r.Models {
		name := m.ModelName
		if m.IsBaseline {
			name += " (baseline)"
		}
		fmt.Fprintf(&b, "| `%s` | **%d/%d (%.1f%%)** | %.1fms | %.1fms | %.1f tok/s | %.1f%% | \\$%.6f |\n",
			name, m.Passed, m.Total, m.PassRatePct, m.AvgTTFTMS, m.AvgLatencyMS, m.AvgTokPerSec, m.AvgBaselineSim, m.TotalCostUSD)
	}
	b.WriteString("\n### Per-Case Verdicts\n\n")
	b.WriteString("| Case | Model | Verdict | TTFT | Latency | Sim | Notes |\n|---|---|---|---:|---:|---:|---|\n")
	for _, cell := range r.Results {
		verdict := "PASS"
		notes := "ok"
		if !cell.Passed {
			verdict = "**FAIL**"
			notes = strings.Join(cell.Failures, "; ")
		} else if cell.DiffPreviewLine != "" && cell.DiffPreviewLine != "exact match" {
			notes = cell.DiffPreviewLine
		}
		fmt.Fprintf(&b, "| `%s` | `%s` | %s | %.1fms | %.1fms | %.1f%% | %s |\n",
			cell.CaseID, cell.ModelName, verdict, cell.TTFTMS, cell.LatencyMS, cell.BaselineSimPct, strings.ReplaceAll(notes, "|", "\\|"))
	}
	return b.String()
}

// FormatJSON renders indented JSON.
func FormatJSON(r *Report) ([]byte, error) {
	return json.MarshalIndent(r, "", "  ")
}

// FormatHTML renders a zero-CDN interactive side-by-side comparison & Blind Arena HTML report.
func FormatHTML(r *Report) string {
	var lbRows strings.Builder
	for _, m := range r.Models {
		fmt.Fprintf(&lbRows, `<tr><td><strong>%s</strong></td><td class="num">%d/%d (%.1f%%)</td><td class="num">%.1fms</td><td class="num">%.1fms</td><td class="num">%.1f tok/s</td><td class="num">%.1f%%</td><td class="num">$%.6f</td></tr>`,
			html.EscapeString(m.ModelName), m.Passed, m.Total, m.PassRatePct, m.AvgTTFTMS, m.AvgLatencyMS, m.AvgTokPerSec, m.AvgBaselineSim, m.TotalCostUSD)
	}

	byCase := make(map[string][]CellResult)
	for _, cell := range r.Results {
		byCase[cell.CaseID] = append(byCase[cell.CaseID], cell)
	}

	var caseBlocks strings.Builder
	for _, c := range r.Cases {
		fmt.Fprintf(&caseBlocks, `<div class="case"><h3>[%s] %s</h3><div class="prompt">%s</div><div class="grid">`,
			html.EscapeString(c.ID), html.EscapeString(c.Name), html.EscapeString(c.Prompt))
		for idx, cell := range byCase[c.ID] {
			alias := fmt.Sprintf("Contender %c", 'A'+idx)
			cls := "pass"
			badge := "PASS"
			if !cell.Passed {
				cls = "fail"
				badge = "FAIL"
			}
			failHTML := ""
			if len(cell.Failures) > 0 {
				failHTML = `<div class="errs">` + html.EscapeString(strings.Join(cell.Failures, " | ")) + `</div>`
			}
			fmt.Fprintf(&caseBlocks,
				`<div class="card"><div class="head"><span class="mname" data-real="%s" data-blind="%s">%s</span><span class="pill %s">%s</span></div><div class="meta">TTFT %.1fms · Total %.1fms · %.1f tok/s · Sim %.1f%% · $%.6f</div>%s<pre>%s</pre><button class="vote" data-case="%s" data-model="%s" onclick="vote(this)">Vote Best Output</button></div>`,
				html.EscapeString(cell.ModelName),
				html.EscapeString(alias),
				html.EscapeString(cell.ModelName),
				cls, badge,
				cell.TTFTMS, cell.LatencyMS, cell.TokensPerSec, cell.BaselineSimPct, cell.CostUSD,
				failHTML,
				html.EscapeString(cell.Output),
				html.EscapeString(c.ID),
				html.EscapeString(cell.ModelName),
			)
		}
		caseBlocks.WriteString(`</div></div>`)
	}

	return fmt.Sprintf(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>llmspar — %s</title>
<style>
body{margin:0;padding:24px;background:#0b1120;color:#e2e8f0;font-family:system-ui,-apple-system,sans-serif}
.wrap{max-width:1280px;margin:0 auto}
.top{display:flex;justify-content:space-between;align-items:center;flex-wrap:wrap;gap:12px;margin-bottom:18px}
button{background:#2563eb;color:#fff;border:0;border-radius:8px;padding:8px 14px;cursor:pointer;font-weight:600}
button.alt{background:#334155}
button.voted{background:#16a34a}
table{width:100%%;border-collapse:collapse;background:#111827;border-radius:10px;overflow:hidden;margin-bottom:22px;font-size:13px}
th,td{padding:10px 12px;border-bottom:1px solid #1f2937;text-align:left}
th{color:#94a3b8}
.num{text-align:right;font-family:monospace}
.case{background:#111827;border:1px solid #1f2937;border-radius:10px;padding:16px;margin-bottom:18px}
.prompt{background:#0f172a;padding:10px 12px;border-radius:6px;color:#cbd5e1;font-family:monospace;font-size:13px;margin-bottom:12px}
.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(300px,1fr));gap:12px}
.card{background:#0f172a;border:1px solid #334155;border-radius:8px;padding:12px;display:flex;flex-direction:column}
.head{display:flex;justify-content:space-between;align-items:center;font-weight:700;margin-bottom:6px}
.meta{font-size:12px;color:#94a3b8;margin-bottom:8px;font-family:monospace}
.pill{padding:2px 8px;border-radius:999px;font-size:11px}
.pass{background:#14532d;color:#bbf7d0}.fail{background:#7f1d1d;color:#fecaca}
.errs{background:#450a0a;color:#fca5a5;padding:6px 8px;border-radius:6px;font-size:12px;margin-bottom:8px}
pre{white-space:pre-wrap;word-break:break-word;background:#020617;padding:10px;border-radius:6px;font-size:12px;flex:1;margin:0 0 10px}
#tally{color:#86efac;font-family:monospace;font-size:13px}
</style>
</head>
<body>
<div class="wrap">
  <div class="top">
    <div><h1 style="margin:0">llmspar — %s</h1><div style="color:#94a3b8;font-size:13px">Baseline: %s · Generated %s</div></div>
    <div style="display:flex;gap:8px;align-items:center">
      <button id="blindBtn" class="alt" onclick="toggleBlind()">Enable Blind Arena Mode</button>
      <span id="tally"></span>
    </div>
  </div>
  <table id="lb"><thead><tr><th>Model</th><th class="num">Pass Rate</th><th class="num">Avg TTFT</th><th class="num">Avg Latency</th><th class="num">Tok/s</th><th class="num">Baseline Sim</th><th class="num">Total Cost</th></tr></thead><tbody>%s</tbody></table>
  %s
</div>
<script>
var blind=false, votes={};
function toggleBlind(){
  blind=!blind;
  document.getElementById('lb').style.display=blind?'none':'';
  document.getElementById('blindBtn').textContent=blind?'Reveal Models & Leaderboard':'Enable Blind Arena Mode';
  document.querySelectorAll('.mname').forEach(function(el){el.textContent=blind?el.dataset.blind:el.dataset.real;});
  renderTally();
}
function vote(btn){
  var c=btn.dataset.case, m=btn.dataset.model;
  votes[c]=m;
  document.querySelectorAll('button.vote[data-case="'+c+'"]').forEach(function(b){b.classList.remove('voted');b.textContent='Vote Best Output';});
  btn.classList.add('voted');btn.textContent='Voted Winner';
  renderTally();
}
function renderTally(){
  var counts={};
  Object.keys(votes).forEach(function(c){var m=votes[c];counts[m]=(counts[m]||0)+1;});
  if(blind){document.getElementById('tally').textContent='Blind votes cast: '+Object.keys(votes).length;return;}
  var parts=Object.keys(counts).map(function(m){return m+': '+counts[m];});
  document.getElementById('tally').textContent=parts.length?'Human votes -> '+parts.join(' | '):'';
}
</script>
</body>
</html>`,
		html.EscapeString(r.SuiteName),
		html.EscapeString(r.SuiteName),
		html.EscapeString(r.Baseline),
		html.EscapeString(r.GeneratedAt),
		lbRows.String(),
		caseBlocks.String(),
	)
}
