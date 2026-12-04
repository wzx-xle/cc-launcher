## Why

用量趋势图的时间窗口只能选"最近 N 天"这一档预设，看不到保留期内的任意一段：想对比"上个月 vs 这个月"、想看"上周一到上周三"，只能改 db 导数据。而"24 小时"这个按钮名不副实——它实际是"今天 0 点到现在"（`oldestBucketStart` 对齐到本地午夜），不是滚动 24 小时。

同时柱状图的悬浮气泡排版没对齐：总词元挤在分项后面、值为 0 的行照样占位、没有色块的两行（总词元 / 会话数）数值往左缩，和上面几行错开一截。

## What Changes

**时间窗口**

- 预设按钮改名并扩容：`24 小时` → **`今日`**（语义不变，仍是"今天 0 点到现在"，只是名字终于说真话）、新增 **`昨日`**（昨天 0 点到今天 0 点，24 个小时桶）、保留 `7 天` / `30 天`
- 移除 `90 天` 按钮，原位换成**自定义日期区间**：起止日**都可选**
- 自定义区间受**数据保留期 90 天**（`cmd/cc-launcher/serve.go` 的 `retentionDays`）约束——超过 90 天的区间前半段本就没有数据，选了也是空壳

**后端数据口径**

- `GET /api/stats` 新增 `window=custom` 与 `from` / `to`（`YYYY-MM-DD`，本地日历日）查询参数
- `internal/stats` 的窗口模型从"最近 N 天（至今）"扩成"任意区间 `[from, to]`"：detail 查询与桶聚合都要有**上界**（现在只有下界，`captured_at >= ?`）
- 桶骨架从"从起点一路长到今天"改成"从起点长到区间终点"——现在选 6/1~6/30 会画出 6/1 到今天的空柱
- 桶粒度不再由桶数反推（`N == 1 → hour`），改为显式：今日 / 昨日 / 单日区间用小时桶，多日区间用日桶

**柱状气泡排版**

- 总词元行**置顶**（它是这一桶的主数）
- 值为 0 的行**整行不渲染**（分项与会话数都算）
- 数值列**右对齐**、名称列**左对齐成固定宽**——总词元与会话数这两行没有色块，数值同样落在同一列上

**不做**

- `ccl stats --day N` 的 CLI 语义**不动**（仍是"最近 N 天含今天"，N 仍限 1..90）
- 不引入第三方日期选择库（控制台保持零依赖）

## Capabilities

### New Capabilities

（无 —— 本次不引入新 capability）

### Modified Capabilities

- `web-usage-stats`:
  - "the dashboard exposes a JSON stats endpoint" —— `window` 参数表新增 `custom`，新增 `from` / `to` 参数与其校验规则
  - "the dashboard supports window switching, filtering and refresh" —— 预设窗口集合改名（今日 / 昨日）、新增自定义日期区间选择
  - "the dashboard page renders the usage overview" —— 悬浮气泡的内容顺序、零值行省略与列对齐

## Impact

**代码**

| 文件 | 改动 |
|---|---|
| `internal/stats/query.go` | `Query` 增 `Since` / `Until` / 显式桶粒度；detail SQL 加上界；粒度不再由桶数反推 |
| `internal/stats/bucket.go` | 新增 `QueryBucketSummaryRange`（旧函数保留为薄封装）；`bucketSkeleton` 按区间生成 |
| `internal/web/server.go` | `windowSpec` 扩成显式区间；新增 `from` / `to` 解析与校验 |
| `internal/web/assets/usage.js` | 窗口状态机（预设 / 自定义区间）；`bucketRows` 重排 + 零值过滤 |
| `internal/web/assets/style.css` | 气泡改 grid 三列对齐；日期输入框样式 |
| `internal/web/assets/index.html` | 预设按钮组与日期区间控件 |

**契约**

- `GET /api/stats` 是**对外行为**：新增参数、响应里 `window` 字段新增取值 `custom`
- `internal/stats` 是**公共包**：`Query` 加字段属向后兼容（现有调用方零改动），`QueryBucketSummary` **签名不变**（新增 range 变体），CLI 路径不受影响

**测试**

- Go：`internal/web/server_test.go` 补 `from` / `to` 的合法与非法用例；`internal/stats` 补区间桶生成用例
- E2E：`internal/web/e2e/console.test.mjs` 补气泡排序/对齐、区间切换两条用例（真浏览器验 DOM，Go 单测验不到）
