## Context

### 桶表现在的样子

```
BUCKET SESSIONS IN    OUT   CACHE_CRE CACHE_READ TOTAL
09-24  3        1.10K 210   0          5.30K        6.61K
09-25  1        0     0    0          0           0
TOTAL  9        3.30K 630   0          15.90K       19.83K
```

**最后一列**是"这一行的词元合计"，**最后一行**是"所有行的合计" —— 两者都叫 `TOTAL`。

### 这个名字是怎么来的

`TOTAL_TOKENS` → `TOTAL` 是上一个 change（`drop-cost-rename-token`）改的，理由是"同一张表里的 `IN` / `OUT` / `CACHE_CRE` / `CACHE_READ` 全是词元计数（缩写里本来就没有 TOKEN），`TOTAL` 与它们同族"。

那个理由**成立**，但漏了一件事：**汇总行也叫 `TOTAL`** —— 改完之后，同一个词在表里指两个东西。当时没发现，是因为当时的验证样本是"另一种形状"的表格（单列表 vs 多列表）。

## Goals / Non-Goals

**Goals:**

- **G1** 桶表的汇总词元列不再与汇总**行**的标签同名。
- **G2** 修好 `time-buckets` 里那条引用旧列名（`TOTAL_TOKENS`）的失效断言。
- **G3** 列名与同族的 `IN` / `OUT` / `CACHE_CRE` / `CACHE_READ` 一致地表达"这是词元计数"。

**Non-Goals:**

- **NG1** 不改汇总**行**的标签（`TOTAL` 行 = 所有桶的合计，是对的）。
- **NG2** 不改 JSON 的 `bucket_rows` / `bucket_totals` 字段名。
- **NG3** 不改其它表的列名（`ccl stats` 的明细表没有合计列；看板是中文表头，不受影响）。

## Decisions

### D1 —— 列名用 `TOKENS`

候选：

| 候选 | 否掉的理由 |
|---|---|
| `TOTAL` | **现状** —— 与汇总行同名 |
| `TOKENS` | ✅ 采用 |
| `ALL` / `SUM` | 没说清是什么的合计 |
| `TOTAL_TOKENS` | 回到旧名 —— 英文 "TOKENS" 出现在 CLI 表里没问题（整张表都是英文缩写：`IN`/`OUT`/`CACHE_CRE`/`CACHE_READ`/`SESSIONS`），但既然上一轮刚把它改掉又改回来，像反复 |

**为什么 `TOKENS` 而不是 `TOKENS_TOTAL`**：这一列**就是**各段之和（`IN+OUT+CACHE_CRE+CACHE_READ`），没有别的口径 —— 名字里带 "TOTAL" 是冗余。而"它是所有词元的合计"这件事，由**同族缩写**（`IN`/`OUT`/`CACHE_*`）和列的位置表达。

**为什么不是中文**：CLI 整张表是英文缩写（表头 `BUCKET` / `SESSIONS` / `IN` …），中文列名会突兀。"词元"的中文说法只用在**中文界面**（看板），那是另一个渲染层（`usage.js`），两边不共用表头。

### D2 —— 汇总**行**的标签不动（`TOTAL`）

它是"所有桶的合计"，行标签用 `TOTAL` 是表格惯例（跟 `ccl stats` 明细表的合计行一致）。**列名**与**行标签**是两个维度，改列名不影响行标签。

### D3 —— 归档 delta 同步改（不是只改主 spec）

上一个 change（`drop-cost-rename-token`）的归档 delta 里写着 `TOTAL`。本仓库的规矩是**主 spec 与归档 delta 保持一致**（"归档后必须 diff 一遍主 spec……补回主 spec **和**归档里的 delta 两处"）—— 归档 delta 存在的意义就是"这份 change 落地后 spec 长什么样"，列名既然改了，归档 delta 也该反映最终状态，否则下次做归档 diff 会误报。

**代价**：归档 change 的 proposal / design 里"列名 `TOTAL`"的表述成为历史记录（那是当时的决策），不追改 —— 追改等于抹掉决策过程。**只改 spec 类文件**（delta），不改叙述类文件。

### D4 —— 顺带修那条失效断言

`time-buckets` 的"omitting --day keeps existing detail-only output"场景写着"输出不含 `TOTAL_TOKENS` 或 `BUCKET`" —— `TOTAL_TOKENS` 这个列名在上一轮就改成 `TOTAL` 了，这条断言**恒真**（输出里当然没有 `TOTAL_TOKENS`），等于没断言。改成 `TOKENS` 后重新有意义：**不带 `--day` 时不能出现桶表的任何表头**。

## Risks / Trade-offs

- **[抓表格输出的脚本要改]** —— 列名变了。属于**用户可见的表格契约变化**，写进 CHANGELOG 的 Compatibility 段。
- **[断言变强可能红]** —— 那条"不含 TOKENS"的断言现在真的会检查桶表没漏出来。实测：不带 `--day` 时输出里没有 `TOKENS` ✓（明细表的表头是 `STARTED | PROJECT | … | CACHE_READ`，没有 TOKENS）。
- **[`TOKENS` 与 JSON 字段 `total_tokens` 不一致]** —— 一个大写一个小写，但一个是**表头**（给人看）、一个是**字段名**（给程序用），不冲突。

## Migration Plan

无数据迁移。回滚 = revert。

## Open Questions

（无 —— 列名由用户拍板为 `TOKENS`。）
