## 1. 精确匹配：共用实现（design D1 / D3 / D4）

- [x] 1.1 `internal/stats/query.go`：`filterClause` 改精确语义 —— provider / model 用 `= ?`；project 用「路径最后一段」精确（`(s.cwd = ? OR substr(REPLACE(s.cwd, '\', '/'), -(length(?) + 1)) = ?)`）
- [x] 1.2 **不用 LIKE**（实现与初稿不同，已同步 design D1/D4）：`substr(X, -N)` 取最后 N 个字符做等值比较 —— `_` 不再是通配符、SQLite 的 `LIKE` 大小写不敏感的问题也一起消失，**不需要转义函数也不需要 ESCAPE 子句**（老实现只转义 `%`，`_` 是 SQL 通配符 → `my_project` 会匹配 `myXproject`，那是个真 bug）
- [x] 1.3 新增项目名归一（`filepath.Base` 归一用户输入；输入为空时不过滤）—— 归一在**一处**做，`filterClause` 只管拼 SQL
- [x] 1.4 `Query` / `Filter` 字段注释从「模糊匹配」改为「精确匹配」，并写清 project 匹配的是 basename
- [x] 1.5 `internal/stats/count.go`：`CountSessionsInWindow` **不再自己抄一份 LIKE**，改用 `filterClause(q.Filter(), &args)` —— 抄一份的地方不改就会**静默对不上**（页面上"会话数"与明细行数不一致，且没有任何测试会红）
- [x] 1.6 `internal/stats/bucket.go`：共用 `filterClause` 的注释同步（桶的语义自动跟着变，不改代码）
- [x] 1.7 删除 `likeArg`（用 LSP `findReferences` 确认无其它引用）

## 2. 精确匹配：CLI 与 UI 文案

- [x] 2.1 `cmd/cc-launcher/statscmd.go`：三个 flag 的帮助文案（`按 cwd 子串过滤` → `按项目名精确匹配` 等）
- [x] 2.2 `internal/web/assets/index.html`：三个输入框的 placeholder（`路径子串` → `项目名`；`名称子串` → `提供商名` / `模型名`），并注明是精确匹配

## 3. 趋势图合并成单面板双轴（design D5 / D6 / D7）

- [x] 3.1 `internal/web/assets/usage.js` `renderTrend`：两个面板 → **一个面板**，左轴 token（柱）、右轴 cost（线），左右各带单位刻度
- [x] 3.2 cost 折线：2px、**中性墨色**（`var(--text-secondary)`，不再用 `--series-1` —— 它和"输入"柱同色）+ **2px 表面色 halo**（叠在柱子上也读得出）
- [x] 3.3 **命中区改成整根柱子**：每根柱挂一个透明矩形覆盖完整堆叠范围；**删掉段级 `attachSegTip`**
- [x] 3.4 tooltip 内容：该桶的**全部**明细（输入 / 输出 / 缓存写入 / 缓存读取 / 总 token / cost / 会话数）；折线点给同样的内容
- [x] 3.5 hover 反馈：命中的柱子提亮（指针移上去图形要有反应）
- [x] 3.6 legend 加 cost（**短线色标**，不是方块 —— 与线型一致）
- [x] 3.7 `internal/web/assets/style.css`：hover 提亮样式 + 成本线颜色 token

## 4. 测试

- [x] 4.1 `internal/stats`：精确语义测试 —— provider 精确（`minimax` 不再命中 `minimax-m3`）、model 精确、project 按 basename 精确
- [x] 4.2 `internal/stats`：`_` / `%` 不再当通配符（`my_project` 不匹配 `myXproject`）
- [x] 4.3 `internal/stats`：**明细行数 == `CountSessionsInWindow`**（过滤条件变化时必须一致 —— 这是"两份过滤实现分叉"的守门人）
- [x] 4.4 `internal/stats`：桶与明细在精确过滤下选同一批会话
- [x] 4.5 e2e（`internal/web/e2e/console.test.mjs`）：悬停柱子 → readout 含四个 token 分量 + cost + 会话数；图表是单面板（右轴存在）
- [x] 4.6 **变异测试**：`filterClause` 改回子串 → 4.1/4.3 必须红；`count.go` 换回自抄 LIKE → 4.3 必须红

## 5. spec 与收尾

- [x] 5.1 `openspec validate --strict` 通过
- [x] 5.2 `CHANGELOG.md` 的 `[Unreleased]` 段记下这次改动（含"精确匹配是语义收窄"的 Compatibility 说明）
- [x] 5.3 本机实测：`ccl stats --provider minimax` 只命中 `minimax`（2 个 session）；web 筛选框输入 `minimax` 同样只命中一个；趋势图悬停任意位置出全部明细
- [x] 5.4 截图对比改前 / 改后（趋势图）
- [x] 5.5 `openspec archive usage-trend-combo-exact-filter` —— 归档后**逐条 diff 主 spec**：比对本 change 的 6 个 MODIFIED requirement 场景数，少的被吞的要补回主 spec 与归档 delta 两处
