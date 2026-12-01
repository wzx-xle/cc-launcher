## Why

**历史会话只涨不减，官方没有按会话粒度的清理入口。** Claude Code 把每次会话的完整记录写进 `~/.claude/projects/<编码cwd>/<session-id>.jsonl`。本机实测：**17 个项目目录、67 个主会话记录、约 176 MB（2026-11-27 复测已涨到 206 MB），单个最大 44.9 MB**（一个会话占了 63 MB 的一个项目里的绝大部分）。Claude Code 官方只给两条路——`claude purge <path>` 整项目一刀切（连 `~/.claude.json` 条目和 file history 一起删），`claude rm <id>` 只管 `--bg` 启动的后台会话——**普通历史会话既列不出来，也没法挑着删**。

**清理这件事天然落在 web 控制台。** ccl 已经有常驻 daemon、有 token 保护的 web 控制台、已经在读本机的 telemetry.db 和 quota.json。删除会话文件不需要新端口、新进程、新一套鉴权。

**现状是手动 `ls` + `rm`。** 会话 id 是 uuid；项目目录名是编码后的 cwd（`-` 与路径分隔符有歧义，**反推不出真实路径**）；手工清理既无从判断"哪个会话老"，也容易删错项目。

## What Changes

- `/ui` 从三视图扩成**四视图**，新增「会话」视图
  - 左栏：项目列表（真实 cwd + 会话数 + 总体积）
  - 右栏：全局会话表（勾选、按时间排序、体积/标题/最后修改时间）
- 新增**会话索引**：扫描 `~/.claude/projects/`，为每个会话产出 id / 标题 / 所属项目（**不透明 ID**）/ 体积 / 最后修改时间
- 三种删除粒度：勾选单个会话、整项目目录、按时间阈值批量
- 删除走**回收站**（`~/.cc-launcher/trash/`），由 serve 后台定期自动清空
- 顺带修 `assetVersion()` 的缓存 bug：它只取 `assets/app.js` 的字节长度，改动其它前端资源不会 bump 版本号 → 浏览器拿旧文件
- `web-config-console` 的四条 requirement 改写：视图数（三→四）、"exactly two editable files" 与新能力的边界、写操作的路径白名单、"写前备份"扩展为"删除即入回收站"
- **路径泄露防护**：项目目录名本身就是编码后的绝对路径（含用户名），**不能出现在响应里、也不能由客户端提交**——改用**不透明项目 ID**（目录名的 sha256 前 8 位）；回收站条目的原路径同样脱敏

## Capabilities

### New Capabilities

- `web-session-console`: 会话索引与会话清单的展示、按会话粒度的删除操作、回收站与其定期清理

### Modified Capabilities

- `web-config-console`: 顶栏由三视图扩到四视图；"exactly two editable files" 明确会话记录可列出与删除但不可编辑；写操作的路径白名单扩展到会话端点；写操作"先备份"的语义扩展为"删除即入回收站"

## Impact

**新增**

- `internal/sessionindex/` —— 扫描 `~/.claude/projects/` + 按字段白名单提取会话元数据（独立于 `internal/sessiondir` 的 cwd resolver，见 design D1）
- `internal/jsonlscan/` —— token 流原语（惰性回调式，永不返回 `RawMessage`）
- `internal/web/sessions.go` —— 会话视图的读写路由
- `internal/web/assets/sessions.js` —— 会话视图模块
- `internal/web/jstest/sessions.test.mjs` —— 前端格式化函数单测

**修改**

- `internal/web/server.go` —— `Mount` 挂路由 + 同步注释版路由表；`assetVersion()` 换算法（抽成 `assetVersionOf(fsys)` 以便测试）
- `internal/web/assets.go` —— `//go:embed` 列表加 `assets/sessions.js`
- `internal/web/assets/index.html` / `app.js` / `style.css` —— nav 按钮、视图容器、VIEWS 注册、项目树与表格样式
- `internal/web/assets_test.go` —— nav 按钮 / 视图容器 / script 引用 / 资源可达表 四处断言
- `internal/web/claude.go` —— 既有"只做用户级两个文件"的注释需重新表述（见 design D11）
- `cmd/cc-launcher/serve.go` —— 接线 projectsDir / trashDir，新增回收站定期清理 goroutine

**行为变更**

- daemon 多一个后台 goroutine（回收站定期清理），沿用现有 `quotaRefreshLoop` / `retentionPruneLoop` 的形态
- `~/.cc-launcher/trash/` 会被自动创建（0700）

**文档**

- `docs/web-console.md` 的"能改什么，不能改什么（故意的）"表要加会话删除这一项

**不涉及**

- 不改 Claude Code 的任何文件格式，不改 daemon 的 telemetry schema，不改 `internal/sessiondir` 的行为（spec 不变，只换内部实现）
- 不读会话内容：白名单只有顶层 `cwd` 与 `ai-title` 记录的 `aiTitle` 两个字段，prompt / message 类记录一律跳过
- 不显示会话成本（`cost-state` 在文件末尾，读它要扫完 159 MB，而需求只要了标题）
