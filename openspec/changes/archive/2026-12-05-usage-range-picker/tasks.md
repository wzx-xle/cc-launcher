## 1. 纯逻辑模块（无 DOM，进 node 单测）

- [x] 1.1 新建 `internal/web/assets/rangedate.js`：预设表（`today`/`yesterday`/`7d`/`30d` → from/to 解析式）、`resolvePreset(window, today)`、`matchPreset(from, to, today)`（命中返回预设名，否则 null）、`parseDay` / `dayStr` / `shiftDay`（**本地日历日**，禁用 `toISOString()`）、`formatRange(from, to)`（`YYYY/MM/DD - YYYY/MM/DD`，单日不重复）
- [x] 1.2 `internal/web/assets.go` 的 `//go:embed` 列表加 `assets/rangedate.js`；`internal/web/assets/index.html` 加 `<script src="/ui/rangedate.js?v=__ASSET_VERSION__">`（**排在 `usage.js` 之前**）
- [x] 1.3 新建 `internal/web/jstest/rangedate.test.mjs`：预设表四个入口、命中/不命中匹配、跨月跨年加减、格式化（单日/区间）、保留期边界（今天 / 今天-89）；确认 `go test ./internal/web/` 会真的跑到它（`jstest_test.go` 的包装）

## 2. 后端等价性（只加测试，不改行为）

- [x] 2.1 `internal/web/` 加 Go 单测：`resolveWindow` 对 `today`/`yesterday`/`7d`/`30d` 与**同区间**的 `custom(from,to)`，`since` / `until` / `kind` 三者全等（design D5 的表格逐行断言）
- [x] 2.2 `go test ./internal/web/...` 绿

## 3. 区间框（HTML + CSS）

- [x] 3.1 `index.html`：删掉两个 `label.field.date`（`#f-from` / `#f-to`），新增区间框 `<button type="button" id="f-range">`（日历图标 + 文本 + 下拉箭头）与日历弹层容器 `#range-pop`
- [x] 3.2 `style.css`：区间框样式、弹层样式、日期格三态（普通 / 区间内高亮 / 起点 / 终点实心）、越界日灰显、hover 预览态、响应式（<640px 单月 + 弹层右对齐）

## 4. 日历弹层交互（usage.js）

- [x] 4.1 `state` 改造：`from`/`to` 成为唯一真源（初始化为 7 天区间），去掉"预设与自定义互斥"的用法
- [x] 4.2 月历渲染：双月并排（窄屏单月）、月份翻页（`‹ ›` 一次翻 2 个月 / 窄屏 1 个月）、`[今天]` 跳转、「跳到终点」箭头（终点不在当前视图时可见）
- [x] 4.3 草稿交互：点第一次定起点、点第二次定终点（终点 < 起点自动交换）、hover 预览区间、点「确定」才写回并取数、「取消」/ Esc / 点弹层外部**完全丢弃草稿**
- [x] 4.4 越界日禁用：可选范围 = 今天-89 ~ 今天，越界日灰掉且点击无反应
- [x] 4.5 预设按钮：点击立即生效（写 `from`/`to` → 取数 → 框里显示具体日期）；`syncPresets` 改为**按区间匹配**（手选命中某预设 → 该按钮 `aria-pressed=true`）
- [x] 4.6 `buildQuery` 改为按生效区间反推参数：命中预设 → `window=<preset>`；否则 → `window=custom&from=&to=`
- [x] 4.7 无障碍：区间框 `aria-haspopup="dialog"` / `aria-label`、弹层 `role="dialog"`、日期格 `aria-label="2026年11月28日"` 与 `data-date="2026-11-28"`、Esc 关闭后焦点归还区间框
- [x] 4.8 清理旧代码：删掉 `f-from` / `f-to` 相关的 `syncRangeBounds` / `onRangeInput` / 旧的 range 防抖逻辑（`rangeTimer` 的新语义：确定后立即取数，不再需要 350ms 防抖）

## 5. e2e（`internal/web/e2e/console.test.mjs`）

- [x] 5.1 改旧断言「点预设后起始日期应清空」→「点预设后区间框显示该预设对应的具体日期」
- [x] 5.2 新增用例：区间框初始文本（7 天区间）/ 点预设后文本与请求 URL（`window=7d`）/ 弹层选起止 → 确定 → 请求 `window=custom&from=&to=` / 取消后文本不变且不发请求 / Esc 同上 / 终点早于起点自动交换 / 手选命中 7 天 → 按钮按下且请求 `window=7d` / 越界日 `disabled` / **框内区间 == 后端返回桶的日期范围** / 最早可选日可正常取数（不被 400）
- [x] 5.3 `bin/verify-console-e2e.sh` 全绿（容器内跑）

## 6. 收尾

- [x] 6.1 `go build ./... && go vet ./... && go test ./...` 全绿
- [x] 6.2 `CHANGELOG.md` 的 `[Unreleased]` 段补记（**与代码同一个 commit**；按既有分类，格式用 `2026/12/04 - 2026/12/10` 这种斜杠区间）
- [x] 6.3 归档后 diff 主 spec：逐条比场景数（该 requirement 归档前 17 个场景 → 归档后应为 26 个），少的就是被 MODIFIED 吞掉的，补回主 spec 与归档 delta 两处
- [x] 6.4 `openspec archive` 归档（用户确认后再执行）
