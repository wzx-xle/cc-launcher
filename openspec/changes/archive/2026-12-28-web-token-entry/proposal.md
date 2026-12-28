# Proposal

## Why

Web 控制台的 session cookie 有有效期（7 天），过期或 token 被 `ccl web --rotate` 轮换后，页面会显示 401 的「需要访问 token」提示页。该页只有一句静态提示，让用户去终端跑 `ccl web` 拿带 token 的 URL —— 用户手里即使已经有 token，也必须回终端重新复制整条 URL 才能恢复访问。

另外 `ccl web` 的输出只打印带 token 的 URL，没有单独一行纯 token；用户从终端复制 token 去页面里粘贴时，要从 URL 里手工挑出 token，不方便。

## What Changes

- 401 的「需要访问 token」页面增加 token 输入框 + 提交按钮：提交后走既有的 `GET /ui?token=<token>` 流程换 session cookie 并重定向回 `/ui`；错误 token 时页面显示错误提示；错误 token 不留在地址栏/历史里。
- `ccl web`（含 `--rotate`）在 URL 列表后额外打印一行**纯 token**（单独一行、只有 token 值），方便直接复制粘贴到页面的输入框。

## Capabilities

### New Capabilities

无。

### Modified Capabilities

- `web-usage-stats`: 修改「dashboard access is protected by a token」——401 HTML 页面提供 token 输入表单并支持从页面提交 token；修改「ccl web is the entry point to the dashboard」——`ccl web` 额外打印一行纯 token。

## Impact

- 后端：`internal/web/server.go`（`unauthorizedHTML`、`protect` 的未鉴权分支）
- CLI：`cmd/cc-launcher/web.go`（`printWebURLs`）
- 测试：`internal/web/server_test.go`、`cmd/cc-launcher/web_host_test.go`、`internal/web/e2e/console.test.mjs`
- 不改 token 生成/存储、session cookie 格式与轮换逻辑
