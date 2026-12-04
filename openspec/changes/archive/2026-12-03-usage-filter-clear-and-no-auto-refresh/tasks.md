## 1. 前端结构（internal/web/assets/index.html）

- [x] 1.1 删掉筛选行里的「自动刷新 30s」checkbox（`id="auto"`）与「更新于 …」的 span（`id="generated-at"`）
- [x] 1.2 三个筛选框改成 `label.field > span.field-box > input + button.clear` 结构，`button.clear` 带 `data-clear-for`、可访问名（`aria-label="清空项目筛选"` 之类）与 `hidden`
- [x] 1.3 「刷新」按钮的更新时间由 JS 写进 `title`（悬停可见，不占版面）—— HTML 里**不预置空 `title`**：空属性会让 Chrome 弹一个空白提示框，比没有提示更糟

## 2. 样式（internal/web/assets/style.css）

- [x] 2.1 `.filters .field` 改成 `flex: 1 1 12em; min-width: 11em`，`.field-box` 改 `position: relative; flex: 1 1 auto; min-width: 0`
- [x] 2.2 `.filters input[type="text"]` 的 `width: 9.5em` 改 `width: 100%`，加 `padding-right` 给框内的 × 留位
- [x] 2.3 `.clear` 按钮样式：绝对定位在框内右侧、hover 变色、小尺寸、与主题色一致 —— **外加 `.clear[hidden] { display: none }`**（作者样式的 `display:inline-flex` 会压过 UA 的 `[hidden]{display:none}`，不显式写这条按钮就永远显着；同 `.sidebar[hidden]` / `.view[hidden]` 的坑）

## 3. 逻辑（internal/web/assets/usage.js）

- [x] 3.1 删掉自动刷新的全部实现：`state.auto`、`timer`、`scheduleAuto()`、`#auto` 的 change 监听、`deactivate()` 里的定时器清理、`render()` 里的 `generated-at` 写入
- [x] 3.2 改掉文件顶部注释里"停掉自动刷新定时器"那段说明（否则注释会骗人）
- [x] 3.3 `render()` 里把 `更新于 <时间>` 写进「刷新」按钮的 `title`
- [x] 3.4 三个筛选框的防抖计时器从闭包变量改成按 id 存表（`timers[id]`），输入时同步清空按钮的显隐
- [x] 3.5 清空按钮的点击处理：清空输入框 → 重置该条 `state` 键 → `clearTimeout(timers[id])` 掐掉待触发的防抖 → `load()` → 焦点回到输入框

## 4. 测试

- [x] 4.1 `internal/web/assets_test.go`：删掉 `id="auto"` / `id="generated-at"` 的存在性断言，补三个 `data-clear-for` 断言；另加**反向断言**（`id="auto"` / `id="generated-at"` / 「自动刷新」字样都不该再出现）
- [x] 4.2 `internal/web/e2e/console.test.mjs`：「用量视图：所有按钮点一遍都不报错」改成只点**可见**按钮（清空按钮空值时是 `hidden`，Playwright 点不可见元素会超时）
- [x] 4.3 e2e 新增用例：输入筛选词 → 清空按钮出现 → 点它 → 输入框变空、按钮消失、请求不再带该筛选参数
- [x] 4.4 e2e 新增断言：用量页停留一段时间不再周期性发 `/api/stats` 请求（去掉自动刷新）—— 用 `page.addInitScript` 盯住 `setInterval`（前端现在**一个**定时器都不该注册），比干等 30 秒快且确定
- [x] 4.5 跑 `go test ./...` 与 `bin/verify-console-e2e.sh` 全绿 —— **e2e 连跑 3 轮，每轮 24/24**
- [x] 4.6 **修 e2e 里一处时序竞态**（`会话视图：整项目删除（确认框要报 memory 文件数）` 间歇性红）：用例**按下标**点左栏项目，而左栏按 TotalSize 排序 —— 前一条用例删掉 45MB 巨型会话后 TotalSize 变 → 顺序翻转 → 点到的项目跟断言的不是同一个（实测：期望 24 个 memory 文件，点到的却是另一个项目的 5 个）。改成**按项目 ID 定位**（`data-project-id`，与顺序无关）+ 删除后**等前端与服务端同步**（左栏「全部」的会话数对上服务端的），不再固定等 1200ms（挪 45MB 进回收站的耗时随机器和数据量变）
- [x] 4.7 **修会话视图状态栏的一处死代码**：`setStatus()` 找 `#sessions-status`，但页面上**从来没有这个 id**（从「会话」视图诞生那天起就没有，`if (!host) return;` 把这条路径吞了）→ **不跟重新渲染的提示永远不显示**（天数填 0、没有可删的会话 —— 用户点了没反应也没解释）。补 `id="sessions-status"`（一行）+ e2e 补一条断言（非法天数要有提示）

## 5. 文档与归档

- [x] 5.1 `CHANGELOG.md` 的 `[Unreleased]` 段记一笔（Features / Compatibility / Tests 分好类）
- [x] 5.2 `openspec archive` 归档本 change，**归档后 diff 一遍主 spec**：逐条 requirement 比对场景数 —— 那条 requirement 改前 8 条场景、改后应为 **11** 条（删 2 条自动刷新、增 5 条），少了的就是被吞的，补回主 spec 和归档里的 delta 两处
  - 实测：归档后主 spec 该条 requirement **11 条场景**（一条没被吞），归档 delta 与主 spec **逐字一致**（只差一个尾部空行），另外 6 条原场景一字未改
