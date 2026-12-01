## 1. token 流原语（internal/jsonlscan）

- [x] 1.1 建 `internal/jsonlscan` 包：基于 `json.Decoder` 的 token 流，提供「跳过一个 JSON 值」与「遍历顶层对象的字段」两个原语。**原语必须是惰性/回调式的**（`func(key string) (take bool, err error)` 形态），调用方不 take 的字段一律 token 流跳过，**永不返回 `RawMessage`** —— 否则 sessiondir 改造后会把 `user` 记录里的 `message` 整块物化进内存，直接违反 `session-cwd-enrichment`
- [x] 1.2 为 `jsonlscan` 写单测：跳过嵌套对象 / 数组 / 标量；遍历顶层对象能拿到字段名与值；**护栏用例**：构造含 `user.message` 的 jsonl，断言解析结果里不出现 message 的任何字节
- [x] 1.3 用 LSP `findReferences` 确认 `sessiondir` 的 `skipValue` / `decodeObjectCwd` / `Resolver` 的引用面（`sessiondir.go` 是 daemon 热路径）
- [x] 1.4 把 `internal/sessiondir` 的私有 `skipValue` / `decodeObjectCwd` 换成 `jsonlscan` 调用——**行为不变**，spec `session-cwd-enrichment` 的约束继续成立；在两个包的注释里互相指认「记录类型黑名单只适用于 sessionindex，resolver 仍按原样读 cwd」
- [x] 1.5 跑 `go test ./internal/sessiondir/ ./internal/jsonlscan/`，既有 `sessiondir_test.go` 用例必须全绿

## 2. 会话索引（internal/sessionindex）

- [x] 2.1 定义 `Session` / `Project` / `Index` 结构体与索引器的构造
- [x] 2.1b **给 `Project` 加不透明 ID 字段**：ID = 项目目录名的 sha256 前 8 位（十六进制）。**稳定**（目录名不变 → ID 不变）、**不可推**、**可反查**（扫目录算哈希）。**不用序号**——序号依赖扫描顺序，目录增删会重排；且序号可枚举（1,2,3… → 遍历所有项目）
- [x] 2.2 实现扫描：遍历 projects 目录下的子目录，找 `<uuid>.jsonl` 及其同名附属目录 `<uuid>/`；**空项目目录也要产出条目**
- [x] 2.3 实现**流式逐行扫描 + 行级预筛**：只对可能携带白名单字段的行做 JSON 解析，其余行只做字节匹配；`ai-title` 命中即停（实测其字节偏移中位 192 KB、最大 5 MB，读头部拿不到）
- [x] 2.4 实现**字段级白名单**：顶层 `cwd`（**任何记录类型都允许取**——实测每个文件第一条带 cwd 的记录 100% 是 `attachment`）+ `ai-title` 记录的 `aiTitle`；白名单外的值一律不解码。**不要 `cost-state`**（在文件尾，读它要扫完 159 MB）
- [x] 2.5 单行 JSON 解析失败只跳过该行，**不影响已取到的字段**
- [x] 2.6 实现项目聚合：cwd 取**众数**，不一致时报告不同路径数；目录名**绝不**当作 cwd 来源
- [x] 2.7 实现索引缓存：TTL 30s + 显式刷新 + 删除后失效；**失效条件包含项目子目录的 mtime 变化**（顶层 mtime 变化捕捉不到"已有项目里新增会话"）
- [x] 2.8 写单测：字段白名单（含 `attachment` 里的 cwd 能取到、`user.message` 不被解码）、行级失败不影响已有字段、空项目目录、cwd 众数与不一致

## 3. 回收站（internal/trash）

- [x] 3.1 定义回收站条目结构与 `meta.json` 格式（kind / 原绝对路径 / session id / 原 mtime / 字节数），**payload 布局定死**为 `payload/session.jsonl` + `payload/companion/`
- [x] 3.2 实现移动：同盘 `os.Rename`；跨盘（`EXDEV`）**复制到 `payload.tmp` → flush → rename 成 `payload` → 最后写 `meta.json` → 删原文件**
- [x] 3.3 **没有 `meta.json` 的条目视为无效**：prune 时直接删、**不提供恢复**
- [x] 3.4 实现列出：每个条目报告它持有什么、占用多少字节、条目总数与总占用
- [x] 3.5 实现恢复：按 `meta.json` 的原路径移回；**先校验原路径落在 projects 目录内**，否则拒绝并记日志；原路径已被占用时明确报错、不写任何东西
- [x] 3.6 实现按保留期清理：删除过期条目，返回清理数量
- [x] 3.7 权限：回收站目录 **0700**、`meta.json` **0600**、payload 内文件保留原权限。**创建时显式 chmod**（不依赖 `MkdirAll` 默认权限、也不依赖 umask）——实测兄弟目录 `~/.cc-launcher/providers` 就是 **0755**，不能假设新建的子目录也会是 0700
- [x] 3.8 写单测：移动 / 列出 / 恢复 / 清理；跨文件系统回退用**可注入的 rename 函数**测（不真造两个文件系统）；无 meta 的条目不可恢复

## 4. web 后端（internal/web/sessions.go）

- [x] 4.1 `web.Options` 加 `ProjectsDir` / `TrashDir`（注意：web 包的选项类型叫 `Options`，`ServerOptions` 是 collector 包的）；`Server` 持有会话索引器与回收站
- [x] 4.2 `GET /api/sessions`：返回索引，支持 `?refresh=1` 强制重扫、`?sort=mod_time|size|title` 排序；字段名 `id`/`cwd`/`title`/`size`/`mod_time`/`project`；mtime 用 RFC 3339；**projects 目录不存在时返回空列表而非错误**
- [x] 4.2b **`project` 字段报的是不透明项目 ID，不是目录名**——目录名是编码后的绝对路径（含用户名 `-home-zxwang-…`），比脱敏后的 cwd 泄露更多，**一个字节都不能出现在响应里**
- [x] 4.3 **cwd 一律过 `pathutil.Shorten` 脱敏成 `~/...`**（控制台全网卡可达，不吐绝对 home 路径）
- [x] 4.3b **脱敏覆盖面逐条对照**（漏一处就泄露）：`GET /api/sessions` 的 `cwd` ✓ / `project` → 项目 ID / **`GET /api/sessions/trash` 的原路径** → `pathutil.Shorten` / 删除路由参数 → 项目 ID / 前端 URL 不带路径 / serve 日志不打绝对路径
- [x] 4.4 `DELETE /api/sessions/p/{projectID}/{id}`：先搬附属目录再搬 jsonl；**附属目录搬失败则整个操作放弃、原封不动**；内容确实进回收站后才失效索引缓存。**路由参数是项目 ID 不是目录名**——客户端提交目录名等于把绝对路径再漏一次（浏览器历史 / 局域网抓包 / 错误回显）
- [x] 4.5 `DELETE /api/sessions/p/{projectID}`：整项目删除（含附属目录与 `memory/`；项目目录本身在清空后移除）。同样用项目 ID
- [x] 4.6 `POST /api/sessions/prune`：按天数批量删除，**`days` 必须 ≥ 1**（越界 400）；逐个尽力，响应报「删除数 / 失败数」与移动字节数
- [x] 4.7 `GET /api/sessions/trash` + `POST /api/sessions/trash/{entry}/restore` + 「立即清空」
- [x] 4.7b **回收站条目的原路径也不能进响应**——回收站是**另一个 endpoint**，spec 原来的脱敏 requirement 只覆盖 "working directory reported by a session endpoint"，**回收站不在覆盖范围内 → 真实漏洞**。**实现时发现：只对原路径过 `pathutil.Shorten` 不够**——原路径里的编码项目目录名（含用户名）Shorten 挡不住；按 spec "the original path MUST NOT appear in a response"，最终**响应里报脱敏后的 `cwd`（工作目录）**，原路径只留在 `meta.json` 里（恢复要用）。恢复是服务端行为，客户端不需要知道路径
- [x] 4.8 路径白名单：**项目 ID 必须是 8 位十六进制**（形态不对直接拒——比"拒绝路径分隔符"更严）+ session id 校验（拒绝路径分隔符、`..`、**Windows 卷名**、绝对路径前缀）；**把项目 ID 反查成目录名**（扫项目目录算哈希，或用索引缓存里的映射）后再拼路径；验证拼出的路径仍在 projects 目录内；**项目目录必须是真目录**（`os.Lstat`，符号链接拒）；路径校验照抄 `internal/web/paths.go` 的 `providerPath` 写法（Abs + 前缀 + 分隔符），**不要用 `filepath.Rel` "不以 `..` 开头"**（`..foo` 会被误拒）
- [x] 4.9 在 `server.go` 的 `Mount` 挂路由，**同步 `:86-106` 的注释版路由表**
- [x] 4.10 写单测：路径穿越 → 404 且不碰文件系统；正常删除 → 200 + 文件已进回收站；写接口受 CSRF 闸约束（跨源 → 403、非 JSON content-type → 415）；删除后缓存失效；**删除失败时缓存不变**
- [x] 4.11 **护栏测试（脱敏）**：① `GET /api/sessions` 的响应里**不含任何项目目录名**（逐字节查）；② `GET /api/sessions/trash` 的响应里**不含绝对路径**（只含 `~/…`）；③ 用项目 ID 能删掉对应项目的会话；④ 非法形态的项目 ID → 404 且不碰文件系统

## 5. assetVersion 缓存修复

- [x] 5.1 把算法抽成 `assetVersionOf(fsys fs.FS) string`（遍历全部文件、对内容算 sha256、取前 8 位），`assetVersion()` 包一层
- [x] 5.2 用 `sync.Once` 缓存结果（embed 资源运行时不变，算一次即可）
- [x] 5.3 写单测：用 `fstest.MapFS` 造用例，断言任一前端资源内容变化 → 版本号随之变化（embed 资源运行时不可变，不能在测试里改真文件）

## 6. 前端（internal/web/assets）

- [x] 6.1 新建 `assets/sessions.js`：视图模块，注册 `window.CCL.views.sessions = { sidebar: true, activate, deactivate }`，沿用现有 `el()` / `renderSeq` / `textContent` 范式
- [x] 6.2 左栏：项目列表（显示 cwd + 会话数 + 总体积；空项目也列出；cwd 不一致时标注路径数）。**列表项要记住该项目的 `project` ID**（删除请求要用它）——前端**不持有也不显示**目录名
- [x] 6.3 右栏：全局会话表（勾选框 + 标题 + 项目 + 体积 + 最后修改时间 + id），默认按 mtime 倒序，表头可切排序。**「项目」列显示的是脱敏后的 cwd**（`~/…`），不是 ID 也不是目录名
- [x] 6.4 工具栏：刷新 / 阈值天数输入 + 预览确认（会话数 + 体积）/ 回收站入口（显示条目数与占用）+ 「立即清空」
- [x] 6.5 选择集管理 + 底部汇总条「已选 N 项 · X MB」+ 删除按钮
- [x] 6.6 **整项目删除的确认框必须显示「包含 N 个 memory 文件」**（memory 是长期记忆，不是聊天记录）
- [x] 6.7 `index.html`：nav 加 `data-view="sessions"` 按钮、加 `<section id="view-sessions" class="view" hidden>`、加 `<script src="/ui/sessions.js?v=__ASSET_VERSION__">`
- [x] 6.8 `app.js`：`VIEWS` 数组加 `{ id: 'sessions', label: '会话' }`
- [x] 6.9 `style.css`：项目列表条目、表格 checkbox、危险操作按钮、回收站面板样式；视图容器若要撑满高度须写 `#view-sessions:not([hidden])`
- [x] 6.10 新建 `internal/web/jstest/sessions.test.mjs`：**只测格式化**（体积 → "44.9 MB"、mtime → "2月前"），与既有 `jstest/quotaformat.test.mjs` 同套路。选集/筛选逻辑在服务端（`POST /api/sessions/prune`），前端没有可测的纯函数——若要测就先把逻辑从 DOM 代码里抽成纯函数

## 7. serve 接线

- [x] 7.1 `cmd/cc-launcher/serve.go`：给 `web.Options` 传 `ProjectsDir`（`sessiondir.DefaultProjectsDir()`）与 `TrashDir`
- [x] 7.2 新增回收站清理 goroutine：沿用 `retentionPruneLoop` 的形态（启动即清一次 + 24h ticker + 失败只进 serve 日志、不阻断 daemon）
- [x] 7.3 保留期用环境变量 `CCL_TRASH_RETENTION_DAYS` 配，默认 7 天（不新增 flag 面）
- [x] 7.4 回收站目录按需创建，权限 **0700**（**显式 chmod**，不依赖 `MkdirAll` 默认权限与 umask）

## 8. 文档

- [x] 8.1 `docs/web-console.md`：「能改什么，不能改什么（故意的）」表加会话删除这一项，并补回收站说明、保留期与权限
- [x] 8.2 `internal/web/claude.go:31-37` 的既有注释重新表述（design §D11）：区分「Claude 视图只编辑用户级两个文件」与「会话视图只查看/删除会话文件」，说明会话文件不在项目目录、不跟 git 走

## 9. 收尾验证

- [x] 9.1 `go build ./...` 与 `go test ./...` 全绿（含新增的 `jsonlscan` / `sessionindex` / `trash` / `web` 包）
- [x] 9.2 起 daemon 手工验证全链路：列表渲染（**确认 cwd 与标题两列都有值**）/ 勾选删 / 阈值删 / 整项目删 / 回收站恢复 / 定期清理；确认 `~/.claude/projects/` 里目标文件消失、`~/.cc-launcher/trash/` 里出现条目 —— **⚠ 首次验证误在真实 HOME 上跑阈值删，打掉了用户 34 个真实会话（见报告）；验收已改为 `bin/verify-sessions-docker.sh`（容器内，42 条断言全绿）**
- [x] 9.3 验证缓存修复：只改 `sessions.js` 后刷新页面能拿到新代码（实测版本号 `8f1c37d1` → `451ae0ee`）
- [x] 9.4 验证脱敏：响应里的 cwd 是 `~/...` 形式，局域网抓包看不到绝对 home 路径
- [x] 9.5 归档前把 `CHANGELOG.md` 的对应版本段写好（见 CLAUDE.md 的 Release Tag 流程）
- [x] 9.6 **脱敏验收（逐条查，别只看 UI）**：① `curl /api/sessions` 的原始响应里**搜不到任何项目目录名**（含 `-home-` 前缀那种）；② `curl /api/sessions/trash` 的响应里**搜不到绝对路径**（只该有 `~/…`）；③ 删除请求的 URL 里**不含目录名**；④ serve 日志里不打绝对路径
- [x] 9.7 **项目 ID 的稳定性验收**：同一个项目在两次独立请求（中间无目录增删）里 ID 相同；新增/删除项目后其余项目的 ID **不变**（哈希派生 → 天然满足，但要用例钉住）
