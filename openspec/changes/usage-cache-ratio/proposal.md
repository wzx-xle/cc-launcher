## Why

「缓存占比」这个量在**六个界面里有五个缺席**。

| 界面 | 缓存绝对值 | 缓存**占比** |
|---|---|---|
| `ccl stats` 明细表 | ✅ IN/OUT/CACHE_CRE/CACHE_READ | ❌ |
| `ccl stats` 桶表 | ✅ CACHE_CRE/CACHE_READ | ❌ |
| 用量视图 KPI 卡 | ✅ 缓存写入 / 缓存读取 | ❌ |
| 用量视图趋势图 tooltip | ✅ 四类明细 + 总量 | ❌ |
| 用量视图占比图 | ✅ 单系列 token 数 | ❌（另说，见 D5） |
| 用量视图会话明细表 | ✅ 四类词元 | ❌ |

**为什么这个量值得单独存在**：Claude Code 的用量里，缓存命中占绝对主导 —— 实测本机三个窗口的缓存占比都在 97% 上下（今日 97.2% / 昨日 97.5% / 本周 97.4%）。这个事实目前**只以绝对值的形式散落在各处**，读者要自己拿"缓存读 36M / 总量 37M"做除法才能看出来。

而它恰恰是最容易被误读的那个量：缓存命中**几乎不花钱**，输出 token 才贵。一个只看绝对值的人，会以为"我今天用了 3700 万词元，额度怎么掉这么快"。

**没有占比，缓存就不是一个"可读的量"，只是一串需要心算的大数字。**

（`provider-usage-summary` change 已经在提供商视图的用量摘要表里加了这一列 —— 但那只是六分之一。）

## What Changes

- **R1 —— 口径统一到一处**：新增 `internal/stats` 的共用计算 —— **总量 = 输入 + 输出 + 缓存读 + 缓存写**，**缓存占比 = (缓存读 + 缓存写) / 总量**。CLI 与 web 共用同一份实现，**杜绝两处各算各的**。
- **R2 —— `ccl stats` 两张表各加一列 `CACHE_PCT`**：明细表与桶表都加，值是一位小数的百分比；总量为零时显示 `-`（ASCII 占位）。
- **R3 —— 用量视图 KPI 区加一张「缓存占比」卡**，放在「缓存读取」之后。
- **R4 —— 趋势图的悬停读数加一行「缓存占比」**，紧跟在总量之后（总量仍是第一行）。
- **R5 —— 用量视图会话明细表加一列「缓存占比」**。
- **R6 —— `GET /api/stats` 的响应加 `cache_ratio` 字段**：`totals`、每个 session 行、每个 bucket 各带一个。
- **R7 —— 占比图（按项目/提供商/模型）不加缓存占比**：它是**单系列**条形图，长度回答"谁用得多"；要塞占比就得改成堆叠（长度=总量、颜色=构成），那是另一个设计，且会让三张图一起变形。
- **R8 —— 总量为零时，百分比是"无定义"而不是 0**：CLI 显示 `-`，web 显示 `—`，**语义一致、符号按介质适配**（终端 ASCII vs 网页中文排版）。
- **R9 —— 用量视图的内容区限宽从 1180px 放宽到 1400px**：1920px 视口下内容区只占 1180px，**两侧各空 370px（合计 740px）**，白白浪费。新增的「缓存占比」列又会让每列再窄 12% —— 放宽后每列宽 ~19%，占比图单图从 383px 变 456px（横向条形图更好读），KPI 卡从 160px 变 191px。**providers 视图不动**（它的 JSON 编辑器越宽越好）。

不涉及 breaking change：所有新增都是**新增字段 / 新增列**。既有字段的语义不变，既有列的顺序不变（新增列一律加在末尾）。

## Capabilities

### New Capabilities

（无）

### Modified Capabilities

- `stats-query`：
  - 改写 "ccl stats prints a table of session usage" —— 表格加 `CACHE_PCT` 列
- `web-usage-stats`：
  - 改写 "the dashboard exposes a JSON stats endpoint" —— 响应加 `cache_ratio` 字段
  - 改写 "the dashboard page renders the usage overview" —— KPI 卡 / 趋势图读数 / 会话明细表带缓存占比；占比图明确**不带**

## Impact

- 代码：
  - `internal/stats/`（新增总量与缓存占比的共用计算；`SessionStats` 与 `BucketRow` 各自能取到）
  - `internal/stats/format.go`（CLI 两张表加列 + 百分比格式化）
  - `internal/web/server.go`（`/api/stats` 的 DTO 加字段）
  - `internal/web/assets/usage.js`（KPI 卡、趋势图读数、会话明细表）
  - `internal/web/assets/style.css`（`#view-usage` 的限宽 1180 → 1400；清掉已无人使用的 `.wrap` 规则）
- 外部行为：
  - `ccl stats` 文本表格**加一列**（`CACHE_PCT`）
  - `ccl stats --json` 的每个 session 对象**加一个字段**（`cache_ratio`）
  - `GET /api/stats` 的响应**加字段**（`totals` / `sessions[]` / `buckets[]` 各带 `cache_ratio`）
- 兼容：全部是新增，既有消费者的解析不受影响；既有列的顺序不变
- 不影响：额度链路、provider 的交付、遥测的写入路径、`provider-usage-summary` 的端点契约
- 依赖：本 change **先做** —— 它定义 `internal/stats` 里的共用计算，`provider-usage-summary` 随后直接调用，两处不会分叉
