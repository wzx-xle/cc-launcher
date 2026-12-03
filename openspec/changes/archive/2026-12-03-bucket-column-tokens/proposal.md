## Why

`ccl stats --day N` 的桶表里，**汇总词元的那一列**叫 `TOTAL`，而**表格最后一行**（所有桶的合计）也叫 `TOTAL`。同一个词在同一个表格里指两个东西：

```
BUCKET SESSIONS IN    OUT   CACHE_CRE CACHE_READ TOTAL
09-24  3        1.10K 210   0          5.30K        6.61K
TOTAL  9        3.30K 630   0          15.90K       19.83K
                    ↑ 最后一列是这一行的合计      ↑ 这一行是所有行的合计
```

两个后果：

1. **读表的人要靠位置消歧** —— "TOTAL" 到底是这一列的合计还是这一行的合计？
2. **测试没法断言列头** —— 断言"输出里含 TOTAL"对列头和汇总行都成立，只能改成"断言第一行"（smoke 测试已经因此改成打在表头行上，多了一层间接）

## What Changes

- **桶表的汇总词元列 `TOTAL` → `TOKENS`**（`BUCKET | SESSIONS | IN | OUT | CACHE_CRE | CACHE_READ | TOKENS`）
- 汇总**行**的标签仍是 `TOTAL`（它是"所有桶的合计"，与列名是两回事）
- **顺带修一处 spec 断言失效**：`time-buckets` 里"不带 `--day` 时输出不含 `TOTAL_TOKENS` 或 `BUCKET`"那条场景，引用的是**早就没有了的旧列名** —— 断言因此恒真（变弱）。改成 `TOKENS` 后重新有意义。

不涉及 JSON（`bucket_rows` / `bucket_totals` 的字段名不变）、不涉及看板、不涉及采集。

## Capabilities

### New Capabilities
（无）

### Modified Capabilities
- `time-buckets`：改写 "ccl stats --day N prints a time-bucket aggregate table"（列名 `TOTAL` → `TOKENS`）、改写 "ccl stats preserves base behavior when --day is not specified"（那条引用旧列名的场景）

## Impact

- **代码**：`internal/stats/format.go`（桶表表头 + 注释）
- **外部行为**：`ccl stats --day N` 的表头最后一列 `TOTAL` → `TOKENS`（**用户可见的表格契约变化** —— 抓表格输出的脚本要跟着改）
- **测试**：smoke 测试的表头断言
- **文档**：README 的桶表列清单、CHANGELOG
