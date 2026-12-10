## 1. spec

- [ ] 1.1 整条替换主 spec 里「the dashboard exports its usage data as CSV」这条 requirement，三处相对表述改成绝对表述（design D1/D2）：
  - 「the data the dashboard shows for that window」→「the data of that window」
  - 「the daily buckets the dashboard's trend chart renders」→「the daily aggregation of the same window」
  - 「the same sessions the dashboard's session table renders, in the same order」→「every session of that window, in reverse chronological order — the most recent session first」
- [ ] 1.2 场景同步改写一条（聚合那条不再点名 chart），**场景数不变（14）**
- [ ] 1.3 保留剩下的 7 处 `dashboard` 提及 —— 那些说的是**页面自己的两个按钮**，该提页面就提页面（design D1）

## 2. 测试

- [ ] 2.1 `internal/web/export_test.go`：桶的兜底测试**基准从 `/api/stats` 换成直接问 stats 包的日聚合**（`stats.QueryBucketSummaryRange(kind="day")`）—— 断言内容不变，只是不再经过页面（design D3/D4）

## 3. 收尾

- [ ] 3.1 `go build ./...` + `go test -tags smoke ./internal/web/ -count=1` 通过（**必须带 `-tags smoke`**）
- [ ] 3.2 `CHANGELOG.md` 的 `[Unreleased]` 段记一句（导出契约不再拿页面当基准；导出行为不变）
- [ ] 3.3 `openspec archive` 归档，归档后核对主 spec 的场景数（**MODIFIED 是整条替换** —— 逐条比对 delta 与主 spec 的该 requirement，少了场景就是被吞的）
