# Tasks

## 1. 先写会失败的测试（TDD 红）

- [x] 1.1 在 `internal/web/jstest/sessions.test.mjs` 补 Windows 路径用例：短路径原样返回；长路径 `ellipsisPath` 默认/40/60 上限均以 `...\` 开头、按 `\` 拼接、保留最后一段且不含 `/`；`ellipsisPathToWidth` 宽度为 0 的降级路径同样按反斜杠风格输出。运行 `node --test internal/web/jstest/sessions.test.mjs`，确认新用例因现有 `split('/')` 行为而失败（红），且失败原因符合预期
- [x] 1.2 确认真实路径风格：验证混合/盘符路径（如 `D:\work\proj`）的切段不会丢掉 `D:` 段（可在同一测试里断言）

## 2. 实现路径风格切段（TDD 绿）

- [x] 2.1 在 `internal/web/assets/sessions.js` 抽取共用路径切段/拼接 helper：按是否含 `\` 决定分隔符，用 `/[\\/]+/` 切段并过滤空段，省略前缀为 `'...'` + 分隔符；`ellipsisPath` 与 `ellipsisPathToWidth` 改用它，保持函数签名与“最后一段永远保留”的既有策略。运行 `node --test internal/web/jstest/sessions.test.mjs` 验证全绿
- [x] 2.2 运行 `go test -tags smoke ./internal/web/...` 验证 `TestFrontendJS_UnitTests` 与全部 Go 测试通过（注意必须带 `-tags smoke`）

## 3. 文档与校验

- [x] 3.1 在 `CHANGELOG.md` 的 `[Unreleased]` 段 `Fix` 分类下记录 Windows 路径省略显示修复
- [x] 3.2 运行 `openspec validate fix-windows-path-ellipsis --strict` 验证 proposal/specs/design/tasks 校验通过

## 4. 右侧会话列表覆盖（用户指出不能只修左栏）

- [x] 4.1 右侧标题行（`.page-head .sub`）的筛选项目路径也改为按原路径风格省略（完整路径放 `title`），与左栏、右表「项目」列共用同一套规则
- [x] 4.2 在 `internal/web/e2e/console.test.mjs` 增加浏览器用例：自造 Windows cwd 会话，断言左栏、右侧会话表项目列、筛选后标题行三处都显示 `...\spark_industry_master`（不含 `/`）且 `title` 为完整路径；运行 `bin/verify-console-e2e.sh` 验证全绿

## Workflow follow-up

- 归档 change（`openspec archive`）后 diff 主 spec `openspec/specs/web-session-console/spec.md`，确认新增 requirement 的场景数完整、既有 requirement 未被吞掉。
- 提交与推送前先单独确认；commit message 用简体中文且不写版本号。
