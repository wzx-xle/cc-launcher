## Why

用量视图（`/ui` 的「用量」页）有两个互相别扭的地方。

### 一、趋势图要悬停到"具体分段"才看得到明细

柱子是 4 段堆叠（输入 / 输出 / 缓存写入 / 缓存读取），每段**各挂一个 tooltip**。本机实测的数据里 **缓存读取（橙）一家独大**（522M 总 token 里 507M 是缓存读取），输入（蓝）被压成柱子底部一条 2px 的缝 —— 想看输入是多少，得把鼠标精确移到那条缝上。`attachSegTip` 挂的是**段**，不是柱。

dataviz 的交互规范说得很直接：**"One tooltip, every series"** —— 悬停某个 X 时，读数要一次给出该 X 上的**所有**序列，指针不必落在某条线或某个色块上。

### 二、筛选是子串匹配，命中的是"一堆"而不是"一个"

本机实测（`~/.cc-launcher/telemetry.db`）：

| provider | session 数 |
|---|---|
| `minimax-m3` | 38 |
| `minimax-m3.1-flash` | 16 |
| `minimax-m3-stliu14` | 7 |
| `minimax-me` | 3 |
| `minimax` | 2 |

在筛选框输入 `minimax`（子串匹配）→ **5 个 provider 全部命中**。用户以为自己选了一个，实际拿到的是一堆 —— "用量"数字对不上"提供商占比"里看到的任何一个条目。项目同理：输入 `manage` 会同时命中 `community-management` 和 `system-manage`。

## What Changes

- **趋势图合并成单面板**（token 堆叠柱 + cost 折线画在**同一个坐标系**，左轴 token / 右轴 cost）。现在上下两个面板各占一段，折线还用的是 `--series-1`（和"输入"柱同色），容易被误读成第 5 个 token 分量。
- **悬停整根柱子 → 一次给出该桶的全部明细**：输入 / 输出 / 缓存写入 / 缓存读取 / 总 token / cost / 会话数。折线点悬停给同样的内容。
- **cost 折线换成中性墨色 + 2px 表面 halo**（叠在柱子上也读得出），右轴单独标注。
- **筛选从子串匹配改成精确匹配**：项目按**项目名**（cwd 的 basename）精确匹配，提供商与模型按**完整值**精确匹配；`ccl stats --project/--provider/--model` 同步（共用同一份过滤实现）。
- **顺手修一个真 bug**：`likeArg` 只转义了 `%`、没转义 `_` —— SQLite 的 `_` 匹配任意**单个**字符，项目名 `my_project` 会匹配到 `myXproject`。改精确匹配时一并修掉。

不是 breaking change 之外的部分：精确匹配是**语义收窄**（原来能匹配的更少了），但原来那种"输入一个前缀拿到 5 个 provider"的行为本来就不是用户想要的。CLI 的 `--provider` 语义同步收窄，记在 CHANGELOG。

## Capabilities

### New Capabilities
（无）

### Modified Capabilities
- `web-usage-stats`：改写 "the dashboard exposes a JSON stats endpoint"（三个筛选参数从子串改精确 + 补项目名的语义）、改写 "the dashboard page renders the usage overview"（趋势图合并成单面板双轴 + 悬停一次给出全部明细）
- `stats-query`：改写 "ccl stats prints a table of session usage"（`--project` 子串→按项目名精确）、改写 "ccl stats groups and filters by model"（`--model` 子串→精确）、改写 "ccl stats reports and filters by the session's provider"（`--provider` 子串→精确）
- `time-buckets`：改写 "ccl stats --day N prints a time-bucket aggregate table"（"同样的子串语义"→同样的精确语义）

## Impact

- **代码**：`internal/stats/query.go`（`filterClause` + 新增 `escapeLike` / 项目名归一，删 `likeArg`）、`internal/stats/count.go`（**第二份过滤实现** —— 改用共用的 `filterClause`）、`internal/stats/bucket.go`（注释）、`cmd/cc-launcher/statscmd.go`（flag 文案）、`internal/web/assets/usage.js`（`renderTrend` 重写 + tooltip 内容）、`internal/web/assets/index.html`（placeholder）、`internal/web/assets/style.css`（hover 反馈）
- **数据**：无（只读查询，不改库、不改 schema）
- **外部行为**：`GET /api/stats` 与 `ccl stats` 的三个筛选参数语义收窄；趋势图由上下双面板变为单面板双轴；悬停整根柱即出全部明细
- **性能**：项目过滤从"前缀可走索引"变成"后缀匹配 + REPLACE" → 用不上 `idx_sessions_cwd_time`，走全表扫。库是 5 MB / 200 来个 session 量级，实测无感（改动后本机实测对比）
- **已知取舍**：单面板双 y 轴是图表的"第一大反模式"（两个刻度的相对位置是任意的，会暗示数据里没有的关联）—— 用户明确要求合并，实现时用**独立标注的右轴 + 与柱区分开的墨色 + 表面 halo** 把误导性压到最低
