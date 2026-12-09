## 1. 建立基线与回归网（先于任何实现）

- [x] 1.1 采集改造前的响应基线：写一个脚本，对本机 `GET /api/stats` 在 `today` / `yesterday` / `7d` / `30d` / `90d` / `custom` 六个窗口 × `session` / `project` / `provider` / `model` 四个 group 下抓 JSON（剔除 `generated_at`），存成基线文件，作为改造后的逐字节比对依据
- [x] 1.2 桶归属对比测试：造一批含**夏令时前拨日与回拨日**的 metric 行，分别用「旧的逐行 `strftime(..., 'localtime')`」与「新的预计算边界 range join」归桶，断言每桶的 sessions 计数与四类词元**完全相等**（此任务先写成"两条路径并存"的对比测试，两条路径都在时也能跑）
- [x] 1.3 占比口径对比测试：断言「一条 UNION ALL 查询」的结果与「分别跑三次单独查询」的结果**逐行相等**（同条目、同顺序、同词元、同占比）

## 2. 桶边界预计算（替掉逐行 localtime）

- [x] 2.1 在 `internal/stats/bucket.go` 实现桶区间构造：按 kind（day / hour）与桶骨架产出 `(key, startMs, endMs)` 列表；日桶用 `AddDate` 推进、小时桶按日历小时推进（**不是** 24h / 60min 加法），确保夏令时切换日的边界与本地日历对齐
- [x] 2.2 验证常量表写法：实测 `modernc.org/sqlite` **不解析** `FROM (VALUES ...)`（`near "(": syntax error`），`SELECT ... UNION ALL SELECT ...` 可以；但四种归集写法的实测对比（每桶一条 240ms / range join 116ms / 旧 strftime 78ms / **CASE 71ms**）选定 CASE 方案 → 见 design D1
- [x] 2.3 `queryBucketTokensSum` 改为对预计算区间做 range join，替掉 `strftime(..., 'localtime')`
- [x] 2.4 `queryBucketSessionsCount` 同样改用同一套区间（它按 `s.started_at` 归桶，区间表通用）
- [x] 2.5 跑既有桶相关测试（含 `internal/stats` 全量）确认全绿，并跑 1.2 的对比测试

## 3. `stats.Query.SkipBuckets`

- [x] 3.1 `Query` 增加 `SkipBuckets bool` 字段；`QueryStats` 的桶聚合启用条件尊重它（为 true 时不跑桶聚合、桶结果留空）
- [x] 3.2 测试：`SkipBuckets=true` 时 session 明细与 totals 与不设该字段时**逐字相同**，桶结果为空；零值（不设字段）行为与改造前一致（CLI 路径不受影响）

## 4. 占比合并为一条 UNION ALL 查询

- [x] 4.1 在 `internal/stats` 新增多维度占比查询函数：一次查询返回 project / model / provider 三个维度的聚合行；**各段的 `GROUP BY` 与聚合表达式复用现有 SQL 构造器**，不另写一份
- [x] 4.2 provider 段按裸值 `COALESCE(s.provider, '')` 分组、**不带 labels 兜底**（与现有 byProvider 查询一致）
- [x] 4.3 跑 1.3 的对比测试

## 5. web 层接线与分段打点

- [x] 5.1 `internal/web/server.go` 的 `handleAPIStats` 改为：明细查询（1 次）+ 占比查询（1 次）+ 桶聚合（1 次）+ 会话计数（1 次）；占比查询设 `SkipBuckets`
- [x] 5.2 provider 占比的取值路径保持现状：`group=session` / `group=provider` 复用 main 的结果（保留 labels 兜底口径），`group=project` / `group=model` 取 UNION ALL 的 provider 段（无兜底）—— 逐条核对与改造前一致
- [x] 5.3 分段耗时打点：明细 / 占比 / 桶 / 会话计数四段耗时 + 窗口 + group + 总耗时，写进 daemon 日志
- [x] 5.4 测试：改造后各窗口 × 各 group 的响应与 1.1 的基线**逐字节一致**（除 `generated_at`）

## 6. 验收

- [x] 6.1 本机跑全量测试（含 `-tags smoke` —— 无 tag 会静默跳过 smoke 那一支）
- [x] 6.2 本机实测各窗口耗时，与改造前对比（改造前基线：7d 0.17s / 30d 0.35s / 90d 0.65s）
- [ ] 6.3 在 Windows 机器上验收：跑同一套「响应比对 + 耗时」脚本，确认响应逐字节一致、耗时下降，并从打点日志里定位那块**按数据量解释不了的多 3 倍开销**（若落在 `sql.Open` / 文件 IO，则回到 design D5 决定是否做连接复用）

## 7. 收尾

- [x] 7.1 删除临时性能探针文件 `internal/stats/perf_probe_test.go`
- [ ] 7.2 `CHANGELOG.md` 的 `[Unreleased]` 段记入本次变更（Refactor / Features / Tests / Docs 分好类，**不写版本号**）
- [ ] 7.3 `openspec archive` 归档本 change，归档后**逐条 diff 主 spec 的场景数**（MODIFIED 是整条替换，少的场景就是被吞的）
