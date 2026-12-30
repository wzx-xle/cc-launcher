# Proposal

## Why

会话视图现在只能看到体积、开始时间与最后修改时间，用户想判断「哪条会话最费 token、值不值得留」时没有依据；删除单条会话也必须在表格里勾选、再到页面底部点「移到回收站」，多一步且不直观。把每条会话的用量与单行删除操作直接放进会话表，能一眼看出高消耗会话并就地清理（仍然先进回收站，可恢复）。

## What Changes

- 会话索引从每条会话记录的 `cost-state` 累计用量中提取四类词元数（输入 / 输出 / 缓存读 / 缓存写），按 `startTime` 分段取每段最后一份快照后求和（与遥测库实测逐字段一致，且不受遥测 90 天保留期限制、覆盖非 ccl 启动的会话）。
- `GET /api/sessions` 的每个会话项新增 `usage` 字段：有数据时为 `{total, input, output, cache_read, cache_creation, cache_ratio}`，无 `cost-state` 记录时为 `null`（字段始终存在）；`cache_ratio` 在总量为零时为 `null`。字段白名单同步更新。
- 会话表（「全部」视图与单个项目视图共用同一张表）新增两列：
  - **用量**：显示 `总词元（缓存占比）`（如 `110.5M (97.2%)`），格式复用 `usageformat.js`（与用量视图同一套进位 / 占位符规则）；无数据或总量为零显示 `—`。
  - **操作**：每行一个「删除」按钮，点击后弹确认框（含会话标题与「7 天内可恢复」提示），确认即调用既有单会话删除接口移入回收站，随后刷新会话列表与回收站；取消不删。
- 不新增后端接口；回收站表、批量勾选删除、阈值删除、整项目删除保持现状。

## Capabilities

### New Capabilities

（无）

### Modified Capabilities

- `web-session-console`: 会话索引新增用量提取与 `usage` 响应字段；会话视图会话表新增「用量」列与「操作」列（单行确认后删除进回收站），两个筛选视图同步生效。

## Impact

- `internal/sessionindex/sessionindex.go`、`internal/sessionindex/metadata.go`：`Session` 新增用量字段；扫描改为读完整文件并提取 `cost-state` 白名单数值。
- `internal/web/sessions.go`：`sessionItem` 新增 `usage`，口径复用 `stats.SessionStats` 的 `TotalTokens` / `CacheRatio`。
- `internal/web/assets/sessions.js`、`internal/web/assets/style.css`：会话表新增两列与行内删除交互、用量格式化纯函数、列宽样式。
- 测试：`internal/sessionindex/sessionindex_test.go`、`internal/web/sessions_test.go`、`internal/web/jstest/sessions.test.mjs`、`internal/web/e2e/console.test.mjs`。
- 文档：`docs/web-console.md`、`CHANGELOG.md` `[Unreleased]`。
- 不改：`GET /api/sessions` 既有字段与排序键、回收站接口与回收站表、删除 API 契约、遥测库 / `stats` 查询层。
