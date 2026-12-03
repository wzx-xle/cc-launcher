## 1. 代码

- [x] 1.1 `internal/stats/format.go`：桶表表头 `...CACHE_READ\tTOTAL` → `...CACHE_READ\tTOKENS`；注释里的列清单同步（**汇总行的 `TOTAL` 标签不动** —— 那是"所有行的合计"，与列名是两回事）

## 2. 测试

- [x] 2.1 `cmd/cc-launcher/smoke_test.go`：表头断言 `TOTAL` → `TOKENS`（断言仍打在**表头行**上 —— 汇总行的标签也叫 `TOTAL`，只看整段输出分不清是哪一个）
- [x] 2.2 同文件里那条"不带 `--day` 时输出不含 `TOKENS` 或 `BUCKET`"的断言：现在**真的会检查**桶表没漏出来（上一轮引用的是早已不存在的 `TOTAL_TOKENS`，断言恒真）

## 3. spec

- [x] 3.1 `openspec/specs/time-buckets/spec.md`：两条 requirement 改写（列名 + 那条失效断言）
- [x] 3.2 **归档 delta 同步**：`2026-12-03-drop-cost-rename-token/specs/time-buckets/spec.md` 同样改（design D3：主 spec 与归档 delta 保持一致，否则下次归档 diff 会误报）

## 4. 文档与收尾

- [x] 4.1 `README.md` 的桶表列清单
- [x] 4.2 `CHANGELOG.md` 的 `[Unreleased]` 段：Compatibility 段更新（列名又变了：`TOTAL_TOKENS` → `TOTAL` → `TOKENS`）
- [x] 4.3 `openspec validate --strict` 通过
- [x] 4.4 本机实测：`ccl stats --day 7` 表头是 `... CACHE_READ TOKENS`，汇总行标签仍是 `TOTAL`
- [x] 4.5 归档后逐条 diff 主 spec（场景数 + 正文逐字）
