## 1. 补上缺失的那道防线：字段名清单改成双向契约

- [x] 1.1 把 `TestAPISessions_FieldNames`（`internal/web/sessions_test.go:90`）从「`strings.Contains` 查原始 body」改成**解析原始 body 取键集**：用 `map[string]any` 收 `sessions` 数组的元素。**不能改用 `sessionsResponse` struct 断言** —— `encoding/json` 会把未知字段**静默丢掉**，用 struct 断言的话实现多报字段照样绿，那正是这次漏账没被发现的根因
- [x] 1.2 断言改成「键集**恰好等于**白名单」：多一个字段红、**少一个字段也红**。白名单 = `id` / `cwd` / `title` / `size` / `mod_time` / `start_time` / `project`
- [x] 1.3 错误信息要写明「spec 说响应只能有这些字段」—— 否则将来有人合法地加了字段、测试红了，下一个人会以为测试坏了而删掉断言（防线被自己拆掉）
- [x] 1.4 断言范围只覆盖**每个 session 条目**的键集。顶层响应还有 `sessions` / `projects` / `projects_dir_available`，`projects` 条目的字段集又不同（`distinct_cwds` / `session_count` / `total_size` / `memory_files`）—— 按 design D5，**不在本次范围**

## 2. 钉住 `start_time` 的语义

- [x] 2.1 新增用例：会话前几条记录**没有** timestamp、后面有一条 → `start_time` 是**那条**记录的时间（**不是**第一条记录的时间、**不是**文件 mtime）
- [x] 2.2 同一用例里断言 `start_time` 是**合法的 RFC 3339**，且**不晚于** `mod_time` —— 开始时间晚于最后修改是物理上不可能的组合（`sessionindex` 侧已有同款断言，web 侧补上）
- [x] 2.3 新增用例：会话**完全没有** timestamp → `start_time` 是**空串**，且**字段存在**（不是省略）—— 这是 spec 新增场景 "a session without a timestamp is reported with an empty start time" 的直接实现

## 3. 验证

- [x] 3.1 `go test ./internal/web/ -run 'Sessions' -count=1` 全绿
- [x] 3.2 `go test ./... -count=1` 全绿（核心包无缓存重跑）
- [x] 3.3 **变异测试**（必做）：临时改实现 —— ① 把 `start_time` 改名 ② 给 session 条目多报一个字段 —— 新断言**必须红**；改回来**必须绿**。**没验证过能变红的断言等于没有断言**（本仓库吃过"跑 N 次没红就当没问题"的亏）
- [x] 3.4 `openspec validate session-start-time-spec` 通过

## 4. 归档

- [x] 4.1 `openspec archive session-start-time-spec`
- [x] 4.2 **归档后 diff 一遍主 spec**：逐条 requirement 比对**场景数** —— 被改的那条应从 **3 个场景变 5 个**（新增 "the start time is reported" 与 "a session without a timestamp is reported with an empty start time"），其余 **14 条一条不少、场景数不变**。MODIFIED 是**整条替换**不是合并，少了的就是被静默吞掉的
- [x] 4.3 确认主 spec 里那条 requirement：字段名清单含 `start_time`、有 "MUST NOT carry any field other than …" 那句、`start_time` 的来源/格式/空值三句都在

## 5. 收尾

- [x] 5.1 `CHANGELOG.md` 的 `[Unreleased]` 段补一条（Fixes 或 Docs 分类）—— 按 CLAUDE.md，**平时就记**，不发版时才转正式段
- [x] 5.2 commit：简体中文 message、conventional commit 前缀、**message 里不写版本号**
- [x] 5.3 **不 push、不打 tag** —— 等用户明确指示
