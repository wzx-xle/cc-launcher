## Why

web 控制台的 `/api/stats` 在 30d / 90d 窗口下响应明显变慢：在 Windows 机器上实测 30d 需 2.3–2.5s、90d 需 4.4s，页面要等好几秒才出数。根因已定位到三处可修的结构性问题：

1. **最贵的桶聚合被跑了三遍** —— `internal/web/server.go` 依次跑 `main` / `byProject` / `byModel` 三次 `stats.QueryStats`，而 `stats.QueryStats` 在 `Since` 非零时无条件附带桶聚合；后两次查询的桶结果被直接丢弃（只用了 `.Sessions`）。
2. **桶聚合本身慢在逐行时区换算** —— `internal/stats/bucket.go` 用 `strftime(..., 'localtime')` 对**每一行** metric 做本地日/时换算；实测去掉 `localtime` 后同一条查询快 2.7 倍（Windows 上 454ms → 123ms）。
3. **占比查询重复扫库** —— project / provider / model 三份占比是三次独立全表扫描，彼此口径相同、只是 `GROUP BY` 不同。

另有一块尚未定位的开销：Windows 上按数据量比例推算只需约 0.85s，实际 2.5s，多出的约 3 倍不在上述三项之内，需要分段打点定位。

## What Changes

- **桶归集改用预计算边界**：Go 侧先算好每个本地日 / 小时的 `[start, end)` 毫秒区间，作为常量表传进 SQL 做 range join，替掉逐行 `strftime(...,'localtime')`。桶的**归属语义逐字不变**（仍是本地日历日 / 日历小时，夏令时切换日不错位）。
- **`stats.Query` 新增 `SkipBuckets`**：占比查询显式声明不需要桶聚合，不再白跑最贵的查询。CLI 路径与既有调用方零改动。
- **三份占比合并为一条 `UNION ALL` 查询**：扫库一次、三段聚合，各段 `GROUP BY` 与现在的单独查询**逐字相同** → 对外数值与行数**零变化**。
- **daemon 记录分段耗时**：每个 `/api/stats` 请求把明细查询 / 占比查询 / 桶聚合 / 会话计数四段的耗时写进 daemon 日志，用于定位 Windows 上那块未解释的开销。
- 非 BREAKING：`/api/stats` 的响应结构、字段、数值口径全部不变。

## Capabilities

### New Capabilities
（无 —— 本次不引入新能力，全部落在既有 capability 的增补与强化上）

### Modified Capabilities
- `web-usage-stats`: 新增「一个请求内的数据库查询次数有界」与「daemon 记录分段耗时」两条 requirement；`/api/stats` 的响应契约不变。
- `time-buckets`: 强化「桶按本地日历日 / 日历小时切分」这条 requirement —— 桶边界的计算方式从逐行时区换算改为预计算边界，夏令时切换日的边界必须仍与本地日历日对齐。
- `stats-query`: 新增「查询可以显式跳过桶聚合」一条 requirement（`SkipBuckets`）。

## Impact

- `internal/stats/query.go`：`Query` 新增 `SkipBuckets` 字段；桶聚合启用条件需要尊重它。
- `internal/stats/bucket.go`：桶归集 SQL 从 `strftime(...,'localtime')` 改为常量表 range join。
- `internal/stats/`：新增「多维度占比一次查询」的对外函数（web 层用）。
- `internal/web/server.go`：`handleAPIStats` 从 6 次 SQL 调用降到 3 次（明细 + 占比 + 桶）+ 1 次会话计数。
- `internal/web/`：分段耗时打点。
- 不改数据库 schema、不改 `ccl stats` CLI 的输出、不改 `/api/stats` 的响应结构。
