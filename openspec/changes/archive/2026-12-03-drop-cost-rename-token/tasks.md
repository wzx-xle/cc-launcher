## 1. 聚合层去 cost（design D1）

- [x] 1.1 `internal/stats/query.go`：`SessionStats.CostUSD` 字段删除；明细 SELECT 去掉 `SUM(CASE WHEN name='claude_code.cost.usage')`；scan 去掉对应位；`sumSessions` 去掉 cost 累加；metric 名注释更新
- [x] 1.2 `internal/stats/bucket.go`：`BucketRow.CostUSD` 字段删除；桶 SQL 去掉 cost 列与 `tokensSum.cost`；scan 同步
- [x] 1.3 `internal/stats/format.go`：5 种分组的 `COST_USD` 表头与单元格删除；桶表的 `COST_USD` 删除
- [x] 1.4 确认没有别处读 `CostUSD`：字段已删除，`go build ./...` 通过 + 全仓 grep 无残留（字段已不存在，findReferences 无从谈起）

## 2. API 层去 cost（design D1）

- [x] 2.1 `internal/web/server.go`：`apiTotals` / `apiSession` / `apiBucket` 的 `cost_usd` 删除；`apiShare` 的 `cost_usd` + `cost_share` 删除
- [x] 2.2 占比聚合里的 `agg.cost` 与 `CostShare` 计算删除

## 3. 前端：去 cost + token→词元（design D2 / D4 / D5）

- [x] 3.1 `usage.js` KPI 卡：删「总 cost」；「总 token」「输入 token」「输出 token」→「总词元」「输入词元」「输出词元」
- [x] 3.2 `usage.js` 趋势图：删 cost 折线 + 右轴 + 右轴标题 + 图例 cost 项 + `drawRightAxis` + `COST_COLOR` + 折线的 halo/z 序逻辑；左轴标题「token」→「词元」；`PAD.r` 66 → 14
- [x] 3.3 `usage.js` 命中区改成**整条 band**（整列可悬停，不再需要 12px 最小高度兜底）
- [x] 3.4 `usage.js` tooltip：删 cost 行；「总 token」→「总词元」
- [x] 3.5 `usage.js` 趋势表格视图：删 COST 列；「总 token」→「总词元」
- [x] 3.6 `usage.js` 占比图 tooltip：删 cost 与 cost 占比两行；「token」→「词元」、「token 占比」→「词元占比」
- [x] 3.7 `usage.js` 会话明细表：删 COST 列
- [x] 3.8 `fmtCost` 不再被引用 → 删除（确认无其它调用）
- [x] 3.9 `style.css`：`.legend .swatch.line`（线型色标）随图例的 cost 项一起失效 → 清理

## 4. CLI（design D3）

- [x] 4\.1 `internal/stats/format.go`：桶表列名 `TOTAL_TOKENS` → `TOTAL`（表头与注释）
- [x] 4\.2 `cmd/cc-launcher/statscmd.go`：`--help` 措辞（「token / cost 聚合」→「词元聚合」）

## 5. 测试

- [x] 5\.1 `internal/stats`：断言 cost 的用例改成断言"没有 cost"（表头不含 COST、JSON 不含 cost_usd）
- [x] 5\.2 `internal/web/server_test.go`：**字段清单双向契约**的用例（多一个少一个字段都红）→ 同步删掉 cost 字段，并加一条"响应里没有 cost 字段"
- [x] 5\.3 e2e：断言右轴与 cost 的用例改成单轴断言（左右刻度数：左 3、右 0；轴标题只有「词元」）；tooltip 断言去掉 cost
- [x] 5.4 **变异测试**：把 `filterClause`…（本次不涉及）—— 改验证"把 cost 字段加回去"→ 5.1/5.2 必须红

## 6. 文档与 CHANGELOG

- [x] 6\.1 `README.md`：用量看板一节去掉 cost 描述；"token" → "词元"（逐条看语境：讲 `web-token` / 额度的不动）
- [x] 6\.2 `docs/web-console.md`：同上
- [x] 6\.3 `CHANGELOG.md` 的 `[Unreleased]` 段：Features（去 cost、词元）+ Compatibility（JSON breaking、CLI 列名变更）

## 7. spec 与收尾

- [x] 7.1 三份 spec 的 delta（`web-usage-stats` 2 条 / `stats-query` 1 条 / `time-buckets` 1 条）—— 用脚本从主 spec **抽取原文再定点改**（手抄会漏内容）
- [x] 7.2 段落 / 场景名比对：无段落被吞；2 处场景改名是有意的（去 cost / 列名变更）
- [x] 7\.3 `openspec validate --strict` 通过
- [x] 7.4 本机实测：看板无 cost、CLI 表格无 cost 列、桶表列名 TOTAL、界面显示"词元"
- [x] 7\.5 `openspec archive drop-cost-rename-token` —— 归档后**逐条 diff 主 spec**（场景数 + 正文逐字）
