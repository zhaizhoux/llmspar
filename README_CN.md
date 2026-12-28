# llmspar

> **一条命令并发对比多个大模型的真实提示词表现：实测 SSE 首字延迟（TTFT）、吞吐（tok/s）、成本、确定性断言、基线相似度，并内置零 CDN 盲测 Arena HTML 界面。**

在将生产任务从昂贵的旗舰模型切换到低成本模型或本地 Ollama / vLLM 前，开发者往往要临时拼凑脚本测试延迟、JSON 合法性与输出偏差。**`llmspar`** 是纯 Go 1.22+ 零外部依赖 CLI，可并发压测任意 OpenAI 兼容接口（支持流式 SSE 与普通 JSON），一键输出终端排行榜、GitHub PR Markdown 对比表、JSON 报告以及支持**隐藏模型名投票的盲测 HTML 页面**。

## 核心特性

- **零外部依赖 & 离线 Demo**：单文件二进制，内置 3 模型流式 SSE 离线演示（`llmspar demo`）。
- **并发 SSE / JSON 实测**：精确采集 TTFT、总耗时、tok/s、估算成本与基线模型 Jaccard 相似度。
- **确定性断言门禁**：内置 `valid_json`、`must_contain`、`must_not_contain`、`regex`、`max_tokens` 与 `--fail-below` CI 退出码门禁。
- **零 CDN 盲测 Arena HTML**：一键切换 Blind Mode（隐藏模型名称为 Contender A/B/C），团队投票后再一键揭晓各模型胜率。

## 快速开始

```bash
go install github.com/zhaizhoux/llmspar/cmd/llmspar@latest

# 运行 100% 离线 3 模型 SSE 演示
llmspar demo

# 导出交互式盲测 Arena HTML
llmspar demo --format html --out arena.html

# 使用自定义模型与用例文件运行并启用 CI 门禁
llmspar run --config spar.json --format md --fail-below 95
```

## 开源协议

MIT License — 详见 [LICENSE](LICENSE)。
