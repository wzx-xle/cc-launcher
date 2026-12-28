# Tasks

## 1. 先写会失败的测试（TDD 红）

- [x] 1.1 在 `internal/web/server_test.go` 补用例：`GET /ui`（无 cookie）的 401 页面含 `name="token"` 输入框与提交按钮（form action `/ui`、method get）；`GET /ui?token=wrong` 的 401 页面含「token 不正确」提示且不种 cookie；正确 token 仍走 302 + cookie（既有用例）。运行 `go test ./internal/web/ -run 'TestAuth'` 确认新断言失败（红）
- [x] 1.2 在 `cmd/cc-launcher/web_host_test.go` 补 `printWebURLs` 输出断言：输出含一行纯 token（行内容 trim 后等于 token），`--rotate` 路径同样。运行 `go test ./cmd/cc-launcher/ -run 'Web'` 确认失败（红）
- [x] 1.3 在 `internal/web/e2e/console.test.mjs` 增加浏览器用例：新 browser context 打开 `/ui`（无 cookie）→ 401 页面 → 填错误 token 提交 → 页面显示错误提示且仍在 401 页面 → 填正确 token 提交 → 进入控制台（`.nav-btn` 出现）。运行 `bin/verify-console-e2e.sh` 确认失败（红）

## 2. 实现（TDD 绿）

- [x] 2.1 `internal/web/server.go`：`unauthorizedHTML` 改为函数 `unauthorizedHTML(wrongToken bool)`，页面加 token 输入表单（`<form method="get" action="/ui">` + `<input name="token">` + 提交按钮），错误 token 时多一行提示；内联脚本在错误页用 `history.replaceState` 清掉地址栏 query；`protect` 在 `tok != ""` 且不匹配时传 `wrongToken=true`
- [x] 2.2 `cmd/cc-launcher/web.go`：`printWebURLs` 增加 token 参数，在 URL 列表后打印「访问 token」与一行纯 token；`runWeb` 两处调用（正常与 `--rotate`）传入当前 token
- [x] 2.3 运行 `go test ./internal/web/ ./cmd/cc-launcher/` 与 `go test -tags smoke ./...` 验证全绿

## 3. 文档与校验

- [x] 3.1 在 `CHANGELOG.md` 的 `[Unreleased]` 段（`Features` 或 `Fix` 分类）记录本次调整
- [x] 3.2 运行 `gofmt -l .`、`openspec validate web-token-entry --strict`、`bin/verify-console-e2e.sh` 验证通过

## Workflow follow-up

- 归档 change（`openspec archive`）后 diff 主 spec `openspec/specs/web-usage-stats/spec.md`，逐条比对场景数确认既有 requirement 未被吞掉（本次是 MODIFIED，整条替换）。
- 提交与推送前先单独确认；commit message 用简体中文且不写版本号。
