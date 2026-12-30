# Design

## Context

- provider 配置住在 `~/.cc-launcher/providers/<name>.json`，由 `internal/provider.Manager` 管理；`List()` 只扫描顶层 `.json` 文件并跳过目录（`internal/provider/provider.go:207-217`）。
- 消费方：
  - 选择列表：`cmd/cc-launcher/main.go` 的 `runTUI` 用 `pm.List()`；`internal/cli/cli.go` 的 `listProviders` / `switchProvider` / `validateProvider` 用 `List()` / `Exists()` / `Get()`。
  - 额度：`internal/quota/refresh.go` 的 `Enumerate` 扫描顶层 `.json`（跳过目录）；`LoadProviderRef` 读顶层 `<name>.json`；`cmd/cc-launcher/serve.go` 的 `providerExists` 只认顶层文件。
  - web：`internal/web/providers.go` 直接按 `providerPath(providersDir, name)` 拼顶层路径做 GET/PUT/DELETE/copy；`handleAPIProviders` 用 `pm.List()`；`pruneQuotaEntries` 用 `pm.List()` 构造 live 集合；quota / usage 接口只认活跃 provider。
- `provider.Manager` 的 `Info` 目前没有归档概念；web 路由以 `name` 为唯一键。

## Goals / Non-Goals

**Goals:**

- 归档只是文件移动：不改 provider JSON 格式、不碰 `ReservedKeys`、不重写 JSONC 注释。
- 名称在「活跃 + 归档」两处全局唯一，web 的 `/api/providers/{name}` 系列路由保持单一解析规则。
- 归档项不进入任何选择 / 刷新 / 启动路径，但额度数据条目保留，恢复后仍可用。
- web 控制台完整支持归档 / 恢复与归档项查看、编辑。

**Non-Goals:**

- 不新增 CLI 子命令或 flag（如 `ccl provider --archive`）；CLI 侧只保证归档项不出现在列表、不能切换 / 校验 / 删除。
- 不改 `quota.Enumerate` 的顶层扫描逻辑（`archived/` 是子目录，天然被 `entry.IsDir()` 跳过）。
- 不自动清理 `state.json` 的 `active_provider` / `dir_bindings`；也不在归档时删额度数据条目或 provider 私有文件（`provider-private-claude-md` 的 `claude-md/<provider>/` 不动）。
- 不做归档项的额度 / 用量展示（不查、不刷）。

## Decisions

### D1: 归档目录为 `providers/archived/`，归档 / 恢复用 `os.Rename`

- 归档路径 `filepath.Join(providersDir, "archived")`；归档 = `MkdirAll(archivedDir, 0755)` 后 `os.Rename(activePath, archivedPath)`，恢复反之。
- 同一目录内 rename 是原子的，字节不变，Windows / Unix 行为一致。
- **不覆盖目标**：移动前先 `os.Stat` 目标，存在即返回冲突错误；不先删目标再 rename（Windows 上目标被占用时 rename 会失败，先删会造出"文件短暂不存在"的窗口，且覆盖归档/活跃文件属于丢数据）。
- 不做备份：移动本身可逆（恢复即还原），无需 `safefile` 备份轮转。
- 备选：在 provider JSON 里加 `archived: true` 字段——会被透传给 Claude Code（还要进 `ReservedKeys`），且归档要重写 JSON 会冲掉 JSONC 注释和排版；文件仍留在顶层目录，`Enumerate` / `List` / `providerExists` 都得加过滤。否。
- 归档目录名 `archived` 与可能存在的 provider 名 `archived` 不冲突（文件是 `archived.json`，目录是 `archived/`）。

### D2: 名称跨活跃 + 归档唯一，`Resolve` 统一解析

- 不变量：同一个 `name` 最多只在一处存在（`providers/<name>.json` 或 `providers/archived/<name>.json`）。
- 保证点：
  - `CreateWithEnv` / web 创建 / 复制：`Exists`（活跃）或 `ExistsArchived` 任一为真都拒绝（409 / 错误）。
  - `Archive`：目标在归档目录已存在 → 冲突错误；`Restore`：目标在活跃目录已存在 → 冲突错误。
- 因此 web 的 `/api/providers/{name}` 不需要区分"活跃 / 归档"前缀：新增 `Manager.Resolve(name) (path string, archived bool, ok bool)`，先查活跃、再查归档；GET / PUT / DELETE / copy 都走它。quota / usage 接口不走 Resolve，仍只认活跃（见 D4）。
- 备选：API 用 `/api/providers/archived/{name}` 独立命名空间——多一套路由、前端要按 archived 分支拼 URL，且名字仍可能在两处重复导致列表里两个同名项。否。

### D3: Manager API 与列表语义

- `Info` 增加 `Archived bool`。
- `List()` 保持「活跃 provider」语义（选择列表 / CLI 列表 / launch 相关调用不用改），只读顶层目录；`archived/` 是目录，天然被跳过。
- 新增 `ListAll() ([]Info, error)`：读顶层 + `archived/`，活跃在前、归档在后，各自按 `(Order asc, Name asc)` 稳定排序；归档条目同样解析 `note` / `order` / `quota` / 凭证 / schema 校验错误。
- 新增 `Archive(name) error`、`Restore(name) error`、`Resolve(name) (path string, archived bool, ok bool)`、`ArchivedDir() string`；`Exists(name)` / `Get(name)` 保持只认活跃（launch / switch / validate / usage 的"是否存在"语义）。
- 归档路径也过一遍 `ValidName` + Abs 前缀复核，落在 `archived/` 之内（与 `web/paths.go` 的 `providerPath` 同写法）。

### D4: 额度与 prune（含 daemon 周期 prune）

- `quota.Enumerate` 只读顶层文件，`archived/` 子目录自动跳过 → 归档项不参与周期刷新。
- **`quota.RefreshAll` 内部每轮都会 `st.Prune(live)`**，原来 `live` 直接由 `refs` 构造（`refresh.go:878-890`、`1142`）——归档项不在 `refs` 里，会被 daemon 当成"配置已删"在下一轮清掉。因此 `RefreshAll` 必须增加显式 `live map[string]bool` 参数，与 `refs` 分开：
  - `refs`：活跃 provider 的刷新候选（`quota.Enumerate` 结果，不含 `archived/`）；
  - `live`：prune 依据 = `ListAll()` 的**全部** provider 名（活跃 + 归档）——遵循 CLAUDE.md「Prune 的 live 集合必须用全部 provider，不能用过滤后的」。活跃 provider 暂时缺额度配置 / 凭证时也不在 `refs` 里，但条目不能被误清。构造 live 失败（归档目录不可读）时跳过本轮刷新，不用残缺集合 prune（代码评审后修正）。
  - `serve.go` 的 `quotaRefreshLoop` 在 `refresh()` 里用 `quotaLiveSet(providersDir)`（内部 `provider.NewManager(providersDir).ListAll()`）构造 `live` 并传给 `RefreshAll`；签名变更会波及 `refresh_test.go` / `credential_test.go` / `vendor_rate_test.go` 的调用点，一起改。
  - 同池语义：归档成员被排除出 `refs` 后，daemon **周期刷新**不再写它的条目（`poolMembers` 来自 `refs`），归档期间条目停在最后已知值，恢复后下一轮同池刷新补齐；**手动刷新**（`RefreshOne` → `Store.UpdatePoolEntries`）按池写入所有同池条目（含归档成员），保持"同池同事实"。
- `serve.go` 的 `providerExists` 只查顶层 `<name>.json` → 激活声明对归档项返回"未知 provider"。
- `web` 的 `pruneQuotaEntries` 改为用 `ListAll()` 构造 live 集合（删除任意 provider 时，归档项的额度条目**不会被误清**；删除归档项本身时 DELETE 解析到归档路径，删完后再 ListAll 已不含它 → 其条目被清掉）。
- `GET /api/providers/{name}/quota`、`/usage`、`POST .../quota/refresh` 继续只认活跃 provider → 归档项返回 404。备选：给归档项返回旧额度——归档不刷新，展示过期数据会误导，且控制台按 spec 只显示"已归档"说明。否。

### D5: Web API 与路由

- `providerItem` 增加 `Archived bool` JSON 字段 `archived`（**不加 `omitempty`**，与 `note` 同约定，字段始终在响应里）。
- `GET /api/providers`：**默认仍只返回活跃项**（保持既有消费方语义不变）；带 `?include_archived=1`（或 `true`）时返回 `ListAll()` 的活跃 + 归档（活跃在前、归档在后）。provider 视图前端显式带 `include_archived=1`。
- 新路由（都走 `writeGuard` + `protect`，与现有写接口一致）：
  - `POST /api/providers/{name}/archive`
  - `POST /api/providers/{name}/restore`
  - 语义：404（不存在 / 状态不对）、409（目标已存在）、500（其他 IO）；成功 200 + `{"archived": name}` / `{"restored": name}`。
- `readProviderFile`、`handleAPIProviderPut`、`handleAPIProviderDelete`、`handleAPIProviderCopy` 改用 `Resolve` 解析路径；PUT 的 ETag / 校验 / 备份 / 原子写逻辑不变，但写入路径必须是解析出的路径（不能继续用按 name 拼活跃路径的 `SaveRaw`）。
- **保存前复核位置（TOCTOU）**：代码评审后改为 `Manager.SaveRawResolved(name, expectArchived, content)`——在 Manager 同一把锁内完成 resolve → 复核 archived 标记一致 → 校验/备份/原子写，位置变化返回 `ErrLocationChanged`（web 回 409，不写旧路径）；DELETE 同理用锁内的 `Manager.DeleteResolved(name)`。跨进程窗口（CLI 同时操作）仍有极小概率，属已接受风险。
- **provider ETag 绑定位置（实现时发现的必需项）**：仅内容哈希的 ETag 在归档 / 恢复后不变——客户端读活跃项后 provider 被归档，再 PUT 时服务端会解析到归档路径且 ETag 仍匹配，于是静默写进归档文件（违反 spec「位置已变返回 409」）。因此新增 `providerETag(data, archived)`：哈希输入 = 位置前缀（`active\0` / `archived\0`）+ 文件字节。位置变化后旧 ETag 自然失配 → 409（conflictBody 带当前位置内容与新 ETag），客户端重新加载即可。`GET / PUT / 创建 / 复制` 的 provider ETag 全部走该函数。
- 创建 / 复制：`handleAPIProviderCreate` 与 `handleAPIProviderCopy` 的重名校验必须查"活跃 **或** 归档"（`Resolve` 能查到就 409），错误文案区分「provider 已存在」与「存在同名归档 provider（请先恢复或改名/删除归档项）」。
- `handleAPIProviderDelete` 删除后仍调用 `pruneQuotaEntries`（live 集合 = `ListAll()` 全部 provider 名）。
- `GET /api/providers?include_archived=1` 在 `ListAll()` 出错（如 `archived` 是普通文件 / 不可读）时降级为活跃列表，不让整个提供商视图 500。
- `providerPath` / 新增 `archivedProviderPath` 做路径白名单复核（归档路径必须落在 `providers/archived/` 之内）。
- `server.go` 顶部路由注释同步补两条新路由。

### D6: 前端（`internal/web/assets/providers.js`）

- 左栏列表：`state.list` 来自 `GET /api/providers?include_archived=1`（已按活跃在前、归档在后排序）。归档项名称文本显示 `p.name + ' [已归档]'`（后缀 `[已归档]`）；活跃项不加。其他副行（note / 警告）照旧。
- 右侧标题行按钮顺序：
  - 活跃：`保存`、`复制`、`归档`、`删除`（归档紧挨删除之前）。
  - 归档：`保存`、`复制`、`恢复`、`删除`（恢复取代归档，同样紧挨删除之前）。
- `归档` 点击先 `window.confirm`（说明文件会移到 `~/.cc-launcher/providers/archived/`、不再出现在选择列表；**若编辑器当前内容与已保存内容不同，确认框额外提示"未保存的改动会丢失"**）；`恢复` 直接 POST。成功后 `loadList()` 保持 `state.current`（`loadList` 现有逻辑：current 仍在列表里就重渲染右栏），使同一 provider 保持选中、按新状态显示按钮与后缀。
- **失败反馈**：归档 / 恢复请求失败（404 / 409 / 500）时，在标题行 status 槽显示 `归档失败：<error>` / `恢复失败：<error>`，不改 `state.current`、不重载列表。
- 页面标题路径：按 `info.archived` 显示 `~/.cc-launcher/providers/archived/<name>.json` 或 `~/.cc-launcher/providers/<name>.json`。
- 归档项的额度卡 / 用量卡：不发起 `/quota`、`/usage` 请求；`renderQuota` / `renderUsage` 渲染「已归档的 provider 不刷新额度与用量」说明（归档项不显示刷新按钮或禁用）。`renderSeq` 机制照旧，避免迟到响应写进新选中项。
- `loadList` 首次自动选中：优先选第一个活跃项（`state.list[0]` 若归档则列表里没有活跃项；有活跃项时因为活跃在前，`state.list[0]` 就是活跃项）。
- 创建表单收到 409 时把后端文案显示出来（含"归档中"提示），不要笼统显示"创建失败"。

### D7: TUI / CLI 文案与行为

- TUI / CLI 用 `List()`，归档项自然消失；`switchProvider` / `validateProvider` 用 `Exists` 报"不存在"。
- `tui.Run` 在 `len(providers)==0` 时的错误文案统一改为「暂无可用提供商配置（已归档的提供商不在选择列表中）」——不新增参数去区分「从未配置」与「全部归档」（两场景对用户的下一步动作相同：去建或去恢复）。
- `ccl provider --new` 名字与归档项重名时由 `CreateWithEnv` 拒绝，错误文案提示同名配置在归档中。
- 不新增 CLI 归档命令；`ccl provider --delete` 仍只作用于活跃 provider。

### D8: 归档不碰 `state.json`，以及运行中会话

- `active_provider` / `dir_bindings` 原样保留：归档可逆，恢复后绑定继续生效；归档时改状态属于隐藏副作用。
- 后果：绑定到归档 provider 的目录启动 TUI 时预选找不到匹配行（落到第一项，无 `[*]` 预选标记）；`ccl quota` 默认解析到归档 provider 会报"不存在"。
- 运行中的 Claude Code 会话：`--settings` 已交付，会话本身继续可用；但 daemon 的 `/ccl/quota?provider=` 与 `ccl quota` 立刻按"未配置"处理（404 / 不存在）→ 状态栏额度消失，直到恢复或换 provider。这是预期行为，写进 `docs/web-console.md`。

### D9: 边界与已有数据

- `archived/` 不存在（全新安装）→ `ListAll` 视为空，不报错；`archived/` 里的非 `.json` 文件与子目录跳过（与 `List` 同规则）。
- 手工把同名文件同时放进活跃目录与归档目录（绕过 ccl 写入口）：`Resolve` 优先活跃；`ListAll` **跳过被活跃同名遮蔽的归档条目**（避免 web 列表出现两个同名项、点归档项却打开活跃内容）；`Archive` / `Restore` 遇到目标已存在一律冲突拒绝。此状态属未支持的手工状态，不自动修复。
- provider 名叫 `archived`：`providers/archived.json`（文件）与 `providers/archived/`（目录）在所有目标平台可共存，不冲突；`ValidName("archived")` 仍为真。
- 备份目录按 `filepath.Base(path)` 命名：活跃与归档的 `foo.json` 备份都进 `~/.cc-launcher/backups/foo.json-*.bak` 并共享 30 份轮转（唯一性下不会同时存在同名两份，但归档前后历史混在同一池里）。可接受，不改备份布局。
- `ccl provider --new` 的 `maxOrder` 只扫活跃项；归档项的 `order` 不参与建议值（无害，恢复后按 `(order, name)` 正常排序）。

## Risks / Trade-offs

- [daemon 周期 prune 清掉归档额度] `quota.RefreshAll` 的 `live` 原来只由 `refs` 构造，归档项不在 `refs` 里 → 每轮被清。→ 增加显式 `live` 参数（`refs` ∪ 归档名）；`quota/refresh_test.go` 与 `serve` 侧显式覆盖「归档条目跨刷新轮次仍在」。
- [手工把同名文件同时放进活跃目录与归档目录] → 所有 ccl 写入口（创建 / 复制 / 归档 / 恢复）强制唯一性；手工复制属未支持状态：`Resolve` 优先活跃、`ListAll` 跳过被遮蔽的归档项、归档 / 恢复冲突检查报 409。
- [Windows 上 rename 目标被占用] → 移动前检查目标存在并返回冲突；不先删目标；rename 失败原样返回错误，源文件保持不动。
- [Unix 上 `os.Rename` 会静默覆盖已存在目标] 「先 Stat 再 Rename」有竞态窗口。→ 单用户桌面场景概率极低；冲突检查在先，且在风险中明示不做原子 no-clobber；如需强保证后续可换 `link` + `unlink` 方案。
- [PUT 与归档 / 恢复并发导致写回旧路径、同名并存] → 写前复核路径与位置，位置变化返回 409；Manager 进程内互斥；跨进程窗口（CLI 同时操作）仍有极小概率，属已接受风险。
- [归档项仍出现在 web 控制台被误以为活跃] → 列表后缀 `[已归档]`、按钮为「恢复」、页面路径显示 `archived/`、额度 / 用量卡显示已归档说明。
- [前端对归档项仍发 quota / usage 请求 → 404 导致卡片停在「加载中…」] → 前端按 `info.archived` 短路，不发请求，直接渲染说明。
- [归档正在使用的 provider 导致状态栏额度消失] → 会话本身继续可用（settings 已交付）；`/ccl/quota` 与 `ccl quota` 按未配置返回 404 / 不存在。写进 `docs/web-console.md` 告知用户。
- [备份历史混池] 活跃与归档同名文件的备份共享 `~/.cc-launcher/backups/foo.json-*.bak` 的 30 份轮转。→ 不影响恢复与写入正确性，接受。
- [跨 change 影响] `GET /api/providers` 默认保持只返回活跃项，未提交的 `provider-private-claude-md` 的 `claude.js` 下拉不受影响；归档 provider 的私有 `claude-md/<provider>/` 不移动、不删除，恢复后可继续使用。

## Migration Plan

- 无数据迁移：已有 provider 文件不动；`providers/archived/` 在第一次归档时按需创建。
- 回滚：把 `providers/archived/*.json` 手工移回 `providers/` 即可；代码回滚后归档目录只是被 `List()` 跳过（目录项本来就跳过）。
