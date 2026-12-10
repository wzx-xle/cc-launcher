## Why

「导出」与「页面展示」是**两种东西**，不该被绑在一起 —— 但主 spec 里那条导出 requirement 有三处拿**页面的展示**当基准：

1. 「导出的小时桶按天聚合后 MUST carry the same totals as **the daily buckets the dashboard's trend chart renders** for that window」
2. 「by=session MUST return one row per session of the window: **the same sessions the dashboard's session table renders, in the same order**」
3. 「so that an export covers exactly **the data the dashboard shows** for that window」

这种「相对表述」有两个坏处：

- **它把展示层绑死了**：以后有人照着它去「把导出的展示跟页面对齐」（顺序、行取舍），就会把导出变成页面的附庸 —— 而导出的需求本来就跟页面不同（导出要小时粒度、要倒排、要跳过空桶，页面要日柱、要补齐）。
- **它把「数字要对」写成了「跟页面一样」**：真正要守的是「导出的数不能算错」，不是「导出要长得像页面」。

## What Changes

- **把那条 requirement 里的三处相对表述改成绝对表述**（**行为零变化**，只是契约的写法）：
  - 1 → 「the daily aggregation of the same window」
  - 2 → 「every session of the window, in reverse chronological order (the most recent session first)」
  - 3 → 「the data of that window」
- **保留「数不能算错」那道兜底**，但把基准从页面换成**同一窗口的日聚合**（stats 包的日桶查询）。
- 导出的**行为一字不改**：顺序（时间倒排）、行的取舍（空桶跳过）、列、格式全不变。

## Capabilities

### New Capabilities
（无）

### Modified Capabilities
- `web-usage-stats`: 整条替换「the dashboard exports its usage data as CSV」—— 三处「拿页面当基准」的表述改成绝对表述，场景同步改写。

## Impact

- `openspec/specs/web-usage-stats/spec.md`：那条 requirement 的措辞（整条替换，场景数不变）。
- `internal/web/export_test.go`：桶的兜底测试的**基准**从 `/api/stats` 换成**直接问 stats 包的日聚合**（不再经过页面）；断言内容不变。
- **不改**：`internal/web/export.go`（导出行为一字不动）、`/api/stats`、stats 包、CLI、前端资源。
