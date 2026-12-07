## 1. 服务端裁剪（「未知」+ 零词元）

- [x] 1.1 `internal/web/server.go` 的 `sharesFrom`：在输出循环里丢掉 `name == unknownLabel && tokens == 0` 的项（**聚合之后**判断，不是逐行丢 —— 逐行丢会把同名桶碎成两行「未知」）
- [x] 1.2 补上函数注释：写清「未知」是占位符、为什么不能按名字过滤（provider 维度实测 25.88% 未归因用量）、为什么不能按值过滤（具名零词元项是真信息）

## 2. 测试

- [x] 2.1 新增夹具：造一个只含「零词元的空维度会话」（只有 `claude_code.session.count`）+ 一个具名带词元的会话
- [x] 2.2 断言：三个占比数组（projects / providers / models）里**都没有**「未知」，且具名项仍在
- [x] 2.3 给既有的 `TestAPI_ProviderShareUnderProjectGroup` 补一条显式断言：「未知」带词元时**仍然出现**且 `tokens > 0`（防后来的人把条件改成按名字过滤 —— 那个改法会砍掉 25.88% 的未归因用量）
- [x] 2.4 断言占比之和仍为 1（丢 0 词元项不改变任何数字）

## 3. 验收

- [x] 3.1 `go build ./... && go vet ./... && go test ./...` 全绿
- [x] 3.2 `gofmt -l .` 无输出（注释里别写 `''`，会被 gofmt 规范化成弯引号）
- [x] 3.3 对真实遥测库跑一次只读验证（`ccl stats --by-model` / `/api/stats`）—— 确认 7 天窗口的 models 里不再有「未知」，且 90 天窗口的 provider 里「未知」带着 25.88% 仍在
- [x] 3.4 **变异测试**：把条件改成 `name == unknownLabel`（按名字过滤）→ 新测试**变红** → 还原后变绿

## 4. 收尾

- [x] 4.1 `CHANGELOG.md` 的 `[Unreleased]` 段补记（**与代码同一个 commit**）：写清"只裁「未知」+ 零词元"的理由与**不裁**的两种情况（未归因用量、具名零词元项）
- [x] 4.2 `openspec archive` 归档（用户确认后再执行）
- [x] 4.3 归档后 diff 主 spec：逐条比场景数（`web-usage-stats` 的 "the dashboard exposes a JSON stats endpoint" 场景数 24 → 27），少了的就是被吞掉的，补回主 spec 与归档 delta 两处
