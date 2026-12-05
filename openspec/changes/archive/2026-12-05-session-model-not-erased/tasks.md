## 1. 写入层修复（model 不再被空值覆盖）

- [x] 1.1 `internal/collector/store.go`：sessions upsert 的 `model` 列改成 `CASE WHEN excluded.model <> '' THEN excluded.model ELSE sessions.model END`（与 provider / cwd 逐字对齐）
- [x] 1.2 改掉 store.go 里那句已经过时的注释（"ended_at / model：保持'后续 batch 覆盖'语义"）—— model 的语义变了；顺手说明 ended_at 目前恒空（parser 从不设 EndedAt）
- [x] 1.3 `internal/collector/launchctx_test.go`：`TestStore_EmptyDoesNotOverwrite` 的断言扩到 `model`（`readSessionRow` 要多返回一列）
- [x] 1.4 新增用例：后续**带** model 的 batch 能**更新**模型名（模型会变 → 后到的非空值胜出）

## 2. 模型回填（照抄 cwd 回填的形状）

- [x] 2.1 `internal/collector/store.go`：新增 `BackfillModelsInFile(dbPath string, limit int) (resolved int, failed int, err error)` + `backfillModelsDB` —— 候选 `WHERE model = ''`，模型名取该 session 最近一条带 `model` 标签的 metric（`json_extract(labels, '$.model')`），回填语句带 `AND model = ''` 二次保护
- [x] 2.2 回填用例：只补空行 / 保留已知值 / 没有可观测模型的行**不动** / 幂等（跑两次结果一致）/ 不改 schema
- [x] 2.3 `cmd/cc-launcher/serve.go`：`--backfill` 同时跑两项回填，输出分别报告（cwd 补上 N 行 / 查不到 M 行；model 补上 N 行 / 无模型信息 M 行）；help 文案改成"回填历史 session 的 cwd 与 model"
- [x] 2.4 `cmd/cc-launcher` 的 CLI 测试：断言 `--backfill` 的输出包含两项计数；`--backfill --stop` 等互斥断言不受影响

## 3. 验收（容器内，绝不在真实 HOME 上跑写操作）

- [x] 3.1 造一份带"模型名被抹掉"形态的合成库（同一 session 先写带 model 的 batch、再写不带 model 的 batch → 断言 model **没被抹掉**）
- [x] 3.2 在容器里对**真实库的一份拷贝**跑回填：断言 14 个 B 类 session 的 model 被补上、56 个 A 类（本来就未知）保持为空、已知 model 的行不变
- [x] 3.3 `go build ./... && go vet ./... && go test ./...` 全绿

## 4. 收尾

- [x] 4.1 `CHANGELOG.md` 的 `[Unreleased]` 段补记（**与代码同一个 commit**）：写清"根因 + 影响面（按模型聚合的桶里 10.9% 词元落进空桶、--model 筛不到）+ 修法 + **不修**的边界（一个 session 中途换模型时词元仍全归到一个模型桶；本来就没有模型信息的 session 仍是'未知'）"
- [x] 4.2 `openspec archive` 归档（用户确认后再执行）
- [x] 4.3 归档后 diff 主 spec：逐条比场景数（`telemetry-storage` 新增 2 条 requirement；`daemon-lifecycle` 那条 **REMOVED + ADDED**，场景数 5 → 7），少的就是被吞掉的，补回主 spec 与归档 delta 两处
