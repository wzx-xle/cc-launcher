# Tasks

## 1. 会话索引用量提取（`internal/sessionindex`）

- [x] 1.1 在 `internal/sessionindex/sessionindex_test.go` 补用例（TDD 红）：单个 `cost-state` 记录的 `modelUsage` 多模型求和；同一 `startTime` 多条快照只取最后一条；不同 `startTime` 分段求和；无 `cost-state` → `Usage == nil`；`cost-state` 全零 → 非 nil 且全零；`type != "cost-state"` 的记录带 `modelUsage` 不参与累计；标题记录在 `cost-state` 之前时仍能拿到用量（读到文件尾）；坏 `cost-state` 行不影响已取到的 `cwd`；`message` 内容仍不物化（`dumpIndex` 不含敏感串）。运行 `go test -tags smoke ./internal/sessionindex/` 确认新断言失败（红）
- [x] 1.2 实现：`Session` 新增 `Usage *Usage`（nil 表示无数据），`Usage` 含 `Input` / `Output` / `CacheRead` / `CacheCreation` 四个 `int64`；`metadata.go` 的 `readMetadata` 改为扫到文件尾，行级预筛增加 `"cost-state"`，命中行用 `jsonlscan.ScanObject` 只解码 `type`、`startTime`、`modelUsage`（映射值结构体只含四个白名单计数，忽略 `costUSD` 等）；按 `startTime` 分段、每段取最后一条快照后求和；标题命中后只跳过 `cwd` / `aiTitle` / `timestamp` 的解析，不再提前 return；同步更新包注释与 `metadata.go` 白名单注释。运行 `go test -tags smoke ./internal/sessionindex/` 变绿

## 2. Web API（`internal/web`）

- [x] 2.1 在 `internal/web/sessions_test.go` 补用例（红）：`GET /api/sessions` 的 `usage` 字段始终存在，无 `cost-state` 时为 `null`；有 `cost-state` 时返回 `total` / `input` / `output` / `cache_read` / `cache_creation` / `cache_ratio` 且数值与四类之和、占比公式一致；总量为零时 `cache_ratio` 为 `null`；更新 `TestAPISessions_FieldNames` 白名单加入 `usage`（双向断言）；与 `stats.SessionStats.TotalTokens()` / `CacheRatio()` 口径一致。运行 `go test -tags smoke ./internal/web/ -run TestAPISessions` 确认新断言失败（红）
- [x] 2.2 实现：`sessions.go` 的 `sessionItem` 新增 `Usage *sessionUsage`（`json:"usage"`，不加 `omitempty`）；`sessionUsage` 字段名与 `usage.go` 对齐（`total` / `input` / `output` / `cache_read` / `cache_creation` / `cache_ratio`），其中 `cache_ratio` 为 `*float64`；由 `sess.Usage` 构造，`total` 与 `cache_ratio` 直接调用 `stats.SessionStats{...}.TotalTokens()` / `.CacheRatio()` 计算，不另写公式；同步更新 `sessionItem` 注释。运行 `go test -tags smoke ./internal/web/` 通过

## 3. 前端会话表（`internal/web/assets`）

- [x] 3.1 `sessions.js` 新增纯函数 `fmtUsage(u)`：`u` 为空或 `totalTokens(u) === 0` 返回 `—`，否则返回 `fmtCompact(total) + ' (' + cacheRatioText(u) + ')'`，复用 `window.CCL.usageFormat`；同时提供四类分项 hover 文本的纯函数（如 `usageTitle(u)`）；导出到 `window.CCL.sessionsFormat`。在 `internal/web/jstest/sessions.test.mjs` 加载 `usageformat.js` 后补用例：常规值、零总量、`null`/`undefined`、占比 0 但总量非零显示 `0.0%`、与 `usageformat` 进位一致。运行 `node --test internal/web/jstest/*.test.mjs` 通过
- [x] 3.2 会话表加两列：`renderTable` 在「体积」后插入「用量」列（`w-usage`，单元格文本用 `fmtUsage`、`title` 用分项），末尾插入「操作」列（`w-act`，每行「删除」按钮）；`style.css` 增加 `.session-table .w-usage { width: 150px; }`（与 `sessions.js` 中列宽约定一致）。删除按钮：`window.confirm` 含会话标题（空标题用 id）与「7 天可恢复」提示；确认后调用既有 `DELETE /api/sessions/p/{project}/{id}`；成功清除该行勾选、状态行「已移到回收站。」并 `loadIndex(true).then(loadTrash)`；404 提示已不存在；其它错误提示「删除失败：…」；取消不发请求。两个视图共用 `renderTable`，不额外分支；回收站表不动
- [x] 3.3 在 `internal/web/e2e/console.test.mjs` 补浏览器用例：利用 `PROJECTS_DIR` 自造带 `cost-state` 的会话（含多段 `startTime`），切到「全部」与点进单个项目视图分别用 `colIndex(表, '用量')` / `colIndex(表, '操作')` 按列名取列（不按位置），断言用量文本格式与 `—` 占位；点某行「删除」并确认，断言会话进回收站、列表与回收站计数刷新、状态行有结果；再用取消确认（临时改 dialog 行为）验证不删。运行 `bin/verify-console-e2e.sh` 通过

## 4. 文档与 CHANGELOG

- [x] 4.1 更新 `docs/web-console.md` 会话视图一节：说明「用量」列来源为会话记录的 `cost-state`（与遥测实测一致、不受 90 天保留期限制、活动会话写出前显示 `—`）、四类词元与缓存占比口径、以及「操作」列单行删除进回收站的行为
- [x] 4.2 在 `CHANGELOG.md` 的 `[Unreleased]` 段记录本次功能（Features / Tests / Docs 分类）

## 5. 集成校验

- [x] 5.1 运行 `go test -tags smoke ./...`、`gofmt -l .`、`node --test internal/web/jstest/*.test.mjs`、`openspec validate web-session-usage-delete --strict` 全部通过
- [x] 5.2 在 Docker 里跑 `bin/verify-sessions-docker.sh`（会话删除相关回归）与 `bin/verify-console-e2e.sh` 通过；**不在真实 HOME 上跑任何删除操作**

## Workflow follow-up

- 归档 change（`openspec archive`）后 diff 主 spec：逐条比对 `web-session-console` 的 requirement 场景数，确认两条 MODIFIED（`the session index reports the stored sessions`、`session metadata is extracted under a field allowlist`）整条替换没有吞掉既有场景；补回时主 spec 与归档 delta 两处都改。
- 提交与推送前先单独确认；commit message 用简体中文且不写版本号。
