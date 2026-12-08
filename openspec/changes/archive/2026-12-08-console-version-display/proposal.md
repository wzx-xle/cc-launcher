## Why

控制台页头目前只有标题、四个视图按钮和主题开关 —— **看不出服务这个页面的 ccl 是哪个版本**。

这不是小事。本机的 daemon 是**常驻进程**：用户升级了 `ccl`（`ccl serve --restart` 之前）之后，页面上跑的还是**旧二进制**。这时候：

- 用户在页面上看到的行为对不上自己刚装的版本 → 不知道该重启 daemon 还是改配置
- 提 issue 时说不清"哪个版本的行为" → 排查来回问一轮

而版本号**本来就有**（`main.Version`，ldflags 注入的 `git describe --tags`），只是没送到页面上。

## What Changes

- **页头主题开关前面加一行 `Version: <version>`**
- **版本号由 cmd 层传进 web 包**（`web.Options.Version` ← `main.Version`）—— web 包不能反向依赖 cmd 包（依赖方向单向：cmd → web）
- **服务端替换占位符**：`index.html` 里写 `__APP_VERSION__`，`indexHTML()` 在返回前替换掉（与既有的 `__ASSET_VERSION__` 同一套机制）
- **前导 "v" 去掉**：本仓的 CHANGELOG 段（`## [0.28.3]`）与 release notes 都是不带 "v" 的写法，页头跟着走；后面的部分原样保留（领先于 tag 时的 `-6-g2f479e9`、脏工作区的 `-dirty` 正是排障要看的）
- **没注入版本号时显示 `dev`**（而不是空着）
- **spec 变更**：`web-config-console` 的 "the dashboard is a four-view console with a top navigation bar" 改写，补上版本号的规则 + 1 个场景

## Capabilities

### New Capabilities

（无）

### Modified Capabilities

- `web-config-console`: 改写 "the dashboard is a four-view console with a top navigation bar" —— 顶栏 MUST 以 `Version: <version>` 的形式报告**服务这个页面的二进制**的版本，位置在主题开关前面；没注入版本号的构建 MUST 报告 `dev`

## Impact

**服务端（`internal/web/`）**

- `server.go`：`Options` 加 `Version` 字段；`handleUI` 把它传给 `indexHTML()`
- `assets.go`：`indexHTML(version)` 替换 `__APP_VERSION__`；新增 `displayVersion()`（去前导 "v"、空 → "dev"）
- `assets/index.html`：主题开关前加 `<span class="app-version" id="app-version">Version: __APP_VERSION__</span>`
- `assets/style.css`：`.app-version` 样式（弱化成次要信息：`--text-muted` / 12px / 等宽数字）

**cmd 层（`cmd/cc-launcher/`）**

- `serve.go`：`web.Options{Version: Version}` —— 传的是**daemon 这个二进制**的版本

**测试**

- `internal/web/server_test.go`：断言页头显示版本号（去掉前导 "v"）、占位符被替换、没注入时显示 "dev"
- `internal/web/e2e/console.test.mjs`：断言页头有非空的版本号，且**位置在主题开关前面**

**spec**

- `openspec/specs/web-config-console/spec.md`：改写 1 条 requirement，补 1 个场景

**文档**

- `CHANGELOG.md` 的 `[Unreleased]` 段补记（与代码同一个 commit）
