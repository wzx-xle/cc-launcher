## 1. 服务端：把「算集合」与「执行删除」拆开

- [x] 1.1 在 `internal/web/sessions.go` 定义 `pruneTarget`（会话 + 记录路径 + 附属目录路径 + 字节数）与 `prunePlan`（天数 / cutoff / 待删列表 / 算不出来的数量 / 总字节数）
- [x] 1.2 实现 `planPrune(days int) prunePlan` —— **纯计算，零副作用**：强制重扫（`Index(true)`，因为阈值删的是"当前"的会话，缓存里的旧 mtime 会误判）→ 按 mtime 过滤 → 反查项目目录 → 用 `trash.DirSize` 算「记录文件 + 附属目录」的字节数。**绝不**调 `MoveSession`、**绝不**调 `Invalidate`、**绝不**写任何东西 —— 这三条要写成注释
- [x] 1.3 实现 `executePrune(plan prunePlan) pruneResponse` —— 逐个 `MoveSession`，搬成的累加 `Deleted`/`Bytes`，搬不成的计入 `Failed`（**逐个尽力**，与现有行为一致）
- [x] 1.4 `handleAPISessionsPrune` 改成：`days` 范围校验 → `planPrune` → `dry_run` 则返回预演、否则 `executePrune` → **真的删了东西之后**才 `Invalidate()`
- [x] 1.5 `days` 范围校验：`days < 1` **或** `days > 3650` → `400`，**必须在算 cutoff 之前**。越界时**什么都不删**
- [x] 1.6 cutoff 改成 `time.Now().AddDate(0, 0, -days)`；**注释里写明「范围校验才是主防线，换算方式只是次要」** —— 将来有人以为「用了 AddDate 就安全」而删掉上限，就重演了删光事故

## 2. trash：字节数算法只留一份

- [x] 2.1 把 `internal/trash/trash.go` 的私有 `dirSize`（879 行）导出为 `DirSize(path string) int64`
- [x] 2.2 `DirSize` 对**不存在的路径**返回 0（大部分会话没有附属目录）
- [x] 2.3 补单测：空目录 / 不存在的路径 / 嵌套目录的字节数

## 3. 预演的响应体

- [x] 3.1 定义 `prunePreviewResponse`：`dry_run` / `would_delete` / `would_fail` / `bytes` / `sessions`
- [x] 3.2 会话项报 `id` / `project`（**不透明 ID**）/ `cwd`（**过 `pathutil.Shorten` 脱敏**）/ `title` / `size` / `mod_time` —— 脱敏口径与 `GET /api/sessions` **完全一致**，不多不少
- [x] 3.3 `bytes` 用 `trash.DirSize` 算「记录文件 + 附属目录」，与 `MoveSession` 报的 `dirSize(payloadDir)` **同一套算法**

## 4. 前端：预演取代客户端预览

- [x] 4.1 `doPrune`（`internal/web/assets/sessions.js:802`）改成：先 `POST {days, dry_run:true}` 预演 → `would_delete === 0` 就用状态行说「没有超过 N 天的会话」并**不发删除请求** → `confirm(...)`（数字**全部来自预演结果**）→ 再 `POST {days}` 实际删除
- [x] 4.2 **删掉**客户端那份 `state.sessions.filter(...)`（809-813 行）—— 它用缓存索引算 hit，是**错位的根源**
- [x] 4.3 确认框内容用预演结果：会话数 / 总体积 / 涉及哪些项目 / 最老与最新的修改时间（比现在那句「将删除 N 个会话（X MB）」有用得多）
- [x] 4.4 天数输入框加 `max="3650"`，与服务端一致（前端只是 UX，**服务端才是权威**）

## 5. 测试

- [x] 5.1 `days > 3650` → `400`，且**什么都没删**（断言会话文件仍在、回收站没多条目）
- [x] 5.2 `days = 3650` → `200`（边界值合法）
- [x] 5.3 `dry_run` **不删任何东西**：会话文件仍在、回收站条目数不变、索引缓存**未被失效**
- [x] 5.4 **同一性**：预演报的集合 == 实际删掉的集合（会话 id 逐一比对）
- [x] 5.5 预演报的字节数 == 实际搬走的字节数
- [x] 5.6 **脱敏护栏**：预演响应里**不含项目目录名**、**不含绝对路径**（逐字节查）
- [x] 5.7 e2e 补一条完整的「**预演 → 确认 → 删除 → 回收站里出现的就是预演的那批**」—— 现有 e2e 对 prune **只测了按钮文案跟着天数变**，删除行为本身没测

## 6. 验证

- [x] 6.1 `go test ./... -count=1` 全绿
- [x] 6.2 **变异测试**：① 去掉 `days` 上限 → 5.1 必须红；② 让 `planPrune` 顺手删了东西 → 5.3 必须红；③ 让预演用另一套计算 → 5.4 必须红。**没验证过能变红的断言等于没有断言**
- [x] 6.3 `bin/verify-sessions-docker.sh` 全绿 —— **删除类操作一律在容器里跑**（`~/.claude/projects/` 下的会话转录不可再生）
- [x] 6.4 `bin/verify-console-e2e.sh` 全绿
- [x] 6.5 **`dry_run` 是只读的 → 在真实 daemon 上验一次**：只发 `dry_run:true` 的 POST，断言会话文件数、回收站条目数、索引都没变。**只发预演请求，绝不发真实删除请求**

## 7. 归档

- [x] 7.1 `openspec archive sessions-prune-dry-run`
- [x] 7.2 **归档后 diff 一遍主 spec**：改的那条 3 → **4** 个场景（新增 "a threshold above the maximum is rejected"）、新增的那条 **4** 个场景，其余 **14 条一条不少、场景数不变**。MODIFIED 是**整条替换**不是合并，少了的就是被静默吞掉的
- [x] 7.3 确认主 spec 里两条 requirement 都在（MODIFIED 的那条含 `3650`、ADDED 的那条含 `preview`）

## 8. 收尾

- [x] 8.0 `docs/web-console.md`：阈值删除那段补上「预览来自服务端」与「天数上限 3650 天」
- [x] 8.1 `CHANGELOG.md` 的 `[Unreleased]` 段补条目（Fixes 记护栏与预演、OpenSpec 记归档）—— 按 CLAUDE.md，**平时就记**
- [x] 8.2 commit：简体中文 message、conventional commit 前缀、**message 里不写版本号**
- [x] 8.3 **不 push、不打 tag** —— 等用户明确指示
