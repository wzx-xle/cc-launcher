## Why

用量页的筛选行现在塞了太多东西：三个筛选框窄到放不下项目名 / 模型名（模型名常常 20+ 字符），右边还挂着「自动刷新 30s」开关和一句常驻的「更新于 …」。

- **自动刷新每 30 秒无差别打一次接口**，而数据源是本地 session 文件 —— 绝大多数轮询回来的数据和上一次一模一样，纯浪费。
- **「更新于 …」常驻占一行**，却只承载了一个时间戳；这个时间戳其实只在用户想确认"这数字是什么时候的"时才有意义，不该天天挂在眼前。
- **三个筛选框没有清空入口**：筛选词打错了只能按住退格逐字删，很容易删漏。

## What Changes

- **BREAKING（仅针对 spec 契约，产品行为不算破坏）**：用量页去掉「自动刷新 30s」开关。数据只在三种时刻重新取数 —— 切回用量视图、点「刷新」、改筛选条件或切时间窗口。不再每 30 秒轮询。
- 用量页去掉常驻的「更新于 …」文字；**更新时间改放进「刷新」按钮的 `title` 属性**（悬停可见），既不占视觉空间，又保住"这数字是什么时候的"这个信号。
- 三个筛选输入框（项目 / 提供商 / 模型）**拉长**：用 flex 平分筛选行剩余宽度，宽屏吃得下长名字，窄屏自然换行、不产生横向滚动。
- 三个筛选输入框**各加一个清空按钮（×）**：输入非空时才出现；点它清空输入框、重置该条筛选、**取消尚未触发的防抖计时器**、立即重新取数。
- 自动刷新的实现（30 秒定时器、开关状态、视图停用时的定时器清理）**一并删除**，不留"看不见但还在跑"的轮询。

## Capabilities

### New Capabilities

（无）

### Modified Capabilities

- `web-usage-stats`：`the dashboard supports window switching, filtering and refresh` 这条 requirement 要求"自动刷新默认开启、间隔 30 秒、可关闭"—— 本 change 取消该要求，并补上筛选框可清空、筛选框宽度、刷新按钮携带更新时间这三项新行为。

## Impact

- `internal/web/assets/index.html` — 删掉自动刷新 checkbox 与「更新于 …」的 span；三个筛选框改为 `label.field > span.field-box > input + button.clear` 结构；「刷新」按钮加 `title`。
- `internal/web/assets/usage.js` — 删 `state.auto` / `timer` / `scheduleAuto()` / `#auto` 监听 / `generated-at` 渲染 / `deactivate` 里的定时器清理；新增清空按钮的显示同步与点击处理；防抖计时器改为按输入框 id 存表，便于清空时掐掉。
- `internal/web/assets/style.css` — `.filters .field` 的 flex 宽度、输入框 `width:100%` 与右侧留白、清空按钮的绝对定位样式。
- `internal/web/assets_test.go` — 移除 `id="auto"` / `id="generated-at"` 的存在性断言，补 `data-clear-for` 断言。
- `internal/web/e2e/console.test.mjs` — 「遍历点按钮」那条改为只点**可见**按钮（清空按钮在空值时隐藏，Playwright 点隐藏元素会超时）；新增一条清空按钮用例。
  - **顺带修掉一处既有的时序竞态**（不是本 change 引入的，但实施时被它绊住）：会话视图那条「整项目删除」用例**按下标**点左栏项目，而左栏按 TotalSize 排序 —— 前一条用例删掉 45MB 巨型会话后顺序翻转 → 点到的项目跟断言的不是同一个。改成按项目 ID 定位 + 等前端与服务端同步，不再固定等 1200ms。
- **后端 API 不变**：`GET /api/stats` 的 `generated_at` 字段保留原样（只是不再常驻显示），`internal/stats` 无需改动。
- `internal/web/assets/sessions.js` — 顺手补 `id="sessions-status"`：`setStatus()` 一直在找这个 id，但页面上从来没有过 → **不跟重新渲染的提示永远不显示**（天数填 0、没有可删的会话 —— 用户点了没反应也没解释）。这不是本 change 引入的，是实施时为了拿到可靠的 e2e 信号才撞出来的既有 bug。
