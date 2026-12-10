## 1. 后端

- [ ] 1.1 `internal/web/export.go` 的 `exportBucketRows`：跳过**四类词元全为 0** 的桶（含「有会话零词元」的桶 —— 用量表里一行全是 0 没有信息量，而那件事在按会话导出里看得到，design D1）
- [ ] 1.2 同函数：整体**倒排**（最新的在前）—— 分片出来是升序的，反转一次即可（design D2）
- [ ] 1.3 不动：接口路径 / 参数 / 响应头 / 列名 / 按会话导出 / 屏幕 / `/api/stats` / stats 包

## 2. 测试

- [ ] 2.1 `internal/web/export_test.go`：
  - 桶与 `/api/stats` 日桶的一致性：导出里出现的天必须相等；**缺的天必须是没有用量的天**（原来要求天数相等）
  - 原「零值小时也有行」那条断言**反转**成「**空桶被跳过**」（四类词元全 0 的行不在文件里）
  - 新增「**时间倒排**」断言（相邻两行的时间严格不递增）
  - 分片等价性：逐日结果按「天从新到旧」拼（导出整体是倒排的）
- [ ] 2.2 `internal/web/e2e/console.test.mjs`：按桶导出的断言改成「行数 ≤ 24 × 天数 / **时间倒排** / **无全零行**」
- [ ] 2.3 `go build ./...` + `go test -tags smoke ./internal/web/ -count=1` 通过 —— **必须带 `-tags smoke`**（不带会静默跳过 smoke 那一支，「全绿」是假象）

## 3. 收尾

- [ ] 3.1 `CHANGELOG.md` 的 `[Unreleased]` 段记入本次改动（并修正上一条里「零值小时也出行」的说法）
- [ ] 3.2 `openspec archive` 归档，归档后核对主 spec 的场景数（**MODIFIED 是整条替换** —— 逐条比对 delta 与主 spec 的该 requirement，少了场景就是被吞的）
