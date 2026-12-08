## 1. 服务端：把版本号接到页面上

- [x] 1.1 `internal/web/server.go`：`Options` 加 `Version string` 字段（cmd 层传进来的 ccl 版本）
- [x] 1.2 `internal/web/assets.go`：`indexHTML(version)` 替换 `__APP_VERSION__` 占位符；新增 `displayVersion()`（去前导 "v"、空 → "dev"）
- [x] 1.3 `internal/web/server.go` 的 `handleUI`：把 `s.opts.Version` 传进去
- [x] 1.4 `cmd/cc-launcher/serve.go`：`web.Options{Version: Version}` —— 传的是 **daemon 这个二进制**的版本（用户升级了 ccl 但没重启 daemon 时，两者不同 —— 页面上要写的是在服务页面的那个）

## 2. 前端：页头加一行

- [x] 2.1 `internal/web/assets/index.html`：主题开关**前面**加 `<span class="app-version" id="app-version" title="ccl 版本">Version: __APP_VERSION__</span>`
- [x] 2.2 `internal/web/assets/style.css`：`.app-version` 样式（`--text-muted` / 12px / `tabular-nums` / `nowrap`）—— 弱化成次要信息，别跟标题抢注意力

## 3. 测试

- [x] 3.1 `internal/web/server_test.go`：断言页头显示 `Version: 9.9.9-3-gabc1234`（前导 "v" 去掉、后面的部分原样保留）
- [x] 3.2 断言 `__APP_VERSION__` 占位符没漏到页面上
- [x] 3.3 断言没注入版本号时显示 `dev`（而不是空着）
- [x] 3.4 `internal/web/e2e/console.test.mjs`：断言页头有非空的版本号，且**位置在主题开关前面**（boundingBox 比较）

## 4. 验收

- [x] 4.1 `go build ./... && go vet ./... && go test ./...` 全绿
- [x] 4.2 `gofmt -l .` 无输出
- [x] 4.3 全量 e2e（`bin/verify-console-e2e.sh`）40/40 通过
- [x] 4.4 视觉确认：浅色 + 深色两个主题下版本号都可读（截图实测）

## 5. 收尾

- [x] 5.1 `CHANGELOG.md` 的 `[Unreleased]` 段补记（**与代码同一个 commit**）
- [x] 5.2 `openspec archive` 归档（用户确认后再执行）
- [x] 5.3 归档后 diff 主 spec：逐条比场景数（`web-config-console` 的 "the dashboard is a four-view console with a top navigation bar" 场景数 4 → 5），少了的就是被吞掉的，补回主 spec 与归档 delta 两处
