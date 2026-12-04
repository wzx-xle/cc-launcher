## Context

控制台的用量视图由 `internal/web`（HTTP + 内嵌静态资源）和 `internal/stats`（直接读 SQLite 的查询层）两部分组成。这次要同时改两层：

- **窗口模型**：`internal/stats` 现在的窗口是"最近 N 天（含今天）"——`oldestBucketStart(now, N)` 把起点对齐到本地午夜，**没有上界**，桶骨架 `bucketSkeleton` 一路长到今天。它表达不了"昨天"（一个已经过去的完整日），也表达不了"6/1 ~ 6/30"这种结束日在过去的区间。
- **桶粒度**：由桶数反推（`query.go` 里 `if *q.Buckets == 1 { kind = "hour" }`）。"昨日"是 24 个小时桶但只有 1 个日历日，这个反推规则给不出正确答案。

三条硬约束卡着：

1. `internal/stats/query.go` 的 detail SQL 与 `internal/stats/bucket.go` 的两条桶 SQL **都只有下界**（`captured_at >= ?` / `started_at >= ?`），没有上界。
2. `bucketSkeleton` 的日桶数按"起点到今天"算，**必然长到今天**——用户选 6/1~6/30 会画出 6/1 到今天的空柱，且 `totals` 里混进 7 月之后的用量。
3. 数据**只保留 90 天**（`cmd/cc-launcher/serve.go` 的 `retentionDays = 90`，`retentionPruneLoop` 每天清理）。自定义区间超过 90 天，前半段本就没有数据。

现有外部行为（不能破坏）：

- `GET /api/stats` 是对外接口，`window` 参数取值 `24h` / `7d` / `30d` / `90d`，未知值 → `400`
- `ccl stats --day N` 的 CLI 路径**本次不动**（N 仍限 1..90，语义仍是"最近 N 天含今天"）
- `internal/stats.QueryBucketSummary` 是导出函数，且 `stats-query` spec 里有以它为名的场景

## Goals / Non-Goals

**Goals:**

- 窗口能表达**任意日历区间** `[from, to]`，上界是真正的上界（不是"到今天"）
- 预设窗口语义准确：「今日」= 今天 0 点到现在、「昨日」= 昨天 0 点到今天 0 点
- 桶的粒度**显式**指定，不再由桶数反推
- CLI 路径**逐字不变**（`--day N` 的输出、桶边界、JSON 形状全不变）
- `QueryBucketSummary` 现有签名不变（spec 里以它为名的场景不受影响）
- 气泡：总词元置顶、零值行不渲染、数值列右对齐、名称列左对齐成固定宽

**Non-Goals:**

- 不改 `ccl stats` CLI 的任何语义
- 不做"上周 / 本月 / 季度"这类日历预设（用户要的是自由区间，预设够用）
- 不引入第三方日期选择库（控制台保持零依赖）
- 不改遥测数据的保留期（90 天）
- 不做区间的时间序列对比 / 同比（另一件事）

## Decisions

### D1：窗口统一成半开区间 `[since, until)`

`Query` 新增三个字段，**零值语义各自明确**，既有调用方零改动：

```go
Since     time.Time  // 窗口下界（含）。零值 = 按 Buckets 推导（旧路径）
Until     time.Time  // 窗口上界（不含）。零值 = **无上界**（不是 now）
BucketKind string    // "hour" / "day"。空 = 按旧规则推导（Buckets==1 → hour）
```

`QueryStats` 里：

```go
since := q.Since
if since.IsZero() {
    if q.Buckets != nil { since = oldestBucketStart(q.now(), *q.Buckets) } else { since = q.now().AddDate(0, 0, -7) }
}
until := q.Until          // 零值 = 无上界
kind := q.BucketKind
if kind == "" { kind = "day"; if q.Buckets != nil && *q.Buckets == 1 { kind = "hour" } }
```

**为什么 `Until` 零值是"无上界"而不是"now"**：CLI 路径必须逐字不变。现路径的 SQL 只有 `>=`，若把零值解释成 `now`，等于给 CLI 悄悄加了个上界——理论上 `captured_at > now` 的行（时钟漂移 / 未来时间戳的 metric）会被剔除，属于行为变化。零值 = 无上界 → CLI 的 SQL 一个字都不用动。

**为什么不用指针**：`time.Time` 零值天然表达"未指定"，且加字段对结构体字面量调用方是向后兼容的。加指针会让每个调用点多一次判空。

### D2：桶查询新增 range 变体，旧函数保留

```go
// 既有，签名不变：until = 无上界（CLI 路径）
func QueryBucketSummary(dbPath, kind string, sinceMs int64, nowFn func() time.Time, filter Filter) ([]BucketRow, error)

// 新增：显式上界
func QueryBucketSummaryRange(dbPath, kind string, sinceMs, untilMs int64, nowFn func() time.Time, filter Filter) ([]BucketRow, error)
```

**为什么不直接改 `QueryBucketSummary` 的签名**：LSP `findReferences` 查过，它只有 3 处引用（定义、`query.go`、一处测试），改起来不难；但 `stats-query` spec 里有以这个函数为名的场景（"QueryBucketSummary nowFn parameter replaces the time.Now() inside"）。**改导出签名 = 动 spec 契约**。新增变体让 CLI 路径连函数都不用换，spec 一个字不改。

`untilMs == 0` 表示无上界——SQL 拼接层按需决定加不加 `AND captured_at < ?`，而不是拼一个 `captured_at < 0` 的死条件。

### D3：`bucketSkeleton` 按区间生成，最后一个桶由 `until-1ms` 定位

`bucketSkeleton` 加一个 `untilMs` 参数（未导出函数，`bucket.go` + 测试共 4 处引用，同步改）。

**桶的切分规则**：`[since, until)` 按本地日历边界切，最后一个桶是**含 `until-1ms` 的那个边界桶**。

- 日桶：首桶 = `since` 所在日，末桶 = `until-1ms` 所在日
- 小时桶：首桶 = `since` 所在小时的整点，末桶 = `until-1ms` 所在小时

各预设的落点：

| 窗口 | since | until | 末桶 | 桶数 |
|---|---|---|---|---|
| 今日 | 今天 00:00 | now | 当前小时 | 当前小时+1 |
| 昨日 | 昨天 00:00 | 今天 00:00 | 昨天 23:00 | 24 |
| 7 天 | 今天-6 天 00:00 | now | 今天 | 7 |
| 自定义 to=6/30 | 6/1 00:00 | 7/1 00:00 | 6/30 | 30 |
| 自定义 from=to=6/30 | 6/30 00:00 | 7/1 00:00 | 6/30 | 1（日桶） |

**日桶数必须用日历天算**（`AddDate` 逐日推进），不能用 `24h` 除法——本地时区跨夏令时会让"跨 N 个日历日"的首末午夜相差 N×24h ± 1h。现有代码用 `math.Round` 兜这个偏差，新实现直接逐日推进，偏差从根上消失。

**"今日"的桶数与现状一致吗**：现状 `oldestBucketStart(now, 1)` = 今天午夜，hour 骨架生成 `0..currentHour` 共 currentHour+1 个 ✓ 完全一致。

### D4：web 层不再用"天数"，直接算区间三元组

`windowSpec` 从 `{label, days, hourly}` 改成能表达显式区间：

```go
type windowSpec struct {
	label string
	from  string  // "YYYY-MM-DD"，非空 = 自定义区间
	to    string
}
```

`resolveWindow(win, now)` 统一产出 `(since, until, kind)`：

| window | since | until | kind |
|---|---|---|---|
| `today`（`24h` 是别名） | 今天 00:00 | now | hour |
| `yesterday` | 昨天 00:00 | 今天 00:00 | hour |
| `7d` | 今天-6 天 00:00 | now | day |
| `30d` | 今天-29 天 00:00 | now | day |
| `90d`（保留，UI 不暴露） | 今天-89 天 00:00 | now | day |
| `custom` | `from` 00:00 | `to`+1 天 00:00 | 跨度 1 天 → hour，否则 day |

**`until` 用半开区间**：`to=6/30` → until = 7/1 00:00，含 6/30 全天。前端传的 `to` 是**含**的日期。

**为什么 `24h` / `90d` 保留但 UI 不暴露**：`/api/stats` 是对外接口，已有局域网消费者可能用它。`24h` 本来就等于 `today`（语义没变，只是名字终于说真话），`90d` 等价于"整个保留期"。两者都保留为合法参数值，成本是零。

**为什么 web 层不再算 `days`**：`days` 只是"从今天往回推几天"的中间量，直接算 since/until 更直白，也让"昨日"这种非"今天往回推"的口径能自然表达。`stats.Query.Buckets` 仍然保留——CLI 的 `--day N` 需要它，web 不再走这条路。

### D5：`from` / `to` 的校验

后端 `400` 的四种情形（错误信息用中文，说清怎么改）：

| 情形 | 判据 |
|---|---|
| 格式非法 | 不是 `YYYY-MM-DD` 或不是真实日期（如 2026-02-30） |
| 缺参数 | `window=custom` 但没给 `from` 或 `to` |
| 起止颠倒 | `from > to` |
| 超出保留期 | `to` 早于"今天 - 89 天"，或 `from > to` |
| 未来 | `to > 今天` |

**为什么上界是"今天 - 89 天"而不是"今天 - 90 天"**：区间含首尾两天，`to = 今天-89天` 恰好是 90 个日历日，与 90 天保留期和 `90d` 预设对齐。保留期按 `now - 90×24h` 的**精确时刻**清理，所以最早那天的前半段可能已被清掉——这是保留期的固有精度，选了也认，但区间本身不能超出 90 天。

前端同时做一遍校验（少一次往返、错误提示更即时），后端仍独立校验（前端校验不是安全边界）。

### D6：气泡改 grid 三列

```css
.tooltip .tt-row {
  display: grid;
  grid-template-columns: 14px 1fr 5em;
  column-gap: 6px;
  align-items: baseline;
}
.tooltip .tt-val { justify-self: end; }
```

- 第 1 列：色块（无色块的行留空）
- 第 2 列：数值 —— `1fr` + 右对齐 → **右边缘**成一条竖线
- 第 3 列：名称 —— 固定 `5em` + 左对齐 → **左边缘**成一条竖线

这同时解决"没有色块的两行数值往左缩"：总词元与会话数没有色块，但它们是**同样的网格单元**，数值照样落在第 2 列。

**为什么名称列固定宽而不是自适应**：自适应的话每行名称起点随内容长度变，还是不对齐；固定宽才有列的概念。`5em` 放得下最长的"缓存写入"（4 汉字 ≈ 4em）。

**占比图的气泡共用 `showTip`**，会一起变成对齐排版（两行，色块+数值+名称）——不影响，只是更好看。

### D7：零值行的语义边界

`bucketRows` 的重排与过滤：

```
总词元（置顶，无色块，加粗）
  ├─ 输入 / 输出 / 缓存写入 / 缓存读取 —— 值为 0 则整行不渲染
会话数 —— 值为 0 则整行不渲染
```

**全 0 的桶怎么办**：一行都不渲染的话，气泡里只剩日期标题，看起来像坏了。退化成一行「无用量」占位。

**"会话数为 0"的桶是合法的**：桶的会话数按 `s.started_at` 归桶、词元按 `m.captured_at` 归集——两个量语义独立。一个昨天开始、今天才继续跑的 session，它的词元落在今天桶、会话数却记在昨天桶。所以"某桶有词元但会话数为 0"完全可能，隐藏这一行是对的。

**总词元为 0 的桶**：整桶无数据，同样落到「无用量」占位。

### D8：前端窗口状态机

```js
state = { window: '7d', from: '', to: '', project: '', provider: '', model: '' }
```

- 点预设 → `window = 预设值`，`from` / `to` 清空
- 改任一日期 → `window = 'custom'`，同步 `from` / `to` → 防抖 350ms 取数（与筛选框一致）
- 预设按钮的 `aria-pressed` 跟随 `state.window`；进 custom 时全部取消按下态
- 日期框的 `min` = 今天-89 天，`max` = 今天；`to` 的 `min` = `from`（选了 from 之后）

**日期控件形态**：两个原生 `<input type="date">`（起 + 止）并排，不用第三方库。原生控件在深色模式下由页面的 `<meta name="color-scheme" content="light dark">` 适配，不需要额外 hack。

## Risks / Trade-offs

- **桶的会话数与词元数口径不同** → 用户可能困惑"昨日会话数 0 但昨日有词元"。缓解：在 spec 里写清两个量语义独立，并在气泡里保持"会话数"独立成行不做合并。
- **保留期边界精度** → 最早那天的数据可能已被部分清理，桶显示不全。这是 90 天保留期的固有代价，不在本次修正。
- **`bucketSkeleton` 改签名** → 未导出函数，4 处引用（LSP `findReferences` 确认），同步改测试。
- **`Query` 加字段** → 公共结构体，但只加可选字段，既有调用方零改动；`Query` 不进 JSON 输出（`Result` 不用它），无序列化兼容问题。
- **气泡名称列固定 `5em`** → 若将来加更长的中文标签会溢出。当前最长是"缓存写入"，余量充足；真溢出时 `max-width: 240px` 会先兜住。
- **前端日期校验与后端重复** → 有意的：前端校验是为即时提示，后端校验是契约边界。
- **E2E 断言几何对齐** → 依赖 Playwright 的 `boundingBox`，不同渲染引擎有亚像素差异。断言用"右边缘差值 < 1px"而不是"完全相等"。

## Migration Plan

无数据迁移。行为变化仅限 `GET /api/stats` 的**新增**参数取值：

- 新增 `window=today` / `yesterday` / `custom`（+ `from` / `to`）
- `24h` / `90d` 继续合法，语义不变
- `web-usage-stats` spec 的 `window` 参数表随之更新

回滚 = 撤掉本次 commit；`internal/stats` 的新增字段与新函数对旧调用方无害，回滚后 CLI 路径照常。

## Open Questions

- 无。区间上界语义（半开 / 含端点）、粒度规则（单日 → 小时桶）、保留期上限（90 天）、气泡列宽（`5em`）均已定。
