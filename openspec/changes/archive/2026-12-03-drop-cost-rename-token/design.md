## Context

### cost 的数据流

```
Claude Code OTel export
  └─ claude_code.cost.usage (metric)
       └─ collector: 入库（存**全部** metric，只裁 labels 不裁 metric 名）
            └─ telemetry.db 的 metrics 表
                 ├─ stats 明细 SQL: SUM(CASE WHEN name='claude_code.cost.usage') → SessionStats.CostUSD
                 ├─ stats 桶 SQL:   同上 → BucketRow.CostUSD
                 ├─ web API:        apiTotals / apiSession / apiBucket / apiShare 的 cost_usd
                 └─ CLI:            ccl stats 的 COST_USD 列
```

**关键事实**：cost 的折算依据在 Claude Code 那边（按官方定价），而用的都是第三方模型 —— 数字对不上真实账单。

### "token" 的四种含义（改词元时的雷区）

```
usage.js   '总 token' / '输入 token' / 'token 占比'   ← 要改（LLM 词元计数）
statscmd.go  "token / cost 聚合"                      ← 要改（LLM 词元计数）
README      "token / cost"                            ← 要改（LLM 词元计数，逐条看语境）

web-token 文件名 / ccl web --rotate / session cookie / ?token=   ← 不能改（访问凭据）
provider-quota 的 /v1/token_plan/remains、/api/usage/token/    ← 不能改（厂商 URL 路径）
bearer token、aliyun-token 模板名                                ← 不能改
highlight.js 的 tokenize()、jsonc.js 的 "Unexpected token"     ← 不能改（语法词法单元）
```

## Goals / Non-Goals

**Goals:**

- **G1** 看板与 CLI **不再显示任何 cost 数字**（不显示 ≠ 展示错的）。
- **G2** cost 不进 API 输出（`cost_usd` / `cost_share` 字段消失）。
- **G3** 用户可见中文文案里的 "token" → **"词元"**。
- **G4** 采集层**不动**（不迁 schema、不改存储热路径）。
- **G5** spec 把"没有 cost"写进契约（不是"忘了显示"，是"明确不显示"）。

**Non-Goals:**

- **NG1** 不清理 `telemetry.db` 里存量的 cost metric 行（collector 不动 → 新数据照旧写进来；清了也很快会被写回来）。想回收空间跑 `ccl serve --compact`。
- **NG2** 不改 JSON 字段名的**其它**部分（`input_tokens` / `total_tokens` 保持不变 —— 它们是对外契约，改了是另一场 breaking）。
- **NG3** 不改 Go 标识符（`InputTokens` / `TotalTokens` / `CostUSD`）—— 内部命名，改了是巨大 diff 无收益。
- **NG4** 不改 spec 里的英文 "token"（英文契约里 token 是标准词，且 spec 大量 token 指的是访问 token / 额度）。
- **NG5** 不动 `ccl quota`（额度是**真实**的厂商数据，与 cost 不是一回事）。

## Decisions

### D1 —— cost 删到 **API 层**，采集层不动

| 层 | 做法 | 理由 |
|---|---|---|
| 采集 | **不动** | 改采集要动 `WriteMetric` 热路径 + `user_version` 迁移 + 存量行处理；收益接近零（cost 行很小，且留着将来支持官方模型还能用） |
| 聚合 | 删字段 + 删 SQL | 便宜，且是"不算就不可能算错"的保证 |
| API | 删字段 | JSON 里没有 = 消费方不可能误用 |
| 前端 / CLI | 删展示 | 用户看不到 |

**为什么不"只删前端"**：那样 JSON 里还留着 `cost_usd`，自己的脚本还会读到那个不准的数字 —— 半吊子。

**为什么不"删到采集"**：见上。

### D2 —— "词元"只改**用户可见中文文案**

改的：web UI 的 8 处中文标签、CLI 帮助文案、README / docs 里的中文表述。

不改的（且**必须不改**）：JSON 字段名、Go 标识符、spec 英文、访问 token、额度 URL、语法 tokenize。

**为什么 JSON 字段名不改**：`input_tokens` 已经被 `ccl stats --json` 的消费方用着（这是本次唯一主动接受的 breaking —— `cost_usd` 消失）；把 `input_tokens` 也改成 `input_词元`?? 那不是 JSON 能表达的形态，中文 key 在 JSON 里能用但会让所有消费方（jq 脚本、别的语言）别扭。

**为什么 spec 英文不改**：spec 是契约文档，英文里 token 就是 token；而且 spec 里大量 token 指的是访问 token / 额度单位。

### D3 —— CLI 桶表列名 `TOTAL_TOKENS` → `TOTAL`

桶表列：`BUCKET | SESSIONS | IN | OUT | CACHE_CRE | CACHE_READ | TOTAL`。

理由：同一张表里的 `IN` / `OUT` / `CACHE_CRE` / `CACHE_READ` 全是词元计数（缩写里本来就没有 "TOKEN"），`TOTAL` 与它们同族；而 `TOTAL_TOKENS` 是唯一带 "TOKENS" 字样的列 —— 既然对外说法统一成"词元"，列名不该再出现英文 token。

**风险**：`TOTAL` 单独看可能与 `SESSIONS` 混淆（"总数？"）—— 靠列的位置与同族缩写消解。这是**用户可见的表格契约变化**，写进 spec 与 CHANGELOG。

### D4 —— 趋势图回到**单轴堆叠柱**

删掉 cost 就没有第二个量纲 → 折线、右轴、右轴标题、图例的 cost 项、`drawRightAxis`、`COST_COLOR`、折线的 halo 与 z 序逻辑全部消失。

**这不是倒退**：双 y 轴是图表的"第一大反模式"（两个刻度的相对位置是任意的 → 读者会以为线与柱有对应关系）。上一个 change（`usage-trend-combo-exact-filter`）为它写了右轴标注 + 墨色 + 表面 halo 三重缓解，CHANGELOG 里还专门记了一条 Compatibility。**现在整个问题不存在了** —— 不用压，直接没有。

`PAD.r` 从 66 回到 14（右轴的留白不需要了），`PLOT_H` 保持 230（单轴时柱更高更好读）。

### D5 —— 命中区改成**整条 band**（整列可悬停）

折线没了之后，柱子的命中区从"柱子自身的高度（最小 12px）"改成"**整条 band 的全高**"：

- 单轴柱图里，一列 = 一个时间桶，指针落在列的哪一格都该给出这个桶的读数
- 顺带解决"值很小 → 柱很矮 → 点不着"（以前要 12px 最小高度兜底）

tooltip 内容不变：输入 / 输出 / 缓存写入 / 缓存读取 / 总词元 / 会话数（**一次给全** —— dataviz 的 "One tooltip, every series"）。

## Risks / Trade-offs

- **[JSON breaking]** → 有意接受（`cost_usd` 是较新加的字段，消费方只有自己的脚本），CHANGELOG 的 Compatibility 段写明。
- **["总 cost" 这类信息彻底没有了]** → 有意：那个数字本来就不准。要看真实账单得去 provider 那边（`ccl quota` 给的是**额度**，不是账单 —— 两者不是一回事）。
- **[CLI 桶表 `TOTAL` 列名可能被误读为"总会话数"]** → 靠列序与同族缩写消解；CHANGELOG 写明。
- **[存量 cost metric 行继续占空间]** → 极小；`ccl serve --compact` 可回收。
- **[spec 里"没有 cost"要写清楚]** → 否则下一个 change 可能又把它加回来（"怎么没有成本列"）。三份 spec 的 requirement 里显式写"不展示 cost"及理由。

## Migration Plan

无数据迁移、无 schema 变更。回滚 = revert。

**兼容**：JSON 少字段（breaking，已在 CHANGELOG 记）；CLI 表格少列 + 列名变；看板少一张卡 / 一条折线 / 一根轴 / 一列。

## Open Questions

（无 —— 四个决策点已由用户确认：① 删到 API 层、collector 不动；② 接受 JSON breaking；③ `TOTAL_TOKENS` → `TOTAL`；④ spec 英文不动。）
