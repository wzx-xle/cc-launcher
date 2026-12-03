## Context

统计查询的两条 SQL 路径各自为政：

```
QueryStats
 ├─ buildSessionStatsSQL(groupBy, q, since)   → WHERE m.captured_at >= ? AND s.cwd LIKE ? AND s.model LIKE ? AND s.provider LIKE ?
 │    └─ 表格 / totals / 占比（web 控制台下半部分、ccl stats 明细）
 └─ QueryBucketSummary(dbPath, kind, sinceMs, q.Clock)   → WHERE … 只有时间
      ├─ queryBucketSessionsCount   WHERE s.started_at >= ?
      └─ queryBucketTokensSum        WHERE m.captured_at >= ?
           └─ 趋势图（web 控制台上半部分）、ccl stats --day N 的桶表
```

**桶那条路径从来不知道"筛选条件"的存在** —— `QueryStats` 调它时只传了 `dbPath / kind / sinceMs / clock`。

**为什么一直没被发现**：spec 的三个过滤场景只断言 `sessions` 与 `totals`（`web-usage-stats` §"the dashboard exposes a JSON stats endpoint"），`buckets` 从来没进过断言；测试同样只查 sessions/totals。

## Goals / Non-Goals

**Goals:**

- **G1** 桶（趋势图 / `ccl stats --day N`）跟随 project / model / provider 三个筛选条件。
- **G2** 桶与明细的**过滤语义逐字一致** —— 不是"看起来一样"，是**同一个函数产出的 SQL 片段**。
- **G3** spec 把"桶跟随筛选"写进契约（三个过滤场景补断言），不让它再次靠人记。

**Non-Goals:**

- **NG1** 不统一桶的 sessions 与明细的 sessions 的**时间口径**（桶按 `s.started_at`、明细按 `m.captured_at`）—— 那是另一个偏差，只影响**跨窗口边界的长会话**（本机实测 11 vs 10）。本次不动，避免把一个 bug 修成另一个。
- **NG2** 不改桶的归桶键（`m.captured_at`，design Decision 4+5）。
- **NG3** 不改响应结构 —— `buckets` 数组的长度和形状都不变，只是内容开始跟随筛选。

## Decisions

### D1 —— 过滤条件抽成 `Filter` 类型，明细与桶**共用一个函数**

```go
type Filter struct {
	Project  string
	Model    string
	Provider string
}

// filterClause 返回筛选条件对应的 SQL 片段，并把参数按固定顺序追加到 args。
func filterClause(f Filter, args *[]any) string
```

**为什么不直接用 `Query`**：`Query` 还带着 `Buckets` / `ByProvider` / `ByProject` / `ByModel` / `Clock` 这些与过滤无关的字段。桶查询只需要过滤条件。

**为什么不各自写一遍**：这正是本次 bug 的成因 —— 两条 SQL 各写一遍过滤条件，早晚分叉（明细写了、桶没写）。**共用一个函数 = 分叉不可能发生**。

**Query 与 Filter 的桥**：`Query.Filter()` 把三个字段取出来。

### D2 —— 过滤语义**沿用既有的子串匹配**，不改

`likeArg`（`%` 包住 + 转义 `%`）与既有明细路径**逐字一致**。web 控制台的筛选框是"输入即匹配"，用户在项目路径的中间片段里搜索，所以用 `LIKE '%x%'` 而不是前缀匹配。

**参数顺序固定：project → model → provider** —— 只有 `filterClause` 一个函数决定顺序。

### D3 —— 桶的两条 SQL 都加过滤，且都作用在 `sessions` 上

- `queryBucketSessionsCount`：`FROM sessions s WHERE s.started_at >= ? AND s.cwd LIKE ? …`
- `queryBucketTokensSum`：`FROM sessions s LEFT JOIN metrics m … WHERE m.captured_at >= ? AND s.cwd LIKE ? …`

过滤的是 **session 的属性**（cwd / model / provider），所以两条 SQL 都挂在 `s` 上，语义与明细路径一致。

### D4 —— spec 补断言，而不是新写一条 requirement

既有 requirement 已经写了 "for the requested window **and filters**" —— **要求是对的，缺的是场景**。所以改写三个过滤场景，各加一句"桶也反映该筛选"，而不是新造一条 requirement（避免同一件事有两个出处）。

**这次的场景本身就是回归防线**：断言写成"**桶的 token 合计 == 明细行和**" —— 这个等式在过滤生效时成立，在过滤失效时立刻不成立，且不需要知道具体数字。

## Risks / Trade-offs

- **[桶的 sessions 数与明细差 1]** → 既有偏差（NG1），本次不动；但**过滤后的桶与明细在 token/cost 上仍然一致**（实测口径相同），所以趋势图的"用量"是对的，只有"会话数"在跨窗口边界时对不齐。已在 proposal 的 Impact 里记明。
- **[`QueryBucketSummary` 是导出函数，改签名影响外部调用方]** → LSP `findReferences` 确认：全仓库只有 3 处引用（自身定义 + 1 个测试 + 1 个生产调用点 `query.go`），无跨包使用。
- **[过滤让桶变空]** → 用户筛了一个不存在的 provider，趋势图会变成一条平线 —— **这是正确的**（本来就该没有数据）。空桶的骨架仍会渲染（24h/7d 的槽位），页面上显示的是"这个筛选下没有用量"，不是"没数据"。

## Migration Plan

- **无数据迁移**：只读查询，不改库、不改文件格式。
- **回滚**：代码回退即可，无残留状态。

## Open Questions

- **桶的 sessions 时间口径要不要统一**（NG1）：值得单独一个 change —— 但要先定"桶表里的 SESSIONS 到底该按会话开始时刻还是按消费时刻归集"，这涉及 `time-buckets` spec 的语义，不适合捎带在一次 bug 修复里。
