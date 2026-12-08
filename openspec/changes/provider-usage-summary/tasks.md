## 1. web 层：用量摘要端点（design D1/D3/D4/D5/D6）

- [ ] 1.1 在 `internal/web/usage.go` 写区间计算函数：按 `s.now()` 的时区算出三段半开区间 `[since, until)`
  - today = `[今日 00:00, 明日 00:00)`
  - yesterday = `[昨日 00:00, 今日 00:00)`
  - week = `[本周一 00:00, 明日 00:00)`，周一用 `time.Monday`
  - 上界取"明日 00:00"而不是 now（理由：`resolveWindow` 的既有语义 —— now 会剔掉时钟漂移的行）
- [ ] 1.2 写聚合函数：对三段区间各调一次 `stats.QueryStats`（`Since`/`Until` 显式给、`Buckets` 留 nil、`Provider` 精确等值），取 `Result.Totals` 的四类词元
  - **不统计会话数**（表格里没有这一列，design D6）—— 省掉一次 `CountSessionsInWindow`
  - **不取数据时效**（表格下方不放说明行，design D6/D9）—— **不需要**在 `internal/stats` 加 `LatestCapturedAt`
  - `total` 与 `cache_ratio` **调用 `internal/stats` 的共用方法**（`usage-cache-ratio` change 定义：`SessionStats.TotalTokens()` / `.CacheRatio()`）—— **不自己算**，两处口径必须同源（design D12）
- [ ] 1.3 写 handler `GET /api/providers/{name}/usage`：拼装响应文档（provider / source / dates / windows）
  - provider 名先过 `validProviderName` 白名单（与 `quota.go` 同一道闸 —— `LoadProviderRef` 自己不校验）
  - provider 不存在 → 404 + "provider 不存在"（与其它 provider 端点同一答案）
  - `source` 固定为 `"local-telemetry"`（纯 ASCII）
  - **响应字段清单**：`provider` / `source` / `dates` / `windows`；每个 window：`total` / `input` / `output` / `cache_read` / `cache_creation` / `cache_ratio`。**没有**会话数、**没有**数据时效
- [ ] 1.4 在 `internal/web/server.go` 注册路由 `GET /api/providers/{name}/usage`，与 quota 端点同样走 `s.protect(..., true)`（token 保护）
- [ ] 1.5 单测：三段窗口的区间边界（**周一 / 周日 / 跨月 / 跨年 / 闰日**各一例）；`total == 四类之和`；`cache_ratio == (缓存读+缓存写)/总量`；`total == 0` 时 `cache_ratio == 0`；未知 provider → 404；非法 provider 名 → 404；库里没数据时三段都是 0 且不报错
- [ ] 1.6 单测：区间用**注入的时钟**（`s.opts.Now`）而非 `time.Now()`，让跨午夜/跨周的断言是确定性的（不接受依赖真实时间的测试）
- [ ] 1.7 单测：响应字段清单做成**双向契约** —— 键集恰好相等（多一个字段、少一个字段都红），防止"顺手多返回一个会话数"
- [ ] 1.8 单测：端点**零网络** —— 测试里不启动任何 HTTP server（端点只读本地 db），并在测试注释里写明这条约束

## 2. 前端：用量表（design D2/D8/D9/D10）

- [ ] 2.1 在 `internal/web/assets/providers.js` 加 `renderUsage(host, summary)`：渲染一张无外框表格
  - 表头：`总量` / `输入` / `输出` / `缓存读` / `缓存写` / `缓存占比`（**顺序照此**）
  - 行：`今日` / `昨日` / `本周`（**顺序照此**）
  - 数字用既有 `fmtCompact`，百分比用既有 `fmtPct`（一位小数）
  - 数字列加 `td.num`（右对齐 + `tabular-nums`），表头同样加 `th.num`
  - 不可信数据一律 `textContent`，不 `innerHTML` 拼接（沿用该文件既有约定）
- [ ] 2.2 空数据：窗口内 `total == 0` 时，该行**每个单元格**显示「—」（占位符），不显示 0（design D8）
  - 三行全空时，表格整体保留（表头 + 三行占位），不塌成一句话
- [ ] 2.3 块内**只有表格**：不加底部说明行、不加"数据截至"、不加来源声明（design D9）
  - 「缓存写」列**照常渲染**（它长时间是 0，但**确实有值** —— 讯飞链路 90 天里有 2 天非零，design Context 第 2 条）。曾按"恒为 0"考虑过移除，因为有值而**撤回**
- [ ] 2.4 标题行复用 `.quota-head` / `.editor-head` 的既有合并规则，刷新按钮在标题行最右（既有 requirement：quota 卡的刷新按钮在标题行最右）
- [ ] 2.5 取数：切 provider 时拉一次 + 刷新按钮重拉；**响应必须比对 `renderSeq`**，迟到的响应直接丢弃（既有 requirement "a late response never lands on a newly selected object" —— 不得绕过）
  - 用 LSP `findReferences` 确认 `renderSeq` 的全部使用点，新增分支沿用同一套序号
- [ ] 2.6 端点不可用（404 / 5xx / 网络失败）时**不影响额度块与编辑器**：用量块显示一行提示，其余照常（design D9 的"块内只有表格"只针对**成功**渲染的表格）

## 3. 样式：额度块与用量块并排（design D7/D9）

- [ ] 3.1 `internal/web/assets/style.css` 加 `.provider-cards`（flex row + `align-items: flex-start` + `gap`），把 `.quota-card` 与 `.usage-card` 并排放进去
  - `flex-start` 而非 `stretch`：额度块的 dimension 条数与用量表的行数不同，拉伸会把短的那个撑出空白
  - **不加窄屏堆叠的媒体查询**（design D7：控制台只承诺宽屏）
- [ ] 3.2 `.usage-card` 复用 `.quota-card` 的表面样式（背景/边框/圆角/内边距），不另起一套
- [ ] 3.3 表格本身**零新增 CSS 规则**：仓库既有的 `table` 样式就是无外框（`th/td` 只有 `border-bottom`，无 table 外框、无竖线，见 `style.css:560-581`）。只需确认 `.usage-card` 内的表格**不落进** `.session-table` 那套固定列宽规则
  - 需要限宽时给 `.usage-card table` 加 `width: auto`（按内容宽，不被卡片拉伸），否则数字列在宽卡片里会散开
- [ ] 3.4 深浅色主题下用量表与额度卡观感一致（复用既有 CSS 变量，不硬编码颜色）

## 4. 测试

- [ ] 4.1 `internal/web/jstest/usageformat.test.mjs`：格式化与占位符的纯逻辑单测
  - `fmtCompact` / `fmtPct` 的复用（不是新写的格式化函数）
  - 占位符分支：`total == 0` → 「—」
  - 三行的顺序与表头的顺序（**列名与行名都是契约**，写死断言）
- [ ] 4.2 Go 侧：把 1.5 / 1.6 / 1.7 的用例跑通，且**用例不依赖真实时钟**（注入 `s.opts.Now`）
- [ ] 4.3 `bin/verify-console-e2e.sh` 加用例：提供商视图选中一个 provider → 用量表出现三行六列；切换 provider → 数字跟着变（**不是上一个 provider 的数字**）
  - 浏览器侧断言（Go 单测验不到 DOM 事件链 —— 2026-11-30 的跨设备恢复 bug 就是 API 全绿、页面一点就炸）
- [ ] 4.4 跑 `gofmt -l`（注释里的引号会被规范化成弯引号 → CI 的 gofmt 步骤变红，vet 和 test 都发现不了）

## 5. 文档与 CHANGELOG

- [ ] 5.1 `docs/` 补一节说明用量摘要的**口径与来源**：总量 = 四类之和、缓存占比 = (缓存读+缓存写)/总量、自然周 = 周一至今、数据来自本机遥测（不是厂商账单）
- [ ] 5.2 `CHANGELOG.md` 的 `[Unreleased]` 段记一笔（**与代码同一个 commit**）
  - 分类：Features（新端点 + 新 UI 块）
  - 段里**不带版本号**（版本号由 `bin/bump-version.sh` 产生）
- [ ] 5.3 在 `CHANGELOG.md` 或 design 里留一句指向 `usage-cache-ratio`（另开 change：用量视图补缓存占比），说明两处口径必须一致
