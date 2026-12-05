## Context

**现状**：`internal/collector/store.go` 的 sessions upsert 里有 7 个列，其中 6 个的覆盖语义是明确的：

```sql
ON CONFLICT(id) DO UPDATE SET
    started_at = MIN(sessions.started_at, excluded.started_at),   -- 只降不升
    ended_at   = excluded.ended_at,                                -- 后到覆盖
    provider   = CASE WHEN excluded.provider <> '' THEN excluded.provider ELSE sessions.provider END,
    provider_endpoint = CASE WHEN excluded.provider_endpoint <> '' THEN excluded.provider_endpoint ELSE sessions.provider_endpoint END,
    cwd        = CASE WHEN excluded.cwd <> '' THEN excluded.cwd ELSE sessions.cwd END,
    model      = excluded.model,                                  -- ← 后到覆盖（问题所在）
```

`provider` / `provider_endpoint` / `cwd` 是"**空值不覆盖非空**"（`spec/session-context-attrs` §"session rows persist the launch context"：an empty value does not overwrite a known one）。`model` 却是"后到无条件覆盖"—— 而**模型名不是时间戳**，空值覆盖它等于丢信息。

**为什么会发生**：

1. Claude Code 上报的 metric 分两类 —— 带 `model` 标签的（`token.usage` / `cost.usage` / `lines_of_code.count`）与**不带** `model` 标签的（`active_time.total` / `code_edit_tool.decision` / `commit.count` / `session.count`）。
2. parser 层的 `sessionMeta` 只在**一次 export 内**记"首个非空值"（`parser.go` 的 sessionMeta 注释），**跨 batch 不记忆** —— 每次 export 是新的 map。
3. 于是：一个只含 `active_time.total` 的后续 batch 解析出的 `Session.Model` 是空串 → upsert 时 `model = excluded.model` 把已知模型名抹成空。
4. `active_time.total` 在会话进行中持续上报，时间上**晚于**带 model 的 `token.usage` → 覆盖发生在"已经知道模型"之后。

实测：14 个被抹的 session，**8/8 抽样**里"最后一条不带 model 的 metric"都比"最后一条带 model 的 metric"晚，末条清一色是 `active_time.total`。

**为什么这个洞能一直存在**：`launchctx_test.go` 的 `TestStore_EmptyDoesNotOverwrite` 已经把"空值不覆盖非空"写成了契约，但断言只查 `provider` / `endpoint` / `cwd`（`readSessionRow` 返回三个字段），**model 不在断言范围里** —— 测试在，缺了一列。

**既有的先例**（照抄对象）：`BackfillCwdInFile` / `backfillCwdDB`（`store.go:671-745`）—— 查候选 id → 逐行回填 → `UPDATE ... WHERE id = ? AND cwd = ''` 二次保护（防并发期间把已补上的值覆盖掉）→ 数据驱动幂等（不动非空行、不消耗一次性标记）。

## Goals / Non-Goals

**Goals:**
- 已知的模型名**不再被后续不带 model 的 batch 抹掉**。
- 已经写坏的行能**补回来**（模型名在 metrics 的 labels 里查得到）。
- 回填的契约与 cwd 回填**形状一致**（幂等、不改 schema、只动空行、并发安全）。
- 契约测试**覆盖 model 这一列**（防止下次再漏一列）。

**Non-Goals:**
- **不修"一个 session 中途换过模型"的桶偏差**：按模型聚合用的是 `s.model`（session 级的单值），一个会话用了两个模型时，词元会全归到 session 行上的那一个。这是**既有**的偏差（不是本次 bug 造成的），要修得让桶统计按 metric 的 labels 分组 —— 那是独立且大得多的改动。
- **不改"本来就没有模型信息"的 session**：只有 `claude_code.session.count` 的 session（0 词元）仍然显示"未知"。模型名在遥测里就不存在，编不出来。
- **不自动跑回填**：与 cwd 回填一样，回填是显式命令（`ccl serve --backfill`），不在 daemon 启动时自动执行。
- **不改 parser 的"首个非空值"语义**：跨 batch 的记忆应该由存储层的 CASE 保护承担（与 provider / cwd 同款），而不是在 parser 里加缓存。

## Decisions

### D1：写入层用 CASE 保护（与 provider / cwd 逐字对齐）

```sql
model = CASE WHEN excluded.model <> '' THEN excluded.model ELSE sessions.model END,
```

**为什么不在 parser 层修**：parser 的 `sessionMeta` 是**每次 export 新建**的，要跨 batch 记忆就得给 store 加一个"已知模型名"的缓存或让 store 查询 —— 都比一行 CASE 复杂得多。更重要的是：**provider / cwd 已经用 CASE 解决了同一个问题**，model 漏了只是遗漏，不是另一种设计。统一到既有模式上，代码里只有一种"空值不覆盖"的写法。

**为什么"后到的非空值仍然覆盖"是对的**：模型**会变**（用户中途换模型）。`provider` / `cwd` 在一个 session 内不变（它们来自 launch 上下文），所以"首个非空值胜出"；模型会变，所以"最后一个非空值胜出"更贴近事实。CASE 恰好实现这个：空的不覆盖、非空的覆盖。

### D2：回填的模型名取自该 session 最近一条带 model 的 metric

回填 SQL（形状照抄 `backfillCwdDB` 的逐行处理）：

```sql
SELECT id FROM sessions WHERE model = '' ORDER BY started_at
-- 对每个 id：
UPDATE sessions SET model = ? WHERE id = ? AND model = ''
```

`?` 来自：

```sql
SELECT json_extract(labels, '$.model') FROM metrics
WHERE session_id = ? AND json_extract(labels, '$.model') IS NOT NULL
ORDER BY captured_at DESC LIMIT 1
```

**为什么取"最近一条"**：与 D1 修好后的写入语义一致（后到的非空值胜出）→ 回填的结果和"当初没被抹"应该一致。

**为什么用 `json_extract(labels, '$.model')`**：模型名存在 metric 的 labels JSON 里（`metrics.labels` 是 JSON，键名就是 `model`）。采集层本来就把 labels 原样存成 JSON，所以回填不需要新的解析路径。

**为什么回填不写"没有 model 的 session"**：那些 session 的 metrics 里根本没有 `model` 键 → 查出来是 NULL → 跳过（与 cwd 回填"查不到就是查不到"同款：不是错误）。

### D3：回填并进 `ccl serve --backfill`，不新增 flag

`--backfill` 现在是"历史 cwd 回填"。再加一个 `--backfill-model` 会让 CLI 多一个 flag（多一份帮助文案、多一份互斥检查、多一条 spec）。而两项回填的语义完全一样（只补空行、幂等、不改 schema）、跑的是同一个 db、面向同一批用户 → **并进同一个命令**，输出分别报告两个计数：

```
回填完成：cwd 补上 12 行，查不到 3 行；model 补上 14 行，无模型信息 56 行
```

**兼容性**：`--backfill` 的语义是"回填历史 session 的缺失维度"，多修一项是纯增益，不破坏任何已有行为（原本的 cwd 回填行为一字不变）。

### D4：写入层的修复立刻生效，回填要显式跑

修好 D1 之后，**新**的 session 不会再被抹。但**已经写坏**的行不会自愈（它们的 `sessions.model` 是空，upsert 只在"该 session 又有新 batch"时才会补 —— 而那也要求新 batch 带 model）。

所以回填是必要的、且必须是显式动作（用户自己决定什么时候补历史数据）。

### D5：契约测试覆盖 model 列

`TestStore_EmptyDoesNotOverwrite` 的断言扩到 `model`；另加两条：
- 后续**带** model 的 batch 能**更新**模型名（模型会变）
- 回填：只补空行、保留已知值、幂等、不改 schema

## Risks / Trade-offs

- **回填是写操作**，会改用户的遥测库 → 放在显式命令后面（用户自己决定跑），且只动 `model = ''` 的行；**验收在容器里做**（`bin/` 下的验证脚本模式），不在真实 HOME 上跑破坏性操作。
- **回填可能把"本来就未知"的行也填上**？不会 —— 只填 metrics 里有 model 键的行；没有 model 键的 session 查出来是 NULL → 跳过 ✓
- **回填与 daemon 并发**：与 cwd 回填同款 —— `UPDATE ... WHERE id = ? AND model = ''` 二次保护；daemon 的写入是 WAL 模式，SQLite 保证事务原子性 ✓
- **不修桶偏差**（Non-Goal）→ 修完之后，"一个 session 换过模型"的词元仍会全归到一个模型桶里。这是**既有**行为，本次不动（但要在 CHANGELOG 里说清楚，免得用户以为"修好了就完全准了"）。
- **`ended_at` 那列目前 145/145 全空**（parser 从不设 `EndedAt`）→ 它的"后到覆盖"语义今天无实际影响（两边都空）。**本次不动**，但 store.go 里那句注释（"ended_at / model：保持'后续 batch 覆盖'语义"）要改 —— 改完 model 的语义后，那句注释就是错的。

## Migration Plan

无 schema 变更、无数据格式变更。升级后：

1. daemon 用新 binary 重启 → 新的 session 不再被抹 ✓
2. 历史脏数据由 `ccl serve --backfill` 补（显式、幂等、可重复跑）

回滚：revert 即可；已回填的行（model 从空变成真名）回滚后仍在 —— 那是**更准确**的数据，不算破坏。

## Open Questions

无。写入层的修法（与 provider / cwd 对齐）、回填的形状（照抄 cwd 回填）、回填的入口（并进 `--backfill`）三条都有仓库内的现成先例可循，且已在调研中用真实数据验证过根因。
