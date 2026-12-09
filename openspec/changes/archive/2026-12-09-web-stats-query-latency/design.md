## Context

`/api/stats` 的耗时结构（本机 Linux 实测，156 sessions / 33k metrics，30d 窗口）：

| 段 | 耗时 |
|---|---|
| detail 查询（session 粒度） | 35ms |
| 桶 tokens 查询（`queryBucketTokensSum`） | 80ms |
| 桶 sessions 计数 | 0.4ms |
| 同一条桶查询去掉 `strftime(..., 'localtime')` | 29ms |
| `/api/stats?window=30d` 端到端 | 0.35s |

Windows 机器上（373 sessions / 80,687 metrics）：30d 端到端 2.3–2.5s、90d 4.4s。按数据量比例推算应约 0.85s，**多出约 3 倍尚未定位**。

三处结构性浪费：

1. `internal/web/server.go:548-562` 跑 `main` / `byProject` / `byModel` 三次 `stats.QueryStats`；`internal/stats/query.go:339` 的启用条件（`q.Buckets != nil || !q.Since.IsZero() || !q.Until.IsZero() || q.BucketKind != ""`）在 web 路径下 `Since` 必非零 → **三次全带桶聚合**，后两次的桶结果被丢弃。
2. `internal/stats/bucket.go:291` 的 `strftime(..., 'localtime')` 对**每一行** metric 做时区换算。
3. project / provider / model 三份占比是三次独立全表扫描。

约束：

- `/api/stats` 的**响应结构与数值口径不得变化**（`web-usage-stats` spec 逐条约束了字段、筛选语义、占位符规则）。
- `ccl stats` CLI 路径的输出不得变化。
- 桶的**归属语义**不得变化：按本地日历日 / 日历小时、按 metric 的 `captured_at` 归集，sessions 计数仍按 `s.started_at` 归集（两个独立的量）。
- 库是只读打开（`mode=ro`），不能写主库；不改数据库 schema（除非实测证明必要）。

## Goals / Non-Goals

**Goals:**

- 一个 `/api/stats` 请求里的**桶聚合只跑一次**，明细查询只跑一次，占比只扫库一次。
- 桶归集不再做逐行时区换算。
- 改造前后**桶归属逐行一致**（含夏令时切换日）。
- 分段耗时可见，Windows 上那块未解释的 3 倍开销能被定位。

**Non-Goals:**

- 不改数据库 schema、不加索引（除非 range join 实测证明必需，届时单独立项）。
- 不追求"具体多少毫秒"——性能契约落在**查询次数**这个可验证的结构性约束上，而不是绑死某台机器的数字。
- 不动 `ccl stats` CLI 的输出与 JSON 形状。
- 不动 `ccl quota`、provider 相关链路。

## Decisions

### D1: 桶归集用 Go 预计算的边界做 CASE 归桶，替掉 `strftime(..., 'localtime')`

**选择**：Go 侧按桶骨架算出每个桶的 `[startMs, endMs)`（本地日/本地小时的 UTC 毫秒边界），SQL 侧用一条 CASE 表达式把每一行归桶：

```sql
CASE WHEN m.captured_at >= ? AND m.captured_at < ? THEN ? ... ELSE NULL END AS bucket
```

**理由**：`localtime` 的成本在**每行**上，而且**强平台相关** —— Linux 上本地时区换算便宜，Windows 上同一份代码实测 454ms 里约 400ms 是它。改成预计算区间后，归桶不再逐行做时区换算，**两个平台的耗时口径一致**。

**四种归集写法的实测对比**（本机真实库快照，31 个桶，窗口内约 12k 行 metric）：

| 写法 | 耗时 |
|---|---|
| 每桶一条 SQL（31 次查询） | 240ms |
| JOIN 常量表做 range join | 116ms |
| 旧 `strftime(..., 'localtime')` | 78ms |
| **CASE + 预计算区间** | **71ms** |

range join 与每桶一条 SQL 都要让**每一行**跟**每个桶**比一遍（行数 × 桶数），CASE 是同样量级的比较但没有 join 的开销。

**备选与否决理由**：

- *把 46k 行 metric 拉回 Go 侧归桶*：要传 4 类 token × 46k 行，序列化开销大，且绕开了 SQL 聚合；且 bucket 查询的 `sessions` 计数另走一条 SQL，形态更碎。
- *JOIN 常量表做 range join*：实现上最直观（区间表直接进 FROM），但**实测比 CASE 慢 63%** —— SQLite 对它做 nested loop，每行跟每桶比一遍，外加子表物化开销。
- *每桶一条 SQL*：区间比较次数最少（每行只比一次），但 31 次查询的 prepare/扫描开销远超收益（240ms，最慢）。
- *给 `metrics(captured_at)` / `(name, captured_at)` 加索引*：文档实测无收益（380→375ms）；且加索引要改 schema（迁移 + 回滚成本）。**先不加**。
- *用固定时区偏移的纯算术*（`(captured_at + offset) / 86400000`）：**每行 O(1)**，理论上还能再快一截（估算 30d 桶段 94ms → ~30ms）。但只在**窗口内时区偏移恒定**时成立 —— 一旦跨 DST 就得退回 CASE 路径，等于两套实现两套口径。本轮**不做**，留作后续优化（见 Open Questions）；它不影响本次的正确性，只是少拿一点性能。

**正确性要点**：

- 日桶边界用 `AddDate(0, 0, ±1)` 推进（**不是** 24h 加法）—— 夏令时下"跨 N 个日历日"的首末午夜相差 N×24h ± 1h。
- 夏令时**回拨日**（本地 01:00 出现两次）：该小时的区间**横跨两小时**（起点取较早的那个 01:00，上界是 02:00 的起点）—— 与旧 `strftime` 行为一致（`localtime` 把两个 01:00 都映射到同一个 `"01:00"` 桶）。
- 夏令时**前拨日**（本地 02:00 不存在）：该桶区间为空（`[x, x)`），不接收任何行 —— 与 `strftime` 一致（本地时刻从 01:00 直接跳到 03:00，没有任何行落在 `"02:00"`）。
- 桶 key 仍由日历字段拼（`"2026-12-09"` / `"17:00"`），与骨架 key 逐字一致；SQL 侧不再拼 key，而是由区间表带入。
- **必须有一个对比测试锁死**：同一批含 DST 切换日的 metric 行，旧语义（逐行做本地时区换算）归桶与新 CASE 归桶的每桶数值必须完全相等。
  - 参考实现放在 **Go 侧**（用同一个 `loc` 逐行 `time.UnixMilli(...).In(loc).Format(...)`），**不能**用 SQL 的 `strftime(..., 'localtime')`：SQLite 的 `'localtime'` modifier 用的是 **Go 的 `time.Local`**（modernc.org/sqlite 是纯 Go 实现），而 `time.Local` 在进程启动时一次性固化 —— 测试里改 `TZ` 环境变量**改不动它**（实测）。用 Go 侧参考实现，时区才能显式指定，夏令时场景才测得到。

### D2: `stats.Query` 增加 `SkipBuckets`

**选择**：新增字段 `SkipBuckets bool`，为 true 时 `QueryStats` 不跑桶聚合（`BucketRows` / `BucketTotals` 留空）。

**理由**：占比查询只需要 `.Sessions`，桶结果被丢弃。让"要不要桶"由调用方显式声明，而不是靠调用方事后丢弃结果。

**备选与否决理由**：*给 `QueryStats` 加一个"只要明细"的独立函数*——会与 `QueryStats` 重复整套明细逻辑（`buildSessionStatsSQL` 那 200 行），两份实现必然分叉。一个布尔字段足够。

**兼容性**：`SkipBuckets` 零值 = false = 现有行为；CLI 路径不设该字段，输出不变。

### D3: 占比查询合并为一条 `UNION ALL` 查询，各段 `GROUP BY` 与单独查询逐字相同

**选择**：新增 stats 包函数，一次查询返回 project / model / provider 三个维度的聚合行（`UNION ALL` 的三段，每段自带 `GROUP BY`）。

**理由**：扫库一次、三段聚合。各段 `GROUP BY` 与现在单独跑 `byProject` / `byModel` / `byProvider` 的 SQL **逐字相同** → 对外数值与行数零变化，而少两次全表扫描。

**备选与否决理由**：*从 main 的 session 行在内存里聚合出三份占比*（初版文档的方案 C）—— **口径会变**：

- provider：SQL 的 `GROUP BY COALESCE(s.provider,'')` 按**裸值**分组，而 main 的 session 行展示名走 `providerName()` 兜底（`sessions.provider` 为空时取 labels 里的 `ccl.provider`）。内存聚合按兜底后的名字分组 → 同一批 session 被切成不同数量的行。
- project：SQL 的 `GROUP BY s.cwd` 按**完整路径**分组，内存侧只有 basename → 不同路径下的同名项目会被合并成一行（数值相同、份数不同）。

这两处都是「看起来等价、实际不等价」，**否决**。

**必须保持的现有行为（逐条核对）**：

- `group=session` 时，provider 占比当前**复用 main 的 session 行**（带 labels 兜底）→ 继续复用，不走 UNION ALL 的 provider 段。
- `group=provider` 时，provider 占比复用 main（main 本身就是 provider 分组）→ 继续复用。
- `group=project` / `group=model` 时，provider 占比来自独立的 byProvider 查询（**无** labels 兜底）→ 由 UNION ALL 的 provider 段提供，同样无兜底。
- UNION ALL 的 provider 段一律按裸值 `COALESCE(s.provider,'')` 分组、无 labels 兜底 —— 与现状一致。

即：**占比查询实际只需要 project + model 两段**（provider 段仅在 `group ∈ {project, model}` 时才需要）。

### D4: 分段耗时打点写进 daemon 日志

**选择**：`handleAPIStats` 记录四段耗时（明细 / 占比 / 桶 / 会话计数）+ 总耗时 + 窗口 + 分组，写进 daemon 日志（stderr → `~/.cc-launcher/serve.log`）。

**理由**：Windows 上那 3 倍未知开销必须靠分段数据定位；没有打点就只能靠猜。打点同时是"查询次数"契约的可观测证据。

**格式**：`stats window=30d group=session detail=35ms share=80ms buckets=120ms count=1ms total=236ms`

**注意**：web 页面不做定时轮询（README），所以每个请求一行日志不会刷屏；若将来引入轮询，需要改成"仅慢请求记录"或按窗口聚合。

### D5: 连接复用列为「由打点决定」的候选项

`stats.QueryStats` 每次调用都 `sql.Open` + `Close` 一次。web 层一个请求要开 3–4 次连接。Windows 上 open（含 WAL/文件检查）可能不便宜，但**目前无数据**。

**决策**：先加打点（把 open 时间也计入各段），实测后若 open 占比显著，再引入 `QueryStatsDB(db *sql.DB, q Query)` 让调用方复用连接。**本次不预先重构**——避免为假想瓶颈改 API。

## Risks / Trade-offs

- **桶归属在 DST 边界上出错**（回拨日/前拨日） → 边界推进一律用 `AddDate` / 日历字段，不用 24h 加法；并加**新旧归桶逐桶相等**的对比测试，覆盖至少一个回拨日与一个前拨日。
- **`UNION ALL` 的各段口径与单独查询不一致**（手写 SQL 时漏改一处 GROUP BY 或 CASE 表达式） → 各段的聚合表达式**从现有 SQL 构造器复用**，不另写一份；并加一个断言：UNION ALL 的结果与"分别跑三次单独查询"的结果逐行相等（测试里同时跑两条路径对比）。
- **range join 退化成每桶一次全表扫**（无索引） → 30 桶 × 46k 行 = 138 万次行比较，仍远小于 46k 次时区换算；用打点验证实际耗时，若异常再单独立项加索引。
- **`VALUES` 常量表在 SQLite 里不被接受 / 性能不佳** → 实现时先验证 `JOIN (VALUES (?,?,?),...)` 在 `modernc.org/sqlite` 下可用；不可用则退回 `CREATE TEMP TABLE` + 批量插入（临时库独立于只读主库，合法）。两条路都在 design 里记着，实现时择一。
- **`SkipBuckets` 被误用到需要桶的调用方** → 字段语义写进 spec；`QueryStats` 的调用方只有 CLI 与 web 两处，均可审计。
- **UNION ALL 让单次查询内存占用上升**（三段结果集同时返回） → 行数 = 维度基数（几十到几百），不是 metric 行数，可忽略。

## Migration Plan

- 无数据迁移、无 schema 变更、无配置项新增。
- 回滚 = 回退代码（响应契约不变，不需要回滚数据）。
- 验收需要在那台 Windows 机器上跑（本机 ssh 不通）：用 `bin/` 下的验收脚本或直接打 `/api/stats`，比对**改造前后**的 JSON（数值、行数、顺序）必须逐字节一致（除 `generated_at`）。

## Open Questions

- Windows 上那块多出的约 3 倍开销具体在哪一段 —— 打点跑完才知道；若是 `sql.Open` 或文件 IO，则 D5 需要落地。
- 本机 Linux 的实测（30d 0.35s）能否代表 Windows 的绝对数字 —— 不能；因此性能契约写成**查询次数**而不是毫秒数。
- **纯算术归桶**（`(captured_at + offset) / 86400000`，仅在窗口内时区偏移恒定时启用，DST 窗口退回 CASE）：估算能把 30d 桶段从 94ms 压到 ~30ms、90d 从 296ms 压到 ~60ms。代价是**两套归桶实现**（两套口径）。本轮不做，等 Windows 上的打点结果出来再决定要不要做 —— 如果 Windows 上桶段仍是大头，它就是下一步。

## 实测结果（本机，真实库快照）

| 指标 | 改造前 | 改造后 |
|---|---|---|
| `/api/stats?window=30d`（group=session） | 384ms | 226ms |
| `/api/stats?window=90d`（group=session） | 677ms | 534ms |
| 30d 分段：detail / buckets / shares / count | （三次桶查询，约 234ms） | 37ms / 94ms / 87ms / 4ms |
| 一个请求里的桶聚合次数 | 3（group=session）/ 4（其它 group） | **1** |
| 一个请求里的全表扫描次数 | 3~4 | **2**（明细 + 占比） |

响应内容验证：同一份 db 快照，旧二进制与新二进制跑 `/api/stats`，**14 个窗口 × 分组组合全部逐字节一致**（除 `generated_at`）；`ccl stats --day 1/7/30/90 --json` 输出也逐字节一致。
