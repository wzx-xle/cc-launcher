# Design

## Context

见 proposal.md。会话视图的数据来自 `internal/sessionindex` 对 `~/.claude/projects/<encoded-cwd>/<session-id>.jsonl` 的扫描；现有 `readMetadata` 逐行流式读取，按字段白名单取 `cwd` / `aiTitle` / 首个 `timestamp`，拿到标题后即停。会话删除已有 `DELETE /api/sessions/p/{projectID}/{id}`，把记录文件与附属目录移入回收站。

本机实测（2026-12-30）：

- 会话记录末尾存在 `type == "cost-state"` 的记录，其 `modelUsage.<model>` 携带 `inputTokens` / `outputTokens` / `cacheReadInputTokens` / `cacheCreationInputTokens`。
- 对 47 个会话逐一比对：46 个有 `cost-state` 的会话，按 `startTime` 分段取每段最后一条快照再求和，结果与 `~/.cc-launcher/telemetry.db` 的 `claude_code.token.usage` 汇总**逐字段完全一致**；剩余 1 个是尚未写出 `cost-state` 的活动会话。
- 一个会话可能有多个 `cost-state` 记录：同一 `startTime` 下的多条是同一段的更新快照（取最后一条）；会话恢复 / 压缩后会产生新的 `startTime` 段（各段求和）。例如 `3a72a542` 有 3 条记录、2 个 `startTime`，分段求和后才与遥测一致。
- 会话 JSONL 的 `message.usage` 不能直接作为会话总量：同一 `message.id` 会出现多条流式快照，且个别 provider 的中间快照与最终值不一致（实测某会话按行汇总与遥测差 25%~50%）。

## Goals / Non-Goals

**Goals:**

- 会话表每条会话显示总词元数与缓存占比，两个筛选视图（全部 / 单项目）一致。
- 每行可直接删除进回收站，带确认与结果反馈。
- 用量口径与用量视图 / `stats` 一致（四类词元之和；缓存占比 = (缓存读 + 缓存写) / 总量）。

**Non-Goals:**

- 不改回收站表的列（不要求与会话表严格对齐）。
- 不新增删除接口，不改删除 / 回收站语义。
- 不显示金额 / cost；不做按用量排序（本次不加新排序键）。
- 不从 `message.usage` 反推用量；对没有 `cost-state` 的会话（活动会话、异常终止）显示 `—`。

## Decisions

### D1: 用量数据源用会话记录的 `cost-state`，不用 `telemetry.db`

备选是直接按 `session_id` 查遥测库。放弃原因：

- 遥测库只保留 90 天（`telemetry-storage`），更老的会话查不到，而会话列表恰恰用于清理旧会话；
- 只覆盖经 ccl 启动的会话（文档已说明），直接运行 `claude` 的会话没有数据；
- 会话删除 / 恢复只移动会话文件，用量随文件走才自洽。

`cost-state` 是 Claude Code 自己写的会话累计用量，实测与遥测逐字段一致；缺点是必须扫完整文件，且活动会话在写出 `cost-state` 前没有数据。本机全量扫描 47 个文件 / 约 200 MB 实测约 250ms（含逐行读取），可接受。

### D2: 聚合口径：按 `startTime` 分段，每段取最后快照，段间求和

- 每条 `cost-state` 记录的 `modelUsage` 是「模型 → 四类计数」的映射，先对同一记录的模型求和。
- 同一 `startTime` 的多条记录是同一段的快照：只算一次，取文件顺序中最后一条。
- 不同 `startTime` 的段分别累计后求和（会话恢复 / 压缩会新起一段）。
- 没有任何 `cost-state` 记录 → 无用量数据（响应 `usage: null`）；有记录但计数全零 → `usage` 对象全零、`cache_ratio: null`。

### D3: API 字段形状与口径复用

`GET /api/sessions` 的会话项新增 `usage`（始终存在）：

```json
"usage": {
  "total": 83656086,
  "input": 555661,
  "output": 330792,
  "cache_read": 82769633,
  "cache_creation": 0,
  "cache_ratio": 0.9879
}
```

- 无数据时 `usage: null`。
- `cache_ratio` 在 `total == 0` 时为 `null`（不是 0），与 `GET /api/providers/{name}/usage` 的约定一致。
- `total` 与 `cache_ratio` 由 `stats.SessionStats{...}.TotalTokens()` / `.CacheRatio()` 计算，保证与用量视图 / `ccl stats` 同一实现，不另写公式。
- 字段名沿用 `usage.go` 的 `input` / `output` / `cache_read` / `cache_creation`，前端 `usageformat.js` 的 `totalTokens(t)` 可直接消费。

### D4: 索引扫描与白名单

- `readMetadata` 改为读到文件末尾（`cost-state` 可能出现在任意位置；标题命中后只是不再解析 `cwd` / `aiTitle` / `timestamp` 字段）。
- 行级预筛增加 `"cost-state"` 字节匹配；只对命中行做 JSON 解析。
- 用 `jsonlscan.ScanObject` 流式解码，只取顶层 `type`、`startTime`、`modelUsage`；`modelUsage` 解进只含四个 `int64` 字段的结构体映射（`encoding/json` 自动忽略其余字段如 `costUSD`）。`message` / `lastPrompt` 等字段继续被跳过，不物化；会话内容护栏不变。
- `type` 不是 `cost-state` 的行不参与用量累计（避免把对话内容里出现的字符串当成记录）。
- 坏行 / 类型不符的字段只跳过自身，不影响已取到的其它字段（与现有行为一致）。
- 单个会话的 `Session` 增加 `Usage *Usage`（nil 表示无数据）或 `Usage Usage` + `HasUsage bool`；由 `sessionindex` 暴露纯数值，不依赖 `stats` 包。

### D5: 前端列与交互

- 列顺序：`〔勾选〕| [项目] | 标题 | 体积 | 用量 | 开始时间 | 最后修改 | id | 操作`。用量紧跟体积（都是「这条会话有多大」），操作放最后。
- CSS：`.session-table .w-usage { width: 150px; }`；操作列复用已有 `.w-act { width: 92px; }`。
- 用量文本纯函数 `fmtUsage(u)`：
  - `u` 为空或 `totalTokens(u) === 0` → `—`；
  - 否则 `fmtCompact(total) + ' (' + cacheRatioText(u) + ')'`，复用 `window.CCL.usageFormat`（`usageformat.js` 在 `sessions.js` 之前加载）。
  - 悬停 `title` 给出四类分项（`输入 / 输出 / 缓存读 / 缓存写`），便于核对。
  - 纯函数导出到 `window.CCL.sessionsFormat` 供 node 单测。
- 操作列按钮「删除」：`window.confirm('把会话「<标题或 id>」移到回收站？\n内容会在回收站里保留 7 天，期间可以恢复。')`；确认后调用既有 `DELETE /api/sessions/p/{project}/{id}`；成功清除该行勾选、状态行提示「已移到回收站。」并刷新索引与回收站；404 提示「已经不在了」；其它错误提示「删除失败：…」。取消不发请求。
- 两个视图共用 `renderTable`，因此自动同步；回收站表不改。

## Risks / Trade-offs

- [扫描成本增加] 索引每次重扫要读完整会话文件（本机约 200 MB / 250ms）；索引已有 30 秒缓存与目录 mtime 失效，可接受；若后续会话量显著增大，可在 `Indexer` 内按 `(path, size, mtime)` 缓存单文件解析结果。
- [活动会话无用量] `cost-state` 由 Claude Code 在会话结束时（或分段结束时）写出，正在进行的会话在写出前显示 `—`。这是有意的：不用 `message.usage` 推算（实测不可靠），也不混用遥测库。
- [与旧测试的字段白名单冲突] `TestAPISessions_FieldNames` 双向断言字段集合，新增 `usage` 必须同步改断言与 spec，否则测试会红——这正是预期。
- [e2e 演示数据没有 cost-state] 现有 `bin/demo-sessions-docker.sh` 生成的会话不含 `cost-state`，新增用例需在 `PROJECTS_DIR` 下自造带 `cost-state` 的会话（e2e 已有 `PROJECTS_DIR` 与自造数据的先例）。
