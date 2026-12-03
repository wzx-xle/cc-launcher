## Why

### 一、cost 的数字是错的，不该展示

ccl 记的 cost 来自 Claude Code 上报的 `claude_code.cost.usage` metric —— 那份折算是按**官方模型定价**做的。而这个仓库的主力 provider 是**第三方模型**（minimax / minimax-m3 / deepseek / 智谱 / 阿里云 …），它们的定价 Claude Code 并不掌握。

结果是：**看板上的 cost 数字与真实账单对不上**。展示一个自己知道不准的数字，比不展示更糟 —— 用户会拿它做决策（"这周花了多少"），而它既不是官方定价的结果，也不是第三方账单的结果。

本机实测的数据规模：12 个 session、522M 词元，看板上显示「总 cost $355.09」—— 这个数**没有任何依据**。

### 二、"token" 在中文界面里是英文借词

看板与 CLI 的界面文案大量出现"总 token""输入 token""token 占比"。中文技术文档里对应 LLM 计数单位的规范译法是**词元**。

⚠️ 但仓库里 "token" 有**四种**不同含义，全局替换会闯祸：

| 含义 | 例子 | 本次 |
|---|---|---|
| LLM 词元计数 | 看板的「总 token」、`input_tokens`、CLI `TOTAL_TOKENS` | ✅ **改** |
| **访问 token**（看板鉴权） | `~/.cc-launcher/web-token`、`ccl web --rotate`、session cookie、URL 的 `?token=` | ❌ 不能改 |
| **额度单位 / URL 路径** | provider-quota 的 `/v1/token_plan/remains`、`/api/usage/token/`、bearer token、`aliyun-token` 模板名 | ❌ 不能改 |
| **语法词法单元** | `highlight.js` 的 `tokenize()`、jsonc.js 的 "Unexpected token" | ❌ 不能改 |

## What Changes

- **删掉 cost**（删到 API 层）：
  - **采集层不动** —— Claude Code 发来的 metric 照收照存（`claude_code.cost.usage` 仍进 `telemetry.db`）。改采集要动存储热路径 + `user_version` 迁移，而收益接近零（cost 行很小）。
  - **聚合层不统计** —— SQL 里的 `SUM(CASE WHEN name='claude_code.cost.usage')` 去掉，`SessionStats.CostUSD` / `BucketRow.CostUSD` 字段删除。
  - **API 不返回** —— `apiTotals` / `apiSession` / `apiBucket` / `apiShare` 的 `cost_usd`、`apiShare` 的 `cost_share` 全删。
  - **前端不显示** —— KPI 的「总 cost」卡、趋势图的 cost 折线与右轴、tooltip 的 cost 行、趋势表格与明细表的 COST 列、占比图的 cost 与 cost 占比、图例的 cost 项。
  - **CLI 不显示** —— `ccl stats` 五种分组的 COST_USD 列、`--day N` 桶表的 COST_USD 列。
- **"token" → "词元"**：只改**用户可见的中文文案**（web UI 的 8 处、CLI 帮助的措辞、文档里的中文表述）。**JSON 字段名（`input_tokens`）、Go 标识符（`InputTokens`）、spec 英文文本一律不动**。
- **CLI 桶表列名 `TOTAL_TOKENS` → `TOTAL`**（列里只有词元计数，与 IN/OUT/CACHE_CRE/CACHE_READ 一族对齐）。
- **⚠️ 副作用：趋势图从"单面板双 y 轴"回到"单轴堆叠柱"** —— 没有第二个量纲了，折线和右轴一起消失。
  这**不是倒退**：双 y 轴是图表的"第一大反模式"（两个刻度的相对位置是任意的，会暗示数据里没有的关联），上一个 change 专门为它写了右轴标注 + 墨色 + 表面 halo 三重缓解。**现在整个问题不存在了。**

### JSON 契约变化（breaking）

`ccl stats --json` 与 `GET /api/stats` 的输出里**不再有** `cost_usd` 字段（`apiShare` 也不再 `cost_share`）。消费方（自己的脚本 / 第三方工具）需要同步。

## Capabilities

### New Capabilities
（无）

### Modified Capabilities
- `web-usage-stats`：改写 "the dashboard exposes a JSON stats endpoint"（`cost_usd` / `cost_share` 字段消失）、改写 "the dashboard page renders the usage overview"（KPI 卡少一张、趋势图单轴、明细表少一列、tooltip 的内容）
- `stats-query`：改写 "ccl stats prints a table of session usage"（列清单与 JSON 输出）
- `time-buckets`：改写 "ccl stats --day N prints a time-bucket aggregate table"（列清单：`COST_USD` 去掉、`TOTAL_TOKENS` → `TOTAL`）

## Impact

- **代码**：`internal/stats/{query,bucket,format}.go`、`internal/web/server.go`、`internal/web/assets/usage.js`、`cmd/cc-launcher/statscmd.go`
- **数据**：无迁移。存量的 cost metric 行**仍在库里**（collector 不动），只是不再被读
- **外部行为**：`/api/stats` 与 `ccl stats --json` 少 `cost_usd` 字段（breaking）；`ccl stats` 表格少一列；桶表少一列且 `TOTAL_TOKENS` → `TOTAL`；看板少一张 KPI 卡、趋势图少一条折线与一根右轴、表格少一列
- **文案**：web UI 与 CLI 帮助里的中文 "token" → "词元"
- **测试影响**：`internal/stats` 里断言 cost 的用例、`internal/web` 里"字段清单双向契约"的用例（多一个少一个字段都红）、e2e 里断言右轴与 cost 的用例
