## 1. stats 层：共用的总量与缓存占比（design D1）

- [x] 1.1 在 `internal/stats/query.go` 给 `SessionStats` 加两个方法：
  - `TotalTokens() int64` = 输入 + 输出 + 缓存读 + 缓存写
  - `CacheRatio() (float64, bool)` = (缓存读 + 缓存写) / 总量；总量为零时返回 `(0, false)`（**无定义 ≠ 0**）
- [x] 1.2 在 `internal/stats/bucket.go` 给 `BucketRow` 加**同样语义**的两个方法（`BucketRow` 的字段名与 `SessionStats` **相同** —— `CacheCreate` / `CacheRead`）
  - 两套方法共用一个私有的计算函数，避免以后改一边忘了另一边
- [x] 1.3 单测：`TotalTokens` 是四类之和；`CacheRatio` 在总量为零时 `ok == false`；非零时比值正确（四舍五入到 4 位小数比较，避免浮点误差让测试flaky）
- [x] 1.4 单测：两个结构的 `CacheRatio` 对**同样的四类数值**给出**同样的结果**（防止两套实现分叉）

## 2. CLI：两张表各加一列（design D2/D3/D9）

- [x] 2.1 在 `internal/stats/format.go` 加 `humanizeRatio(r float64, ok bool) string`：一位小数百分比（`97.2%`）；`ok == false` 时返回 `-`（**ASCII 占位符**，终端表格要对齐）
- [x] 2.2 `FormatTable`（明细表）加 `CACHE_PCT` 列，**加在末尾**；既有列顺序一个字不动
  - 值来自 1.1 的 `SessionStats.CacheRatio()`
  - 总量行（TOTAL）用合计行的 `CacheRatio()`
- [x] 2.3 `FormatBucketTable`（桶表）加 `CACHE_PCT` 列，**加在末尾**（既有列 `BUCKET/SESSIONS/IN/OUT/CACHE_CRE/CACHE_READ/TOKENS` 顺序不动）
  - 值来自 1.2 的 `BucketRow.CacheRatio()`
- [x] 2.4 单测：明细表与桶表的表头都含 `CACHE_PCT`；列顺序是既有列 + `CACHE_PCT` 在末尾
- [x] 2.5 单测：已知四类数值 → 输出 `97.2%`；全零行 → 输出 `-`（**不是** `0%`）
- [x] 2.6 单测：`--json` 输出每个 session 多一个 `cache_ratio` 字段（既有字段一个不少、一个不多 —— 键集断言）
  - **实现绕路**：`SessionStats` 上已有 `CacheRatio()` 方法，同名不能共存 → 用**嵌入包装**（`jsonSession` / `jsonBucketRow`）在输出边界加字段，不污染内部模型
  - CLI 的 JSON 路径原本直接 `json.MarshalIndent(result)`（`stats.FormatJSON` 是生产死代码）→ 改为调用 `stats.FormatJSON`，输出结构一致，只多这一个字段

## 3. web 后端：`/api/stats` 响应加字段（design D4）

- [x] 3.1 `internal/web/server.go`：`apiTotals` 加 `CacheRatio float64`；`apiSession` 加 `CacheRatio float64`；`apiBucket` 加 `CacheRatio float64`
  - 值来自 1.1 / 1.2 的共用方法
  - 总量为零时给 **0**（字段必须在，结构化数组里缺字段会让前端到处判空）
- [x] 3.2 `apiShare` **不加** `CacheRatio`（design D5：占比图不显示缓存占比）
- [x] 3.3 单测：响应里 `totals` / `sessions[]` / `buckets[]` 各带 `cache_ratio`；`projects` / `providers` / `models` **不带**
  - 用**双向键集断言**（多一个或少一个都红）

## 4. web 前端与样式：三处显示缓存占比 + 内容区放宽（design D6/D7/D8/D9/D11）

- [x] 4.1 `internal/web/assets/usage.js` 的 `renderKpis`：加第 7 张卡「缓存占比」，**放在「缓存读取」之后**
  - 用既有 `fmtPct`（一位小数），不新写格式化
  - 窗口总量为零时显示占位符 `—`（**不是** `0%`）
- [x] 4.2 `renderKpis` 里「总词元」卡的口径：`totalTokens(t)` 是四类之和 —— 与新的 `cache_ratio` 口径一致（缓存占比的分母就是它），**确认两者不是两个分母**
- [x] 4.3 趋势图的悬停读数：加一行「缓存占比」，**紧跟在总量之后**、各类型明细之前
  - 总量仍是第一行（既有 requirement）
  - 桶总量为零时该行显示 `—`
  - 各类词元的零值行照旧省略；**缓存占比行不省略**（它是派生指标，省略就回到"读者自己心算"）
- [x] 4.4 `renderSessions` 的表头 `cols` 加「缓存占比」，**加在末尾**
  - 数字列的右对齐判断是 `i >= 4` —— 新列索引更大，自动继承 `num` 类 ✓
  - 每行的缓存占比由该行自己的词元算；总量为零 → `—`
- [x] 4.5 **占比图不动**（`renderShare` 不改）：单系列条形图回答"谁用得多"，要塞占比就得改成堆叠（design D5）
  - 加一条测试断言占比图的输出里**没有**缓存占比
- [x] 4.6 `internal/web/jstest/` 加单测：KPI 卡 / tooltip / 明细表三处的缓存占比显示，含占位符分支
  - 百分比**一位小数**（CLI 与 web 一致 —— `97.2%` 不是 `97%`）
- [x] 4.7 `internal/web/assets/style.css`：`#view-usage` 的 `max-width` 从 **1180px 改成 1400px**（design D11）
  - 1920 视口下两侧空白 370 → 260；占比图单图 383 → 456px；KPI 卡 160 → 191px
  - **providers 视图不动**（它没有限宽，JSON 编辑器越宽越好）
- [x] 4.8 清掉 `.wrap` 的死代码（`style.css` 里那条 `max-width: 1180px`）—— 它现在**没有任何元素在用**（原看板时代的遗留），留着会误导人以为改它能生效；限宽的唯一真源是 `#view-usage`
  - 删之前 grep 一遍确认没有 `class="wrap"` 的元素（只有 `.table-wrap`，是另一个类）

## 5. 测试

- [x] 5.1 Go 侧：第 1 / 2 / 3 节的用例全部跑通
- [x] 5.2 `bin/verify-console-e2e.sh` 加用例：
  - 用量视图的 KPI 区出现「缓存占比」卡
  - 悬停趋势图的柱子，读数里有「缓存占比」行且在总量之后
  - 会话明细表有「缓存占比」列
  - 占比图**没有**缓存占比
  - **1920 视口下 `#view-usage` 的宽度是 1400px**（限宽真的生效了 —— 这条是 CSS 改动，Go 单测验不到）
- [x] 5.3 跑 `gofmt -l`（注释里的引号会被规范化成弯引号 → CI 的 gofmt 步骤变红，vet 和 test 都发现不了）

## 6. 文档与 CHANGELOG

- [x] 6.1 `docs/` 说明「缓存占比」的口径：**(缓存读 + 缓存写) / 总量**，总量 = 四类之和；一位小数；总量为零时是占位符不是 0
- [x] 6.2 `CHANGELOG.md` 的 `[Unreleased]` 段按既有分类记（**与代码同一个 commit**）：
  - **Features** —— `ccl stats` 两张表加 `CACHE_PCT` 列；用量视图补缓存占比（KPI 卡 / 趋势图读数 / 会话明细表）；`GET /api/stats` 响应加 `cache_ratio`
  - 段里**不带版本号**（版本号由 `bin/bump-version.sh` 产生）
- [x] 6.3 在 `provider-usage-summary` 的 design D12 里注明：本 change 已定义 `internal/stats` 的共用计算，那边的用量摘要表**直接调用**，不自己算 —— 两处口径同源

## 7. 衔接

- [x] 7.1 本 change **先做**（design D10）：它定义共用计算
- [x] 7.2 `provider-usage-summary` 的 tasks 加一条："调用 `internal/stats` 的 `TotalTokens()` / `CacheRatio()`，不自己算"
- [x] 7.3 两个 change 都完成后，各自的 spec 里对「缓存占比」的定义**逐字一致** —— 归档前 diff 一遍
  - 实测：两个 change 的三处 spec（provider-usage-summary / usage-cache-ratio 的 web 与 CLI）现在**逐条一致**（分母 / 总量 / 取值域 / 无定义=null / 理由）；措辞也对齐了（`the sum of its input, output, cache read and cache creation tokens`）
  - 实装的 `cache_ratio` 全部走**同一个函数** `stats.RatioPtr`（usage.go / server.go / format.go 共 9 处调用）—— 口径不会分叉
