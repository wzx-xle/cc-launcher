## 1. 后端：按桶导出改成小时桶

- [x] 1.1 `internal/web/export.go` 的 `exportBucketRows` 改成**逐日取小时桶再拼接**：对窗口内的每一天调 `stats.QueryBucketSummaryRange(kind="hour", 当天 00:00 → 次日 00:00)`，按天顺序拼起来（design D2/D4）
  - 「天」按**本地日历日**推进（`AddDate(0,0,1)`）→ 夏令时切换日自然是 23 / 25 小时
  - 行的标识用 `bucket_iso`（跨天唯一；`label` 只是钟点，跨天会重复）
- [x] 1.2 窗口内**没有用量的钟点也出行**（零值行）—— 行数固定 = 24 × 天数（design D1）
- [x] 1.3 筛选条件照旧跟随（`q.Filter()` 传给每次分片查询）
- [x] 1.4 `internal/stats` / `/api/stats` / CLI **一个字都不改**（design D2）

## 2. 测试

- [x] 2.1 改 `internal/web/export_test.go` 的桶一致性测试：从「导出的桶与 `/api/stats` 的 `buckets` 逐行相等」改成「**导出的小时桶按天聚合后 == `/api/stats` 的日桶**」+「行数 == 24 × 天数」（design D3）
- [x] 2.2 加一条等价性断言：**分片拼接的结果 == 逐日单独查询的结果**（逐行相等）—— 钉住「按天拼」没有改变任何一行的归属
- [x] 2.3 加一条断言：窗口内**没有用量的钟点也有行**（零值行），且行数 == 24 × 天数
- [x] 2.4 `go build ./...` + `go test -tags smoke ./internal/web/ -count=1` 通过 —— **必须带 `-tags smoke`**（不带会静默跳过 smoke 那一支，「全绿」是假象）

## 3. 前端 & 收尾

- [x] 3.1 `assets/index.html` 的按钮 `title` 说明粒度（「每行一个桶（按小时）」）—— 屏幕是日柱、导出是小时行，不说清楚会以为导错了
- [x] 3.2 e2e（`internal/web/e2e/console.test.mjs`）：导出用例补断言 —— 7 天窗口导出的桶文件有 **168 行**、每行的时间形如 `YYYY-MM-DDTHH:00`
- [x] 3.3 `CHANGELOG.md` 的 `[Unreleased]` 段记入本次改动
- [x] 3.4 `openspec archive` 归档，归档后核对主 spec 的场景数（**MODIFIED 是整条替换** —— 逐条比对本 change 的 delta 与主 spec 的该 requirement，少了场景就是被吞的）
