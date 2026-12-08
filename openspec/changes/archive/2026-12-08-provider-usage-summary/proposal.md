## Why

web 控制台的「提供商」视图里，选中一个 provider 时右侧只显示**额度**（厂商侧的剩余额度），不显示**用量**（这个 provider 已经消耗了多少）。想知道"我今天用了多少""昨天用了多少""这周用了多少"，只能切到「用量」视图 → 用筛选器手选 provider → 再手选区间，三步操作；而「用量」视图是全局看板，单看某一个 provider 时那些占比图和会话明细反而是噪音。

两块信息其实**互补**：额度回答"还能用多少"，用量回答"已经用了多少、消耗得多快"。它们来自完全不同的两个世界（厂商接口 vs 本机遥测），并排放在一起才看得出"额度还剩 60%，但这周已经用掉 43% 词元"这种信号。

口径上有三件事必须先定死，否则界面上会出现**误导性数字**（详见 design D3/D4/D11）：

- **缓存读是输入的 37 倍**（今日实测 36,383,340 vs 989,239）。挑任何一个当"主数字"都会误导 —— 挑计费词元，读者看不到"缓存占了 97%"；挑总词元，缓存命中冒充消耗。**所以不设主数字，改用平级表格列**，让读者自己看构成。
- **"本周"不是"7 天"**：现有 `7d` 窗口是今天往前 6 天。今天是周二（2026-12-08）时，自然周（周一至今）实测 256 万词元，滚动 7 天是 607 万 —— **差 58%**，两者必须区分，不能混用同一个标签。
- **时区**：区间的"今天"必须按**服务端**时区算。前端自己算日期，在跨时区访问（服务器 CST、手机浏览器在别的时区）时会与服务端错位一整天 —— 这类 bug 极难复现、极难排查。

## What Changes

- **R1 —— 新增只读端点 `GET /api/providers/{name}/usage`**：返回该 provider 的今天 / 昨日 / 本周三段用量。三个区间由**服务端**按本地时区计算（自然周 = 本周一 00:00 至今），响应里带上 `today` 与 `week_start` 两个日期，**前端不需要自己算日期**。
- **R2 —— 用量以无外框的表格呈现**：行 = 今日 / 昨日 / 本周，列 = 总量 / 输入 / 输出 / 缓存读 / 缓存写 / 缓存占比。**总量 = 四类之和**、**缓存占比 = (缓存读 + 缓存写) / 总量**，两者都由**后端**算，前端只做格式化。
- **R3 —— 端点零网络**：只读本地遥测库，与 quota 只读端点同一性质（前端会频繁调用它）。
- **R4 —— 响应只含表格用得到的字段**：不含会话数、不含数据时效（表格下方不放说明行，所以界面上没有它们的位置）。连带省掉一次取"最新 metric 时刻"的 SQL。
- **R5 —— 控制台「提供商」视图把用量表放在额度块右侧**：两块并排。**只承诺宽屏** —— 控制台外壳在窄屏本来就打不开（sidebar 固定 348px，无折叠规则），加堆叠断点是给用不上的场景做设计。
- **R6 —— 空数据用「—」而不是 0**：0 说的是"测到了，值是 0"；「—」说的是"这一格没有数据"。
- **R7 —— 表格用不到的字段一律不返回**：会话数、数据时效、精确整数。前端复用既有的 `fmtCompact`（`1.05M` / `989K`）与 `fmtPct`（一位小数），与「用量」视图完全一致。
- **R8 —— 不改变额度链路的任何行为**：额度端点、额度刷新、额度数据文件一律不动。

**另开 change（不在本 change 范围）**：「缓存占比」这个量在用量视图的 KPI 卡、趋势图、占比图、会话明细表里**全都缺席** —— 那些地方只有缓存的绝对值。本 change 只补这一块（`usage-cache-ratio` 负责用量视图那一侧），两处口径必须一致：`(cache_read + cache_creation) / total`，后端算，前端 `fmtPct` 格式化。

不涉及 breaking change：新增端点与新增 UI 块，既有端点、既有字段、既有语义全部不变。

## Capabilities

### New Capabilities

- `provider-usage-summary`：
  - the daemon serves a provider's usage summary over a read-only endpoint（端点契约：路径、零网络、provider 名白名单、响应字段边界）
  - the usage summary reports today, yesterday and the current week（三段区间、自然周、服务端时区、总量与缓存占比的口径）
  - the console shows the usage summary beside the quota of the selected provider（UI 契约：并排、无外框表格、六列三行、占位符、刷新、竞态防护）

### Modified Capabilities

（无）—— 额度链路（`provider-quota` / `quota-read-endpoint`）与用量看板（`web-usage-stats`）都不改。

## Impact

- 代码：
  - `internal/web/usage.go`（新增：端点 handler、区间计算、响应组装）
  - `internal/web/server.go`（新增路由 `GET /api/providers/{name}/usage`）
  - `internal/web/assets/providers.js`（新增：用量表渲染、取数、竞态防护）
  - `internal/web/assets/style.css`（新增：并排布局；表格本身复用既有 `table` 样式，不新增表格规则）
- 新增接口：`GET /api/providers/{name}/usage`（web 控制台自己的 API，与 quota 端点同在 :4318，由同一 token 保护）
- 前端接口：新增一个 JS 单测文件（`internal/web/jstest/usageformat.test.mjs`）
- 外部行为：**新增**一个端点；既有端点与字段不变
- 不影响：Claude Code 的启动链路、provider 的交付（`--settings`）、额度接口的请求形状、遥测的写入路径
- 数据：只读本地遥测库，**不写任何文件**、不发任何网络请求
