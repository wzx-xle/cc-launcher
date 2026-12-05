## Why

用量页筛选行现在把「起始日期」「结束日期」拆成两个原生 `<input type="date">`，且与四个预设按钮（今日 / 昨日 / 7 天 / 30 天）**互斥**：点预设就把两个日期框清空，动一下日期就把预设全部取消按下态。结果是**用户永远看不到当前图表到底覆盖哪一段日期**——要么框是空的（预设生效时），要么按钮全是灰的（自定义生效时），想知道"我现在看的是哪 7 天"只能靠猜。

预设与自定义不是两种互斥的"模式"，而是同一组日期的两种取法。把它们统一成**一个显示具体日期的区间框**之后，框、按钮、请求三者始终一致，"我正在看哪段日期"变成一眼可见的事实。

## What Changes

- **BREAKING（仅限前端交互契约）**：筛选行上的两个原生日期输入框被**一个区间框**取代（`<button>`，只读文本 + 日历图标 + 下拉箭头），文本格式 `YYYY/MM/DD - YYYY/MM/DD`（单日区间不重复日期）。原生 `input[type=date]` 不再出现。
- 点区间框弹出**自写的双月日历弹层**（自建月历网格，不使用浏览器原生 picker）：点第一次定起点、点第二次定终点（终点早于起点时自动交换）、悬停预览区间高亮、底部 `[取消] [确定]`、`[今天]` 快捷键、底部标注"最早可选 YYYY-MM-DD"。
- 弹层内的选择是**草稿**：必须点「确定」才写回并取数；「取消」/ Esc / 点击弹层外部**完全丢弃**草稿，区间与图表不变。
- 四个预设按钮从"互斥模式"变成**区间框的快捷方式**：点预设立即生效，并把该预设对应的具体日期填进区间框。
- `state.from` / `state.to`（生效中的具体日期）成为**唯一真源**；预设由区间**反推**得出。请求参数随之反推：区间命中某预设时发语义参数 `window=7d|today|yesterday|30d`，其余发 `window=custom&from=…&to=…`。
- 手选出的区间**正好等于**某个预设时，该预设按钮呈按下态（`aria-pressed=true`）——框、按钮、请求三者永远一致。
- 可选范围 = 今天往前 89 天 ~ 今天（遥测保留期 90 天）；越界日在日历中**禁用不可点**。
- **后端接口零改动**：`/api/stats` 的 `window` 参数语义、响应结构、保留期校验全部保持原样。额外补一条 Go 单测，把"预设窗口 ≡ 同区间 custom 窗口"（`since` / `until` / `kind` 三者全等）钉死。
- 纯日期逻辑抽到新文件 `internal/web/assets/rangedate.js`（无 DOM 依赖），进 node 单测；`assets.go` 的 `//go:embed` 列表同步补一项。

## Capabilities

### New Capabilities

（无）

### Modified Capabilities

- `web-usage-stats`: 「the dashboard supports window switching, filtering and refresh」这条 requirement 整体重写——区间控件由两个原生日期框改为单个区间框，预设与自定义区间由"互斥清空"改为"同一组日期的两种取法"，并新增日历弹层的选择/取消/越界禁用等场景。

## Impact

**前端（`internal/web/assets/`）**
- `index.html`：删两个 `label.field.date`，新增区间框 `#f-range` 与日历弹层 `#range-pop`
- `rangedate.js`（**新增**）：预设表、区间↔预设匹配、日期加减、格式化（无 DOM 依赖）
- `usage.js`：日历渲染 + 弹层交互；改写 `applyWindow` / `syncPresets` / `buildQuery` / 区间校验
- `style.css`：区间框、日历弹层、响应式（<640px 弹层改单月视图）
- `../assets.go`：`//go:embed` 列表新增 `assets/rangedate.js`（embed 是显式枚举，漏加直接 404）

**测试**
- `internal/web/jstest/rangedate.test.mjs`（**新增**）：日期纯逻辑 node 单测
- `internal/web/e2e/console.test.mjs`：改 1 条旧断言（"点预设后起始日期应清空"），新增区间框文本 / 预设请求参数 / 弹层选择与确定 / 取消不生效 / 手选命中预设 / 越界日禁用 / 框内区间与后端桶区间一致等用例
- `internal/web/server_test.go`（或同包新文件）：预设窗口 ≡ 同区间 custom 窗口的等价性单测

**文档**
- `CHANGELOG.md`：`[Unreleased]` 段补记（与代码同一个 commit）
- `openspec/specs/web-usage-stats/spec.md`：归档时整条替换被修改的 requirement

**不受影响**
- `/api/stats` 的对外契约（参数、响应、错误码）、CLI `ccl stats`、遥测存储与保留期策略
