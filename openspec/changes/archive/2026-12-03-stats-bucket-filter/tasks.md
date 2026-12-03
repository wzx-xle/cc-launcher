## 1. 过滤条件共用化（design D1 / D2）

- [x] 1.1 `internal/stats/query.go` 新增 `Filter` 类型（Project / Model / Provider）与 `Query.Filter()` 桥接方法 —— 桶查询只需要过滤条件，不需要 `Buckets` / `ByXxx` / `Clock` 那些字段
- [x] 1.2 新增 `filterClause(f Filter, args *[]any) string`：**唯一**产出过滤 SQL 片段的地方，参数顺序固定为 project → model → provider，沿用既有的 `likeArg` 子串匹配
- [x] 1.3 明细路径 `buildSessionStatsSQL` 改用 `filterClause`（语义逐字不变，只是不再各写一遍）

## 2. 桶查询跟随筛选（design D3）

- [x] 2.1 `QueryBucketSummary` / `queryBucketSummaryAt` / `queryBucketSessionsCount` / `queryBucketTokensSum` 四个函数加 `filter Filter` 参数
- [x] 2.2 `queryBucketSessionsCount` 的 WHERE 加上 `s.cwd` / `s.model` / `s.provider` 三个 LIKE 条件（挂在 `s` 上）
- [x] 2.3 `queryBucketTokensSum` 的 WHERE 加同样的三个条件（`LEFT JOIN metrics` 仍按 `m.captured_at` 归桶）
- [x] 2.4 `QueryStats` 调用点传 `q.Filter()`（原来只传 dbPath / kind / sinceMs / clock —— 整个 `q` 被丢掉了）
- [x] 2.5 改签名前用 LSP `findReferences` 确认影响面：全仓库 3 处引用（定义 + 1 个测试 + 1 个生产调用点），无跨包使用

## 3. 测试

- [x] 3.1 新增 `internal/stats/bucket_filter_test.go`：桶跟随 provider / project / model 三个过滤各自成立（用两个 provider / 两个 project / 两个 model 的既有测试库）
- [x] 3.2 组合过滤 + **桶与明细口径一致**：同一过滤下"桶的 token 合计 == 明细路径的桶合计"（两条 SQL 各写一遍过滤条件就会分叉，这是守门人）
- [x] 3.3 `internal/web/server_test.go`：`TestAPI_ProviderFilter` 补上"桶的 token 合计 == 明细行和"（原来只断言 sessions 与 totals —— **桶从来没进过断言**）
- [x] 3.4 新增 `TestAPI_BucketsFollowEveryFilter`：三个筛选条件各自都要跟随到桶
- [x] 3.5 **变异测试验证测试本身有效**：把 `filterClause` 改成返回空（模拟原始 bug）→ 4 个新测试全红；还原后全绿
- [x] 3.6 全仓 `go test ./...` 全绿，既有 bucket / stats / web 测试一个不红

## 4. spec 补断言（design D4）

- [x] 4.1 `web-usage-stats` 改写 "the dashboard exposes a JSON stats endpoint"：三个过滤场景各加一句"every entry in `buckets` reflects only those …"，并新增一条"桶的 token 合计 == 明细行和"的场景（**MODIFIED 写完整新版本**，不是改动的那几行）
- [x] 4.2 `time-buckets` 改写 "ccl stats --day N prints a time-bucket aggregate table"：补上"与 `--provider` / `--project` / `--model` 同用时桶表按同一筛选过滤"的语义与场景
- [x] 4.3 `openspec validate --strict` 通过

## 5. 验证与收尾

- [x] 5.1 本机实测：`/api/stats?provider=X` 的 `buckets` 与 `totals` 一致，且与不带筛选时不同（趋势图真的跟着筛选变了）
- [x] 5.2 `CHANGELOG.md` 的 `[Unreleased]` 段记下这次修复
- [x] 5.3 `openspec archive stats-bucket-filter` —— 归档后**逐条 diff 主 spec**：比对本 change 的 MODIFIED requirement 场景数，少的被吞的要补回主 spec 与归档 delta 两处
