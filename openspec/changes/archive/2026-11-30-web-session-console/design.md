## Context

ccl 的 web 控制台目前是三视图（用量 / 提供商 / Claude），跑在 daemon 进程里、token 保护、零构建步骤。本 change 给它加第四个视图「会话」，用来查看并清理 Claude Code 的历史会话文件。

**要操作的真实数据（2026-11-23 本机实测）**

```
~/.claude/projects/<编码cwd>/
  ├── <session-id>.jsonl              主记录 —— 67 个，最大 44.9 MB
  ├── <session-id>/                   会话附属目录
  │   ├── subagents/agent-*.jsonl     子 agent 转录 —— 11 个
  │   └── tool-results/*.txt           大 tool 输出
  └── memory/                          项目级 memory（**不属于会话**）
```

- 17 个项目目录、**67 个主会话记录** + 11 个附属转录 = 78 个 jsonl，**约 176 MB**（主记录 159 MB）
  - **2026-11-27 复测**：会话数与目录数未变（67 / 17），但总量已涨到 **206 MB**（+30 MB）——**只涨不减**，正是本 change 要解决的问题
- 分布极不均：`cc-launcher` 32 个会话 85 MB；`community-management` **只有 2 个会话却占 63 MB**（两个巨型会话 44.9 MB + 19.8 MB）；其余 14 个是 `-tmp-ccl-probe*` / `-tmp` 这类临时目录，共 21 个会话约 4.3 MB
- 目录名是**编码后的 cwd**，编码规则不唯一（`-` 与路径分隔符歧义）→ **禁止反推 cwd**
  - **2026-11-27 实测**：目录名**含用户名与完整目录结构**（`-home-zxwang-workspace-golang-cc-launcher`）→ 它比脱敏后的 cwd 泄露更多 → **不能出现在响应里，也不能由客户端提交**（见 D5）
- **每个文件里第一条带 `cwd` 的记录，100% 是 `attachment` 类型**（67/67）；`cwd` 也出现在 `user` / `system` / `assistant` 记录里
- **`ai-title` 只有 26/67 个文件里有**，字节偏移最小 **124,516**、中位 192,274、最大 5,021,403 → **读文件头部拿不到标题**
- `cost-state` 记录在**文件末尾**（`totalCostUSD` / `startTime` / `modelUsage`）

**Claude Code 官方已有的能力（不重复造轮子的边界）**

| 命令 | 粒度 | 与本 change 的关系 |
|---|---|---|
| `claude purge <path>` | 整项目一刀切（transcripts + tasks + file history + `~/.claude.json` 条目） | 官方基线；本 change 补的是**按会话粒度 + 可视化** |
| `claude rm <id>` | 单个**后台**会话（`--bg` 启动的） | 不覆盖普通历史会话 |
| `claude agents --json --all` | 只列**活着的**会话 | 官方证明会话元数据结构存在（本 change 自建索引，不依赖它） |

**既有纪律与约束**

- `internal/sessiondir` 及其 spec `session-cwd-enrichment`：**prompt / message 内容绝不落盘、落库或进内存**；读取器"取到第一个带顶层 `cwd` 的记录即停"，**不得读取任何其它字段**
- `internal/web/claude.go:31-37`：网页只管用户级两个文件，理由是"网页是全局的，不知道当前项目是哪个；项目文件跟着 git 走，在网页上改容易和 git 打架"
- `internal/web/claude.go:64-66` + 既有 spec：Claude 文件路径**必须脱敏成 `~/...`**——"该接口是全网卡可达的"
- 前端零框架 / 零 CDN / 零构建；不可信数据只用 `textContent`；每视图一份模块级 `state`；`renderSeq` 轮次序号防竞态

## Goals / Non-Goals

**Goals**

- 在网页上列出全部历史会话：id、标题、所属项目、体积、最后修改时间
- 三种删除粒度：勾选单个会话、整项目目录、按时间阈值批量
- 删除可撤销：先进回收站，serve 定期自动清空
- 元数据提取**零 prompt/message 内容**：严格字段白名单
- 会话文件路径**不可由客户端提供**
- **工作目录脱敏**：控制台全网卡可达，不吐绝对 home 路径

**Non-Goals**

- **不读会话内容**：不预览对话、不做全文检索、不导出
- **不读会话成本**：jsonl 的 `cost-state` 在文件末尾，读它要扫完整个 159 MB；用户只要了标题 → 砍掉（见 D2）
- **不做活跃会话检测**：不判断"这个会话此刻是否正在被 Claude Code 使用"（见 D8）
- **不改 Claude Code 的任何文件格式**，不改 daemon 的 telemetry schema
- **不改 `internal/sessiondir` 的行为**（spec 不变，只换内部实现，见 D1）
- **不做项目级配置编辑**：仍然只读项目元数据 + 删会话文件，不碰项目里跟着 git 走的文件
- **不做全文搜索 / 会话恢复到 Claude Code**：回收站恢复只把文件放回原路径，不重建 Claude Code 的 resume 索引

## Decisions

### D1. 元数据提取器独立成 `internal/sessionindex`，token 流原语抽成 `internal/jsonlscan`

**问题**：`internal/sessiondir` 的读取器语义是"已知 session id → 反查 cwd"，读法是"取到第一个带 `cwd` 的记录即停，**不得读任何其它字段**"（spec `session-cwd-enrichment` 明文）。本需求要**枚举全部会话 + 提取多个字段**，两者语义不同。

**更关键的坑**：`cwd` 在真实数据里**只出现在 `attachment` / `user` / `system` / `assistant` 记录中**，每个文件的第一条带 cwd 记录 **100% 是 `attachment`**。所以"跳过 attachment 记录"的白名单写法会让 cwd **永远取不到**，左栏全空。

**决策**：

1. 新建 `internal/jsonlscan` —— 纯工具层，**不含任何策略**：基于 `json.Decoder` 的 token 流，提供"跳过一个 JSON 值"与"遍历顶层对象的字段"两个原语。
   **硬约束：原语必须是惰性/回调式的**，调用方不要的字段一律 token 流跳过，**永不返回 `RawMessage`**。否则 sessiondir 改造后会把 `user` 记录里的 `message` 整块物化进内存 → 直接违反既有 spec。
   **回调形态（实现时细化，2026-11-30 定）**：`func(key string) (target any, err error)` —— 回调对不想要的字段返回 `nil`（该字段被 token 流跳过），对想要的字段返回**目标指针**（解码器只把值填进去）。
   **为什么不是"要不要"的布尔**：若回调只回答"要不要"，解码器就得自己决定把值放到哪——解成 `any` 会把对象字段整个物化（**正是本包要防的**），解进固定结构体又对不上字段顺序与类型。**由调用方给出目标指针**，物化范围完全由调用方掌控。
   **类型不匹配不中断遍历**：字段类型不对 → 该字段视为"没取到"，同对象里其它字段照常取到（字段级白名单的语义）。
2. 新建 `internal/sessionindex` —— 策略层：扫描 `~/.claude/projects/`，提取白名单元数据。**白名单是字段级的**：任何记录类型都允许取顶层 `cwd`（因为 `cwd` 就在白名单里），但该记录的**其它字段一律不解码**。
3. `internal/sessiondir` —— **行为不变**，仅把私有的 `skipValue` / `decodeObjectCwd` 换成 `jsonlscan` 调用（机械替换，`sessiondir_test.go` 现有用例必须全绿）。

**为什么不直接复用 sessiondir 的读取器**：那条 spec 的约束对象是 "The **resolver**"。若在同一个函数里顺手取 `aiTitle`，就变成了"读取器读了 `cwd` 之外的字段"——正是那条 spec 明令禁止的形状。拆开之后，spec 的约束继续成立，新功能的白名单由新 spec 单独声明。

**记录类型黑名单只适用于 `sessionindex`**：`session-cwd-enrichment` 的 resolver 仍按原样读 `cwd`（它本来就是字段级的——`decodeObjectCwd` 不看 `type`）。这条要在两个包的注释里互相指认，免得后来人把黑名单当通用纪律推广，把 resolver 弄坏。

### D2. 流式逐行扫描，命中即停——不是"读前 N KB"

`ai-title` 的字节偏移中位是 **192 KB**、最大 **5 MB**，读头部拿不到。`cost-state` 在文件末尾，要读就得扫完整个 159 MB。

**决策**：逐行流式读，**行级预筛**——只对可能携带白名单字段的行做 JSON 解析，其余行只做字节匹配就跳过。

- `cwd`：几乎第一条就命中（`attachment` 记录），读完那行即可
- `ai-title`：命中即停，不再往下读
- **砍掉 `cost-state`**：它在文件尾，为了它要扫完全部 159 MB（vs 砍掉后约 9 MB），而唯一的消费方 `startTime` 用户没要求。成本信息在 telemetry 里有（覆盖 44/67），要的话后续再加

**读取量估算**：26 个有标题的文件各扫到 ~200 KB（早停）+ 41 个无标题的小文件各扫完（15 KB~163 KB）≈ **9 MB**，比全量 159 MB 快一个数量级。

**单行失败只跳过该行**，不影响已取到的字段；不按字节硬切（切在行中间会让 decoder 报 `ErrUnexpectedEOF`，分不清"文件坏了"还是"我们自己切的"）。

### D3. 「古老」判据 = 文件最后修改时间（mtime）

stat 就能拿到，零内容读取，扫 67 个文件极快。

- 阈值批量删除：删除所有 `mtime < now - N 天` 的会话
- 语义边界：**mtime 是"最后活动"，不是"开始时间"**。一个三个月前开始、昨天还在用的会话会被阈值命中 → UI 上显示 mtime 让用户自己判断
- **没有 `startTime` 可显示**（D2 砍掉了 `cost-state`）→ 这是已知的能力缺口，写进 Non-Goals

### D4. 索引缓存：daemon 内缓存 + 显式刷新

67 个会话 × 平均 ~130 KB ≈ **9 MB** 读取 + 行级预筛，**每次请求都重扫不行**。

**决策**：

- daemon 内维护一份索引缓存，带 TTL（默认 30s）
- `GET /api/sessions` 返回缓存；`?refresh=1` 强制重建
- **失效条件**：TTL 到期 / 显式 refresh / 删除后失效 / **`~/.claude/projects/` 下任一目录的 mtime 变化**
  - 只看顶层目录的 mtime **不够**：用户在已有项目里新建会话只改**项目子目录**的 mtime，顶层不变 → 新会话 30 秒内出不来
- 扫描时本来就要 stat 每个文件，比对 mtime 几乎免费

### D5. 删除的安全护栏：客户端只传**项目 ID** + session id，不传路径也不传目录名

继承 `web-config-console` 的 "write operations are confined to a path allowlist" 纪律。

**项目目录名本身就是编码后的绝对路径**（2026-11-27 实测）：

```
~/.claude/projects/-home-zxwang-workspace-community-management
~/.claude/projects/-home-zxwang-workspace-golang-cc-launcher
```

它含**用户名**和**完整目录结构**——比脱敏后的 cwd（`~/workspace/golang/cc-launcher`）泄露得**更多**。所以**目录名本身不能出现在任何响应里，也不能由客户端提交**（客户端要提交目录名 → 协议层面就做不到 D12 的脱敏）。

**决策**：用**稳定的不透明项目 ID** 代替目录名。

- **ID = 项目目录名的 sha256 前 8 位**（十六进制）
  - **稳定**：目录名不变 → ID 不变（不是序号，序号会随扫描顺序变）
  - **不可推**：拿到 ID 反推不出目录名
  - **可反查**：服务端扫项目目录、逐个算哈希即可定位（目录数是个位数到几十，代价可忽略；也可在索引缓存里建 ID→目录名 的映射）
- **路由**：`DELETE /api/sessions/p/{projectID}/{id}`、`DELETE /api/sessions/p/{projectID}`（整项目）
- **响应字段**：`project` 字段报**项目 ID**，不报目录名；前端显示的是**脱敏后的 cwd**

**仍然要做的路径护栏**（ID 也要校验）：

- ID 必须是 8 位十六进制 —— 形态不对直接拒（这比"拒绝路径分隔符"更严）
- 服务端用固定的 `projectsDir` 拼接路径，并**验证最终路径仍在 `projectsDir` 之内**
- **项目目录必须是真目录**：`os.Lstat` 检查，符号链接直接拒（词法前缀检查挡不住指向外部的 symlink）
- 路径校验照抄 `internal/web/paths.go` 的 `providerPath` 写法（Abs + 前缀 + 分隔符），不要用 `filepath.Rel` "不以 `..` 开头"（`..foo` 这种兄弟目录名会被误拒）
- **不接受任何来自客户端的绝对路径或相对路径**——连"删这个路径"这种接口都不提供

**为什么不是"让客户端继续传目录名，但响应里不给"**：客户端传的目录名会进浏览器历史 / 局域网抓包，而且删除接口必须回显它才能对账——等于把绝对路径又漏出去一次。**ID 一劳永逸地解决两端。**

**为什么不用序号**：序号依赖扫描顺序（目录增删会重排），用户刷新一次页面同一个项目的 ID 就变了；而且序号可枚举（1,2,3… → 遍历所有项目）。

### D5b. 回收站条目里的原路径同样要脱敏

回收站的 `meta.json` **必须记绝对路径**（恢复要靠它，见 D6），但**响应里不能出现它**：

- `GET /api/sessions/trash` 列出条目时，**报的是工作目录**（`cwd`，过
  `pathutil.Shorten` → `~/...`），**不报原路径**
- 恢复是**服务端行为**（`POST /api/sessions/trash/{entry}/restore`），客户端**不需要**知道原路径 → 脱敏不影响功能
- `meta.json` 本身在 0700 的回收站目录里（D13），落盘存绝对路径没问题

**为什么之前漏了**：spec 的脱敏 requirement 只覆盖 "working directory reported by a **session endpoint**"，而回收站是**另一个** endpoint —— 写 spec 时按 endpoint 逐个列，落下了回收站这个。

**2026-11-30 实现时发现：只对原路径过 `pathutil.Shorten` 不够。**

原路径长这样：

```
~/.claude/projects/-home-zxwang-workspace-golang-cc-launcher/S1.jsonl
```

`Shorten` 只把 home 前缀换成 `~` —— **编码后的项目目录名还在路径里**，而目录名
含**用户名**（`-zxwang-`）。也就是说"脱敏后的原路径"照样泄露用户名，跟
D12「项目目录名一个字节都不能出现在响应里」直接冲突。

而 spec 的 requirement 写得更死：**"The original path ... MUST NOT appear in a
response"**，且场景期望报的是 `~/work/proj`（**工作目录**，不是编码路径）。

**所以最终方案：响应里报 `cwd`（工作目录，脱敏成 `~/...`），原路径只留在
`meta.json` 里。** 用户看到"删的是 ~/workspace/proj 下的会话"——认得出来，
也不泄露任何编码目录名。代价是 `meta.json` 多存一个 `cwd` 字段（搬进回收站
时由调用方从索引里取）。

### D5c. 回收站的恢复必须校验原路径

`meta.json` 里的 `orig_path` 是**外部可改的文件**（用户可能手改）→ 恢复前必须校验它落在 `projectsDir` 之内，否则拒 + 记日志（D6 已写，实现时要落实）。


### D6. 回收站：`~/.cc-launcher/trash/`，条目自带 `meta.json`

**回收站条目结构**

```
~/.cc-launcher/trash/
  20261123T101500Z-<session-id>/
    meta.json     {"kind":"session","orig_path":"...","session_id":"...","mtime":"...","size":...}
    payload/
      session.jsonl    ← 原 <session-id>.jsonl
      companion/       ← 原 <session-id>/（有才建）
  20261123T101500Z-project-<dirname>/
    meta.json     {"kind":"project","orig_path":"...","session_count":N,"size":...}
    payload/          ← 原项目目录内容
```

**为什么 payload 布局定死**（而不是 meta.json 里记两个原路径）：恢复时按固定布局还原即可，少一个可能填错的字段。

**为什么用 meta.json 而不是把原路径编码进目录名**：跟 `~/.claude/projects/` 的编码歧义是同一个坑——路径编码不可逆推。meta.json 是明文，零歧义。

**移动的顺序（跨盘时尤其重要）**：

1. 同盘 → `os.Rename`（原子）
2. 跨盘（`EXDEV`）→ **复制到 `payload.tmp` → flush → rename 成 `payload` → 最后写 `meta.json` → 删除原文件**
   - **meta.json 必须最后写**：先写的话，崩溃后会留下"有 meta 没内容"的空条目，7 天后被清掉，用户永远不知道自己删过什么
   - **没有 meta.json 的条目视为无效**，prune 时直接删、不提供恢复

**为什么移动而非复制**：磁盘占用是用户要解决的真实问题（176 MB）。复制会让占用翻倍。

### D7. 定期清理：serve 里新增一个 goroutine，沿用 `retentionPruneLoop` 的形态

```
启动即清一次 → 之后每 24h 清一次 → 失败只进 serve 日志，不阻断 daemon
```

- 保留期默认 **7 天**，用环境变量 `CCL_TRASH_RETENTION_DAYS` 配（daemon 已在跑，不新增 flag 面）
- 沿用 `cmd/cc-launcher/serve.go:284` 的既有形态
- 与 telemetry 的 `retentionPruneLoop`（90 天）是两码事，不合并

### D8. 不做活跃会话检测（明确的能力边界）

Claude Code 正在使用的会话文件被删：Unix 下进程持有 fd，**进程照常跑**，只是 resume 不了；Windows 上文件被占用 → 删除直接失败（天然保护）。

**决策**：不做"这个会话此刻是否活跃"的检测。

- 理由：可靠检测需要读 `claude agents` 的进程状态（fork CLI）或依赖 telemetry（只覆盖 ccl 启动的会话），两者都不够可靠
- 缓解：UI 显示每个会话的**最后修改时间**，阈值批量删默认只命中 mtime 早于阈值的（活跃会话 mtime 很新，天然被排除）
- 风险已知并接受：手动勾选删掉一个正在跑的会话 → Unix 下它继续跑完，但内容不再落盘

### D9. 视图结构：左栏项目 + 右栏全局会话表

```
┌──────────┬─────────────────────────────────────────┐
│ 项目      │ [刷新] [删除 N 天前的 ▾] [回收站(3)]      │
│  cc-laun… │ ☐ 标题        项目    体积   最后修改  id │
│  tmp×14  │ ☐ 集成测试…   cc-laun… 44.9MB 2月前  d36e…│
│          │ ☐ 讨论…       tmp      8.1MB 1小时前 27bd…│
│          │ ─────────────────────────────────────── │
│          │ [移到回收站]  已选 2 项 · 53.0 MB        │
└──────────┴─────────────────────────────────────────┘
```

- **左栏 = 项目**：按 `~/.claude/projects/` 的子目录分组（**目录名是分组的依据，但显示的 cwd 必须来自 jsonl**）
- **右栏 = 全局会话表**：跨项目平铺，默认按 mtime 倒序，点表头可切排序
- **一个项目目录可能有多个不同 cwd**（编码歧义的直接后果）→ 项目条目显示**出现次数最多的 cwd**，并在不一致时标注"N 个路径"
- 空项目目录也列出来（迟早会有），显示 0 个会话，可整目录删
- 项目条目可单独"整目录删"——**该目录下的 `memory/` 一并进回收站**，确认框必须显示"N 个 memory 文件"（memory 是长期记忆，不是聊天记录，丢掉不可恢复）

### D10. `assetVersion()` 改为对全部 embed 资源算内容哈希

**问题**：`internal/web/server.go` 的 `assetVersion()` 取 `assets/app.js` 的字节长度当版本号。新增 `assets/sessions.js` 后，**只改 sessions.js 而不改 app.js 时版本号不变** → 浏览器从缓存拿旧文件 → "改了没生效"。这个坑对 `usage.js` / `providers.js` / `claude.js` 同样存在。

**2026-11-27 复核**：`assetVersion()` 仍是 `strconv.Itoa(len(data))`（只读 app.js）—— bug 属实。**而且今天又新增了 `assets/jsonc.js`**（provider 配置的 JSONC 剥离器）→ 又多一个"改了它但不 bump 版本"的坑，**本条修复的必要性比初稿时更高**。

**决策**：改为遍历 `assetFS` 的全部文件，对内容算 sha256，取前 8 位十六进制作为版本号。

- embed 的资源运行时不变 → 用 `sync.Once` 缓存结果，算一次即可
- 代价：首次调用读全部前端资源（约 100 KB）+ 一次 sha256，< 1ms
- 收益：任何前端改动都会 bump 版本，不再依赖"改 app.js"这个隐式约定
- **为了可测**：算法抽成 `assetVersionOf(fsys fs.FS) string`，`assetVersion()` 包一层；单测用 `fstest.MapFS` 造用例（embed 的资源在运行时不可变，没法在测试里改）

### D11. `internal/web/claude.go` 的既有注释要重新表述

现有注释（`claude.go:31-37`）列了三条"不做项目级文件"的理由，其中"网页是全局的，不知道当前项目是哪个"与本 change 的新能力**表面冲突**。

**决策**：改写该注释，明确区分两件事：

- 「Claude」视图：只管**用户级**两个文件的**编辑**
- 「会话」视图：只管 `~/.claude/projects/` 下会话文件的**查看与删除**，不碰项目里跟着 git 走的任何文件

两者不混。注释要写清"会话文件不在项目目录里、不跟 git 走，所以删除它不跟 git 打架"——这正是原注释里那条反对理由不适用于本场景的原因。

### D12. 工作目录必须脱敏，**项目目录名更是不能出现**

`internal/web/claude.go:64-66` 已经定过规矩："展示用的 path 脱敏成 `~/...` 形式……**该接口是全网卡可达的**"。控制台挂在 `:4318`，只看 token 就能从局域网访问。

会话的工作目录若原样吐绝对路径 = 把用户名 + 目录结构泄露出去。**同一份变更里，另一条 requirement 刚为 Claude 文件接口立了脱敏的规矩**，新接口不能漏。

**决策**：

1. 响应里的 `cwd` 一律过 `pathutil.Shorten`（Claude 视图已在用）。`~/workspace/golang/cc-launcher` 足够用户辨认，且不含用户名。
2. **项目目录名一个字节都不能出现在响应里** —— 它是编码后的绝对路径，含用户名（`-home-zxwang-workspace-…`），比脱敏后的 cwd 泄露更多。改用 D5 的**不透明项目 ID**。
3. **回收站条目的原路径也要脱敏**（D5b）—— 回收站是另一个 endpoint，容易漏。

**脱敏的覆盖面清单**（实现时逐条对照，别只做 cwd）：

| 出现在哪 | 内容 | 处置 |
|---|---|---|
| `GET /api/sessions` 的 `cwd` | 工作目录绝对路径 | `pathutil.Shorten` |
| `GET /api/sessions` 的 `project` | 项目目录名 | **换成项目 ID** |
| `GET /api/sessions/trash` 的条目 | 原路径（**含编码目录名**） | **不报原路径**，报脱敏后的 `cwd`（见 D5b） |
| 删除路由参数 | 项目目录名 | **换成项目 ID** |
| 前端 URL / hash | —— | 不带路径 |
| 日志 | —— | serve 日志里也不打绝对路径（现有日志不打，但实现时注意） |


### D13. 回收站权限必须是私有的

**2026-11-27 实测的目录权限**（design 初稿写的是"`~/.cc-launcher` 是 0755"，不准确）：

```
700  ~/.cc-launcher            ← 目录本身已经是 0700（更早创建时就是）
755  ~/.cc-launcher/providers  ← 兄弟目录是 0755
700  ~/.cc-launcher/cache
```

`os.MkdirAll(stateBaseDir, 0755)`（`cmd/cc-launcher/serve.go`）只在目录**不存在**时用 0755；`~/.cc-launcher` 早已存在，所以它的 0700 是历史遗留。

**但结论不变，而且更该做**：兄弟目录 `providers/` 就是 **0755**（里面有明文凭证的 provider 配置）—— 同一父目录下的兄弟目录就是 0755，**不能假设新建的子目录也会是 0700**。回收站里是**完整的会话内容**（对话里可能有 token、代码、私密路径），`meta.json` 里的 `orig_path` 还含用户名。

**决策**：回收站目录 **0700**、`meta.json` **0600**、payload 内文件保留原权限。**创建时显式 chmod**（不依赖 `MkdirAll` 的默认权限，也不依赖 umask）。

## Risks / Trade-offs

**[读不到标题的会话占多数]** → 41/67 个文件没有 `ai-title`（都是短会话）→ 标题列显示"—"。这是数据本身的性质，不是 bug

**[流式扫描仍要读 9 MB]** → 有缓存（30s TTL）+ 手动刷新；会话数上千时需要分页，届时再说

**[正在运行的会话被删]** → 见 D8。Unix 下进程继续跑但内容不再落盘；Windows 上删除失败。接受该风险，靠"移到回收站"兜底

**[跨文件系统移动失败]** → `os.Rename` 遇 `EXDEV` 回退到复制 + 删除（D6）。复制大文件（44.9 MB）耗时，但只在跨盘时发生

**[回收站本身占磁盘]** → 用户要省磁盘，回收站短期内反而占着。缓解：保留期 7 天 + 回收站入口显示总占用 + 提供"立即清空"

**[索引缓存过期]** → 用户在别处删了会话，页面还显示旧的 → 点删除拿到 404，前端应显示"该会话已不存在"而不是错误

**[mtime 被外部工具改动]** → 阈值删除的依据是 mtime，若用户手动 touch 过文件会失真。UI 显示 mtime，用户能自己判断

**[重复实现 token 流的风险]** → D1 抽出 `internal/jsonlscan` 消除重复；**原语必须是惰性的**（永不返回 RawMessage），这是守住"不物化 prompt"的关键。`sessiondir_test.go` 现有用例必须全绿作为重构护栏

**[`assetVersion` 改算法导致一次缓存全失效]** → 一次性的，影响可忽略

**[扫描 67 个主记录文件的耗时随会话数线性增长]** → 索引缓存 + 早停；当前量级无感

## Migration Plan

无数据迁移。新增能力，不改动既有行为。

- 既有三视图的 API、spec 行为**完全不变**；`web-config-console` 只有"three-view"、"exactly two editable files"、"path allowlist"、"writes are backed up"四条 requirement 需要改
- `~/.cc-launcher/trash/` 首次删除时按需创建（0700）
- 回滚：还原 daemon 二进制即可；已被移走的会话文件在 `~/.cc-launcher/trash/` 里躺着，可手工移回

## 已决（原 Open Questions）

- **回收站保留期**：默认 **7 天**，`CCL_TRASH_RETENTION_DAYS` 可配
- **要不要做"恢复"UI**：**做**——否则回收站只是延迟删除，不是真兜底。恢复 = 按 `meta.json` 的原路径移回（先校验原路径在 projects 目录内）
- **整项目删除时 `memory/` 的去向**：**一并进回收站**（可恢复），确认框显示"N 个 memory 文件"
- **要不要显示会话成本**：**不显示**——`cost-state` 在文件末尾，读它要扫完 159 MB，而用户只要求了标题
