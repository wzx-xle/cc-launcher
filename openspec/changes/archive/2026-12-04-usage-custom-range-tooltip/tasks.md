## 1. internal/stats：窗口模型扩成区间

- [x] 1.1 `Query` 增三个字段：`Since time.Time`（零值 = 按 `Buckets` 推导）、`Until time.Time`（零值 = **无上界**，不是 now）、`BucketKind string`（空 = 按旧规则推导）
- [x] 1.2 `QueryStats` 改为尊重显式 `Since` / `Until` / `BucketKind`；`Since` 零值时走原有推导分支（`Buckets != nil` → `oldestBucketStart`；否则 now-7d），保证 CLI 路径逐字不变
- [x] 1.3 `QueryStats` 的 detail SQL 加上界：`Until` 非零时追加 `AND m.captured_at < ?`；`Until` 零值时 SQL 一个字不变
- [x] 1.4 新增 `QueryBucketSummaryRange(dbPath, kind, sinceMs, untilMs, nowFn, filter)`；`untilMs == 0` 表示无上界（SQL 不拼上界条件，不是拼 `captured_at < 0`）
- [x] 1.5 旧 `QueryBucketSummary` **签名不变**，改为薄封装转发到 range 版本（`untilMs = 0`）
- [x] 1.6 `bucketSkeleton` 加 `untilMs` 参数：日桶首桶 = `since` 所在日、末桶 = `until-1ms` 所在日；小时桶首桶 = `since` 所在小时的整点、末桶 = `until-1ms` 所在小时；**逐日用 `AddDate` 推进**（不用 24h 除法，避开 DST 偏差）
- [x] 1.7 `bucketSkeleton` 的日桶标签 / `bucket_iso` 保持既有格式（`MM-DD` / `YYYY-MM-DD`），小时桶保持 `HH:00` + 当前小时加 `*` 后缀
- [x] 1.8 `QueryStats` 调用桶查询时按需走 range 版本：`Until` 非零 → 传 `Until.UnixMilli()`；零值 → 传 0
- [x] 1.9 同步 `internal/stats/bucket_test.go` 里 `bucketSkeleton` 的调用点（4 处引用，LSP 已确认）
- [x] 1.10 跑 `go test ./internal/stats/...`，确认 CLI 路径（`--day 1` / `--day 7`）的既有测试全绿

## 2. internal/web：窗口解析与校验

- [x] 2.1 `windowSpec` 改成能表达显式区间（`label` + `from` + `to`），去掉只对预设有用的 `days` / `hourly`
- [x] 2.2 `parseWindow` 认 `today` / `yesterday` / `7d` / `30d` / `90d` / `custom`，**保留 `24h` 作为 `today` 的别名**；未知值仍 `400`
- [x] 2.3 新增 `resolveWindow(win, now)` 产出 `(since, until, kind)`：
  - `today` → 今天 00:00 → now，hour
  - `yesterday` → 昨天 00:00 → 今天 00:00，hour
  - `7d` → 今天-6 天 00:00 → now，day；`30d` → 今天-29 天；`90d` → 今天-89 天
  - `custom` → `from` 00:00 → `to`+1 天 00:00，跨度 1 天用 hour 否则 day
- [x] 2.4 新增 `from` / `to` 解析与校验，失败一律 `400` 且错误信息说清是哪条不满足：格式非法 / 缺参 / `from > to` / `to` 在未来 / 区间超出保留期（`to` 早于"今天 - 89 天"）
- [x] 2.5 `handleAPIStats` 接线：把 `(since, until, kind)` 写进 `stats.Query`（`Since` / `Until` / `BucketKind`），**不再走 `Buckets` 路径**；三次分组查询共用同一窗口
- [x] 2.6 响应里 `window` 字段按实际取值填（`today` / `yesterday` / `7d` / `30d` / `90d` / `custom`）
- [x] 2.7 `go test ./internal/web/...` 全绿

## 3. 前端：窗口控件与状态机

- [x] 3.1 `index.html`：预设按钮组改成 `今日` / `昨日` / `7 天` / `30 天`（**删掉 `90 天`**），原位加两个 `<input type="date">`（起始 / 结束，都可编辑）
- [x] 3.2 `usage.js`：`state` 加 `from` / `to`，`state.window` 取值扩为 `today` / `yesterday` / `7d` / `30d` / `custom`；默认值仍 `7d`
- [x] 3.3 `buildQuery()`：`custom` 时发 `window=custom&from=…&to=…`，其余发预设的 `window` 值
- [x] 3.4 日期输入变化 → 防抖 350ms 取数（与三个筛选框同一套防抖机制），并把 `state.window` 切到 `custom`
- [x] 3.5 点预设 → `state.window` 切到该预设、清空 `from` / `to`、取数；预设按钮的 `aria-pressed` 跟随 `state.window`，进 `custom` 时全部取消按下态
- [x] 3.6 日期框的 `min` = 今天-89 天、`max` = 今天；`to` 的 `min` 随 `from` 联动
- [x] 3.7 前端做一遍区间校验（缺参 / 起点晚于终点 / 超出保留期 / 终点在未来）：不满足时**不发请求**，就地提示而不是等后端 400
- [x] 3.8 `style.css`：日期输入框样式（与三个文本筛选框同一套视觉），窄屏下不撑破筛选行

## 4. 前端：柱状气泡排版

- [x] 4.1 `bucketRows` 重排：总词元置顶（无色块），随后是输入 / 输出 / 缓存写入 / 缓存读取，会话数收尾
- [x] 4.2 零值行整行不渲染（四个分项 + 会话数都算）；整桶全 0 时退化成一行「无用量」占位
- [x] 4.3 `style.css` 的 `.tooltip .tt-row` 从 flex 改 grid：`grid-template-columns: 14px 1fr 5em`，数值 `justify-self: end`（右对齐），名称固定宽左对齐
- [x] 4.4 总词元行加粗（它是这一桶的主数）
- [x] 4.5 确认占比图的气泡（共用 `showTip`）改后仍正常：两行、数值右对齐、名称左对齐

## 5. 测试

- [x] 5.1 `internal/stats` 单测：区间桶生成 —— 昨日窗口出 24 个小时桶且无今天的桶；自定义区间出区间内的日桶且无区间外的桶；单日区间出小时桶
- [x] 5.2 `internal/stats` 单测：`Until` 零值时 SQL 不带上界（CLI 路径不变）
- [x] 5.3 `internal/web/server_test.go`：`from` / `to` 的合法用例（区间正确、桶落在区间内、totals 不含区间外数据）+ 非法用例（格式错、缺参、起止颠倒、超保留期、终点在未来）
- [x] 5.4 `internal/web/server_test.go`：`window=24h` 仍合法且与 `window=today` 等价；`window=90d` 仍合法
- [x] 5.5 E2E（`internal/web/e2e/console.test.mjs`）：气泡总词元在首行、零值行不出现、数值右边缘对齐（`boundingBox().right` 差值 < 1px）
- [x] 5.6 E2E：选日期区间 → 请求带 `window=custom&from=…&to=…` 且图表刷新；点预设 → 日期框清空
- [x] 5.7 跑 `bin/verify-console-e2e.sh`（**容器里跑**，不碰真实 HOME）与 `go test ./...`

## 6. 收尾

- [x] 6.1 `CHANGELOG.md` 的 `[Unreleased]` 段记本次变更（Features / Refactor 分好类，段里不带版本号）
- [x] 6.2 `openspec archive` 归档本 change，**归档后逐条 diff 主 spec 的场景数**（MODIFIED 是整条替换，少了场景就是被吞了）
- [x] 6.3 提交（commit message 用简体中文，不写版本号）；push 与打 tag 单独找用户确认
