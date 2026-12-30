# Tasks

## 1. Provider 层：归档存储与列表语义

- [x] 1.1 在 `internal/provider/provider_test.go` 补用例（TDD 红）：`List()` 排除 `archived/` 下的文件；`ListAll()` 返回活跃在前、归档在后且各自按 `(order, name)` 排序、归档条目带 `Archived=true` 与完整元数据；`archived/` 不存在时 `ListAll()` 返回空且不报错；活跃与归档同名时 `ListAll()` 只报活跃项；`Archive` / `Restore` 移动前后字节一致；归档目标已存在 / 恢复目标已存在时拒绝且两个文件都不变；归档不存在或已归档的 provider、恢复活跃或不存在的 provider 报错；非法名字（`../x`、含分隔符）被拒绝。运行 `go test -tags smoke ./internal/provider/` 确认新断言失败（红）
- [x] 1.2 `internal/provider/provider.go` 实现：`Info.Archived`、`ArchivedDir()`、`ListAll()`（缺失目录视为空、跳过非 `.json` 与子目录、跳过被活跃同名遮蔽的归档项）、`Archive(name)`、`Restore(name)`、`Resolve(name)`（先活跃后归档，返回路径 / 是否归档 / 是否存在）、`SaveRawAt(path, content)`（供 web 写归档文件）；`Archive` / `Restore` 用 `os.Rename`，移动前检查目标存在即返回冲突错误、不先删目标；归档路径做 `ValidName` + Abs 前缀复核；`List()` / `Get()` / `Exists()` 保持只认活跃。运行 `go test -tags smoke ./internal/provider/` 变绿
- [x] 1.3 `CreateWithEnv` 与 web 创建 / 复制路径都拒绝与归档项同名（web 创建走 `SaveRaw`，不走 `CreateWithEnv`，三处都要查）：`CreateWithEnv` 内查 `Resolve` / 归档存在性；web 侧在 3.1 接上 `Resolve` 检查；错误文案区分「已存在」与「同名配置在归档中」。补用例：归档目录有 `foo.json` 时 `CreateWithEnv("foo", …)` 失败、已有活跃 `foo` 时归档失败。运行 `go test -tags smoke ./internal/provider/` 通过

## 2. 选择列表与额度适配

- [x] 2.1 TUI / CLI 侧：`internal/tui/tui.go` 空列表错误文案改为「暂无可用提供商配置（已归档的提供商不在选择列表中）」；`internal/cli/cli_test.go` 补用例：`ccl provider --list` 不显示归档项、`ccl provider <archived>` 报不存在、`ccl provider validate <archived>` 报不存在；TUI 测试：归档项不出现在列表、预选指向归档项时无 `[*]` 标记。运行 `go test -tags smoke ./internal/cli/ ./internal/tui/` 通过
- [x] 2.2 `quota.RefreshAll` 增加显式 `live map[string]bool` 参数（与 `refs` 分开），内部 `st.Prune(live)` 改用它；`cmd/cc-launcher/serve.go` 的 `quotaRefreshLoop` 构造 `live` = `refs` 名 ∪ `ListAll()` 中 `Archived=true` 的名字（**不要**用全部 `ListAll` 名字，保持既有「活跃 provider 去掉 quota 配置 / 坏 JSON 时条目被 prune」的行为）；同步更新 `refresh_test.go` / `credential_test.go` / `vendor_rate_test.go` 全部 `RefreshAll` 调用点，并新增用例：归档 provider 的额度条目跨一轮周期刷新仍在、且本轮不发它的请求；`Enumerate` 忽略 `archived/` 子目录；`providerExists` 对归档项返回 false（激活声明被拒）。运行 `go test -tags smoke ./internal/quota/ ./cmd/cc-launcher/` 通过

## 3. Web API

- [x] 3.1 `internal/web/server.go` 注册路由 `POST /api/providers/{name}/archive`、`POST /api/providers/{name}/restore`（均走 `protect` + `writeGuard`），并同步顶部路由注释；`internal/web/providers.go`：`providerItem` 增加 `archived` 字段（不加 `omitempty`）、`handleAPIProviders` 默认用 `List()`、带 `?include_archived=1` 时用 `ListAll()`；新增归档 / 恢复处理器（404 状态不对、409 目标冲突、200 成功）；GET / PUT / DELETE / copy 改用 `Resolve` 解析活跃或归档路径；PUT 写入走 `SaveRawAt(resolvedPath, …)`，并在写前复核文件仍在解析出的位置（位置变化 → 409，不写旧路径），Manager 加进程内互斥锁；创建 / 复制用 `Resolve` 检查活跃或归档同名（409，文案区分归档）；`internal/web/paths.go` 补归档路径白名单复核。在 `internal/web/server_test.go` / `console_test.go` 补用例覆盖：默认列表不含归档、`include_archived=1` 含归档且活跃在前、`archived` 字段始终存在、归档 / 恢复成功与 404/409、读写删复制归档项、保存时位置已变返回 409 且不重建活跃文件、创建 / 复制与归档同名 409、quota / usage / refresh 对归档项 404。运行 `go test -tags smoke ./internal/web/` 通过
- [x] 3.2 `pruneQuotaEntries` 改用 `ListAll()` 构造 live 集合；补测试：删除活跃 provider 后归档 provider 的额度条目仍在，删除归档 provider 后其额度条目被清掉。运行 `go test -tags smoke ./internal/web/` 通过

## 4. Web 前端

- [x] 4.1 `internal/web/assets/providers.js`：`loadList` 请求 `/api/providers?include_archived=1`；左栏归档项名称后追加 `[已归档]`；标题行活跃项为「保存 / 复制 / 归档 / 删除」、归档项为「保存 / 复制 / 恢复 / 删除」；归档前 `window.confirm`（内容与已保存值不同时提示未保存改动会丢失）、恢复直接提交；失败时在 status 槽显示 `归档失败：…` / `恢复失败：…` 且不改选中项；动作成功后 `loadList()` 保持同一 provider 选中；页面标题路径按 `info.archived` 显示 `archived/<name>.json`；归档项不请求 `/quota`、`/usage` 与刷新，卡片显示「已归档」说明；创建 409 时显示后端文案；把可测的纯逻辑（如列表项显示文本、标题行动作序列）导出到 `window.CCL.providerList` 并补 `internal/web/jstest/` 用例。运行 `node --test internal/web/jstest/` 通过
- [x] 4.2 在 `internal/web/e2e/console.test.mjs` 补浏览器用例：新建 provider → 点归档并确认 → 左栏出现 `[已归档]` 后缀、标题行出现「恢复」、额度 / 用量卡显示已归档说明 → 点恢复 → 后缀消失、按钮回到「归档」（用例内用独立 provider 名并在 finally 里恢复，避免污染后续用例）；另验证默认 `/api/providers` 不含归档项、带 `include_archived=1` 才出现。**同步修既有用例**：`DESTRUCTIVE` 正则加 `归档`（否则「所有按钮点一遍」会点归档并接受确认框，把 `minimax` 归档掉导致后续 `selectProvider('minimax')` 找不到）；`selectProvider` 按 `textContent === name` 精确匹配，归档项带 `[已归档]` 后缀需在新用例里用前缀/去后缀匹配（或给 helper 加可选参数），既有活跃项匹配不受影响。运行 `bin/verify-console-e2e.sh` 通过
- [x] 4.3 更新 `docs/web-console.md`：补充归档目录布局、`include_archived` 参数、归档 / 恢复接口与按钮、`[已归档]` 后缀、归档项不刷新额度 / 用量、归档不改写 `state.json` 绑定、归档正在使用的 provider 后运行中会话仍可用但状态栏额度 404 的说明

## 5. 集成校验

- [x] 5.1 运行 `go test -tags smoke ./...`、`gofmt -l .`、`openspec validate provider-archive --strict` 全部通过
- [x] 5.2 在 `CHANGELOG.md` 的 `[Unreleased]` 段记录本次功能（Features / Tests / Docs 分类）

## Workflow follow-up

- 归档 change（`openspec archive`）后 diff 主 spec：逐条比对 `provider-list-rendering`、`web-config-console` 的 requirement 场景数，确认 MODIFIED 整条替换没有吞掉既有场景；补回时主 spec 与归档 delta 两处都改。
- 提交与推送前先单独确认；commit message 用简体中文且不写版本号。
