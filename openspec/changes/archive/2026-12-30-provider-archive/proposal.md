# Proposal

## Why

用户会积累一批不再使用、但又不舍得删除的 provider（旧账号、临时网关、换过 key 的配置）。现在只能二选一：留着——每次启动 TUI 都要在一长串列表里翻找；删掉——配置文件没了，想找回只能翻 `~/.cc-launcher/backups` 的带时间戳备份。

需要一个「归档」状态：配置原样保留，但退出选择列表；web 控制台仍能看到、编辑、恢复。

## What Changes

- 存储布局：在 provider 目录下新增归档子目录 `~/.cc-launcher/providers/archived/`；归档 = 把 `<name>.json` 移入该目录，恢复 = 移回 provider 目录。归档/恢复都是同一文件系统内的原子移动，不复制、不备份、不覆盖已有文件。
- 名称唯一性跨「活跃 + 归档」两个位置保持：创建、复制、归档、恢复遇到同名冲突一律拒绝（不静默覆盖）。这样 `name` 在全部 provider 接口里仍是唯一标识。
- 选择列表隐藏归档项：`Manager.List()` 只返回活跃 provider；TUI 选择列表、`ccl provider --list`、`ccl provider <name>` 切换、`ccl provider validate` 都把归档项当不存在。web 控制台列表用新增的 `ListAll()` 拿到全部（带 `archived` 标记）；`GET /api/providers` 默认仍只返回活跃项，带 `?include_archived=1` 才包含归档项（保持既有 API 消费方兼容）。
- 额度：归档项不参与周期刷新（`quota.Enumerate` 只读 provider 目录顶层文件，天然跳过 `archived/` 子目录）；不能被激活声明；但额度数据条目**保留**——web 删除时的 `pruneQuotaEntries` 与 daemon 周期刷新里的 `quota.RefreshAll` 都必须把归档项算进 prune live 集合（否则归档的额度数据会被误清）。
- web 控制台：
  - 左栏列表：归档项在名称后追加后缀 `[已归档]`；活跃项在前、归档项在后，各自按 `(order, name)` 排序。
  - 右侧标题行按钮：活跃项为「保存 / 复制 / 归档 / 删除」（归档紧挨在删除之前）；归档项为「保存 / 复制 / 恢复 / 删除」（恢复取代归档，同样在删除之前）。
  - 归档前弹出确认框说明文件会被移入 `archived/`；恢复直接生效。
  - 归档项仍可在控制台查看与编辑（读写落到归档目录里的文件，沿用乐观锁 / 校验 / 备份 / 原子写），页面标题路径显示为 `~/.cc-launcher/providers/archived/<name>.json`。
  - 归档项的额度卡 / 用量卡不发起请求，显示「已归档」说明（归档项不刷新额度与用量）。
  - 新增 `POST /api/providers/{name}/archive` 与 `POST /api/providers/{name}/restore`；`GET/PUT/DELETE /api/providers/{name}`、`copy` 对活跃与归档项都能按名字解析（名称跨两处唯一）。
- CLI 不新增归档命令（本次只做 web 入口）；`ccl provider --delete` 仍只作用于活跃 provider。

## Capabilities

### New Capabilities

- `provider-archive`: 归档 provider 的存储布局（`providers/archived/`）、归档 / 恢复 / 同名冲突语义、归档项在选择列表与额度刷新中的可见性，以及 prune live 集合包含归档项。

### Modified Capabilities

- `provider-list-rendering`: `Manager.List()` 只返回未归档 provider；新增 `Manager.ListAll()` 返回活跃 + 归档（`Info.Archived` 标记），排序为活跃在前、归档在后，各自按 `(Order asc, Name asc)`。
- `web-config-console`: `GET /api/providers` 返回全部 provider 并带 `archived` 标记；provider 读写 / 删除 / 复制按名字跨活跃与归档解析；新增归档 / 恢复端点与按钮、`[已归档]` 后缀、归档项卡片展示；创建 / 复制拒绝与归档项同名；删除时 prune live 集合包含归档项。

## Impact

- `internal/provider/provider.go`：`Info.Archived`、`ListAll()`、`Archive()`、`Restore()`、归档路径解析与冲突检查、创建 / 复制的跨位置重名检查
- `internal/web/providers.go`、`internal/web/server.go`、`internal/web/paths.go`：列表 `archived` 字段与 `include_archived` 参数、归档 / 恢复路由与处理器、读写删除按位置解析、prune live 集合
- `internal/quota/refresh.go`、`cmd/cc-launcher/serve.go`：`RefreshAll` 增加显式 live 集合（活跃 refs ∪ 归档项名），避免 daemon 周期 prune 清掉归档额度条目
- `internal/web/assets/providers.js`（及必要样式）：后缀、按钮、确认框、归档项卡片与路径显示
- 测试：`internal/provider/provider_test.go`、`internal/web/server_test.go`、`internal/quota/refresh_test.go`、`internal/web/jstest/`、`internal/web/e2e/console.test.mjs`（或容器 e2e）
- 文档：`docs/web-console.md`、`CHANGELOG.md` `[Unreleased]`
- 不改：provider JSON 配置格式、`ReservedKeys`、`quota.Enumerate` 的顶层扫描逻辑、state.json 的 active / dir_bindings 内容（归档不自动改写绑定）、CLI 子命令集合
