## Why

会话行上的模型名会被**后续不带 model 属性的遥测 batch 抹成空**，而空模型在看板里显示成"未知"。

实测（`~/.cc-launcher/telemetry.db`，145 个 session）：

- **70 个 session 的 `model` 是空的**，其中 **14 个是被抹掉的** —— 它们的 metrics 里有 5 ~ 1602 条带 `model` 标签的 `token.usage`，真实模型（如 `MiniMax-M3.1-Flash[1m]`）查得到，只是没写回 session 行
- 另 **56 个是本来就未知**（只有 `claude_code.session.count` 一条 metric，它本身不带 model；0 词元）—— 那部分"未知"是诚实的

**影响不止明细表上的两个字**：

- **按模型聚合的桶里有个空桶，占了近 30 天全部词元的 10.9%**（1.77 亿 / 16.27 亿）→ 占比图、趋势分解、`ccl stats` 的模型分组全都不对
- **`--model` 精确筛选筛不到这些 session**（`s.model = ?` 匹配不到空串）→ `ccl stats --model` 同样漏
- 会话明细的「模型」列显示"未知"（近 7 天 13 行里 2 行，但这两行带着 8365 万词元）

根因是 `internal/collector/store.go` 的 sessions upsert 里，**`model` 是唯一没有"空值不覆盖"保护的列**：

```sql
provider = CASE WHEN excluded.provider <> '' THEN excluded.provider ELSE sessions.provider END,
cwd      = CASE WHEN excluded.cwd      <> '' THEN excluded.cwd      ELSE sessions.cwd      END,
model    = excluded.model,        -- ← 无条件覆盖
```

Claude Code 上报的 metric 分两类：带 model 的（`token.usage` / `cost.usage` / `lines_of_code.count`）与**不带 model 的**（`active_time.total` / `code_edit_tool.decision` / `commit.count` / `session.count`）。后者在会话进行中持续上报、时间上更晚，upsert 时就把已知模型名覆盖成空了。

同一个洞之所以能一直存在：`launchctx_test.go` 的 `TestStore_EmptyDoesNotOverwrite` 断言了"空值不覆盖非空"，但**只查 provider / endpoint / cwd，唯独没断言 model** —— 契约测试在，却漏了这一列。

## What Changes

- **sessions upsert 的 `model` 列加"空值不覆盖"保护**，与 `provider` / `provider_endpoint` / `cwd` 逐字对齐（`model = CASE WHEN excluded.model <> '' THEN excluded.model ELSE sessions.model END`）
- **新增 model 回填**：从该 session 自己的 metrics 里取最近一条带 `model` 标签的 metric，解析出模型名写回空模型行；**并进 `ccl serve --backfill`**（与既有的 cwd 回填同一次执行，输出分别报告两个计数），幂等、不改 schema
- **补测试**：`TestStore_EmptyDoesNotOverwrite` 增加 `model` 断言；新增"后续带 model 的 batch 能更新模型名""回填只补空行、保留已知值、幂等"等用例
- **spec 变更**：`telemetry-storage` 新增两条 requirement（模型名持久化 / 模型名回填）；`daemon-lifecycle` 的 "ccl serve --backfill runs the historical cwd backfill" 改写为同时包含模型回填
- **不影响**：已经写入的脏数据由回填补上（本次不自动跑，回填是显式命令）；**本来就没有模型信息的 session 仍然是"未知"**（0 词元，无从知道）

## Capabilities

### New Capabilities

（无）

### Modified Capabilities

- `telemetry-storage`: 新增两条 requirement —— "the model observed in the metrics is persisted on the session row"（含"后续 batch 不抹掉已知模型名"）与 "session rows are repaired with the model observed in their metrics"（回填契约）
- `daemon-lifecycle`: 改写 "ccl serve --backfill runs the historical cwd backfill" —— 该命令现在同时回填 cwd 与 model

## Impact

**采集层（`internal/collector/`）**
- `store.go`：sessions upsert 的 `model` 列加 CASE 保护；新增 `BackfillModelsInFile` / `backfillModelsDB`（照抄 `BackfillCwdInFile` / `backfillCwdDB` 的形状）
- `launchctx_test.go`：`TestStore_EmptyDoesNotOverwrite` 增加 `model` 断言；新增回填用例

**CLI（`cmd/cc-launcher/`）**
- `serve.go`：`--backfill` 的 help 文案与输出改为"cwd + model 两项回填"，分别报告计数

**查询层（`internal/stats/`、`internal/web/`）**
- **不改**：查询照旧读 `sessions.model`；修好写入层后桶与明细自然恢复

**spec**
- `openspec/specs/telemetry-storage/spec.md`：新增 2 条 requirement
- `openspec/specs/daemon-lifecycle/spec.md`：改写 1 条 requirement

**文档**
- `CHANGELOG.md` 的 `[Unreleased]` 段补记（与代码同一个 commit）
