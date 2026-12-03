## Context

### 过滤：一份实现，一份拷贝

`internal/stats/query.go` 的 `filterClause` 是**唯一**该产出过滤 SQL 的地方 —— 明细路径（`buildSessionStatsSQL`）与桶路径（`queryBucketSessionsCount` / `queryBucketTokensSum`）都调它。`stats-bucket-filter` change 刚把这两条路径统一到这一个函数上。

但 `internal/stats/count.go` 的 `CountSessionsInWindow` **自己抄了一份**：

```go
where += " AND s.cwd LIKE ?"
args = append(args, likeArg(q.Project))
// ... model / provider 各抄一遍
```

它的注释写着"过滤条件与 QueryStats 相同，保证数字对得上" —— 靠的是**人工同步**，不是代码保证。这次要改匹配语义，抄一份的地方不改就会**静默对不上**（页面上"会话数"和明细行数不一致）。

### 库里的值与界面上的值不是一回事

| | 库里 (`sessions`) | 界面显示 |
|---|---|---|
| 项目 | `cwd` = **完整路径**（`/home/zxwang/workspace/golang/cc-launcher`） | `filepath.Base(cwd)` = `cc-launcher` |
| 提供商 | `provider` = `minimax-m3` | 同左 |
| 模型 | `model` = `MiniMax-M3[1m]` | 同左 |

`PROJECT` 列、`projects` 占比分解都是按 **basename** 算的（`projectName()`）。所以"项目的精确匹配"必须匹配 **basename**，否则用户输入界面上看到的 `cc-launcher` 却永远匹配不上（库里存的是完整路径）。

### 图表：两个面板 + 段级 tooltip

```
token 面板（190px）      cost 面板（96px），中间 40px 断缝
┌──────────────┐        ┌──────────────┐
│ ▓▓ (4 段堆叠) │        │   ╱╲    ╱╲   │  ← 折线
└──────────────┘        └──────────────┘
   每段各挂一个 tooltip → 悬停必须精确落到那一小段
```

本机实测：缓存读取占 507M / 522M → 输入段是 2px 宽的缝。

## Goals / Non-Goals

**Goals:**

- **G1** 悬停**整根柱子** → 一次给出该桶的全部明细（4 个 token 分量 + 总 token + cost + 会话数）。
- **G2** 趋势图合并成**一个面板**：柱与线同坐标系，左右各一根轴且各自标注。
- **G3** 三个筛选器（项目 / 提供商 / 模型）改成**精确匹配**，web 与 `ccl stats` **共用同一份实现**。
- **G4** 修掉 `_` 未转义的 LIKE 通配符 bug。
- **G5** spec 把新语义写成契约（web / CLI / 桶表三处都要一致）。

**Non-Goals:**

- **NG1** 不给 `sessions` 表加 `project` 列（不迁 schema）。理由见 D2。
- **NG2** 不做 IPv6 / 不动其它视图（提供商 / Claude / 会话）。
- **NG3** 不改"按项目/提供商/模型占比"那三张横条图（它们不是趋势图，且不受合并影响）。
- **NG4** 不给筛选框做下拉选择 —— 占比分解返回的是**已过滤后**的结果，拿它填下拉是循环依赖（筛完 provider，占比里就只剩那一个 provider 了）。
- **NG5** 不改 `ccl stats` 的窗口语义、桶的归桶键等其它统计口径。

## Decisions

### D1 —— 精确匹配：provider / model 用 `=`，project 用「路径最后一段」精确

```sql
-- provider / model：库里就是这个值，直接等值
AND s.provider = ?
AND s.model    = ?

-- project：库里是完整路径，界面显示的是 basename
AND (s.cwd = ? OR substr(REPLACE(s.cwd, '\', '/'), -(length(?) + 1)) = ?)
     ↑ 相对路径的 cwd      ↑ 取路径最后 (len+1) 个字符，与 "/<项目名>" 比
```

**为什么 project 要特殊处理**：库里存 `/home/x/golang/cc-launcher`，用户看到并输入的是 `cc-launcher`。等值匹配 `s.cwd = 'cc-launcher'` 永远不成立。

**为什么用 `substr` 的负起点而不是 `LIKE '%/名字'`**：`substr(X, -N)` 取 X 的**最后 N 个字符**，与 `"/" || 名字` 比 —— 这就是"路径末段精确等于"，而且：

| | `LIKE '%/名字'` | `substr(..., -(len+1)) = '/名字'` |
|---|---|---|
| `_` 当通配符 | ✗ `my_project` 会匹配 `myXproject` | ✓ 纯字符串比较 |
| 大小写 | ✗ SQLite 的 `LIKE` 对 ASCII **默认不区分大小写**（`CC-Launcher` 会命中 `cc-launcher`） | ✓ `=` 是 BINARY 比较，区分大小写 |
| 转义 | 要 `ESCAPE` 子句 + 转义 `\ % _` 三个字符 | 不用转义，一个字符都不用 |

实测 11 个用例（含 Windows 路径、相对路径、大小写、`_`）全部符合预期。

**为什么 `REPLACE(s.cwd, '\', '/')` 要在 SQL 里做**：Windows 上 cwd 是 `C:\Users\x\project`，`\` 不是路径分隔符的通用写法也不该在 pattern 里硬编码。归一化成 `/` 之后，一条表达式覆盖两种平台。

**代价**：用不上 `idx_sessions_cwd_time`（前缀索引对末段比较无效）→ 全表扫。库是 5 MB / 200 来个 session，实测无感。

**输入值先取 basename**：用户在框里可能粘一整条路径（`/home/x/golang/cc-launcher`），归一成 `cc-launcher` 再去比 —— 与界面上显示的值同构。归一在 `Filter()` 里做（**一处**），`filterClause` 只管拼 SQL。

### D2 —— 不加 `project` 列（记录被否掉的方案）

| 方案 | 否掉的理由 |
|---|---|
| **`sessions` 加 `project` 列**（basename） | 最干净（`s.project = ?`，可索引）。但要改 schema（`user_version` 3→4）+ 迁移 + 回填存量行 + 改 collector 的写入路径 —— 改动面从一个过滤函数扩到 daemon 的存储层。收益（索引）在 5 MB 的库上是零。**下次真的要加时再说。** |
| **SQL 里算 basename**（`reverse` / `instr` 技巧） | SQLite 有 `reverse()`（3.35+），但 driver 版本要确认，且拼出来的表达式没人读得懂；"以 `/名字` 结尾"更直白。 |
| **Go 层过滤** | 桶是 SQL 聚合，Go 层过滤不了 → 明细与桶的语义必然分叉（`stats-bucket-filter` 刚修好的坑）。 |

### D3 —— `count.go` 改用共用的 `filterClause`（消除第二份实现）

```go
where += filterClause(q.Filter(), &args)   // 不再自己抄 LIKE
```

**为什么现在必须做**：不改匹配语义的话，抄一份的地方不改 → "会话数"与明细行数对不上，而且**没有任何测试会红**（两边各自都有测试，各自都"对"，只是对得不一样）。

这是 `stats-bucket-filter` 那次的同类病：**断言只查"该有的有"，漏查"该跟着变的有"**。这次补一条断言：过滤条件改变时，明细行数与 `CountSessionsInWindow` 必须一致。

### D4 —— 精确匹配顺带修掉两个 LIKE 的毛病

老实现 `likeArg` 只转义了 `%`：

```go
func likeArg(substr string) string {
	return "%" + strings.ReplaceAll(substr, "%", `\%`) + "%"
}
```

两个毛病：

1. **`_` 没转义** —— SQLite 的 `_` 匹配**任意单个字符**，项目名 `my_project` 的 pattern 是 `%my_project%`，会匹配到 `myXproject`、`my-project`。
2. **SQLite 的 `LIKE` 对 ASCII 默认不区分大小写** —— `--provider MiniMax` 会命中 `minimax`。

新实现**完全不用 LIKE**（D1 的 `substr` + `=`），两个毛病一起消失，不需要 `ESCAPE` 子句，也不需要转义函数。

### D5 —— 趋势图：单面板双 y 轴（用户明确要求）

**结构**：

```
  token（左轴）              cost（右轴）
151M ┤   █            │  $108 ┤╲
     │   █    █       │   $54 ┤ ╲     ╱──╲
 75M ┤   █    █       │       │  ╲───╱   ╲
     │   █    █   ╱   │    $0 ┤        ╲
   0 ┼───█────█───────┴───────┴───────────
      11-27 11-28 11-29 11-30 12-01 …
```

**已知代价**（双 y 轴是图表的"第一大反模式"：两个刻度的相对位置是任意的，读者会以为线与柱存在对应关系）。用户明确要求合并，实现时用三条把误导性压到最低：

1. **左右轴各自标注**（左 `token`、右 `cost`，各带单位刻度），不让读者猜哪根轴是谁的
2. **cost 线用中性墨色**（见 D6）而不是第 5 个系列色 —— 一眼看出"这不是第 5 个 token 分量"
3. **cost 线画在柱子后面**（z 序更低）+ 用**淡墨色**（`--text-muted`，与轴刻度同一档）：
   折线与柱子讲的是同一批桶，叠在柱子上会让人先读线，深墨色的 2px 线也很跳。
   它退回成**背景里的一条趋势参考** —— 代价是线在柱子覆盖的地方会被挡住
   （这正是"退居次要"想要的），悬停读数不受影响（柱子的命中区给的是同一份）
4. **线加表面色 halo**（线在柱与柱的空隙里压在网格线上，halo 把它与网格分开）

**为什么不做成 small multiples**（两个面板贴在一起）：用户明确选了"真合并"。小倍数在 dataviz 规范里是更正确的形态，但它不满足"合并在一起"这个诉求。

### D6 —— cost 线的颜色：**中性墨色**，不是第 5 个 categorical hue

**候选与验证**（跑 `validate_palette.js`）：

| 候选 | 亮色 all-pairs | 暗色 all-pairs | 结论 |
|---|---|---|---|
| violet `#6250d6` | **FAIL** ΔE 4.5 deutan / 10.5 normal（vs 蓝） | — | 蓝紫在色觉缺陷下分不开 |
| magenta `#e87ba4` | **FAIL** 12.9 normal（vs 橙）；亮色对比度 2.62 | **FAIL** ΔE 1.6 deutan（vs 青） | 2px 细线在亮底上太淡 |
| red `#e34948` | **FAIL** 7.1 normal（vs 橙） | FAIL 7.1 | 与橙撞 |
| green `#008300` | FAIL 13.7 normal（vs 橙） | FAIL | 与橙撞 |
| **中性墨色** `var(--text-secondary)` | — | — | **不可能与任何系列色混淆** |

**为什么 5 色 categorical 在这里根本无解**：cost 线与 4 根柱同屏 = all-pairs 场景，而**既有的 4 色里 yellow↔orange 本身就失败**（normal ΔE 13.7 < 15，dark CVD ΔE 4.8）—— 无论第 5 个色选什么，all-pairs 都不会通过。

**所以正确的框架不是"第 5 个类别"**：cost 是**另一个量纲**（另一个轴上的另一个度量），不是 token 的第 5 个分量。用中性墨色 + 独立标注的右轴 + 线型（线 vs 填充块）三重区分，身份**不靠颜色单独承担**（dataviz 规范的要求）。

**墨色选哪一档**：`--text-secondary`（浅底 #52514e）太重 —— 2px 的线很跳；用
`--text-muted`（#898781，与轴刻度同一档），线退回成背景参考。配合 D5 的
"画在柱子后面"，线不再抢柱子的注意力。

现有 4 个系列色与参考调色板的 slot 1–4 逐字一致（蓝/橙/青/黄），新加的墨色沿用页面既有的 `--text-secondary` token，明暗两套都不用新增变量。

### D7 —— 悬停整根柱 → 一个 tooltip 给出全部

**命中区**：每根柱子挂**一个**透明矩形，覆盖该柱的**完整堆叠范围**（柱顶到基线），而不是每段各挂一个。原来的 `attachSegTip`（段级）删除。

**tooltip 内容**（该桶的全部明细）：

```
11-27
─────────────
  12,345      输入
   6,789      输出
      0      缓存写入
  110,000     缓存读取
  ─────────
  129,134     总 token
    $10.70    cost
      12      会话数
```

- **数值在前、标签在后**（dataviz：值是强元素，标签次要）—— 现有 `tt-val` / `tt-name` 已是这个顺序 ✓
- **色标用短线**（`tt-key` 已是 14×2px 的线段 ✓，不用改成方块）
- 折线点的命中圈（r=12 透明圆）保留，**给同样的内容** —— 两个命中区重叠时显示的是同一份读数，不冲突

**hover 反馈**：命中的柱子提亮（`filter: brightness()` 或改 fill 的 opacity）—— dataviz 要求"指针移上去时图形要有反应"。

**可访问性**：dataviz 要求"tooltip 里的每个值都要能不经 hover 拿到" —— 本页已有「表格视图」按钮（`trend-table`），桶的四个 token 分量 + cost 都在表里 ✓。

## Risks / Trade-offs

- **[双 y 轴会暗示不存在的关联]** → 用户明确要求；用独立标注的右轴 + 中性墨色 + halo 压到最低。**这是取舍，不是 bug** —— 记在 CHANGELOG 与 spec 里。
- **[项目过滤用不上索引 → 全表扫]** → 库 5 MB / 200 来个 session，实测无感。若将来库到百 MB 级，改成给 `sessions` 加 `project` 列（D2 里那个被否掉的方案）。
- **[精确匹配让"输入前缀"不好使了]** → 这是用户要的。但**打错字就是零结果**且没有提示 —— UI 的 placeholder 会改成"项目名 / 提供商名 / 模型名"（精确），且「表格视图」与占比分解仍在，用户能立刻看到"过滤后只剩什么"。
- **[相对路径 cwd 的边角]** → `s.cwd = ?` 分支覆盖（cwd 恰好等于项目名）。带尾斜杠的 cwd（`/a/b/`）不匹配 —— Claude Code 不会产出这种值。
- **[Windows 路径]** → `REPLACE(s.cwd, '\', '/')` 归一化后跨平台一致。
- **[`count.go` 与 `filterClause` 合并后，`CountSessionsInWindow` 的参数顺序变了]** → 它自己拼 `where` + `args`，改成 `where += filterClause(...)` 后参数追加顺序与 `filterClause` 内部一致（project → model → provider）✓；`bucket.go` 已经是这个用法，可作参照。

## Migration Plan

无数据迁移、无 schema 变更。回滚 = revert。

**兼容**：精确匹配是语义**收窄** —— 原来能匹配的更少。依赖旧行为的脚本（拿 `--provider minimax` 当前缀用）会拿到更少的结果 —— 这是有意的，记在 CHANGELOG 的 Compatibility 段。

## Open Questions

（无 —— 三处决策已由用户确认：单面板双轴、项目按 basename 精确、三个筛选器全精确且 CLI 同步。）
