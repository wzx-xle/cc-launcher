## Why

web 控制台的「用量趋势」不跟随搜索条件变化 —— **只随时间区间变化**。用户筛了 provider / project / model，表格跟着变了，趋势图纹丝不动。

查出来的根因不在前端：前端**确实**把 `project` / `provider` 发给了后端（`usage.js` 的 `buildQuery`），后端 API 层**也确实**把它们收进了 `Query`。问题出在**第三条路径**：

统计查询有**两条独立的 SQL 路径**：

| 路径 | SQL | 筛选条件 |
|---|---|---|
| 明细（表格、totals、占比） | `buildSessionStatsSQL` | ✅ project / model / provider 全部进 WHERE |
| 桶（趋势图、`ccl stats --day N`） | `QueryBucketSummary` | ❌ **只有时间条件** |

`QueryStats` 调用桶查询时把整个 `q` 丢掉了，只传了 `dbPath / kind / sinceMs / clock` —— 于是桶永远按"全量"算。

**spec 其实已经要求了**（`web-usage-stats`：「MUST return the usage aggregates for the requested window **and filters**」），但三个过滤场景**只断言了 `sessions` 与 `totals`，没有一个断言 `buckets`** —— 与会话接口那次漏账同一种病：**断言只查"该有的有"，漏查"该跟着变的有"**。于是既没被 spec 覆盖，也没被测试抓住。

## What Changes

- **桶查询跟随筛选条件**：project / model / provider 三个子串过滤进桶的两条 SQL（sessions count 与 tokens/cost sum），语义与明细路径**逐字一致**。
- **过滤条件抽成一份共用实现**（`Filter` 类型 + `filterClause`）：明细与桶走同一个函数 —— 两条 SQL 各写一遍过滤条件，早晚分叉（这次分叉就是这么来的）。
- **spec 把漏账补成契约**：三个过滤场景加上"桶也反映该筛选"的断言；`time-buckets` 补一条 `--day N` 与筛选条件同用时的行为。
- `ccl stats --day N --provider X` 同样恢复过滤（同一个 bug 的第二个表现）。

不涉及 breaking change：响应结构不变，只是 `buckets` 的内容开始跟随筛选（这本来就是 spec 要求的）。

## Capabilities

### New Capabilities
（无）

### Modified Capabilities
- `web-usage-stats`：改写 "the dashboard exposes a JSON stats endpoint" —— 三个过滤场景补上 `buckets` 的断言（原来只断言 `sessions` 与 `totals`）
- `time-buckets`：改写 "ccl stats --day N prints a time-bucket aggregate table" —— 补上桶表与 `--provider` / `--project` / `--model` 同用时的过滤语义与场景

## Impact

- 代码：`internal/stats/query.go`（新增 `Filter` 类型 + `filterClause`，明细路径改用它）、`internal/stats/bucket.go`（四个函数加过滤参数，两条 SQL 加 WHERE）
- 数据：无（只读查询，不改库）
- 外部行为：`GET /api/stats` 的 `buckets` 内容开始跟随筛选；`ccl stats --day N` 的桶表同理
- 已知遗留（不在本次范围）：桶的 sessions 数按 `s.started_at` 归集、明细按 `m.captured_at` → **跨窗口边界的长会话**会让两者差 1（实测本机 11 vs 10）
