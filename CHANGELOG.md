# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/),
and this project adheres to [Semantic Versioning](https://semver.org/).

## [Unreleased]

## [1.2.0] - 2026-12-30 — 会话表用量列与行内删除

### Features
- **web 控制台会话表增加「用量」与「操作」两列**（全部项目 / 单项目两个视图同步）：
  - 用量取自会话记录的 `cost-state` 累计记录（按 `startTime` 分段取最后快照后求和；实测与遥测库逐字段一致，不受 90 天保留期限制）；显示 `总词元（缓存占比）`，无记录或总量为零显示 `—`，悬停看四类分项；复用 `usageformat.js` 与 `stats.SessionStats` 口径
  - `GET /api/sessions` 每项新增 `usage` 字段（无数据为 `null`；`total` / `input` / `output` / `cache_read` / `cache_creation` / `cache_ratio`，总量为零时 `cache_ratio` 为 `null`）
  - 操作列每行一个「删除」按钮：确认框写明会话与 7 天可恢复提示，确认后调用既有单会话删除接口进回收站并刷新会话列表与回收站；取消不删；会话已不存在时提示事实而非成功
  - 会话索引改为读到文件尾（`cost-state` 可能出现在标题之后），仍只解码字段白名单内的内容，不物化 `message`

### Fix
- **去掉 scoop manifest 的 `pre_uninstall` 钩子**：scoop 在 update 时也会触发它，时机不对（会在更新时停掉 daemon / 输出 hook 提示）；`build.sh bump-scoop` 与 `bin/bump-scoop.ps1` 不再生成该字段，bucket manifest 同步移除，README 改为提示更新 / 卸载前手动 `ccl serve --stop`

### Tests
- `internal/sessionindex/sessionindex_test.go` 补 `cost-state` 用量提取用例（多模型求和、同 `startTime` 快照去重、分段求和、无记录 / 全零、非 cost-state 忽略、标题后继续扫描、坏行容错）
- `internal/web/sessions_test.go` 补 `usage` 字段名与数值 / `null` / 零总量占比用例；字段白名单双向断言加入 `usage`
- `internal/web/jstest/sessions.test.mjs` 补 `fmtUsage` / `usageTitle` 用例
- `internal/web/e2e/console.test.mjs` 补两个视图的用量列与行内删除（取消 / 确认 / 已不存在）浏览器用例

### Docs
- `docs/web-console.md` 会话视图补充「会话表的用量列」数据来源、聚合口径与占位符规则，以及行内删除说明

## [1.1.0] - 2026-12-30 — 提供商归档功能

### Features
- **provider 归档功能**：不再使用的 provider 可移入 `~/.cc-launcher/providers/archived/`，配置原样保留但退出选择列表
  - 存储：归档 / 恢复都是 `os.Rename` 移动（字节、JSONC 注释、权限不变），不覆盖已存在文件；名称跨「活跃 + 归档」唯一（创建 / 复制 / `ccl provider --new` 遇归档同名拒绝）
  - 选择列表隐藏归档项：TUI、`ccl provider --list` 不显示；`ccl provider <name>` / `validate` 报不存在；不提供 CLI 归档命令
  - web 控制台：左栏归档项带 `[已归档]` 后缀；标题行活跃项「保存 / 复制 / 归档 / 删除」、归档项「保存 / 复制 / 恢复 / 删除」；归档前确认（未保存改动会提示丢失），失败在状态行报错；归档项仍可编辑 / 复制 / 删除，路径显示 `archived/`，额度 / 用量卡显示已归档说明且不发请求
  - 接口：`GET /api/providers` 默认仍只返活跃项，`?include_archived=1` 才含归档（带 `archived` 字段）；新增 `POST /api/providers/{name}/archive` / `restore`；读写删复制按名字解析活跃或归档；provider ETag 绑定位置（活跃 / 归档），归档 / 恢复后旧 ETag 失配返回 409 且不写回旧路径
  - 额度：归档项不刷新、不能被激活声明，但额度条目保留（web `pruneQuotaEntries` 与 daemon `quota.RefreshAll` 的 prune live 集合都用全部 provider 名：活跃 + 归档）；删除归档项才清其条目；daemon 周期刷新只写同池活跃成员（归档成员冻结，恢复后补齐），手动刷新按池写入所有同池条目
  - 归档不改写 `state.json` 的 `active_provider` / `dir_bindings`（恢复后绑定继续生效）；归档正在使用的 provider 后运行中会话继续可用，但状态栏额度 404

### Fix
- **daemon 周期额度刷新把归档 / 暂时缺配置的 provider 条目误当残留清掉**：`quota.RefreshAll` 增加显式 `live` 集合参数（全部 provider 名：活跃 + 归档），与刷新候选 `refs` 分开；live 构造失败（归档目录不可读）时跳过本轮刷新而不是用残缺集合 prune

### Tests
- `internal/provider/provider_archive_test.go`、`internal/quota/archive_test.go`、`cmd/cc-launcher/provider_archive_test.go`、`internal/web/provider_archive_test.go`、`internal/web/jstest/providerlist.test.mjs`
- `internal/cli/cli_test.go` / `internal/tui/tui_test.go` 补归档项不可见 / 不可切换 / 预选无标记用例
- `internal/web/e2e/console.test.mjs` 补浏览器归档 / 恢复用例；既有「所有按钮点一遍」把 `归档` 加入破坏性按钮过滤

### Docs
- `docs/web-console.md` 补充归档目录布局、接口、按钮、额度行为与运行中会话影响

### Compatibility
- `GET /api/providers` 新增 `archived` 字段（附加字段，默认列表语义不变）；provider ETag 现在绑定所在位置（活跃 / 归档），升级前缓存的旧 ETag 首次保存会得到一次 409，重新加载即可

## [1.0.4] - 2026-12-28 — 401 页面输入 token 与 ccl web 纯 token 行

### Features
- **web 控制台 401 页面支持直接输入 token**：session 过期或 token 被轮换后，401「需要访问 token」页面新增 token 输入框 + 提交按钮，提交走既有的 `GET /ui?token=` 流程换 session cookie 并进入控制台；错误 token 显示「token 不正确」提示，且用 `history.replaceState` 清掉地址栏里的 token（刷新不重复提交、不留浏览器历史）
- **`ccl web` 输出增加一行纯 token**（含 `--rotate`）：单独一行只有 token 值，供 401 页面要求输入 token 时直接复制粘贴，不必从 URL 里挑 token

## [1.0.3] - 2026-12-28 — 编辑器双向滚动条错位修复

### Fix
- **web 控制台 Claude 视图编辑器（`CLAUDE.md`）双向滚动条同时出现时，最下方/最右方文本与选区错位**：透明 textarea 叠在高亮 `<pre>` 上的实现里，textarea 出现占位滚动条后 `clientWidth/clientHeight` 各少一个滚动条宽/高，而 `<pre>`（`overflow: hidden`）不占 → 两层最大滚动距离差一个滚动条的距离，滚到底时高亮层被浏览器截断（实测差 15px）
  - `editor.js` 运行时读取滚动条占位并写入 CSS 变量，`style.css` 把占位补到高亮层的右/下 padding 上，两层最大滚动距离对齐；内容/尺寸变化时自动重算
  - e2e 关闭 Playwright 默认的 `--hide-scrollbars`（否则滚动条不占位，该缺陷测不出来），并新增用例断言滚到最右下时两层 `scrollTop`/`scrollLeft` 完全一致

## [1.0.2] - 2026-12-24 — Windows 路径按原风格省略

### Refactor
- `/bump-version` 技能全局化（`~/.claude/skills/bump-version/`），其他项目也能用
  - 移除项目内 `.claude/commands/bump-version.md`（同名会覆盖全局技能）；cc-launcher 专属的 Release Tag 流程仍留在 `CLAUDE.md`
  - 全局技能优先调用项目自带的 `bin/bump-version.sh`，没有则用技能自带脚本
  - 去掉 `--follow-tags` 推送建议（lightweight tag 推不上去，会静默跳过），统一 `git push origin <branch> <tag>`
  - `bin/bump-version.sh` / `bin/bump-version.ps1` 的推送提示同步去掉 `--follow-tags`

### Fix
- **web 控制台会话列表的 Windows 路径省略显示**：`ellipsisPath` / `ellipsisPathToWidth` 原来只按 `/` 切段，`D:\WuhuTech\...\spark_industry_master` 这类反斜杠路径被当作单段，省略完全失效，整条路径原样显示成 `.../D:\...`（尾部还会被 CSS 截掉）
  - 改为同时识别 `/` 与 `\` 切段，省略后保持原路径风格：反斜杠路径用 `...\` 与 `\` 拼接，正斜杠路径仍是 `.../` 与 `/`
  - **左栏项目列表、右侧会话表「项目」列、筛选后的右侧标题行**三处都走这套规则；右侧标题行原来直接显示完整路径，现在也按路径风格省略（完整路径放 hover `title`）
  - 前端单测补 Windows 路径、盘符与混合分隔符用例；浏览器 e2e 补三处展示点的断言

### Tests
- `internal/release/psscript_test.go`：`.ps1` 的字节级约定守卫（BOM + CRLF）改成**自动发现**仓库里所有 `.ps1`，不再靠手写清单
  - 之前是手写的 `psScripts` 数组 —— **新增 .ps1 忘了登记，那两条守卫就完全不覆盖它**：`verify-windows-daemon-detach.ps1`（2026-12-10 加入）就漏登记过 → BOM 漏了、CRLF 漏了，一路绿灯到 Windows 实机才炸（PS 5.1 按 ANSI 解码中文 → 整份脚本语法错误，验证脚本连阶段 1 都进不去）
  - 现在遍历仓库自动收集 → 「新增 .ps1 要记得登记」这个**需要人记得的步骤**没有了
  - 另加一条**防空转**断言：发现逻辑一旦匹配不到任何文件，两条守卫会静默变成恒绿（一个文件都不检查就全绿）→ 现在直接 fail。这跟上面那个 bug 是**同一个失败模式**，只是换了个入口

## [1.0.1] - 2026-12-10 — Windows 上关终端不再误杀 daemon

### Fix
- **Windows 上 daemon 脱离终端控制台**：关终端不再误杀 daemon，`exit` 之后窗口也能正常关
  - **症状（两个一起来）**：Windows 上 daemon 继承了启动它的控制台 → ① shell `exit` 之后**窗口不关**（Windows 控制台要等所有附着进程都退出才关）→ 用户以为程序卡死，只能强杀；② 用户强行关窗口 → conhost 向所有附着进程发 `CTRL_CLOSE_EVENT` → Go 运行时映射成 SIGTERM → **daemon 被"误杀"**（遥测采集断、额度刷新停、看板 `:4318` 不可达）。用户只是关了个终端
  - **日志里那条 `terminated` 就是 SIGTERM**：Windows 上 `syscall.SIGTERM` 的名字就叫 `terminated`（`syscall/types_windows.go`）；Go 把 `CTRL_CLOSE_EVENT` / `CTRL_LOGOFF_EVENT` / `CTRL_SHUTDOWN_EVENT` 三个控制台事件映射成 SIGTERM（`runtime/os_windows.go` 的 `ctrlHandler`）。而 Windows 上 SIGTERM 的**唯一**来源就是控制台事件 —— `os.Process.Signal(SIGTERM)` 直接返回 `EWINDOWS`，`ccl serve --stop` 走的 `TerminateProcess` 不可捕获 → 那条路径**不会**打出"收到信号"这行日志
  - **改法**：fork daemon 时加 `DETACHED_PROCESS`（+ `CREATE_NEW_PROCESS_GROUP`）→ 子进程不继承父控制台，收不到任何控制台事件
    - **不是 `CREATE_NEW_PROCESS_GROUP` 就够了**：它只挡 Ctrl+C，挡不住 `CTRL_CLOSE_EVENT`（后者发给所有附着进程，不管进程组）—— 单用它两个症状一个都修不了
    - **日志不受影响**：stdout/stderr 走的是文件句柄，`STARTF_USESTDHANDLES` 与控制台附着是两件独立的事
    - **Unix 行为一字未改**（`Setpgid=true` 本来就对）。Windows 上 daemon 因此不再收到 SIGTERM → `ccl serve --stop` 仍是硬杀（与今天一样；今天那个"优雅退出"其实是被误杀顺带触发的巧合，不是设计）
- **`bin/verify-windows-daemon-detach.ps1` 在 Windows PowerShell 5.1 下跑不起来** —— 两个编码坑，都会让验证结论失真
  - **脚本文件缺 UTF-8 BOM**：PS 5.1 读无 BOM 的 .ps1 按系统 ANSI(GBK) 解码 → 中文全变乱码 → **直接语法错误**（阶段 1 都进不去）。仓库 `.gitattributes` 第 3-9 行早就写明「.ps1 需要 UTF-8 with BOM」，`bin/` 下另外两个 .ps1 也都有 BOM —— 只有这个新脚本漏了
  - **读 `serve.log` 没指定编码**：`Get-Content` 默认按 ANSI 解码 Go 写的 UTF-8 日志 → 「监听 :4318」「收到信号 terminated」这些中文匹配全部落空。**后果不是报红，是报绿**：阶段 2 的「关窗口没有触发 SIGTERM」断言会恒真 —— daemon 真被误杀了也看不出来（恒绿比误报红危险得多）。改成 `-Encoding UTF8`（5.1 / 7+ 语义一致）
  - 顺带：阶段 2「daemon 进程仍然存活」断言**失败时**的详情文案原来还写「仍在进程表里」，改成按实际结果二选一

### Tests
- `cmd/cc-launcher/probe_windows_test.go`（Windows-only）：钉住 `CreationFlags` 含 `DETACHED_PROCESS` + `CREATE_NEW_PROCESS_GROUP`、`HideWindow` 为真 —— 这个 bug 不报错不崩溃、只是"东西悄悄没了"，光靠注释钉不住
- `bin/verify-windows-daemon-detach.ps1`：Windows 上验证 daemon 已脱离控制台
  - 阶段 1：用 `GetConsoleProcessList` 断言 daemon 的 PID **不在**启动它的控制台的进程列表里（决定性断言），顺带断言日志仍落盘
  - 阶段 2：关掉终端窗口后跑 —— 断言 daemon 仍存活 + `:4318` 仍在服务 + `serve.log` 没有新增「收到信号 terminated」
- **Windows 实机验证：未修复版 vs 修复版各跑一遍阶段 1 + 阶段 2**（两个 binary 分别是 `c84c401` 与 HEAD 单独构建出来的）
  - **未修复版**：阶段 1 决定性断言 **FAIL**（daemon PID 就在控制台进程列表里）；鼠标关掉终端窗口后阶段 2 **3/3 FAIL** —— daemon 死了、`:4318` 不通、`serve.log` 出现「收到信号 terminated」
  - **修复版**：阶段 1 **4/4 PASS**（daemon 已脱离控制台）；鼠标关掉终端窗口后阶段 2 **3/3 PASS** —— daemon 仍存活、端口仍通、日志没有新增误杀指纹
  - 窗口是**用真实鼠标事件点的关闭按钮**（`SetCursorPos` + `mouse_event`），不是 `Stop-Process` 那种绕过控制台事件的关法 —— 否则测不到 `CTRL_CLOSE_EVENT` 这条路径
- `internal/release/psscript_test.go`：把 `bin/verify-windows-daemon-detach.ps1` 登记进 `psScripts` 清单
  - **之前它不在清单里** → 仓库那两条守卫测试（`.ps1` 必须带 UTF-8 BOM、必须 CRLF 行尾）**根本没覆盖它** → BOM 漏了、CRLF 漏了，一路绿灯到实机才炸。**新增 .ps1 必须登记进清单**，否则守卫是假的

### OpenSpec
- `windows-daemon-detach`：Windows 上 daemon 脱离启动它的控制台（`DETACHED_PROCESS`）

## [1.0.0] - 2026-12-10 — 用量数据可导出 CSV（按桶 / 按会话两个粒度）

### Features
- **web 控制台「会话明细」卡右上角加两个导出按钮**：按桶导出 / 按会话导出
  - **新增 `GET /api/stats/export?by=bucket|session`**：返回 CSV（`text/csv; charset=utf-8` + `Content-Disposition` 附件名）
    - `by=bucket` —— 导**小时桶**：窗口内**有用量的**那些小时，列：时间 / 会话数 / 输入 / 输出 / 缓存写入 / 缓存读取 / 总词元 / 缓存占比
      - **比屏幕的趋势图细**：趋势图 7 天是 7 根**日**柱（x 轴刻度只写钟点，多天同钟点会撞成歧义，30 天 720 根柱也没法看），导出要的是**原料** —— 日粒度把「一天里什么时候在用」压平了
      - **时间倒排**（最新的在前）：与**按会话导出**的顺序约定一致（那边是 `started_at` 倒序）—— 两个导出文件放一起看，顺序是统一的
      - **空桶跳过**（四类词元全为 0 的那个小时不导出）：这是一张**用量**表，一行全是 0 没有信息量；而「会话开始了但没消耗词元」在按会话导出里看得到（实测本机 7 天窗口：168 行 → 48 行）
      - **跨天小时桶在 web 层按天拼**：stats 包的小时桶是「单天」概念（桶 key 是钟点 → 不同天的同一钟点会互相覆盖，所以它对跨天区间直接报错）。逐日取再拼接，**stats 包 / `/api/stats` / CLI 一个字节都没改**
        - **为什么不改 stats 包让它原生支持跨天**：桶归集走 CASE 表达式（每行 × 每桶比较，O(N×M)），桶数翻 24 倍耗时也翻 ~24 倍 —— 实测（本机真实库）90 天窗口：一次 2160 桶 **5.2s**，按天分片 **908ms**
    - `by=session` —— 导**会话明细**，每行一个会话：开始时间 / 会话ID / 项目 / 提供商 / 模型 / 输入 / 输出 / 缓存写入 / 缓存读取 / 总词元 / 缓存占比
  - **窗口与筛选参数与 `/api/stats` 完全一致**（同一份解析代码 `parseStatsWindow`）→ 导出覆盖的就是那个窗口的数据
    - **导出与页面是两种东西**：展示层各自独立 —— 导出要小时粒度 / 倒排 / 跳空桶，页面要日柱 / 补齐；**唯一要守的是「导出的数不能算错」**
  - **按会话导出时忽略「模型未知且用量为 0」的会话**：这些会话启动了却没消耗任何词元（model 属性是跟着 token.usage 上报的 —— 没有 token 就永远没有 model），导出去是纯噪音行
    - 判的是**原始 model 值**（空串）而不是展示用的「未知」字样 —— 万一有个模型真叫「未知」，按字样杀会误伤一条有名字的记录
    - 这条规则与占比那套（`sharesFrom`）**刻意不同**：那边是聚合之后判断（多个空 model 的 session 聚成一个「未知」桶，桶里有量就整体留着），这边是逐行的
  - **导出链接钉死具体日期**（`window=custom&from=&to=`）而不是相对窗口：相对窗口按**请求时刻**解析 —— 页面 23:59 打开、00:01 点导出，区间整个平移一天，**屏幕上的数字和文件里的数字对不上**；钉死日期还让同一个链接永远出同一份文件（可复现、可脚本化）
  - **CSV 的三个细节**：UTF-8 **BOM** 开头（Windows Excel 靠它认出 UTF-8，否则中文表头乱码）、RFC 4180 转义（项目名是路径末段，`my,project` 这种真实存在 → 不转义就串列）、缓存占比写**数值**（`0.289412` 而不是 `28.9%` —— 占比列要能直接参与计算），总量为 0 时**留空**（比例无定义 ≠ 0）
  - **文件名带区间**：`ccl-usage-sessions-20261204-20261210.csv` —— 过几天再看这个文件，光看名字就知道是哪段区间
  - 窗口内没有数据时按钮置灰
  - 前端资源是 `go:embed` 进二进制的 → **改了必须重新构建并重启 daemon 才生效**

### Tests
- **导出的数不能算错**（唯一的跨层兜底）：导出的**会话**与 `/api/stats` 的 `sessions`（过滤后）**逐行相等**；导出的**小时桶按天聚合后**与**同一窗口的日聚合**逐项相等
  - **基准不是页面**：桶的那条直接问 stats 包的日聚合（`stats.QueryBucketSummaryRange(kind="day")`），**不经过 `/api/stats`** —— 导出 ⟷ 数据 ⟷ 基准，全在数据层；以后页面改展示（换粒度 / 换顺序 / 换取舍）不会被牵连
  - 导出走的是「逐日分片」（一次跨天查询 90 天要 5.2s，分片 908ms），这条路径**没有第二个消费者** —— 分片漏掉某个小时、算错数，只有导出自己知道，所以这道兜底必须留
- **按天分片的等价性测试**：断言「分片拼接的结果 == 逐日单独查询的结果」逐行相等 —— 分片是实现手段，但不能改变任何一行的归属
- 导出的单测：BOM、中文表头、含逗号/引号/换行的字段转义、缓存占比是数值且总量为 0 时留空、文件名带区间、`by` 非法或缺失 → 400、未鉴权 → 401、**模型真叫「未知」的会话不被误丢**、**空桶（四类词元全 0）被跳过**、**时间倒排**（最新的在前）
- e2e（容器内 Playwright）：点两个导出按钮 → 抓到下载 → 验文件有 BOM + 中文表头 + 至少一行数据 + 文件名格式；按桶导出额外验**行数 ≤ 24 × 窗口天数**、**时间倒排**、**无全零行**（天数从链接里钉死的 from/to 算，不写死 —— 前面的用例会把预设挨个点一遍，窗口可能已经不是 7 天了）

### OpenSpec
- `web-usage-export-csv`：web 控制台用量数据的 CSV 导出（按桶 / 按会话两个粒度 + 忽略「模型未知且用量 0」的会话）
- `web-usage-export-hourly-bucket`：按桶导出改成一律**小时桶**（屏幕的趋势图不动）
- `web-usage-export-bucket-order`：按桶导出的**时间倒排** + **空桶跳过**
- `web-usage-export-decoupled`：导出的契约不再拿**页面展示**当基准 —— 数据层面的表述全改成绝对表述（「这个窗口的日聚合」「这个窗口的每个会话，倒序」）。**导出行为一字不改**，只是以后不会有人照着 spec 去「把导出的展示跟页面对齐」

## [0.29.3] - 2026-12-09 — 用量趋势图小时轴全量刻度

### Features
- **用量趋势图的小时轴改为逐小时全部标出**：今日 / 昨日窗口的 x 轴从「每 2 个标 1 个」（24 个小时只画出 13 个刻度）改成 **24 个刻度全标**，标签只写小时数（`00:00` → `00`）
  - **为什么**：看小时趋势时最常问的是「**某个钟点有没有用量**」—— 原来要在脑子里做插值（`00:00 / 02:00 / 04:00` 反推 `01:00` 落在哪一格），而 `:00` 那两字符在一行 24 个刻度里纯属噪音
  - **当前小时（进行中的那一格）的 `*` 标记保留**（`17:00*` → `17*`）—— 它是"这一格还没走完"的唯一视觉标记；tooltip 里的文案不动（那里 `00:00` 有用，它说明这是哪个钟点的完整一小时）
  - **日桶窗口维持抽稀**（`7d` / `30d` / `90d` 的 30 个刻度全画会挤成一团）；**窄屏退回抽稀**（每桶可用宽度 < 20px 时 24 个标签会互相压字 —— 压字比抽稀更糟，读者会以为那是错位的刻度）
  - **后端一个字节都没改**：`/api/stats` 的 `buckets` 数组与 `label` 逐字不变（`label` 同时是 CLI 桶表的 `KEY` 列，改它会连带改 `ccl stats --day 1` 的输出），压小时刻度是纯展示层的事
  - 前端资源是 `go:embed` 进二进制的 → **改了必须重新构建并重启 daemon 才生效**

### OpenSpec
- `web-usage-trend-hour-axis`：用量趋势图的小时轴刻度规则（全量小时刻度 + 标签只写小时 + 窄屏抽稀）
## [0.29.2] - 2026-12-09 — web 用量查询提速：桶聚合去重 + 占比合并

### Refactor
- **web 控制台的用量查询（`/api/stats`）从「6 次数据库查询」降到「3 次」** —— 30d / 90d 窗口的慢查询（Windows 上实测 2.3–2.5s）有三处结构性浪费，本次全部拆掉：
  - **最贵的桶聚合被跑了三遍** —— `internal/web/server.go` 依次跑 `main` / `byProject` / `byModel` 三次 `stats.QueryStats`，而 `stats.QueryStats` 在 `Since` 非零时**无条件附带桶聚合**，后两次的桶结果被直接丢弃（只用了 `.Sessions`）。现在占比查询显式声明 `SkipBuckets`，**一个请求只跑一次桶聚合**
  - **占比查询重复扫库** —— project / provider / model 三份占比是三次独立全表扫描；现在合并成一条 `UNION ALL` 查询（**各段的 `GROUP BY` 与聚合表达式复用明细查询的同一段 SQL 构造器** → 数值与行数零变化）
  - **桶归集逐行做时区换算** —— `internal/stats/bucket.go` 用 `strftime(..., 'localtime')` 对**每一行** metric 做本地日/时换算；现在由 Go 侧预计算每个桶的 `[start, end)` 区间，SQL 侧用 CASE 表达式归桶
    - **为什么换掉它**：`localtime` 的成本在每行上，而且**强平台相关** —— Linux 上本地时区换算便宜，Windows 上同一份代码实测 454ms 里约 400ms 是它。换成预计算区间后，两个平台的耗时口径一致
    - **四种写法的实测对比**（本机真实库，31 桶 / 窗口内约 12k 行 metric）：每桶一条 SQL 240ms、JOIN 常量表 range join 116ms、旧 `strftime` 78ms、**CASE 71ms** —— range join 与每桶一条 SQL 都要让每行跟每桶比一遍，CASE 没有 join 开销
    - **实测收益**（本机，真实库快照）：`/api/stats?window=30d` **384ms → 226ms**，`window=90d` **677ms → 534ms**；30d 的分段耗时变成 detail 37ms / buckets 94ms / shares 87ms / count 4ms
  - **对外行为零变化**：同一份 db 快照，旧二进制与新二进制跑 `/api/stats`，**14 个窗口 × 分组组合全部逐字节一致**（除 `generated_at`）；`ccl stats --day 1/7/30/90 --json` 输出同样逐字节一致
  - `stats.Query` 新增 `SkipBuckets` 字段（零值 = 现有行为，CLI 路径不受影响）；`stats.QueryDimensionShares` 是新增的对外函数
  - **`stats.Result` 新增 `Timings` 字段，带 `json:"-"` —— 不进 JSON 输出**（CLI 的 `--json` 必须逐字节不变，而耗时每次都不同）

### Features
- **daemon 记录每次 `/api/stats` 请求的分段耗时**：明细 / 桶 / 占比 / 会话计数四段 + 窗口 + 分组 + 总耗时，写进 daemon 日志（`~/.cc-launcher/serve.log`），格式如 `stats window=30d group=session detail=37ms buckets=94ms shares=87ms count=4ms total=224ms`
  - **为什么**：30d 窗口慢的时候，光看"整个请求 2.5 秒"根本不知道慢在哪 —— 是明细聚合、占比查询、桶聚合，还是开库本身慢？打点之后下一次看到慢请求就能直接读出是哪一段，不必再靠猜
  - 这一条也顺带用来定位 Windows 上「按数据量比例解释不了的多 3 倍开销」（该机器 373 sessions / 80,687 metrics，按比例推算应约 0.85s，实测 2.5s）—— 至今未定位，需要在 Windows 上跑一次拿打点数据

### Tests
- **桶归属 parity 测试**：同一批 metric 行，用「旧的逐行本地时区换算」与「新的预计算区间 + CASE」归桶，每桶的 sessions 计数与四类词元**必须完全相等** —— 覆盖夏令时**前拨日**（本地 02:00 不存在）与**回拨日**（本地 01:00 出现两次）
  - **参考实现放在 Go 侧**（用同一个 `loc` 逐行换算），**不能**用 SQL 的 `strftime(..., 'localtime')`：SQLite 的 `'localtime'` modifier 用的是 **Go 的 `time.Local`**（modernc.org/sqlite 是纯 Go 实现），而 `time.Local` 在进程启动时一次性固化 —— 测试里改 `TZ` 环境变量**改不动它**（实测：TZ 从空改成 America/New_York 后 sqlite 的 localtime 输出不变）
  - 另有一条断言直接钉住 DST 形态：回拨日 `01:00` 桶的区间**横跨两小时**，前拨日 `02:00` 桶区间**为空**
- **占比合并查询的口径等价性测试**：断言「一条 UNION ALL 查询」与「逐个维度单独查询」的结果**逐行相等**（同条目、同词元），且三合一与单查也相等
- **web 层占比等价性测试**：四种分组（session / project / provider / model）下，`projects` / `providers` / `models` 三份分解与改造前**逐项相同**（名字、词元、占比）
- `SkipBuckets` 的测试：桶结果为空，而 session 明细与 totals 与不设该字段时**逐字相同**

### Docs
- `bin/capture-stats-baseline.sh`：采集 `/api/stats` 响应的基线并逐文件比对两个基线目录 —— 用于「查询路径改造不得改变响应」这类验收（Windows 上也用它跑验收）

### OpenSpec
- `web-stats-query-latency`：web 控制台用量查询的耗时优化（桶聚合去重、占比合并、桶归集换掉逐行时区换算、分段耗时打点）
## [0.29.1] - 2026-12-09 — 测试断言按列名定位

### Fix
- **修 CI：`cmd/cc-launcher` 的桶表 smoke 断言不再把「缓存占比」当成「词元总数」** —— 桶表加了 `CACHE_PCT` 列之后，原来那条「末列应是 humanize 数字形态」的断言从 `TOKENS` 列滑到了 `CACHE_PCT` 列上（百分比 → 断言红）
  - **同一个坑在本次改动里出现两次**：加 `CACHE_PCT` 列时 `internal/stats/bucket_test.go` 已经踩过一次（改成按列名定位），`cmd/cc-launcher/smoke_test.go` 里同一处却漏了 —— 断言**还在跑，只是测的是另一列**，本地完全看不出来
  - **修法**：按**列名**定位 `TOKENS` 与 `CACHE_PCT` 两列，不再依赖列的位置（谁挨着谁都不影响）
  - **顺带补上 `CACHE_PCT` 列的形态断言**：`NN.N%`，总量为零时是 `-`（比例无定义）—— 这列之前**没有任何断言管着**
  - **断言有效性用变异测试验过**：把这列输出成数字、把 `TOKENS` 输出成百分比、把这列从表头删掉，三种改法都会让测试变红（不是"跑着就算数"）
- **本地验证口径与 CI 对齐**：`cmd/cc-launcher/smoke_test.go` 带 `//go:build smoke`，CI 跑 `go test -tags smoke ./...`，而本地习惯性的 `go test ./...` **静默跳过这一支**（连 "no tests to run" 都不报）—— 这次 CI 失败正是因为 smoke 那一支在本地从未跑过

### Tests
- **全仓扫了一遍"按位置取列"的断言，剩下的都改成按列名定位**（同一个坑在本次改动里已经踩了两次，这是第三次收尾）：
  - `cmd/cc-launcher/smoke_test.go` 的 `j_text_and_json_consistency`：原来写死 `fields[1..5]` + `len(fields) < 7` + 注释"7 个 field"（加列后已是 8）。现在从表头行建 **列名 → 索引** 映射，缺的列直接 `Fatalf`；数据行靠首字段 `MM-DD` 形态识别（不再靠"不在跳过名单里"），并要求**行字段数 == 表头列数**（对不上说明解析不可信）
  - 顺带堵掉一个**潜伏 bug**：这几列在文本侧是 `humanizeTokens` 过的，而实测 `fmt.Sscanf("1.00K", "%d", &v)` **静默返回 `v=1, err=nil`** —— fixture 一旦超过 999 词元，这条用例会拿 `1` 去比 JSON 的 `1000`，报一条与它无关的红。现在非纯整数直接 `Fatalf` 并说明原因，不再悄悄解析或跳过整行
  - `internal/web/e2e/console.test.mjs` 新增 `colIndex(tableSel, label)`（按 `thead th` 的列名取索引），两处位置取列改用它：用量视图会话明细表的 `td:nth-child(3)`（提供商列）与回收站表的 `cells[1]` / `cells[2]`（项目 / 标题列）。这两处**没有表头契约兜底**（会话明细表只断言了"末列是缓存占比"，没钉列序）→ 中间插一列会静默测错
  - **变异测试双向验过**：列名改掉 → 红且报错列出实际列名；**表中间插一列 → 仍绿**（位置取列在同样情况下必红）；值改错 → 红；humanize 形态 → 被闸门拦住并说清原因

## [0.29.0] - 2026-12-08 — usage-cache-ratio + provider-usage-summary

### Features
- **用量视图与 `ccl stats` 补上「缓存占比」**：KPI 区多一张「缓存占比」卡、趋势图悬停气泡多一行、会话明细表多一列、`ccl stats` 两张表多一列 `CACHE_PCT`
  - **为什么**：缓存命中在 Claude Code 的用量里占绝对主导（实测本机 90 天里 **97%~99%**），但这个事实**只以绝对值散落在各处** —— 读者要自己拿"缓存读 36M / 总量 37M"做除法才知道。而它恰恰是最容易被误读的量：**缓存命中几乎不花钱，输出 token 才贵**；只看绝对值会得出"我今天用了 3700 万词元、额度掉得真快"的错误结论
  - **口径**：`(缓存读 + 缓存写) / 总量`，总量 = 输入 + 输出 + 缓存读 + 缓存写 —— **实现在 `internal/stats` 一处**（CLI 与网页共用 `TotalTokens()` / `CacheRatio()`），口径不会分叉
  - **两种「零」分清**：总量为零 → `—`（网页）/ `-`（终端）占位符；总量非零但缓存占比真的是 0 → `0.0%`（**不是**占位符）
  - **占比图不加**：那三张图是**单系列**条形图（长度=该分组的词元数，回答"谁用得多"）；要塞占比就得改成堆叠，且缓存占比在分组之间几乎没差异（都 97% 上下），画进去是零信息量的装饰
  - **JSON / API 也带**：`ccl stats --json` 的每个 session / totals / bucket 行多一个 `cache_ratio`（0~1；总量为零时是 `null`）；`GET /api/stats` 的 `totals` / `sessions[]` / `buckets[]` 各带一个 `cache_ratio`
- **用量视图的内容区限宽从 1180px 放宽到 1400px**：1920px 视口下 content 有 1880px，旧的限宽让**两侧各空 370px（合计 740px）**白白浪费，而这页要放四张宽表（会话明细 9 列、趋势图表格 8 列），每列都被挤窄 12%
  - 1440px（覆盖面最广的笔记本分辨率）上现在**几乎全宽**；2560px 上仍限宽（超宽的表格每列隔太远反而难读）
  - **providers 视图故意不动**：它的内容是 JSON 编辑器 + 卡片，编辑器越宽越好
  - 顺带删掉 `.wrap` 那条已无人使用的 CSS 规则（原看板时代的遗留，限宽的真源现在是 `#view-usage`）
- **提供商视图：额度块右侧多一块用量摘要表**（行 = 今日 / 昨日 / 本周，列 = 总量 / 输入 / 输出 / 缓存读 / 缓存写 / 缓存占比）
  - **为什么**：额度回答"还能用多少"，用量回答"已经用了多少、消耗得多快" —— 两块**互补**，放在一起才看得出"额度还剩 60%，但这周已经用掉 43% 词元"这种信号。而"这个 provider 今天用了多少"原先要去全局的「用量」视图手选 provider + 手选区间（三步操作），单看一个 provider 时那些占比图和会话明细反而是噪音
  - **新增只读端点 `GET /api/providers/{name}/usage`**（**零网络**，只读本地遥测库）：返回该 provider 的今天 / 昨日 / 自然周三段用量
  - **「本周」是自然周（周一 00:00 至今），不是滚动 7 天** —— 实测两者差 58%，混用会直接看错
  - **日期由服务端算**（时区 = 服务器本地时区）：消费方不用自己算"今天几号"，跨时区访问时也不会与服务端错开一天
  - **总量 = 四类词元之和**，缓存占比 = (缓存读 + 缓存写) / 总量 —— **两者都取自 `internal/stats` 的共用实现**（与「用量」视图的那份同源，口径不会分叉）
  - **总量为零时整行是「—」**（不是 0）：0 说的是"测到了、值正好是 0"，「—」说的是"这一格没有数据"
  - **块内只有这张表** —— 没有"数据截至"、没有来源声明（那两条会让人拿它当厂商账单对账）
  - **两块卡等宽等高**（各占一半，`flex: 1 1 0` + `align-items: stretch`）：一开始是"各按内容宽、互不影响"，实测两块挤在左边、**右侧空一大片**（容器 1212px 只用了 612px）且高度参差，看着像"没做完"；现在两块各 599×188，读起来是一对
  - **数据来自本机遥测、只统计经 ccl 启动的 Claude Code** —— 不能拿去和厂商账单对账

### Tests
- **`bin/verify-console-e2e.sh`**：`KEEP=1` 现在**连数据一起留** —— `cleanup()` 原来只按 KEEP 决定删不删容器，却**无条件** `rm -rf` 临时目录；而 telemetry.db 是从那个目录**挂载**进容器的，源目录一删容器里的数据就没了 → 页面报 "telemetry db 不存在"。也就是说「保留容器自己点」这个功能一直是**坏着**的（2026-12-08 实测：保留的容器打开就是 500）
- **`internal/stats/ratio_test.go`**（新增）：`TotalTokens` / `CacheRatio` 的口径、总量为零时 `ok == false`、两个结构（`SessionStats` / `BucketRow`）对**同样的数值**给出**同样的比例**（防两套实现分叉）
- **`internal/stats/ratio_test.go`**：CLI 两张表的 `CACHE_PCT` 列在**末尾**（既有列顺序不动）、已知数值 → `97.2%`、全零行 → `-`；`--json` 的 `cache_ratio` 键集**双向断言**（多一个少一个都红）
- **`internal/stats/bucket_test.go`**：既有测试的"取最后一列"改为**按列名定位** —— 加一列就会让"最后一列"从 `TOKENS` 变成 `CACHE_PCT`，位置取列的测试会**静默地测错东西**（断言还在跑，只是测的是另一列）
- **`internal/web/server_test.go`**：新增 `TestAPI_StatsCacheRatio` —— `totals` / `sessions[]` / `buckets[]` 各带 `cache_ratio`，`projects` / `providers` / `models` **不带**（键集用**原始 JSON** 断言：解码到结构体后没声明的字段本来就看不见）
- **`internal/web/assets/usageformat.js`** + **`internal/web/jstest/usageformat.test.mjs`**（均新增）：把用量的纯逻辑从 `usage.js` 拆出来（`usage.js` 顶层碰 `document`，没法进 node 单测），单测守住"总量为零 → 「—」"与"总量非零但占比为 0 → 「0.0%」"这条**反直觉**的规则
- **`internal/web/e2e/console.test.mjs`**：新增「缓存占比出现在 KPI 卡与明细表，占比图不显示」与「内容区用满视口给的宽度」；既有悬停用例的期望行名加上「缓存占比」（它逐行比对气泡行名）
- **全量 e2e 42/42 通过**（容器里跑，`bin/verify-console-e2e.sh`）
- **`internal/web/usage_test.go`**（新增）：用量端点的区间边界（**周一 / 周日 / 跨月 / 跨年 / 闰日** —— 周日那个最容易错，`Weekday()` 是 0 不是 7）、响应**字段清单双向契约**（多一个少一个都红，防止"顺手多返回一个会话数"）、未知/非法 provider 名 → 404、"没有遥测库"与"没用过"都是 200 + 三段 0 而不是错误
  - **端点零网络**：这批测试**不 mock 任何厂商 HTTP server** —— 真要起了，就说明端点偷偷联网了
  - **区间用注入的时钟**（`Options.Now`）+ **遥测数据的 captured_at 也是固定值**：跨午夜/跨周的断言是确定性的，不受"跑测试那天是几号"影响
- **`internal/web/jstest/providerusage.test.mjs`**（新增）+ **`internal/web/assets/providers.js` 导出 `window.CCL.providerUsage`**：守住**列名与行名的顺序**（它们是契约不是实现细节）与占位符规则
- **`internal/web/assets/usageformat.js`**：`fmtCompact` 从 `usage.js` 搬进来 —— 用量视图与提供商视图共用同一套数字格式化（两份实现必然漂移：一个 56.0K 一个 56K，用户会以为两处口径不同）；`internal/web/jstest/quotaformat.test.mjs` 的沙箱改成**按生产顺序先加载它**
- **`internal/web/e2e/console.test.mjs`**：新增「提供商视图：用量表三行六列，数字与 API 一致，换 provider 跟着变」
  - **e2e 现在真的在点按钮了**：容器里以前没有 provider 配置，左栏是空的，"所有按钮点一遍"那个用例**空转**（一个按钮都点不到）；现在 before() 里用 API 造两个 provider（名字与遥测种子对上），它才真的在点
  - 两处「遍历点按钮」都**跳过额度卡里的按钮**：测试造的 provider 没有额度接口，点「刷新」必然 400（"这个 provider 没有额度接口"）—— 那是**既有行为**，不是页面的 bug；用量卡的「刷新」不在跳过范围内（它只读本地库，不会失败）
- **全量 e2e 43/43 通过**（容器里跑，`bin/verify-console-e2e.sh`）

### Docs
- **`docs/web-console.md`**：新增「用量视图的『缓存占比』（口径与来源）」—— 口径公式、出现在哪些地方、两种「零」的区别、**数据来自本机遥测不是厂商账单**（不能拿去对账）、以及「缓存写入几乎恒为 0 但**不是**恒为 0」的实测（讯飞链路 90 天里有 2 天非零）
- **`docs/web-console.md`**：新增「提供商视图的用量摘要表」—— 两块卡为什么互补、自然周与滚动 7 天的区别、口径表、端点响应样例、与全局「用量」视图的分工

### OpenSpec
- **新增 `usage-cache-ratio` change**（`openspec/changes/usage-cache-ratio/`）：改写 `stats-query` 的 "ccl stats prints a table of session usage"（加 `CACHE_PCT` 列 + JSON 的 `cache_ratio`）、改写 `web-usage-stats` 的 "the dashboard exposes a JSON stats endpoint"（响应加 `cache_ratio`）与 "the dashboard page renders the usage overview"（KPI 卡 / 悬停读数 / 会话明细表带缓存占比 + 内容区限宽 1400px）
- **新增 `provider-usage-summary` change**（`openspec/changes/provider-usage-summary/`）：新增 capability `provider-usage-summary` —— 用量摘要端点（路径 / 零网络 / provider 名白名单）、三段窗口的口径（自然周、服务端时区、总量四类之和）、控制台里用量表与额度卡并排（无外框表格、六列三行、占位符、不加说明行）
- **归档 `usage-cache-ratio` change**（`openspec/changes/archive/2026-12-08-usage-cache-ratio/`）：`stats-query` spec 改写 "ccl stats prints a table of session usage"（加 `CACHE_PCT` 列 + JSON 的 `cache_ratio`）、`web-usage-stats` spec 改写 2 条（"the dashboard exposes a JSON stats endpoint" —— 响应加 `cache_ratio`；"the dashboard page renders the usage overview" —— KPI 卡 / 悬停读数 / 会话明细表带缓存占比 + 内容区限宽 1400px）。归档后核对：场景数 **12 → 17 / 27 → 31 / 14 → 19**，**旧场景一条没丢**（MODIFIED 是整条替换，逐条比对过）
- **归档 `provider-usage-summary` change**（`openspec/changes/archive/2026-12-08-provider-usage-summary/`）：**新增 capability `provider-usage-summary`**（3 条 requirement）—— 用量摘要端点（`GET /api/providers/{name}/usage`，零网络、provider 名白名单）、三段窗口的口径（**自然周**、服务端时区、总量 = 四类之和、缓存占比 = (缓存读+缓存写)/总量、总量为零时 `cache_ratio` 是 `null`）、控制台里用量表与额度卡并排（无外框表格、六列三行、占位符「—」、**不加任何说明行**）。归档后核对：3 条 requirement 的场景数 **3 / 10 / 10** 逐条对上（新增的 capability 没有 MODIFIED，不存在被吞的场景）

## [0.28.4] - 2026-12-08 — console-version-display

### Features
- **控制台页头显示 ccl 的版本号**（主题开关前面）：`Version: 0.28.3`
  - **为什么**：本机的 daemon 是**常驻进程** —— 用户升级了 `ccl` 但还没重启 daemon 时，页面上跑的还是**旧二进制**。这时候用户看到的行为对不上自己刚装的版本 → 不知道该重启 daemon 还是改配置；提 issue 时也说不清"哪个版本的行为"，排查来回问一轮
  - **版本号从哪来**：`main.Version`（ldflags 注入的 `git describe --tags`）—— **本来就有**，只是没送到页面上。现在由 cmd 层经 `web.Options.Version` 传进 web 包（web 不能反向依赖 cmd）
  - **显示的是 daemon 那个二进制的版本** —— 正是要显示的那个：daemon 常常比用户手里那份 ccl 旧，页面上写清楚是哪个在服务
  - **前导 "v" 去掉**：本仓的 CHANGELOG 段（`## [0.28.3]`）与 release notes 都是不带 "v" 的写法，页头跟着走；后面的部分**原样保留**（领先于 tag 时的 `-6-g2f479e9`、脏工作区的 `-dirty` 正是排障要看的）
  - **没注入版本号时显示 `dev`**（而不是留空 —— 空着看起来像坏了）

### Tests
- **`internal/web/server_test.go`**：新增 `TestUI_ShowsVersion`（页头显示版本号 + 占位符没漏）与 `TestUI_VersionDefaultsToDev`（没注入时显示 dev）
- **`internal/web/e2e/console.test.mjs`**：新增「页头：版本号显示在主题开关前面」—— 非空版本号 + **位置在主题开关前面**（boundingBox 比较）
- **全量 e2e 40/40 通过**（容器里跑，`bin/verify-console-e2e.sh`）

### OpenSpec
- **新增 `console-version-display` change**（`openspec/changes/console-version-display/`）：`web-config-console` spec 改写 "the dashboard is a four-view console with a top navigation bar" —— 顶栏 MUST 以 `Version: <version>` 报告服务这个页面的二进制版本，位置在主题开关前面；没注入版本号的构建 MUST 报告 `dev`

## [0.28.3] - 2026-12-08 — trend-segment-min-height

### Fix
- **用量趋势图：段与段之间不再留缝；桶里有量的 token 类型现在一定会被画出来（至少 1px 高）**
  - **症状**：**每一根柱子的「输出」段都不见了**。实测本机真实遥测库（7 天窗口，轴上限 2.32 亿）：12-01 的输出段真高 0.34px、12-03 是 0.77px、12-07 是 0.82px —— **全部渲染成 0 高度**。数据没丢（悬停气泡里四个分项都在），但扫一眼趋势图会得出"那天没有输出 token"的结论，而实际上有 82 万
  - **根因**：段与段之间留了 2px 的"表面缝"，而**缝是从段自己的高度里扣的** → 渲染高度 = `真高 - 2px` → 真高不足 2px 的段**被缝整个吃掉**。根子其实是**共享的单轴刻度**：轴上限由最大的桶决定，小桶里非缓存的部分天然不到 1px，缝只是把"发丝细"变成了"彻底没有"（代码里那句"段高不失真"的注释是不准确的）
  - **修法**：
    - **不留缝了**：各段严丝合缝地摞上去，靠颜色分界（`GAP` 常量整个删掉）
    - **有量就至少 1px**（`MIN_SEG`）—— 真高不足 1px 的段照样画
    - **补齐的增量从最大段借回来** —— 否则柱子的总高会超过真值（柱子比轴高、顶出绘图区）。借走后柱高仍严格等于该桶的总词元 → **轴不失准**（实测柱高 230px = 绘图区高，分毫不差）
- **`dbinspect seed` 的 type 标签改成 Claude Code 实报的 camelCase**（`cacheRead` / `cacheCreation`）—— 原来写的是 `cache_read` / `cache_creation`，而查询侧是 `JSON_EXTRACT(labels,'$.type') = 'cacheRead'` **精确匹配** → **那些 metric 一条都统计不到**：e2e 合成数据里缓存读取整项从看板上消失，趋势图也不是"缓存占大头"的真实形状。不修这条，本次要验的场景在 e2e 里**根本测不到**（第一次写完新测试，变异后仍然全绿，就是踩到了这个坑）

### Tests
- **`internal/web/e2e/console.test.mjs`**：新增「用量趋势：有量的段至少 1px 高，且段间不留缝」—— 每根柱子里渲染出的段数 == 该桶非零分项数、**每段高度 ≥ 1px**、**相邻两段之间无缝隙**（盯的是渲染高度不是段数：老实现里被吃掉的段仍在 DOM 里，只是 height=0，数段数抓不到）
- **变异测试验证新测试真的有效**（两个方向）：① 去掉 1px 下限 + 缝改回固定 2px → 新用例**变红**（"第 0 桶（12-02）有一段只有 0px 高"）；② 只给高段留 2px 缝（各段仍 ≥1px）→ 新用例**变红**（"第 0 桶（12-02）的段间还有 2px 的缝"）
- **全量 e2e 39/39 通过**（容器里跑，`bin/verify-console-e2e.sh`）—— 种子数据的形状变了（缓存读取终于被统计到），其他用例没因此红

### OpenSpec
- **归档 `trend-segment-min-height` change**（`openspec/changes/archive/2026-12-08-trend-segment-min-height/`）：`web-usage-stats` spec 改写 "the dashboard page renders the usage overview" —— 补上"非零的 token 类型 MUST 被画成一段且至少 1px 高""各段 MUST 连续不留缝""柱高 MUST 仍与总词元成正比"三条规则 + 1 个场景。归档后核对：场景数 13 → 14，**旧场景一条没丢**（MODIFIED 是整条替换，逐条比对过）

## [0.28.2] - 2026-12-07 — share-unknown-zero-row + gofmt-comment-quotes

### Fix
- **注释里的成对单引号不再被 gofmt 规范化成弯引号** → CI 的 gofmt 步骤变红
  - Go 1.19+ 的 doc comment 规范化会把注释里的两个 ASCII 单引号 `''` 改写成弯引号 `”` —— 于是"我写的是 `''`、gofmt 说的是 `”`"，`gofmt -l` 永远列着这个文件。CI 的 go test job 里 gofmt 步骤因此变红（v0.28.1 的 release workflow 不含这一步，产物是好的；红的是 main 分支上的 CI run）
  - 改法：注释里不写 `''`，改成"model 为空的行"这种描述性说法
  - **不重打 v0.28.1 tag** —— gofmt 只影响注释、不影响二进制，release 产物与 tag 指向的 commit 内容一致；重打远端 tag 只会造成"tag 变了但已发布的 release 没变"的错位
- **用量看板的占比分解不再出现「未知」且 0 词元的行**（实测 7 天窗口的「按模型占比」里有一行 `未知  tokens=0  share=0.000%`）
  - **根因**：占位符「未知」与"零词元的会话"撞在一起 —— 库里所有 `model` 为空的 session 都只有 `claude_code.session.count` 一条 metric、**零词元**（它们启动了但没消耗任何词元；model 属性是跟着 `token.usage` 上报的，没有 token 就永远没有 model）。这些 session 在占比分解里聚成一个 0% 的「未知」项 → 0 词元的分组对分子分母都贡献 0，信息量为零，只是占一行版面 + 一个前 8 名的名额
  - **修法**：`internal/web/server.go` 的 `sharesFrom` 丢掉**「未知」且词元数为 0** 的项（三个维度共用这一处 → project / provider / model 行为一致）
  - **⚠️ 刻意**只丢这一类，另外两种**保留**：
    - **「未知」+ >0 词元** → 保留。实测 **90 天窗口的 provider 维度里「未知」带着 7.4 亿词元（25.8%）** —— 那是没走 ccl 启动的会话（provider / cwd 为空）的用量，全落进占位符桶。按名字隐藏的话，可见占比之和会从 100% 掉到 74%，用户以为数据丢了
    - **具名 + 0 词元** → 保留。实测 90 天窗口里的 `test-prov` / `minimax-m3-stliu14` 说的是"这个 provider 在窗口内出现过、只是没消耗词元"，是真信息
  - **不影响**：会话明细表里的 0 词元 session 仍然显示（真实会话，`totals.sessions` 与明细行数一一对应的契约依赖它们）；`group=model` 的分组行仍包含那个空模型桶（spec 说"one row per distinct model"）

### Tests
- **`internal/web/server_test.go`**：新增 `TestAPI_ShareUnknownZeroTokenDropped`（零词元的「未知」被丢 / 具名零词元项留着 / 占比之和仍是 1 / 会话数与明细行数不受影响）与 `TestAPI_ShareUnknownWithTokensKept`（**带词元的「未知」仍在** —— 防后来的人把条件改成按名字过滤）
- **变异测试验证新测试真的有效**：① 把条件改成按名字隐藏「未知」→ `TestAPI_ShareUnknownWithTokensKept` **变红**；② 把条件改成丢掉所有零词元项 → `TestAPI_ShareUnknownZeroTokenDropped` **变红**；还原后均变绿
- **真实数据只读验证**：7 天窗口的 models 里「未知」消失、90 天窗口的 projects 里「未知」消失、90 天窗口的 providers 里「未知」（7.4 亿词元 / 25.8%）仍在、具名零词元项仍在

### OpenSpec
- **归档 `share-unknown-zero-row` change**（`openspec/changes/archive/2026-12-07-share-unknown-zero-row/`）：`web-usage-stats` spec 改写 "the dashboard exposes a JSON stats endpoint" —— 补上占位符的裁剪规则与 3 个场景（零词元的「未知」被丢 / 带词元的「未知」仍报告 / 具名零词元项仍报告）。归档后核对：场景数 24 → 27，**旧场景一条没丢**（MODIFIED 是整条替换，逐条比对过）

## [0.28.1] - 2026-12-06 — session-model-not-erased

### Fix
- **会话的模型名不再被后续不带 model 属性的遥测抹掉**：看板会话明细的「模型」列显示"未知"、**按模型聚合的桶里有个空桶**（实测占全量词元的 **9.52%**）、`--model` 精确筛选也筛不到那些 session —— 三个症状是同一个根因
  - **根因**：`internal/collector/store.go` 的 sessions upsert 里，**`model` 是唯一没有"空值不覆盖非空"保护的列**（`provider` / `provider_endpoint` / `cwd` 三列都有 `CASE WHEN excluded.x <> '' THEN ... ELSE ... END`）。Claude Code 上报的一批 metric **不带 model 属性**（`active_time.total` / `code_edit_tool.decision` / `commit.count` / `session.count`），它们在会话进行中持续上报、时间上**晚于**带 model 的 `token.usage` → 后续那批把已知模型名覆盖成空
  - **实测**（本机遥测库 145 个 session）：70 个 session 的 model 是空的 —— 其中 **14 个是被抹掉的**（它们的 metrics 里有 5 ~ 1602 条带 model 的 `token.usage`，真实模型查得到），另 56 个是**本来就未知**（只有 `session.count` 一条 metric，它本身不带 model；0 词元）
  - **修法**：upsert 的 `model` 改成与 provider / cwd 同款的空值不覆盖（**非空值仍然覆盖** —— 模型会变，用户中途换模型是常事，"最后一个非空值胜出"更贴近事实）；另加**模型名回填**（从该 session 自己 metrics 里最近一条带 model 标签的 metric 反查），并进 `ccl serve --backfill`
  - **回填实测**：对真实库的一份拷贝跑回填 → `resolved=14 failed=56`（与上面那两类**精确吻合**）；空模型桶的词元占比 **9.52% → 0.00%**，已知的模型名一个没动
  - **⚠️ 有两件事本次不修**：① 一个 session **中途换过模型**时，词元仍会全归到 session 行上的那一个模型（按模型聚合用的是 session 级的单值 —— 这是**既有**偏差，不是本次 bug 造成的，要修得让桶统计按 metric 的 labels 分组，是独立且大得多的改动）；② 遥测里根本没有 model 标签的 session **仍然是"未知"**（模型对它不可观测，不编造）
- **`ccl serve --backfill` 现在回填两项**（cwd 与 model），输出分别报告计数；help 文案同步改

### Tests
- **`internal/collector/launchctx_test.go`**：`TestStore_EmptyDoesNotOverwrite` 的断言**扩到 `model`** —— 这条契约测试原本只查 provider / endpoint / cwd，**唯独漏了 model**，测试在、缺了一列，正是这个洞能一直存在的原因；另加 `TestStore_LaterModelUpdatesModel`（后到的非空 model 能覆盖旧值 —— 模型会变）
- **变异测试验证新测试真的有效**：把 upsert 的 `model` 改回 `excluded.model`（旧写法）→ 新测试**变红**（"空 model 不应覆盖已知模型: model=\"\""）→ 还原后变绿
- **`internal/collector/model_test.go`（新增）**：模型名回填的契约 —— 只补空行 / 保留已知值 / **没有可观测模型的行保持空**（不编造）/ 幂等（跑两次第二次没有新增）/ 不改 schema / 库不存在时报错
- **`cmd/cc-launcher/backfill_model_test.go`（新增）**：`ccl serve --backfill` **两项都跑、都报告**（用临时 HOME 隔离，不碰真实的 `~/.cc-launcher/telemetry.db`）—— 回填逻辑在 collector 层有单测，但"命令有没有真的把两项都跑"只有从命令入口看得到

### OpenSpec
- **归档 `session-model-not-erased` change**（`openspec/changes/archive/2026-12-05-session-model-not-erased/`）：`telemetry-storage` spec **新增 2 条 requirement**（"the model observed in the metrics is persisted on the session row" —— 含"后续 batch 不抹掉已知模型名"；"session rows are repaired with the model observed in their metrics" —— 回填契约）；`daemon-lifecycle` spec **改写 1 条**（"ccl serve --backfill runs the historical cwd backfill" → **REMOVED + ADDED** 成 "runs the historical session backfill"，因为命令现在做两件事，旧标题不再描述它）

## [0.28.0] - 2026-12-05 — usage-custom-range-tooltip + usage-range-picker

### Features
- **日期区间合成一个框：框里直接显示当前生效的具体日期**（`2026/11/29 - 2026/12/05`），点开是**自写的双月日历弹层**（起止日都可选）
  - **为什么**：以前预设生效时两个日期框是**空的**、自定义生效时四个预设按钮**全是灰的** —— 用户永远看不到当前图表覆盖哪一段日期，想知道"我现在看的是哪 7 天"只能靠猜。现在框里始终写着具体日期
  - **框是唯一真源**：生效区间就是两个具体日期，预设由区间**反推**（`today-6~today ≡ 7d`、`today~today ≡ today`、`today-1~today-1 ≡ yesterday`、`today-29~today ≡ 30d`）→ 框里显示的日期、按钮的按下态、发出的请求参数三者永远一致；**手选出一个正好等于 7 天的区间，「7 天」按钮自然按下**
  - **命中预设时请求仍发语义 `window=7d`**（不带 `from`/`to`）—— 后端对四个预设与"同区间的 custom 窗口"**完全等价**（`since`/`until`/`kind` 三者全等，由 `internal/web/window_test.go` 钉死），这样 `/api/stats` 响应里的 `window` 字段保持有意义（那是对外契约，不能被前端顺手改成一坨 `custom`）
  - **弹层里选完必须点「确定」才生效**：「取消」/ Esc / 点外面**完全丢弃草稿**，区间与图表一个字都不动
  - **终点早于起点自动交换**（不报错）—— 点错顺序不是在表达"我要一个非法区间"
  - **越界日直接不可点**（保留期 90 天之外 / 未来的日子），底部标出「最早可选 YYYY-MM-DD」
  - **窄屏（<640px）弹层改单月**（双月并排每格不足 24px，触控目标过小）；区间框用 `<button>`，Tab 可达、Esc 关闭后焦点归还
- **用量页的时间窗口从"最近 N 天"扩成任意区间**：预设按钮 `24 小时` → **`今日`**（语义没变，仍是"今天 0 点到现在"，只是名字终于说真话）、新增 **`昨日`**（昨天 0 点到今天 0 点，24 个小时桶）、保留 `7 天` / `30 天`；**`90 天` 按钮删掉**，原位换成**自定义日期区间**（起止日都可选）
  - **为什么删 90 天**：数据只保留 90 天（`retentionDays`），"最近 90 天"等价于"整个保留期"—— 而自定义区间能表达它表达不了的东西（"上个月 vs 这个月"、"上周一到上周三"），以前只能改 db 导数据
  - **自定义区间受保留期约束**：区间含首尾两天 → `to` 最早 = 今天 - 89 天；越界 / 起止颠倒 / 终点在未来 / 格式非法 / 缺参一律 **400**（错误信息点明是哪一条）。前端也做一遍同样的校验（为即时提示），**后端校验才是契约边界**
  - **⚠️ 预设与区间不再互斥**（`usage-range-picker` change 改的）：以前是"选区间 → 预设全部取消按下态；点预设 → 两个日期框清空"，现在两者是**同一组日期的两种取法** —— 见上面「日期区间合成一个框」
- **柱状气泡排版对齐**：总词元**置顶并加粗**（它是这一桶的主数，读者就是为它悬停的）；**值为 0 的行整行不渲染**（四个分项 + 会话数都算）；数值列**右对齐**、名称列**左对齐成固定宽**
  - **为什么从 flex 改 grid**：flex 下每行是独立的流，没有色块的两行（总词元 / 会话数）数值会往左缩，与上面几行错开一截。grid 三列（色块 14px / 数值 1fr / 名称 5em）对所有行一致 → 数值的右边缘、名称的左边缘各成一条竖线
  - **整桶全 0 退化成一行「无用量」**：一行都不渲染的话气泡里只剩日期标题，看起来像坏了
  - **会话数与词元是两个独立的量**（词元按 `captured_at` 归桶、会话数按 `started_at` 归桶）—— 某桶有词元但会话数为 0 完全可能（跨天 session），那种情况隐藏这一行是对的

### Fix
- **小时骨架按日历小时推进**（夏令时日的桶会撞车）：回拨日（01:00 出现两次）用 `Add(time.Hour)` 这种**绝对时长**会依次产出两个 "01:00" —— key 撞车、数值重复一遍；前拨日（02:00 不存在）骨架只剩 23 个桶，而 web 的补齐逻辑见不足 24 个就补 —— 补出来的末桶与已有末桶撞名且恒为 0。改成**按日历小时推进**，且 key / label / iso 由**日历字段**拼（Go 对不存在的本地时刻会归一化成相邻时刻，用归一化后的值拼 key 会再撞一次）。两种夏令时日现在都稳定出 24 个 key 唯一的桶
  - **跨天 + hour 区间在导出层直接报错**（原先会静默产出 48 个桶 / 24 个唯一 key 的错数据）—— hour 的桶 key 只有钟点，跨天必然互相覆盖
- **点预设没掐掉区间的防抖计时器**：`rangeTimer` 声明在 `bind()` 闭包里，`applyWindow` 结构上就拿不到它。选完日期 350ms 内点预设 → 防抖回调照样触发，把刚切好的预设翻回 custom（`from`/`to` 已被清空）→ 图表是预设的数据，却没有任何预设处于按下态，还挂一条红色警告。`rangeTimer` 提到模块作用域、`applyWindow` 里 `clearTimeout`
  - ⚠️ **这条防抖后来整个删掉了**（`usage-range-picker` change 把区间改成"点确定才生效"，不再有 350ms 防抖）—— 记在这里是因为它确实是本版修过的真实缺陷

### Refactor
- **`internal/stats` 的窗口模型从"最近 N 天（至今）"扩成"任意区间 `[since, until)`"**：`Query` 新增 `Since` / `Until` / `BucketKind` 三个字段，**零值语义各自明确**（`Since` 零值 = 按 `Buckets` 推导；`Until` 零值 = **无上界**、不是 now；`BucketKind` 空 = 按旧规则推导）
  - **为什么 `Until` 零值是"无上界"而不是 now**：CLI 的 `ccl stats --day N` 必须逐字不变。现路径的 SQL 只有 `>=`，把零值解释成 now 等于给 CLI 悄悄加了个上界 —— `captured_at` 略晚于请求时刻的行（时钟漂移 / 未来时间戳）会被剔除，属于行为变化
  - **新增 `QueryBucketSummaryRange`**，旧 `QueryBucketSummary` **签名不变**、改成 `untilMs = 0` 的薄封装 —— `stats-query` spec 里有以它为名的场景，改导出签名 = 动契约
  - **`bucketSkeleton` 按区间生成**，末桶由 `until-1ms` 定位；日桶**逐日用 `AddDate` 推进**（不用 24h 除法 —— 本地时区跨夏令时首末午夜差 N×24h ± 1h，旧实现靠 `math.Round` 兜这个偏差，新路径从根上没有偏差）
  - **桶粒度不再由桶数反推**（`N == 1 → hour`）：今日 / 昨日 / 单日区间用小时桶，多日区间用日桶 —— "昨日"是 24 个小时桶但只有 1 个日历日，反推规则给不出正确答案
  - `CountSessionsInWindow` 同步尊重显式 `Since` / `Until`（签名不变）—— 自定义区间的"会话数"必须也带上界，否则区间外的 session 会被算进去，与明细行数对不上

### Tests
- **`internal/web/jstest/rangedate.test.mjs`（新增，23 条）**：日期区间的纯逻辑（无 DOM 依赖 → 直接进 node 单测）：四个预设解析成具体区间、区间反查预设（命中 / 不命中 / **昨天的"7 天"不是今天的"7 天"**）、日历日加减跨月跨年闰年、`2026-02-30` 这种不存在的日期被拒、保留期边界（最早可选 = 今天 - 89 天）、格式化（单日不重复日期）、月历网格（周一起头 / 行数按需不硬凑 6 周 / 本月格子首尾是 1 号与最后一天）
- **`internal/web/window_test.go`（新增）**：**预设窗口 ≡ 同区间 custom 窗口**（`since` / `until` / `kind` 三者全等，每个预设一行）—— 这是"命中预设就发语义 `window`"那条推理的**地基**：两边只改了一边的话，数据不错、也不报错，但框里显示的日期与图表覆盖的区间就对不上了；另加 custom 区间半开边界（`until` = 终点 + 1 天）与单日 → 小时桶
- **e2e（`internal/web/e2e/console.test.mjs`）新增 11 条**：区间框初始显示 7 天的具体日期 / 点预设立即生效并把具体日期填进框 / 单日区间只显示一个日期 / 弹层选起止 → **点确定才生效**（确定前零请求）/ 取消与 Esc 丢弃草稿（**零请求**、焦点归还区间框）/ 终点早于起点自动交换 / 手选命中 7 天 → 预设按下且请求 `window=7d`（不带 `from`/`to`）/ 保留期外与未来的日子 `disabled` / **框内区间 == 后端返回桶的首尾日期** / 最早可选日能正常取数（前后端保留期常量漂移会被这条逮住）/ 弹层开着时点预设 → 预设立即生效、草稿丢弃
  - **e2e 的结构顺手修了两处**：`goto` 挪进 `before()` —— 访问 token 是**一次性的**（第二次带 token 的 goto 会 401），而"页面已打开"是所有用例的前提（单跑一个用例时页面也得在控制台上，否则 `reload` 在 about:blank 上永远悬着）；每个新用例开头**重载页面** —— 生效区间是**页面级**状态，前一个用例切了窗口后一个用例看到的还是那个区间，不重载会写出**假的断言**（实测：前一个用例点了「今日」，下一个用例断言"初始显示 7 天"就红了，代码其实是对的）
  - **"遍历点一遍所有按钮"那条必须跳过 disabled 的按钮** —— 日历里越界的日子是 disabled 的，Playwright 点它会一直等到超时
- **`internal/stats/range_test.go`（新增）**：昨日出 24 个小时桶且**无今天的桶**；自定义区间出区间内日桶、**无区间外的桶**；单日区间出小时桶；区间外的活动不进 totals；**`Until` 零值时无上界**（一条未来时间戳的 metric 在 CLI 路径照样计入、显式 `Until=now` 时被排除 —— 这条是"别把零值悄悄解释成 now"的回归网）
  - **夏令时两条回归**（`America/New_York`）：回拨日 01:00 出现两次、前拨日 02:00 不存在 —— 小时骨架必须**按日历小时**推进且 key 由日历字段拼（Go 对不存在的本地时刻会归一化成相邻钟点，用归一化后的值拼 key 会撞出重复桶）；跨天 + hour 区间在导出层直接报错（hour 的桶 key 只有钟点，跨天必然互相覆盖）
  - **前端防抖竞态**（本版修过，随后随区间框改造**整个删除**）：选完日期 350ms 内点预设，不能被残留的区间防抖翻回 custom —— 这条防抖与它对应的 e2e 用例在 `usage-range-picker` change 里已随"点确定才生效"的交互一起删掉
- **`internal/web/server_test.go`**：`from` / `to` 的合法用例（区间正确、桶落在区间内、totals 不含区间外数据）+ 八种非法用例（缺参 / 格式非法 / 不存在的日期 / 起止颠倒 / 终点在未来 / 超出保留期）；`24h` 与 `today` 桶边界逐个相同；`90d` 仍合法；非 custom 窗口忽略 `from`/`to`；保留期边界（今天 - 89 天）合法
- **e2e（`internal/web/e2e/console.test.mjs`）新增 5 条 + 改 1 条**：气泡总词元在首行且加粗、零值行不出现、数值右边缘 / 名称左边缘对齐（`boundingBox` 差值 < 1px）；占比图气泡（共用 `showTip`）同样三列对齐；整桶全 0 退化成「无用量」；预设集合是今日/昨日/7 天/30 天且没有 90 天；选区间发 `window=custom&from&to`
  - **⚠️ 其中三处描述的是"两个原生日期框"时代的形态，已随 `usage-range-picker` change 改写**：日期框的 `min`/`max` 约束 → 改成**日历里越界日不可点**；"点预设清空日期" → 改成**点预设把具体日期填进区间框**；"区间不合法时不发请求并就地提示" → **整条删除**（现在越界日不可点、终点早于起点自动交换，产生不出非法区间）
  - **改的那条**是"悬停柱子给出全部明细"：零值行现在整行不渲染，断言从"六个名字全在"改成**按 API 数据推导期望行名后逐行比对**（合成种子的 `cache_creation` 恒为 0，正好是零值行不渲染的现成验证）

### Compatibility
- **用量页筛选行的两个原生日期输入框换成一个区间框按钮**（`#f-from` / `#f-to` → `#f-range`）—— 只影响页面自身的交互；**`/api/stats` 的参数、响应、错误码零改动**，CLI `ccl stats` 也不受影响
- **`GET /api/stats` 新增 `window=today` / `yesterday` / `custom`（+ `from` / `to`）**；`24h` 与 `90d` **继续合法**（`24h` 与 `today` 同窗口，`90d` 等价于整个保留期）—— `/api/stats` 是对外接口，已有局域网消费者可能还在用，保留的成本是零
- `from` / `to` 在非 `custom` 窗口下**一律忽略**（多带参数不 400）
- `ccl stats --day N` 的 CLI 语义**完全不变**（N 仍限 1..90，仍是"最近 N 天含今天"）

### OpenSpec
- **归档 `usage-custom-range-tooltip` change**（`openspec/changes/archive/2026-12-04-usage-custom-range-tooltip/`）：`web-usage-stats` spec **改写 3 条**（"the dashboard exposes a JSON stats endpoint" —— 新增 `window=today` / `yesterday` / `custom`（+ `from` / `to`）与保留期校验；"the dashboard supports window switching, filtering and refresh" —— 预设集合与自定义日期区间；"the dashboard page renders the usage overview" —— 气泡排版）；`time-buckets` spec **改写 2 条**（任意区间 `[since, until)` 的桶骨架与粒度）
  - **MODIFIED 写的是整条新版本**（不是改动那几行）—— 归档是整条替换，delta 里没提到的旧场景会被**静默吞掉**（2026-11-30 实测过）。归档后已 diff 主 spec：那三条 requirement 场景数 **15/10/11 → 24/13/17**（+18，原 36 个场景一个没丢）
- **归档 `usage-range-picker` change**（`openspec/changes/archive/2026-12-05-usage-range-picker/`）：`web-usage-stats` spec **改写 1 条**（"the dashboard supports window switching, filtering and refresh" —— 两个原生日期框换成**一个区间框**、预设与区间由互斥改成"同一组日期的两种取法"、点「确定」才生效、越界日不可点）
  - 归档后已 diff 主 spec：那条 requirement 场景数 **17 → 26**（+9），整个 spec **81 → 90**（差值精确吻合），**26 个场景逐条比对一条没被吞**
  - **design 里有 4 条是实现时才定的**（初稿没写，靠真浏览器才发现）：日历补白格**不可点**（双月并排时同一个日子会在两个网格里各出现一次）；"点外面=取消"必须在 **capture 阶段**判断（点格子后重建 DOM → click 冒泡到 document 时 `e.target` 已不在文档 → 弹层会自己关掉、刚点的日子白点）；弹层视图定位到区间两端里**较早**的那个月（否则终点可能在视野外）；e2e 每个用例开头**重载页面**（生效区间是页面级状态，不重载会写出假的断言）

## [0.27.0] - 2026-12-04 — drop-cost-rename-token + bucket-column-tokens + usage-trend-combo-exact-filter + web-url-multi-host + usage-filter-clear-and-no-auto-refresh

### Features
- **看板与 CLI 不再显示任何 cost**：用的都是第三方模型，Claude Code 按**官方定价**折算出来的 cost 根本对不上真实账单 —— 展示一个自己知道不准的数字，比不展示更误导（用户会拿它做决策）
  - **删到 API 层**：采集层**不动**（Claude Code 发来的 cost metric 照收照存，改采集要动存储热路径 + schema 迁移，收益接近零）；聚合层**不统计**（SQL 里的 `SUM(CASE WHEN name='claude_code.cost.usage')` 去掉）；API **不返回**（`cost_usd` / `cost_share` 字段消失）；前端与 CLI **不显示**
  - 看板删掉的：KPI 的「总 cost」卡 · 趋势图的 cost 折线与右轴 · tooltip 的 cost 行 · 趋势表格与明细表的 COST 列 · 占比图的 cost 与 cost 占比 · 图例的 cost 项
  - CLI 删掉的：`ccl stats` 五种分组的 COST_USD 列 · `--day N` 桶表的 COST_USD 列
  - **⚠️ 趋势图从"上下两个面板"（词元柱 + cost 折线各一块）变成"单轴堆叠柱"** —— 没有第二个量纲了，折线与右轴一起消失。这**不是倒退**：双 y 轴是图表的"第一大反模式"（两个刻度的相对位置是任意的，会暗示数据里没有的关联），中途试过把它压成"单面板双 y 轴"并专门写了右轴标注 + 墨色 + 表面 halo 三重缓解 —— **现在整个问题不存在了**，不用压，直接没有
- **中文界面的 "token" 改成"词元"**：看板 KPI（总词元 / 输入词元 / 输出词元）· 趋势图轴标题（词元）· tooltip（总词元 / 词元 / 词元占比）· 趋势表格表头（总词元）
  - **只改用户可见的中文文案** —— JSON 字段名（`input_tokens`）、Go 标识符、spec 英文一律不动
  - **⚠️ 仓库里 "token" 有四种含义，只有第一种改**：① LLM 词元计数（本次改的）② **访问 token**（`~/.cc-launcher/web-token`、`ccl web --rotate`、session cookie、URL 的 `?token=`）③ **额度单位与厂商 URL 路径**（`/v1/token_plan/remains`、`/api/usage/token/`、`aliyun-token` 模板名）④ **语法词法单元**（`highlight.js` 的 `tokenize()`、jsonc.js 的 "Unexpected token"）—— 后三种是**别的意思**，改了就是 bug
- **用量趋势图：悬停整根柱子 → 一次给出该桶的全部明细**（输入 / 输出 / 缓存写入 / 缓存读取 / 总词元 / 会话数）。以前是**每段各挂一个 tooltip** —— 悬停必须精确落到那一小段；而缓存读取常常占掉整根柱子的 95%（本机实测 507M / 522M），输入段被压成 2px 的缝，根本点不着。现在命中区是整根柱，指针不必精确
  - **⚠️ 中途试过把趋势图"合并成单面板"（词元柱 + cost 折线同轴）—— 最终没上**：cost 整个删掉之后就没有第二个量纲了，折线与右轴一起消失（见上一条）。**发布版里没有任何 cost 图形**，留下来的是"命中区改成整根柱 + 悬停一次给全"
  - **悬停反馈**：命中的柱子整根提亮（指针移上去图形要有反应）
- **三个筛选器改成精确匹配**（项目按**项目名** / cwd 的 basename，提供商与模型按**完整值**）：
  - **子串匹配的危害是本机实测出来的**：provider 有 `minimax` / `minimax-m3` / `minimax-m3.1-flash` / `minimax-m3-stliu14` / `minimax-me` 五个，输入 `minimax`（子串）→ **五个全中**（66 个 session）。用户以为自己选了一个，实际拿到的是一堆，"用量"数字对不上占比分解里的任何一条。项目同理：输入 `manage` 会同时命中 `community-management` 和 `system-manage`
  - **项目按 basename 而不是完整路径**：库里存的是完整路径（`/home/x/golang/cc-launcher`），界面上显示的是 basename（`cc-launcher`）—— 按完整路径等值匹配的话，用户输入界面上看到的值**永远匹配不上**。输入里带路径也没关系（取最后一段）
  - **大小写敏感**：SQLite 的 `LIKE` 对 ASCII **默认不区分大小写**（`CC-Launcher` 会命中 `cc-launcher`），新实现是纯字符串等值比较
  - `ccl stats --project/--model/--provider` **同步**（共用同一份过滤实现 —— 上次 stats-bucket-filter 刚把两条 SQL 统一，再分叉会前功尽弃）
- **`ccl web` 打印多条看板 URL，并支持 `--host` 指定域名**：
  - **自动发现的部分从 2 条变成最多 5 条**：以前只打"第一个非 loopback IPv4" + `127.0.0.1`。多网卡机器（有 + 无线 + VPN 隧道）上那个"第一个"取决于 `net.Interfaces()` 的接口索引顺序 —— 用户从另一块网卡所在网段访问时只能自己手拼 URL（token 还得从别处复制）。现在**每块真实网卡一条** + `127.0.0.1`，且 `127.0.0.1` **永远保留**（网卡再多也不会被挤掉 —— 它是"在这台机器上打开看板"唯一稳的入口）
  - **容器 / 虚拟网桥被跳过**：本机实测 7 个非 loopback IPv4 里**4 个是** `docker0` / `br-*` / `virbr0` —— 那些地址在别的机器上根本不通（`172.17.0.1` 是容器内部网关），打出来就是一条死链。判定靠**接口名**（Go 标准库拿不到路由表 —— `/proc/net/route` 是 Linux 专有，Windows 得走 `GetAdaptersAddresses` 手工算前缀 —— 跨平台只有接口名这一条便宜的判据）。**VPN / 隧道保留**（`wg*` / `tun*` / `tap*` / `utun*` / `tailscale*` / `zt*`）：它们的地址在对应的网络里是真的可达的，正是用户想访问看板的那条路
  - **新增 `--host`（可重复）**：走自建域名 / 反向代理时用它。**只收纯主机名或 IPv4**（不含端口 / scheme / 路径）—— 带 `https://` 或 `:8443` 的值**报错退出**（exit 1），不是静默纠正：静默纠正 = 用户以为自己连的是 HTTPS，实际是明文 HTTP。端口恒为 4318。追加的链接**不受 5 条上限限制**（那个上限是给"自动发现"的，`--host` 是用户点名要的），硬顶 20 条防手滑；与自动发现的地址重复时只打一条
  - **`--open` 打开 `--host` 的第一条**（没给 `--host` 才回退 `127.0.0.1`）—— 不是"自动发现的第一条"：那是有线 / 无线 / 隧道里按接口顺序的第一个，**用户当前未必连着它所在的网络**
  - **ccl 不做连通性检查**：`--host` 的域名能不能用（DNS 要解析到本机、4318 端口要可达）得自己保证 —— `ccl web` 的契约是"打印 URL"，不是"探活"
  - **安全面**：URL 里带 token，链接变多 = token 在终端历史 / 截图 / 工单里留痕变多；`--host` 指向公网域名 = token 暴露公网（拿到它等于能改本机 provider 明文凭证与 `CLAUDE.md`）。`--host` 是显式 opt-in，随时 `ccl web --rotate` 作废
- **用量页的三个筛选框能一键清空了**：输入框右侧有个 ×，只在框里有内容时出现；点一下清空输入、重置该条筛选、立刻重新取数（顺手掐掉还没触发的防抖，免得连打两次接口）
  - **为什么**：筛选是**精确匹配**（输入 `minimax` 只命中 `minimax` 那一项），打错一个字符就是"筛出 0 条"和"筛出想要的那条"的区别 —— 而原来没有清空入口，只能按住退格逐字删，很容易删漏
  - **顺手把三个框拉长了**：原来是 `width: 9.5em`（13px 字号下约 124px），放不下 `MiniMax-M3.1-Flash[1m]` 这种 22 字符的模型名。现在三个框**平分筛选行剩下的宽度**，宽屏吃得下，窄屏自然换行（不横向滚动）
- **「刷新」按钮现在带更新时间**：悬停「刷新」能看到「更新于 2026-12-03 14:32」。原来是常驻在筛选行末尾的一句「更新于 …」—— 那句话只在用户想确认"这数字是什么时候的"时才有意义，不该天天挂在眼前

### Fix
- **看板的 K/M 进位与后端对齐**：前端的 `fmtCompact` 原本**没有**后端 `humanizeTokens` 的 999500 阈值 —— 999,500~999,999 这段两边显示不一致（看板 `1000K` / CLI `1.00M`），K 到 1000 还不进位看着别扭。现在前端照抄后端规则（阈值 + 精度 + 边界写法全一致），23 个边界值实测**逐字相同**
- **用量趋势的柱子弹出提示改做进位处理**：分项值原来给的是**原始数字**（`145,643,278`），而同一个气泡里的「总词元」是 `151M` —— 两种写法并排看着别扭，原始数字还把气泡撑得很宽。现在分项一律走进位（`146M` / `340K` / `5.38M`）
- **用量页「会话明细」与上面那排占比图之间补上 16px 间距**：`.grid3` 里的三张卡被清掉了 `margin-bottom`（行内三张卡不该各自带间距），但**容器本身**没有下边距 → 后面那张卡直接贴上来。给 `.grid3` 补 `margin-bottom: 16px`（与 `.card` 一致）
- **`_` 当通配符的 bug**（老实现只转义了 `%`）：SQLite 的 `_` 匹配任意**单个**字符，项目名 `my_project` 会命中 `myXproject`、`my-project`。新实现**完全不用 LIKE**（路径末段用 `substr` 取最后 N 个字符做等值比较），两个毛病一起消失 —— 不用 `ESCAPE` 子句，也不用转义函数
- **`CountSessionsInWindow` 自己抄了一份过滤实现**（`internal/stats/count.go` 里另写了一遍 LIKE，没走共用的 `filterClause`）：抄的地方不同步改就会**静默对不上**（页面上"会话数"与明细行数不一致，而且**没有任何测试会红** —— 两边各自都有测试，各自都"对"，只是对得不一样）。现在改用共用的 `filterClause`，并补了断言守门
- **会话视图的状态栏提示有一半永远不显示**（`setStatus()` 找的是 `#sessions-status`，但页面上**根本没有这个 id** —— 从「会话」视图诞生的那天起就没给过，`if (!host) return;` 把这条路径悄悄吞了）：状态文案只能靠**下一次重新渲染**带出来，于是**不跟渲染的提示就丢了** —— 天数填 0（"天数必须 ≥ 1"）、没有超过 N 天的会话（"没有超过 N 天的会话"）这两条，用户点了**没反应、也没有任何解释**。补上 `id="sessions-status"`（一行），`setStatus` 的 DOM 更新路径才真正通

### Tests
- **新增 `TestAPIStats_NoCostFields`**：`/api/stats` 的顶层字段清单做**双向契约**（多一个少一个都红）+ 嵌套结构（totals / sessions / buckets / 三个 breakdown）里任何名字含 cost 的键都不许有 —— 之前"字段没了"**没有任何测试守着**，将来谁加回来都没人发现
  - **变异测试验证有效**：把 `cost_usd` 加回 API → 该测试必须红 ✓
- **smoke 测试**：桶表表头断言改成打在**表头行**上 —— `TOTAL` 既是列名也是汇总行的行标签，只看整段输出分不清是哪一个
- **`time-buckets` 里一条恒真的场景**：断言引用的是早已不存在的旧列名（`TOTAL_TOKENS`），条件永远成立 —— 列名改成 `TOKENS` 后才重新有意义
- **e2e**：趋势图断言改成单轴（右轴刻度数 = 0、轴标题只有「词元」、图例里没有 cost）；tooltip 断言去掉 cost 并加一条"不含 `$`"
- **新增 `internal/stats/exact_filter_test.go`**：provider / model / project 的精确语义；`_` / `%` 不再当通配符；粘一整条前缀不同的路径也命中（归一化只看末段）
- **`TestCountSessionsMatchesQueryStats`**：10 组过滤条件下，`CountSessionsInWindow` 与明细行数必须一致 —— 这是"两份过滤实现分叉"的守门人
- **`internal/stats/dimension_test.go`**：老测试断言的是子串语义（`--model deepseek` 命中 `deepseek-chat`），按新契约改成精确值，并补一条"前缀不再命中"的断言
- **e2e（`internal/web/e2e/console.test.mjs`）新增 3 条**：趋势图是**单轴堆叠柱**（左 3 刻度、轴标题只有「词元」、没有右轴、图例里没有 cost）；悬停柱子出该桶的**全部明细**（输入 / 输出 / 缓存写入 / 缓存读取 / 总词元 / 会话数）；provider 前缀不再命中别的 provider
- **`cmd/dbinspect seed`**：给 e2e 灌合成遥测（容器里只挂 Claude Code 会话记录、没有遥测 → 趋势图是空的，"悬停柱子出明细"这种 DOM 事件链根本无从验证 —— Go 侧单测验不到 DOM）
- **变异测试验证测试本身有效**：4 个变异（filterClause 退回子串 / count.go 换回自抄过滤 / projectKey 不归一 basename / 项目过滤退回 LIKE）全部被新测试抓住 —— 其中"projectKey 不归一"这一条**第一轮没抓住**：断言用的路径与库里存的完全相同，`=` 分支照样命中；换成"前缀不同的路径"后抓住了
- **新增 `cmd/cc-launcher/web_host_test.go`**：`isVirtualBridge` 表驱动（容器 / 虚拟网桥判 true，物理网卡与 VPN 隧道判 false）；`validateHost` 表驱动（只收主机名 / IPv4）；`dashboardURLs`（上限 5 条含 loopback / `--host` 不受上限 / 去重 / 顺序）；`hostList` 收集与 `validateHosts` 校验（格式 + 20 条上限）
- **端到端断言 `runWeb` 真的会调校验**：`TestRunWebRejectsBadHost` / `TestRunWebRejectsTooManyHosts` 断言报错退出且**不打印任何看板 URL** —— 纯单测只证明"校验函数本身对"，不证明"runWeb 调了它"
- **变异测试验证测试本身有效**：6 个变异（不过滤虚拟网桥 / 上限不截断 / 校验放水 / 不去重 / `--host` 也被上限卡住 / `--open` 忽略 `--host`）全部被新测试抓住；还原后全绿
- **`cmd/cc-launcher/web_smoke_test.go`**：`ccl web --help` 的选项段断言补上 `--host`；`ccl __complete web ""` 的候选断言补上 `--host`
- **e2e 新增 2 条**（`internal/web/e2e/console.test.mjs`）：① 筛选框的清空按钮（输入后出现 → 点它 → 输入框变空、按钮消失、请求不再带该筛选参数）；② 用量页不再周期性刷新 —— 用 `page.addInitScript` 盯住 `setInterval`（前端现在**一个**定时器都不该注册），比干等 30 秒确定又快
- **e2e「所有按钮点一遍」改成只点可见按钮**：筛选框里的清空按钮在框为空时是 `hidden` 的，Playwright 点不可见元素会一直等到超时 → 用例会红。页面没坏，是"所有按钮都点得到"这个假设在新 UI 下不成立
- **Go 单测补了反向断言**（`internal/web/assets_test.go`）：`id="auto"` / `id="generated-at"` / 「自动刷新」字样都**不该**再出现在页面上（以前只有"该有的元素都在"的正向断言，删元素没人发现）
- **e2e 修掉一处时序竞态**（`会话视图：整项目删除（确认框要报 memory 文件数）` 会间歇性红）：用例**按下标**点左栏项目，而左栏是按 TotalSize 排序的 —— 前一条用例刚删掉 45MB 的巨型会话 → TotalSize 变 → 顺序翻转 → 点到的项目跟断言的那个不是同一个（实测：期望 24 个 memory 文件，点到的却是另一个项目的 5 个）。现在改成**按项目 ID 定位**（按钮上的 `data-project-id`，与顺序无关），删除后**等前端与服务端同步**（左栏「全部」的会话数对上服务端的）而不是固定等 1200ms（挪 45MB 进回收站的耗时随机器和数据量变）

### Docs
- **`README.md`**：用量看板一节去掉 cost 描述、token → 词元；桶表列清单改成 `… | TOTAL` 并写明为什么没有 COST_USD 列；隐私默认一节写明"cost 仍入库，只是不展示"
- **`docs/web-console.md`**：用量视图说明改成"词元统计（不含 cost）"
- **`README.md`**：用量看板一节补上"最多 5 个地址 + `--host`"与新的趋势图形态；`ccl stats` 三个筛选 flag 的示例从子串改成精确
  - 顺带修上一版（`web-url-multi-host`）漏掉的一处：README 里还写着"`ccl web` 会打印两个地址" —— 那次只改了 `docs/web-console.md` 与 CHANGELOG，**漏了 README**
- **`docs/web-console.md`**：新增「访问地址：`ccl web` 打印哪些 URL」一节 —— 自动发现的 5 条上限、虚拟网桥过滤规则、VPN 保留、`--host` 的语义与边界；安全一节补「URL 越多 = token 留痕越多」
- **`README.md`**：用量看板一节去掉「30s 自动刷新」，改成「手动刷新（悬停「刷新」按钮能看到数据更新时间；页面不做定时轮询）」+ 筛选框带一键清空

### Compatibility
- **JSON 契约 breaking**：`ccl stats --json` 与 `GET /api/stats` 的输出**不再有** `cost_usd`（`projects` / `providers` / `models` 也不再 `cost_share`）。消费方需同步
- **CLI 桶表列名 `TOTAL_TOKENS` → `TOKENS`** —— 汇总**行**的标签仍是 `TOTAL`（那是"所有行的合计"，与列名是两回事）。列名不用 `TOTAL` 是因为它会和汇总行的标签撞名：同一个词在同一张表里指两个东西，读表的人要靠位置消歧，测试也只能把断言打在表头行上
- 看板少一张 KPI 卡、趋势图少一条折线与一根右轴、两张表各少一列
- **筛选从子串匹配改成精确匹配 = 语义收窄**：原来能匹配的更少了。依赖旧行为的脚本（拿 `--provider minimax` 当前缀用）会拿到更少的结果 —— 这是有意的（原来那种"输入一个前缀拿到 5 个 provider"的行为不是用户想要的）
- 趋势图由上下双面板（词元柱 + cost 折线各一块）变为单轴堆叠柱 —— 中途试过"单面板双轴"（**双 y 轴是图表的"第一大反模式"**：两个刻度的相对位置是任意的，会暗示数据里没有的关联），但 cost 整个删掉后就没有第二个量纲了，折线与右轴一起消失（见 Features 第一条）
- **看板不再每 30 秒自动刷新**：筛选行末尾的「自动刷新 30s」开关下线了。数据只在**三种**时刻重新取数 —— 切回用量视图、点「刷新」、改筛选条件或切时间窗口
  - **为什么**：数据源是本地 session 文件，30 秒轮询回来的绝大多数结果和上一次一模一样 —— 纯浪费；而且留一个"看不见也关不掉"的后台轮询是最坏的一种（用户想停都停不了）
  - **代价**：控制台一直开着不动的话，数字会停在你打开它那一刻（切走再切回用量视图会重载）。更新时间藏进「刷新」按钮的 title 作为折中 —— 悬停可见，不占版面

### OpenSpec
- **归档 `drop-cost-rename-token` change**（`openspec/changes/archive/2026-12-03-drop-cost-rename-token/`）：`web-usage-stats` spec **改写 2 条**（"the dashboard exposes a JSON stats endpoint" —— 响应里不再有任何 cost 字段；"the dashboard page renders the usage overview" —— 页面不再显示任何 cost）；`stats-query` spec **改写 1 条**（`ccl stats` 的表与 `--json` 都不再有 cost 列/字段）；`time-buckets` spec **改写 1 条**（桶表不再有 COST_USD 列）
- **归档 `bucket-column-tokens` change**（`openspec/changes/archive/2026-12-03-bucket-column-tokens/`）：`time-buckets` spec **改写 2 条**（"ccl stats --day N prints a time-bucket aggregate table" —— 汇总列名 `TOTAL_TOKENS` → `TOKENS`，与列头 `IN` / `OUT` / `CACHE_CRE` / `CACHE_READ` 同为词元计数；"ccl stats preserves base behavior when --day is not specified" —— 那条引用旧列名的恒真场景改成引用 `TOKENS`）
- **归档 `usage-filter-clear-and-no-auto-refresh` change**（`openspec/changes/archive/2026-12-03-usage-filter-clear-and-no-auto-refresh/`）：`web-usage-stats` spec **改写 1 条**（"the dashboard supports window switching, filtering and refresh" —— 去掉"自动刷新默认开启、30 秒间隔、可关闭"，改成"**不轮询** + 筛选框**可清空** + 筛选框**平分筛选行** + **刷新按钮携带更新时间**"）
  - **MODIFIED 写的是整条新版本**（不是改动那几行）—— 归档是整条替换，delta 里没提到的旧场景会被静默吞掉（2026-11-30 实测过）。归档后已 diff 主 spec：那条 requirement 场景数 **8 → 11**（删 2 条自动刷新、增 5 条），**一条没被吞**，归档 delta 与主 spec 逐字一致
- **归档 `usage-trend-combo-exact-filter` change**（`openspec/changes/archive/2026-12-03-usage-trend-combo-exact-filter/`）：`web-usage-stats` spec **改写 2 条**（"the dashboard exposes a JSON stats endpoint" —— 三个筛选参数改精确；"the dashboard page renders the usage overview" —— 趋势图合并成单面板双轴 + 悬停一次给全）、`stats-query` spec **改写 3 条**（`--project` / `--model` / `--provider` 三个子串语义改精确）、`time-buckets` spec **改写 1 条**（"同样的子串语义"→"同样的精确语义"，并补一条"桶表与基础查询选中同一批 session"）
  - **⚠️ 其中"合并成单面板双轴"后来被 `drop-cost-rename-token` 推翻**：cost 整个删掉之后折线与右轴都没了 —— **发布版是单轴堆叠柱**，发布说明里凡是提到 cost 折线的地方都按这个口径写
  - **写 delta 时用脚本逐段比对主 spec**：抓到 3 处问题 —— 一处场景措辞被手滑改掉（"OS version" 写成 "host identifier"）、一处场景标题被改名、一处场景（`--provider and --project are combinable`）**整个丢掉**。MODIFIED 是整条替换，不比对就会静默吞掉
- **归档 `web-url-multi-host` change**（`openspec/changes/archive/2026-12-03-web-url-multi-host/`）：`web-usage-stats` spec **改写 1 条**（"ccl web is the entry point to the dashboard" —— 链接条数上限、虚拟网卡过滤、`--host` 追加与校验、`--open` 目标）；`cli-help` spec **改写 1 条**（web 的 flag 清单补上 `--host`）；`cli-shell-completion` spec **改写 1 条**（web 的 flag 清单补上 `--host`，"flag 清单自动同步"那条补上 `fs.Var(...)` 这一种注册方式）
- **顺带修正一处 spec 漂移**：`web-usage-stats` 里 `ccl web --backfill` 的 bullet 与场景早在 `web-backfill-to-serve` 就挪到 `ccl serve --backfill` 了，但那次只改了 `cli-help` / `daemon-lifecycle` / `cli-shell-completion` 三个 spec，**漏了 `web-usage-stats`** —— 实际 `ccl web --backfill` 现在报 unknown flag。这次因 MODIFIED 必须写完整新版本，把这两条移除：backfill 的完整契约（unbounded / 幂等 / 计数上报 / 与其它 serve 动作互斥）本来就由 `daemon-lifecycle` 覆盖

## [0.26.1] - 2026-12-03 — quota-credential-visibility + stats-bucket-filter

### Fixes
- **缺凭证的 provider 不再被当成"有额度接口"**：火山方舟的额度接口只认 Access Key 签名，而 provider 的 `quota` 块里没配 AK/SK 时，ccl 仍会按 base_url 认出方舟 adapter → **每轮都去查一次、每次都失败**，界面上却只说"还没有额度记录"（web 说 `has_quota: true` + `found: false`），三个界面没有一个说清原因。现在：adapter 声明自己需要的额外凭证，解析阶段就判定拿不拿得到 —— 拿不到时按**没有额度接口**处理（不参与刷新、不占厂商配额），`ccl quota` 退出码 2 并**点名缺哪一项**（"缺 access key、secret key：请加上 quota 块并填入对应的凭证"），web 控制台多一个 `no_quota_reason` 字段说清该配什么
  - **判据是"adapter 必需的凭证拿不拿得到"，不是"有没有 quota 块"**：MiniMax / DeepSeek / New API 没有 quota 块也有额度（它们只需推理 key），一刀切会把它们的额度抹掉
  - **"没有 quota 块"时环境变量兜底不生效**（`Config.Credentials()` 在没有配置对象时直接返回空，根本不去读环境变量）—— 进程环境里带的是**某一个账号**的凭证，而 provider 可能属于**另一个账号**（比如别人分享给你的推理 key），拿它去查会把**自己账号的额度**显示成那个 provider 的。宁可明确失败，不静默串数据
  - **补上凭证后自动恢复**：数据文件里的旧条目不删（既有契约"刷新失败者的条目 MUST 保留"），下一次刷新就回来了
- **daemon 的日志改由 daemon 自己写进状态目录**（`~/.cc-launcher/serve.log`）：自动拉起的 daemon 早就把 stdout 接到了 serve.log，但**手动启动**的（`ccl serve` / nohup / systemd）走启动方自己的重定向 —— 日志落在哪全看启动方。本机实测：手动起的 daemon 把日志写到了 `/tmp/ccl-daemon.log`，而 `/tmp` 里的东西迟早被清 → "出问题想看日志"时已经没了。`daemon-lifecycle` 里"ccl serve records its log to a local file"这条**既有 requirement** 早就要求日志写在状态目录，现在实现补上了（**stdout/stderr 不动** —— systemd 的 journal 照样收得到）
- **用量趋势（时间桶）跟随搜索条件了**：web 控制台的「用量趋势」与 `ccl stats --day N` 的桶表**只按时间过滤** —— 表格按 provider / project / model 筛了，趋势图还是全量，看起来像"筛选没生效"。根因：统计查询有**两条独立的 SQL 路径**（明细走 `buildSessionStatsSQL`，桶走 `QueryBucketSummary`），后者压根没有过滤参数 —— `QueryStats` 调用时把整个 `q` 丢掉了，只传了 dbPath / kind / sinceMs / clock
  - **过滤条件抽成一份共用实现**（`Filter` 类型 + `filterClause`）：明细与桶走**同一个函数**产出 SQL 片段 —— 两条 SQL 各写一遍过滤条件，早晚分叉（这次分叉就是这么来的）
  - **口径实测对齐**：同一过滤下"桶的 token 合计 == 明细的 totals"逐位相同（本机实测 `provider=minimax` → 12317210；`project=community-management` → 451200）
  - **spec 其实早就要求了**（web-usage-stats："for the requested window **and filters**"），但三个过滤场景**只断言了 `sessions` 与 `totals`，没断言 `buckets`** —— 与会话接口那次漏账同一种病：断言只查"该有的有"，漏查"该跟着变的有"。这次把 `buckets` 补进断言，让它不再靠人记
  - **已知遗留**（不在本次范围）：桶的 sessions 数按会话开始时刻归集、明细按消费时刻 → **跨窗口边界的长会话**会让两者差 1（本机实测 11 vs 10），token / cost 不受影响

### Features
- **额度刷新失败的原因现在能被看到**（原来只在 daemon 日志里，而日志会被清、也可能根本找不到 → 用户只看到"额度没更新"，不知道是限流、厂商报错还是认证失败）：失败原因写进数据文件的条目（`last_error` / `last_error_at`），`ccl quota --json`、daemon 只读端点与 web 控制台都能拿到
  - **从没成功过的 provider 也会补建条目**：厂商一直报错的 provider 原先连条目都没有 → 失败原因无处可落，界面上仍然只剩一句"没数据"。补建的条目**只有原因、没有额度数据**（`fetched_at` 为 0、维度为空），不会被当成"采到过额度"
  - **失败时旧数据保留**（既有契约），下一次成功刷新**清掉**原因
  - **写入前剔除密钥材料并截断到 500 字符**：厂商的报错可能把请求内容回显出来
  - **"没有额度记录"的退出码契约不变**（仍是 1），但消息里带上原因 —— 改退出码会破坏消费方的分流

### Tests
- **新增 `internal/quota/credential_test.go`**：只有方舟声明额外凭证；凭证项里**不含密钥材料**（只有名称与"去哪配"）；缺 AK / 只配一半 → 判定为没有额度接口且**不发请求、不进池**；MiniMax / DeepSeek **没有 quota 块**依然有额度；**没有 quota 块**时环境变量**不生效**（防静默串数据）；配了 quota 块时环境变量能兜底
- **新增 `internal/quota/failure_test.go`**：失败原因落盘 / 旧数据保留 / 成功即清空；失败原因**不含密钥材料**、**压成一行**、**截断到 500 字符**；对外文档的**字段名清单是双向契约**（多一个少一个都红 —— 会话接口那次就是因为单向"包含"断言，实现多报了一个字段而没人发现）
- **新增 `cmd/cc-launcher/serve_log_test.go`**：daemon 的日志写在状态目录、**追加**（重启不抹掉上一轮）、**0600 仅用户可读**、**超限截断**
- **新增命令层与 web 层用例**：缺凭证 → 退出码 2 且**点名缺哪一项**；失败原因随文档给出 / 随"没有记录"的消息给出；web 响应的字段名双向契约 + `no_quota_reason`
- **新增 `internal/stats/bucket_filter_test.go`**：桶跟随 provider / project / model 三个筛选各自成立；组合过滤下"**桶的 token 合计 == 明细路径的桶合计**"（两条 SQL 各写一遍过滤条件就会分叉，这是守门人）
- **`internal/web/server_test.go`**：`TestAPI_ProviderFilter` 补上"桶的 token 合计 == 明细行和"（原来只断言 sessions 与 totals —— **桶从来没进过断言**）；新增 `TestAPI_BucketsFollowEveryFilter`（三个筛选都要跟随到桶）
- **变异测试验证新测试本身有效**：把 `filterClause` 改成返回空（模拟原始 bug）→ 4 个新测试**全红**；还原后全绿 —— 不是"跑通了"就算数

### Docs
- **`docs/provider-quota.md`**：补「**用环境变量兜底时 `quota` 块必须留着**」（整个块删掉 → 环境变量兜底**不生效**）与「缺凭证时按没有额度接口处理」；新增**带注释的完整方舟配置示例**（可直接照抄：申请步骤、为什么要子账号、额度是账号级的都写在注释里）

### OpenSpec
- **归档 `quota-credential-visibility` change**（`openspec/changes/archive/2026-12-03-quota-credential-visibility/`）：`provider-quota` spec **新建 1 条 + 改写 3 条**（新增「**拿不到必需凭证的 provider 按没有额度接口处理**」；改写方舟鉴权那条的"缺 access key"场景、存储那条（条目记失败原因）、命令那条（输出与消息带原因））；`quota-read-endpoint` spec **改写 1 条**（端点文档与命令同源同构，都带失败原因）
- **归档 `stats-bucket-filter` change**（`openspec/changes/archive/2026-12-03-stats-bucket-filter/`）：`web-usage-stats` spec **改写 1 条**（三个过滤场景各加一句"every entry in `buckets` reflects only those …"，并新增"桶的 token 合计 == 明细行和"那条场景 —— **把当初漏掉的 `buckets` 补进契约**）；`time-buckets` spec **改写 1 条**（补上 `--day N` 与 `--provider` / `--project` / `--model` 同用时桶表按同一筛选过滤的语义与场景）

## [0.26.0] - 2026-12-03 — web-session-console + sessions-prune-dry-run + session-start-time-spec

### Features
- **网页控制台新增第四个视图「会话」**：列出 Claude Code 的历史会话（id / 标题 / 所属项目 / 体积 / 最后修改时间），支持三种删除粒度 —— 勾选单个会话、整项目目录、按时间阈值批量
  - **为什么要有**：历史会话**只涨不减**（本机实测 2026-11-27 已涨到 206 MB，单个最大 44.9 MB）。Claude Code 官方只给 `claude purge <path>`（整项目一刀切，连 `~/.claude.json` 条目和 file history 一起删）与 `claude rm <id>`（只管 `--bg` 启动的后台会话）——**普通历史会话既列不出来，也没法挑着删**
  - **新增 `internal/sessionindex`**：扫描会话目录产出索引，**字段级白名单** —— 只读顶层 `cwd` 与 `ai-title` 记录的 `aiTitle`；`message` / `lastPrompt` / `cost-state` **一律不解码**（会话内容绝不进内存）
  - **新增 `internal/jsonlscan`**：token 流原语（`SkipValue` / `ScanObject`），**惰性回调式、永不返回 `RawMessage`** —— 一旦有了"把原始字节交给你"这个出口，调用方迟早会把 `message` 整个读进内存
  - **流式逐行扫描 + 行级预筛**：只有可能携带白名单字段的行才做 JSON 解析；`ai-title` 命中即停（实测其字节偏移中位 192 KB、最大 5 MB，**读文件头部拿不到标题**）；**砍掉 `cost-state`**（在文件末尾，读它要扫完 159 MB，而需求只要了标题）
  - **索引缓存 30s**：`?refresh=1` 强制重扫；失效条件包含**项目子目录**的 mtime 变化 —— 只看顶层目录捕捉不到"已有项目里新增会话"（顶层 mtime 不变）
  - **项目 cwd 取众数**：一个项目目录可能有多个 cwd（目录名编码歧义的直接后果）→ 显示出现次数最多的那个，并标注"N 个路径"
  - **新增 `internal/trash` 回收站**：删除**先把内容搬进** `~/.cc-launcher/trash/`（**移动不是复制** —— 用户要解决的就是磁盘占用，复制会让占用翻倍），条目可恢复；serve 启动即清一次、之后每 24h 清一次；保留期默认 7 天（`CCL_TRASH_RETENTION_DAYS` 可配）
  - **删除的两种粒度都有兜底**：附属目录（子 agent 转录 + 大 tool 输出）**先搬**，它失败就整体放弃、会话原封不动；跨文件系统（`EXDEV`）回退到"复制 → flush → rename → 最后删原件"，搬被打断时**原件还在**
  - **路径泄露防护**：项目目录名是**编码后的绝对路径**（`-home-user-workspace-proj`，**含用户名**），比脱敏后的 cwd 泄露更多 → **一个字节都不进响应**，改用**不透明项目 ID**（目录名的 sha256 前 8 位：稳定、不可推、可反查）；删除路由参数也是项目 ID，**客户端永远不提供路径**；工作目录一律脱敏成 `~/...`
  - **回收站条目不报原路径**：原路径即使脱敏掉 home 前缀，**编码后的项目目录名还在里面**（照样泄露用户名）→ 响应里报脱敏后的**工作目录**，原路径只留在 `meta.json` 里（恢复要用）

- **会话列表新增「开始时间」列**（在「最后修改」之前）：取会话**第一条带 timestamp 的记录**的时间（实测在第 5 条记录 —— 前几条是 `last-prompt` / `mode` / `permission-mode` 这类**没有时间戳**的元信息记录）。为此把 `timestamp` 加进索引的**字段白名单**（只取第一条，找到就停 —— 否则每条带时间戳的记录都要解析，慢一个数量级）
- **回收站表与会话表的列严格对齐**：两张表原先各排各的（列宽由内容决定、回收站表还在卡片里多 15px 内边距）→ 同名列对不齐。改成**固定列布局 + 同一套列宽 class**（`.session-table .w-*`），id 列自适应吃掉剩余空间；回收站表补一个与勾选列同宽的空列
- **回收站列表补上标题列**（会话标题原先压根没记进回收站条目）
- **回收站列表补上 id、开始时间、最后修改三列**：回收站条目原先只报"内容 / 工作目录 / 体积 / 删除时间"—— 恢复前看不出是哪个会话、也不知道它什么时候开始、最后动过是什么时候。现在条目自带这些（会话 id 或项目 ID、内容的开始时间、内容的最后修改时间）
- **时间显示改为「1 小时内给相对时间，超过 1 小时给具体日期时间」**（`2026-11-27 16:06`）：再往前的相对时间（"3 天前"）不如具体日期好核对。会话列表的「最后修改」与回收站的「删除时间」都用这条规则
- **回收站按项目过滤**：选中某个项目时，它的回收站就显示在那个项目的会话列表下面 —— 删了会话当场就能看到、能恢复，不用翻全局。项目视图只显示该项目的条目（「全部」视图仍是全局的），工具栏的「回收站（N）」计数也跟着按项目算

### Fixes
- **两张表（会话表 / 回收站表）的「项目」列**：① 整项目删除的条目，标题是一句没信息量的「（整项目）」→ 改成「—」，路径归「项目」列；② 「项目」列的截断方式与**左栏项目列表**对齐（路径太长时**从开头省**、保留最有辨识度的项目名，完整路径进 hover 提示）—— 之前回收站那列用的是 CSS 的 `text-overflow`，**从尾巴截**，恰好把项目名截掉；③ 「项目」列**只在「全部」视图下有**，且**排在最前**（左栏是项目列表，项目在第一）；选中某个项目时**两张表都**去掉这一列 —— 条目都来自那一个项目，而标题行已经写着它的路径了，纯重复。两张表共用**同一条列规则**（`baseCols`），观感统一靠同一条规则保证
- **会话视图的刷新按钮直接压在表头上**：`.toolbar` 的 margin-bottom **漏了**（缺省 0），而它上方的间距有 32px —— 工具栏孤零零悬在表格头上，上下完全不对称。更根子上：**各处间距是几个 margin 相加凑出来的**（标题→工具栏 = page-head 22 + toolbar 10 = 32；表格→汇总条 = card 16 + sel-bar 12 = 28），**相加的数改一处就变另一处**，永远统一不了。改成用 flex `gap` 统一控制（16px）、子块自己的 margin 清零（否则跟 gap 相加）、只给标题行留额外空间 → **32 / 16 / 16 / 16**。另外**空的状态行也会白吃一个 gap**（它是 flex item，高度 0 但仍占位）→ 汇总条到回收站的间距在 16 / 32 之间随机跳，用 `:empty` 让它彻底不参与布局。补了一条 e2e 断言钉住「工具栏与表格不能贴着」
- **阈值删除（`POST /api/sessions/prune`）有两个洞**：① **`days` 没有上限，换算成时间界限时还会运行期溢出** —— `body.Days` 是变量，编译期不拦，`days=100000` 时界限落到 1753 年，于是**一个 POST 抹掉磁盘上全部历史会话**（走 API 路径连预览都没有）；② **前端的「预览」是另一套计算** —— 它拿浏览器里的缓存索引 filter 一遍，而 POST 的 body 只有天数、服务端自己重扫自己决定删哪些，确认框里那个数字对服务端行为**零约束力**（错位窗口 = 用户在确认框上停留的时间，期间有会话增删改，服务端就可能删掉预览里没有的）。现在：`days` 收进 `1..3650`（越界 400、什么都不删），并新增 **`dry_run` 预演** —— 服务端用**同一套计算**报出「会删哪些、涉及哪些项目、多大体积」，前端改成先预演再确认，确认框的数字来自服务端，不再自己算一遍
- **会话接口的字段名清单与实现脱节**：主 spec 写着「MUST report … its start time」，字段名清单里却**没有 `start_time`** —— 实现和前端都报了，唯独 spec 没记（`start_time` 是实现阶段后加的，design 与 tasks 都没记这项决策）。根因是**三道防线同时失灵**：spec 是人读的、测试抄的是 spec、而断言**只查「该有的有」**（实现多报一个字段照样绿）。现在：① spec 字段清单补上 `start_time`，并写清它的来源（**第一条带 timestamp 的记录**）/ 格式（RFC 3339）/ 空值（**空串，字段不省略**）；② requirement 里加上「响应不得携带清单以外的字段」，把清单从**描述**升级成**约束**；③ `TestAPISessions_FieldNames` 从单向包含改成**键集恰好相等** —— 多一个少一个都红（已用变异测试验证：字段改名 / 多报一个字段 / 改成 `omitempty` 三种破坏都能被抓住；其中「多报一个字段」旧断言**根本抓不到**）
- **回收站恢复后，会话的「最后修改」时间被改成了恢复时刻**：跨文件系统恢复走的是**复制**路径，复制出来的是**新文件** → 它的 mtime 是复制时刻 → 一个三个月前的会话恢复后变成"刚刚"。复制时**保留原文件的 mtime**（目录的也要，内容拷完后还原）
- **点过「回收站」之后，每个项目的会话列表下面都挂着一句「这个项目没有可恢复的条目」**：面板的显示条件里带了个"用户点过回收站"的开关，而这个开关**一旦打开就永远是开的** → 之后每切一个项目都挂一句。改成**当前范围没有条目就不渲染面板**（不占地方、不挂提示），空的时候只在状态行说一句话；**切换筛选时清掉状态行**（上下文变了，上一句提示已经不适用）
- **会话视图切到某个项目后，标题行还显示全局的会话数**：看着像"筛选没生效"。标题行现在跟着左栏的筛选走 —— 选中项目时显示**项目路径 + 该项目的会话数与体积**
- **左栏的项目路径按写死的字符数截断**：侧栏从 232px 拉到 348px 之后，24 字符的预算**过于保守**（明明放得下还在省，307px 能放 ~39 个字符）→ 改成**按实际可用像素宽度裁**（canvas 量文本宽度，从头部省、保留尾部几段）
- **左栏的项目路径太长时从**尾巴**截**：CSS 的 `text-overflow: ellipsis` 只能截尾巴，而**最后一个路径节点（项目名）才是用户唯一认得出来的东西** → 改成从**开头**省（`.../community-management`），完整路径留在悬停提示里
- **网页静态资源的版本号只按 `app.js` 的字节长度算**：只改其它资源（`usage.js` / `providers.js` / `claude.js` / `jsonc.js` / 新的 `sessions.js`）时版本号不变 → 浏览器从缓存拿旧文件 → **"改了没生效"**。改成**对全部 embed 资源算内容哈希**（sha256 前 8 位，文件名也进哈希 → 新增/删除资源同样 bump 版本）
- **Claude 视图保存空的 `settings.json` 会拿到 400**：前端编辑器的 `validate()` 对**空内容**直接放行（那是对 markdown 的照顾 —— `CLAUDE.md` 可以是空的），于是把空 `settings.json` 发了出去 → 后端 `json.Unmarshal("")` 失败 → 400，页面上只显示一句没头没脑的"保存失败"。改成：**JSON 模式下空内容就是错的**，前端当场拦下并说清原因
- **回收站列表的顺序不可靠**：条目**目录名里的时间戳**与 `meta.json` 的 `created_at` 是两次独立取时，跨秒时会差一秒；而同秒创建的多个条目排序靠**目录名**（ReadDir 按名字排）→ "最新的在最前"失真（2026-11-30 实测：删除与阈值删落在同一秒，列表把**最早**的那条排到了最前 → 前端按位置恢复时恢复了错的那一条）。改成：**取一次时间两处用**，排序键用**目录 mtime**（纳秒精度，文件系统的权威说法）
- **回收站的「恢复」在跨文件系统时失败**：回收站目录与会话目录**不一定在同一个盘上**（实测：会话目录是容器里的 bind mount → 另一个设备）→ 直接 `os.Rename` 报 `invalid cross-device link` → 恢复直接报错。改成走与"搬进回收站"同一条回退路径（复制 → flush → rename → 最后删回收站里的那份）。搬进回收站那侧本来就有这个处理，**只有恢复这侧漏了**

### Refactor
- **`internal/sessiondir` 的私有 `skipValue` / `decodeObjectCwd` 换成 `internal/jsonlscan` 调用**：**行为不变**（`session-cwd-enrichment` spec 的约束继续成立，既有单测全绿），消除重复的 token 流实现；两个包的注释互相指认「记录类型黑名单只适用于 sessionindex，resolver 仍按原样读 cwd」（真实数据里第一条带 cwd 的记录 100% 是 `attachment`，把黑名单推广过去会让 cwd 永远取不到）

### Tests
- **新增 `internal/jsonlscan/jsonlscan_test.go`**：跳过嵌套对象/数组/标量、遍历顶层对象取字段、**类型不匹配只丢那一个字段**（不中断同对象里其它字段）、以及**护栏用例**（`user` / `assistant` 记录里的 `message` 内容不出现在任何解析结果里）
- **新增 `internal/sessionindex/sessionindex_test.go`**：`attachment` 记录里的 cwd 能取到（按记录类型过滤会让 cwd 永远取不到）、`aiTitle` **只**从 `ai-title` 记录取（记录类型黑名单）、坏行只跳过自己不丢已取字段、空项目目录也产出条目、cwd 众数与不同路径数、缓存命中/强制重扫/**项目子目录 mtime 变化触发失效**
- **新增 `internal/trash/trash_test.go`**：移动/列出/恢复/清理、跨文件系统回退（用**可注入的 rename** 模拟 `EXDEV`，不真造两个文件系统）、**没有 meta.json 的条目不可恢复**、**原路径在会话目录外 → 拒绝恢复并记日志**、原路径被占用 → 明确报冲突且不写任何东西、权限（回收站目录 0700 / `meta.json` 0600 / payload 内文件保留原权限）
- **新增 `internal/web/sessions_test.go`**：路径穿越 → 404 且不碰文件系统、非法形态的项目 ID → 404、正常删除 → 200 + 文件已进回收站、CSRF 闸（跨源 → 403、非 JSON content-type → 415）、删除失败时索引不变、**全链路**（列 → 删 → 回收站 → 恢复 → 又有了）、**项目 ID 稳定性**（两次请求一致；新增/删除项目后其余项目的 ID 不变）
- **新增脱敏护栏测试**：`GET /api/sessions` 的响应里**不含任何项目目录名**；`GET /api/sessions/trash` 的响应里**不含绝对路径、不含项目目录名、不含用户名**（这条是实现时发现的真实漏洞的回归防线）
- **新增 `internal/web/assetversion_test.go`**：用 `fstest.MapFS` 断言**任一**前端资源内容变化 → 版本号随之变化（embed 的资源运行时不可变，改不了真文件）
- **新增 `internal/trash` 的列表顺序回归测试**：把时钟**钉死**（所有条目 `created_at` 同秒），断言列表仍是"最新的在最前"——同秒创建的条目靠 `created_at` 分不开先后，这条用例专治那个坑（已用变异测试验证：改回旧排序即红）
- **新增 `internal/web/jstest/sessions.test.mjs`**：只测**格式化**（体积 → "44.9 MB"、mtime → "2月前"）—— 与既有 `jstest/quotaformat.test.mjs` 同套路（node 加载 assets 里的真实 JS，vm 沙箱）
- **前端 JS 语法检查从只查 `app.js` 扩到全部 embed 资源**：任何一个资源有语法错误时页面会**静默空白**，没有单元测试能发现这种故障
- **新增 `bin/verify-sessions-docker.sh`**：会话视图的**销毁性**验收（全链路 42 条断言）**在 Docker 容器里跑** —— 合成会话数据 + 真 daemon（`alpine` + 静态 binary）关进容器，宿主只通过 HTTP 驱动它、断言核对容器内的文件状态。覆盖列表/脱敏/删除/阈值删/整项目删/恢复/清空/权限/路径白名单。**为什么必须隔离**：`~/.claude/projects/` 下的会话转录是**不可再生**的历史数据（无云端副本、无快照），拿真实数据跑删除类验收 = 拿用户资产做实验（2026-11-30 就出过事故，误删 34 个真实会话）
- **新增 `internal/web/e2e/console.test.mjs` + `bin/verify-console-e2e.sh`**：**浏览器**端到端测试（Playwright + node:test），14 条用例覆盖四个视图 —— 核心断言是「**点任何按钮都不许报错**」（console error / 未捕获异常 / 失败请求 / 4xx-5xx 一个都不许有），外加破坏性流程的结果断言（勾选删除 → 回收站计数变化、阈值删 → 按钮文案跟天数走、整项目删 → 确认框报出 memory 文件数、恢复 → 成功且 mtime 不变、清空 → 回收站为空、回收站按项目过滤、无可恢复条目时不挂空面板）。**在容器里跑**（合成数据），绝不碰真实会话
  - **为什么要有这一层**：Go 侧单测验 API，**验不到"点了按钮会不会报错"** —— 跨设备恢复那个 bug 就是 API 全绿、页面一点就炸
  - **缺依赖就跳过**（node / npm / chromium 任一没有 → 明确说明并退出 0），别让 CI 因为没浏览器就红
- **新增 `bin/demo-sessions-docker.sh`**：起一个**常驻**的演示控制台（容器内，合成数据）供人上手体验 —— 9 个项目 / 63 个会话 / 46 MB，体积 1 KB~44 MB、mtime 跨 88 天、含「多 cwd 项目」「空项目」「home 外的路径」三种边界形态。停止：`bin/demo-sessions-docker.sh --stop`
  - 合成数据的时间戳**与文件的 mtime 自洽**（会话从 start 开始、最后活动落在 mtime）—— 否则页面上会出现「开始时间晚于最后修改」这种物理上不可能的组合（2026-11-30 用户指出）

### OpenSpec
- **归档 `sessions-prune-dry-run` change**（`openspec/changes/archive/2026-12-01-sessions-prune-dry-run/`）：`web-session-console` spec **改写 1 条 + 新增 1 条** —— 「阈值删」那条加上 `days` 的取值范围（`1..3650`）与越界行为（400、什么都不删）；新增「**阈值删除可以先预演而不删任何东西**」那条（预演与删除走**同一套计算**、不碰回收站、不改索引、脱敏口径与列表接口完全一致）
- **归档 `session-start-time-spec` change**（`openspec/changes/archive/2026-12-01-session-start-time-spec/`）：`web-session-console` spec **改写 1 条**（`the session index reports the stored sessions`）—— 字段名清单补 `start_time`、写清其来源/格式/空值约定、确立「**响应不得携带清单以外的字段**」这条约束，场景 3 → 5。**零运行时改动**（实现本来是对的）；顺带补上归档 change 里缺失的 `timestamp` 决策推导（`timestamp` 为什么进白名单、为什么只取第一条、为什么仍然不要 `cost-state` —— 归档 design 里「startTime 用户没要求」说的是 `cost-state.startTime`，与本字段**不是同一个东西**）
- **归档 `web-session-console` change**（`openspec/changes/archive/2026-11-30-web-session-console/`）：
  - `web-session-console` spec **新建（+15 条 requirement）** —— 会话视图 / 会话索引 / **字段级白名单**（只读 `cwd`、`ai-title` 的 `aiTitle` 与第一条带 `timestamp` 的记录）/ 路径脱敏 / **不透明项目 ID**（目录名是编码后的绝对路径，含用户名）/ 三种删除粒度 / 回收站（移动·恢复·定期清理·0700 权限）/ **路径白名单**（客户端永远不提供路径）
  - `web-config-console` spec **改名 1 条 + 改写 4 条** —— 三视图 → **四视图**；「用户级 Claude 配置文件」补一句"会话记录可列出与删除、但**不可编辑**"；「写操作的路径白名单」扩到会话端点（并加"**客户端不得提交项目目录名**"）；「写前备份」扩为"**删除即入回收站**"

### Docs
- **`docs/web-console.md`**：视图表扩到四个、「能改什么，不能改什么（故意的）」表加会话删除这一项（会话记录**可列可删、不可编辑**）、新增「会话视图」一节（三种删除粒度 / 回收站与保留期 / 路径脱敏）
- **`bump-scoop` skill 的 GitHub 访问方式描述**：原文写"靠全局 `insteadOf` 规则把 https 换成 ssh"，而**该规则已不存在**（2026-11-27 实测）—— 照做会连错远端、推到不存在的仓库。现改为：走**按 URL 匹配的 git proxy**（`http.https://github.com.proxy`），remote 保持 https URL，**别动全局 git 配置**

## [0.25.0] - 2026-11-27 — quota-ark-agent-plan + provider-jsonc-comments

### Features
- **新增火山方舟 Agent Plan 个人版额度 adapter**（provider 配置里写 `"quota": {"source": "ark", "accessKey": "…", "secretKey": "…"}`）：读管控面的 `POST https://ark.<region>.volcengineapi.com/?Action=GetAFPUsage&Version=2024-01-01`，输出**三个窗口维度**（5h / 周 / 月，单位 AFP）
  - **这个接口只认 Access Key 签名**：拿推理用的 `ark-…` API Key 打过去是 400 `InvalidAuthorization`（100024），无鉴权是 400 `InvalidCredential`（100025）→ ccl 自研了火山引擎 **V4 签名**（`internal/quota/arksign.go`，只用标准库，**不引官方 SDK**）；实现已与 `volcengine-go-sdk v1.0.260` 的签名输出**逐字节比对通过**，并用真实凭证打出 HTTP 200
  - **凭证走 `quota` 块，不走 `env` 块**：`env` 块会**原样交付给 Claude Code**（经 `--settings`），账号级 AK/SK 不能交给模型、它的 hook 与它的子进程。不想明文落盘的话，环境变量 `VOLCENGINE_ACCESS_KEY_ID` / `VOLCENGINE_SECRET_ACCESS_KEY` 兜底（**改完要重启 `ccl serve`**——daemon 是常驻进程，环境变量在它启动时就固定了）
  - **识别要 host + path 两个条件**：按量部署是**同一个 host**（`ark.cn-beijing.volces.com`）但路径是 `/api/v3`，它没有 Agent Plan 套餐——只看 host 会把按量用户也识别成套餐用户，然后拿着不存在的套餐去查
  - **报的是账号额度，不是这把 API Key 的额度**：接口入参里**没有 API Key 的位置**（签名只有 AK 代表"调用者是谁"），官方口径也一致（"主账号下所有子账号共享该额度池"）→ 同一账号下多个 provider 显示的是**同一个数**。实测子账号 AK 与主账号 AK 查到的额度**完全一致**
  - **额度池按 Access Key 分**（不是按 API key）：AFP 是**账号套餐级**配额，同一对 AK 下的多个推理 key 共用一个池——按 API key 分池会让同一份额度被查多次、存多份、还多消耗管控面配额
  - **日额度窗口不报**：接口返回四个窗口，但 `AFPDaily.Used` 在**文本模型推理场景恒为 0**（实测同刻 5h 窗口 328.5542 AFP、daily 是 0）——方舟文档写明日限额"仅限视觉/语音模型、Harness"，它计的是图片/语音模型与 Harness 能力调用；官方 CLI `arkcli usage plan` 同样只输出三个窗口
  - **AFP = Agent Fuel Point**（厂商文档写成 "Agent Frame Point"，是笔误），`1 AFP ≈ 0.01 元`（按量口径）；**1 AFP 不是固定的 token 数**（抵扣系数随模型变，`deepseek-v4.1-flash` 是 2.5、`deepseek-v4-flash` 是 0.5）→ **不换算成 token 显示**
  - **权限最小化**：查额度是纯只读需求，**用只读 IAM 子账号的 AK**（实测子账号可用），别用主账号 AK（那是账号全权：能建资源、改账单、买套餐）
- **额度接口新增"Access Key 签名鉴权"这一类厂商**：厂商差异仍全部关在 adapter 里（识别 / 端点推导 / 请求 / 解析 / 成功判据），ccl 的其它层（store / refresh / 命令）不变。**额度池键从"一律按 API key"放宽为"厂商可自带池键"**（可选接口 `PoolKeyer`，不实现就回退原行为——已有 adapter 零改动）
- **provider 的 JSON 配置支持 JSONC 注释**（`//` 与 `/* */`）：provider 配置里最该被解释的就是那些需要外部知识才能填对的字段——「这个 accessKey 去哪申请」「这个 endpoint 是私有网关」「这个额度是账号级还是 key 级」，而 JSON 的语法不允许注释（写进去就是解析失败，provider 直接加载不了），于是这些信息**只存在于人的脑子里**
  - **注释在保存后保留**：保存走**原样写盘**（`SaveRaw` 不做 `MarshalIndent`），所以只要解析端容忍注释，注释就不会丢——网页编辑器保存后**逐字节不变**
  - **注释不进 Claude Code**：交付的 settings 是**重新序列化**出来的，注释只活在 provider 自己的文件里（透传出去等于给 Claude Code 塞一个它不认识的键）
  - **解析错误带行号列号**：剥注释时用**等长空白**替换、**换行保留** → 每个字节的位置不变 → 报的行号仍指向**原文件**（删掉注释会让后面所有行往上移，用户看到"第 3 行出错"实际是第 47 行的注释有问题）
  - **不支持尾随逗号**：JSONC 规范（jsonc.org）本身不允许，且尾随逗号是"删键忘删逗号"的高发区，报错比容忍更有帮助
  - **不引第三方库**：ccl 只有 2 个直接依赖（bubbletea / lipgloss），是刻意保持轻量的；剥离器自己写（~80 行状态机）
  - **字符串里的 `//` 不是注释**——provider 配置里全是 URL（`https://ark.cn-beijing.volces.com/api/plan`），判错就整行废了；状态机**必须先判字符串再判注释**
  - **网页的 provider 编辑器也认注释**：后端容忍了而前端用标准 `JSON.parse` 的话，带注释的配置会被判非法、**保存按钮被禁用**（"能读不能改"）→ 前端也加剥离器（`assets/jsonc.js`，与 Go 版同语义）
  - **高亮器也认注释**：`highlight.js` 的 tokenizer 遇到 `//` / `/* */` 输出注释 token——**不处理会导致高亮错乱**（注释里的引号会被当字符串开始，后面整片内容跟着错）

### Fixes
- **网页刷新额度失败时错误信息重复前缀**：后端返回 `"刷新失败: <原因>"`、前端又拼一层 `'刷新失败：'` → 页面上显示成"刷新失败：刷新失败: 未知的 quota.source …"。后端改成只给**原因**，前缀归展示层

### Tests
- **新增 `internal/quota/arksign_test.go`**：两条**黄金向量**（长期 AK / STS 临时凭证，均由官方 SDK 在**固定 `X-Date`** 下产出——签名把时间算进哈希，用"当前时间"就永远复现不了）+ 护栏用例：多一个 `X-` 头**必须**进签名列表（写死列表将来会漏签 → 服务端 403 且报错完全看不出是漏签）、query 里的空格要 `%20` 不是 `+`、空 body 用 `sha256(空串)`、端口 80/443 要剥离
- **新增 `internal/quota/adapter_ark_test.go`**：以**真机响应**为夹具（medium 档：`Quota` 10000/35000/100000、`Used` 328.5542、`AFPDaily.Used` 0）断言产出 5h/7d/30d 三个维度且**没有** daily；额度字段 **number 与 string 两种形态**都能解（官方文档写 string、真机返回 number）；字段级非法只丢**那一个**维度、不让整个响应解析失败；`Quota == 0` → unlimited；无 `Result` → 失败；429 → `RateLimitError`；错误信息带厂商 `Code`；**错误信息不含 AK/SK**；池键**不明文落盘**（只存 sha256）
- **新增 `internal/jsonc/jsonc_test.go`**：位置不变（**行号指向原文件**）、无注释时逐字节恒等、URL 里的 `//` 不是注释、字符串里的 `/* */` 不是注释、转义引号后的 `//` 不是注释、注释出现在任何位置、尾随逗号仍被拒、块注释没闭合报错
- **新增 `internal/web/jstest/jsonc.test.mjs`**：与 Go 版一一对应——**两份实现必然漂移，要测的正是浏览器里跑的那份**（node 加载 assets 里的真实 JS，vm 沙箱，无 DOM 依赖）。注意 **Node 24 的 V8 错误格式有两种**：`Expected … at position N`（带位置）与 `Unexpected token 'X', "…" is not valid JSON`（**只有片段、无位置**）→ 后者要用"出错字符在字符串字面量之外的第一次出现"来定位
- **新增 provider / quota / web 三个包的注释行为测试**：带注释的配置在 `List()` / `Get()` / `SaveRaw` 校验 / `Enumerate` / `LoadProviderRef` **五条路径上行为一致**（漏一处就会造出"provider 在列表里能看见、额度却查不了"）、保存后注释逐字节保留、注释不进 Claude Code、解析错误的行号指向原文件

### Docs
- **`docs/provider-quota.md`**：新增「provider 配置支持 JSONC 注释」一节（注释规则表、**尾随逗号不支持**、保存保留、不进 Claude Code、错误带行号，以及**划界**：`~/.claude/settings.json` 的注释**仍会丢**——网页的 Claude 视图是原样写盘能保留，但 CLI 的迁移路径用 `json.MarshalIndent` 重写整个文件）；「外部行为实测结论」补**「怎么申请这个 AK/SK」的操作步骤**（建只读 IAM 子账号 → 绑只读策略 → 建 AccessKey → 填进 `quota` 块）与三个坑（策略生效延迟 1~5 分钟、必须绑定同一套餐主账号、官方没列最小策略清单）
- **`docs/provider-quota.md`**：「`quota` 块」补 `accessKey` / `secretKey` 两键，以及「**为什么不放 `env` 块**」与「改了环境变量要重启 `ccl serve`」；adapter 表补 ark 一行与「host + path 缺一不可」；「外部行为实测结论」补方舟的**实测契约**——端点与入参、错误码（100024 / 100025 / 100026 均为实测）、**`Quota`/`Used` 实测是 number 而文档写 string**、日额度恒为 0 的原因、账号级语义、AFP 单位与"不换算 token"的理由、窗口时长的近似规则（5h 锚在首次请求 / 周是自然周 / 月是**订阅月**不是固定 30 天）

### OpenSpec
- **归档 `quota-ark-agent-plan` change**（`openspec/changes/archive/2026-11-27-quota-ark-agent-plan/`）：`provider-quota` spec **+2 added / ~2 modified** —— 新增「读取火山方舟 Agent Plan 额度接口」与「用 Access Key 签名鉴权」两条 requirement；修改「解析 adapter 与端点」（加方舟的识别与端点推导规则）与「daemon 周期刷新」（额度池键可由厂商自带）
- **归档 `provider-jsonc-comments` change**（`openspec/changes/archive/2026-11-27-provider-jsonc-comments/`）：`provider-list-rendering` spec **+2 added** —— 新增「provider 配置文件接受 JSONC 注释」与「网页的 provider 编辑器接受注释」两条 requirement

## [0.24.1] - 2026-11-18 — web-unlimited-quota-amount

### Fixes
- **网页额度卡对"无限额度"的维度显示 `--`**：codex2api 的 key 级金额预算在 `quota_limit == 0`（无限额度）时，维度形状是**无分母 + 无 `remaining` + 只有 `used`** —— 网页的 `dimText` 只读 `remaining` → 渲染成 `--`
  - **`--` 会被读成"没有额度"**，而事实是"没有上限、只知道花了多少" —— 两者含义完全相反（同一张卡片的隔壁还专门写过"这不是无限额"，结果无限额的那条自己显示成了 `--`）
  - **改法**：没有百分比时，`remaining` 有就显示 `remaining`（余额语义），没有就退回**已用绝对值**，**并带标记词**（网页"已用 12.16"）—— 裸数字会被读成余额，方向正好相反
  - **与终端状态栏口径一致**：终端在同样情况下显示 `12.16 used`（只能用 ASCII —— 终端字形缺失时中文渲染不了）→ 两边**数值口径一致，措辞按介质适配**（`web-config-console` spec 要求"网页与状态栏 never disagree about the same provider"，这条把它落到了实处）

### Docs
- **`docs/provider-quota.md`**：「三种 kind」一节补上这**第四种形状**（无分母 + 无 `remaining` + 只有 `used`）的渲染规则 —— 这是给仓库外消费方的契约；并删掉「已知偏差」里那条已经过时的说明

### Tests
- **前端单测加 5 条**（`internal/web/jstest/quotaformat.test.mjs`）：无限额度的三种形状 + 两条回归（`remaining` 优先、什么数都没有时仍是 `--`）。前端单测被 `internal/web/jstest_test.go` 接进 `go test`

## [0.24.0] - 2026-11-17 — quota-codex2api-adapter + windows-statusline-probe

### Features
- **新增 codex2api 额度 adapter**（provider 配置里写 `"quota": {"source": "codex2api"}`）：读 codex2api 的 **API Key 自助用量接口** `GET <base_url>/api/key-usage/summary`（Bearer 鉴权），输出**一个**额度维度——key 级金额预算（`key.quota_used` 已用 / `key.quota_limit` 总额度，单位 USD）
  - **识别靠显式配 `source`**：codex2api 是自建服务，跑在任意 host 上（实测是裸 IP + 端口），没有任何可据以识别的主机特征。**识别错比识别不到更糟**（识别错 = 拿着用户的 API key 去打一个不是 codex2api 的地址）→ `Match()` 恒 false，与 New API 同款处置
  - **字段口径别搞混**（上游源码 `database/postgres.go`）：每次请求按 `user_billed` 累加时 `quota_used` 与 `total_used` **同步涨**，但 `ResetAPIKeyQuota` **只清 `quota_used`**（`total_used` 永不清零）→ `quota_used` = **自上次手动重置以来的累计**（"配额周期"由管理员点重置才换，**没有天/周的自然周期**），`total_used` = **历史总花费**。**只能用 `quota_used` 配 `quota_limit`**（上游的额度耗尽判定就是 `QuotaLimit > 0 && QuotaUsed >= QuotaLimit`）——混用会算出假百分比；`total_used` 只进 `dimension.raw` 供排查
  - **`quota_limit == 0` = 无限额度** → 维度标记 `unlimited`，**不派生百分比**（没有上限就没有分母）
  - **不填重置时间**：配额周期结束于管理员手动重置那一刻，不可知——填 `last_reset_at`（那是**过去**的时刻）会让人以为额度马上要恢复
  - **summary 里的 5h/7d 流量窗口不映射成额度维度**：那是"最近 5 小时**花了多少钱**"，**没有分母**（硬上限在上游 ChatGPT 账号那边，不在 key 上）→ 塞进 `window` 画不出条形图，塞进 `balance` 方向又反了（余额是剩余、额度是已用）。要真正的 ChatGPT 5h/7d 限额百分比得走 `/api/key-usage/accounts`（**服务端默认关掉**，需管理员开「账号用量查看」）
  - **降级不崩**：404（服务端关了公开用量页）/ 厂商改字段 / 解析失败 → 刷新失败 → **保留上一次的额度条目**（自动 stale），**绝不影响 Claude Code 启动**；429 走既有退避框架

### Tests
- **新增 `bin/statusline-probe.js` 诊断脚本**（Windows 7.6 复测的诊断工具，留在仓库里做日常回归）：测两条额度通道的耗时分布（命令那条走状态栏的**真实路径**：cmd.exe shim → cmd.exe → exe）、状态栏在**空闲/繁忙**两种负载下额度段到底是 ccl 的额度还是回落到 `rate_limits`、以及耗时构成（node 启动 / git 子进程 / 额度通道）
  - **判据用不可能撞上的哨兵**：构造 `rate_limits` 塞 **4321%**（真实百分比到不了 100 以上）+ 不给 `CCL_PROVIDER` 的对照组 → **不依赖"ccl 的额度恰好是某个数"这种脆弱假设**；**有回落时退出码 1**（可脚本判定）
  - **状态栏测量用异步 spawn**：`spawnSync` 的同步包装在 Windows 上要 ~117ms，那是**测量工具自身的开销**，不是被测物的
- **实测结论修正了此前的归因**：Windows 上贵的**不是** scoop 的两层 cmd.exe（直调 exe 259ms vs 走 shim 261ms，**只差 3ms**），而是 **Windows Defender 对未签名 exe 的实时深扫**——每起一个进程都付一次（cc-launcher.exe 259ms、git.exe 61ms、node.exe 128ms）。推论：Windows 上任何"起进程"的读额度方案都进不了 250ms 预算，**只有零进程（常驻 daemon + 回环 HTTP）行**

### Docs
- **`docs/provider-quota.md`**：adapter 表补 codex2api 一行；「外部行为实测结论」补 codex2api 的端点、响应形状、**字段口径**，以及另两个自助端点（`/api/key-usage/accounts` = 上游账号的 5h/7d 限额百分比，默认被管理员关掉；`/api/image-studio/quota` = 生图门户额度，与文本 provider 无关）；「已知偏差」记两条——`key.status` 取值未特殊处理（原值进 raw）；**无限额度时状态栏显示 `--` 是消费方的渲染选择，不是数据问题**（没有分母就没有百分比）
- **`docs/provider-quota.md` 的 Windows 实测数字换成 2026-11-13 的**（命令通道 **30/30 全部超时** p50 261ms / p95 271ms——不是"忙的时候才超时"；HTTP 回环端点 p50 **7.5ms**，余量 24 倍），并补"**状态栏脚本自己也要零进程**"一节：额度换成端点后，状态栏**整体**仍是 307.6ms（node 启动 128.5ms + 额度 7.5ms + `git branch --show-current` 子进程 61.3ms）→ 把 git 换成零进程读 `.git/HEAD`（0.24ms）后整体 **140.7ms**（进 250ms 预算，余量 109ms）

### Chore
- **删掉 `bin/patch-statusline-git.js`**：它是为了"改另一台机器上我碰不到的状态栏脚本"造的——本人直接手动替换那一段更快，也不需要它的版本识别/备份/回滚那套逻辑。**保留 `bin/statusline-probe.js`**（测量脚本：7.6 的耗时分布靠它留档，也是判断"额度通道有没有退化"的日常工具）

### OpenSpec
- `quota-codex2api-adapter`：codex2api 的额度 adapter（端点推导 / 鉴权 / 字段口径 / 无限额度 / 降级）
- `quota-daemon-endpoint` §7.6 补记两轮 Windows 复测与最终结论（40/40 全勾）

## [0.23.0] - 2026-11-12 — quota-daemon-endpoint

### Features
- **daemon 新增只读额度端点** `GET /ccl/quota?provider=<名字>`：返回与 `ccl quota --json` **逐字段同构**的文档（`provider` / `source` / `stale` / `fetched_at` / `dimensions`），**只接受回环来源**。状态栏因此能**零进程**读额度（实测本机 HTTP 通道 **1.3 ms**）
  - **为什么**：Windows 上 `ccl quota --json` 的耗时几乎全在**进程启动**（`cmd.exe(scoop shim)` → `cmd.exe(app\ccl.cmd)` → `cc-launcher.exe`，p50 **166~190ms** / max 252ms），而状态栏的调用预算只有 **250ms**——余量仅 60~80ms。系统繁忙时（Claude Code 刚启动、三个 hook 各起一个 node 进程、Defender 扫 18MB 的 exe）必然超时 → 脚本 catch → 回落到 Claude Code 自己的 `rate_limits` → **用户看到"额度显示成默认的用量"，而且只在忙的时候错**（闲下来 166ms 就对）。这就是"刚启动不对、等会就正常"的成因
  - **只读**：不写数据文件、不触发刷新。数据仍由 daemon 周期刷新写进 `~/.cc-launcher/quota.json`
  - **回环限制是必需的**：daemon 监听 `:4318` = **所有网卡**，不限的话局域网内任意机器都能读到本机额度余额。限回环**恰好等于**"本机进程本来就能直读数据文件"的边界，不引入新的本机暴露面
- **新增对外环境变量 `CCL_QUOTA_URL`**（值 = `http://127.0.0.1:4318/ccl/quota`）：ccl 启动 Claude Code 时交付给消费方，交付方式与 `CCL_PROVIDER` **完全同构**（`--settings` 的 `env` 块为主通道 + 进程环境为冗余副本），"ccl 自己的键赢"的纪律不变，**无条件交付**（不因 daemon 没起来就不给——消费方连不上就自己回落）
- **`ccl quota` 优先走 daemon 端点**，不可达时回落直读本地数据文件：两条路径读同一个文件、用同一份组装逻辑 → **输出逐字节一致**，退出码 0/1/2 的语义不变
- **额度输出的组装逻辑搬到 `internal/quota`**（`Output` + `BuildOutput`）：命令与端点**共用同一份实现** → stale 判定（周期 + 1 秒容忍 + 读不到配置兜底 60 秒）只有一处，不会出现"命令说 stale、状态栏说不 stale"

### Security
- **`POST /ccl/activate` 收紧到只接受回环来源**（此前无鉴权）：daemon 是 ccl fork 出来的子进程（或用户在本机手动起的）→ 声明方必然与 daemon 同机 → **永远是回环来源**，收紧零风险。而不收紧的话，局域网内任意机器都能让 daemon 带着用户的 API key 去查其**已配置** provider 的额度端点
- **判定只看连接的来源地址**（`RemoteAddr`），**不读任何请求头**：daemon 是裸 HTTP server，没有可信的转发链——看 `X-Forwarded-For` 等于把鉴权交给请求方
- **`/v1/*`（OTel 协议端点）与 `/ui`、`/api/*`（看板）不受此限制**：OTel 的合法调用方可能是 WSL2 / 容器里的 Claude Code（WSL2 连 Windows 的 `localhost:4318` 走 NAT，源地址是虚拟网段**不是回环**）→ 一收紧遥测就断；看板本就要支持从别的机器打开（已有 token 保护）。**daemon 的监听地址保持 `:4318` 不变**，收紧只落在端点级

### Compatibility
- **新增对外契约 `CCL_QUOTA_URL`**：变量名与 URL 的形态都是对外契约，**改名 / 改形态按 breaking change 处理**（会静默弄坏仓库外的消费方）。名字不带凭证特征（`TOKEN`/`KEY`/`SECRET`/`PASSWORD`）——Claude Code 的 subprocess scrub 会把凭证类变量从子进程环境删掉
- **`ccl quota --json` 的输出字段、退出码语义、"不向额度接口发请求"的纪律全部不变**：读取侧只读**本机**数据（daemon 可达时经回环端点，否则直读文件）——**回环 HTTP ≠ 向外网发请求**，原纪律的意图（不打扰厂商的额度接口）不变
- **旧版本 daemon 在跑时行为不变**：那时没有 `/ccl/quota` 这个路径（mux 回 `404 page not found`）→ 客户端识别出"这不是端点的应答"→ **回落直读本地数据文件**（不误报"没有额度记录"）。端点的每个响应都带 `X-Ccl-Endpoint: quota` 标记头，用来区分"端点说没有记录"与"端点根本不存在"
- **`ccl quota --refresh` 的路径不变**：它自己联网查 → 写文件 → 直接组装（刚查到的数据，不绕 daemon）

### Docs
- **`docs/provider-quota.md` 增补端点契约与 `CCL_QUOTA_URL` 的契约**，并给出**可直接粘贴的状态栏脚本**（Node 内置 http 的 HTTP 优先 + 命令兜底双通道）；两条通道的输出同构 → **消费方的解析逻辑一行都不用改**
- **`docs/provider-name-env.md` 加同族变量的交叉引用**；**README 额度一节**补一句"状态栏可以零进程读额度"

### OpenSpec
- `quota-daemon-endpoint`：daemon 的只读额度端点 + `CCL_QUOTA_URL` 的交付契约 + `/ccl/*` 的回环收紧

## [0.22.2] - 2026-11-11 — install-command-name

### Fixes
- **`./build.sh install` / `local` 装出来的命令名改回 `ccl`**：构建产物名是 `cc-launcher`（= Go 模块名），但**对外命令名一直是 `ccl`** —— README 全篇、Windows（scoop 装 `ccl.cmd`）、所有文档都用 `ccl`。而 install / local 此前直接 `cp "$BINARY" "$INSTALL_DIR/"` → 用户装完敲 `ccl` 得到 `command not found`，只能自己 `ln -s` 兜着。现在装的是 `ccl`，并建 **`cc-launcher` → `ccl`** 的软链（老用户敲长名照常可用，不破坏任何现有用法）
- **写入前先删目标（防覆盖源文件）**：`cp` 在目标是**符号链接**时会跟随链接写入 —— 用户自己 `ln -s ccl <repo>/cc-launcher` 很常见，不先 `rm -f` 就会把仓库里的二进制覆盖掉，而链接还在 → 看起来"装成功了"其实已经损坏

### Docs
- **README 补 Windows 的 scoop 安装流程**：原先「安装」章节只有 Linux/macOS 的编译安装，Windows 用户（scoop 分发的实际用户群）看不到自己该怎么装。补了 scoop 五步（装 scoop → 加 bucket `wzx-xle/scoop-bucket` → install / update / uninstall）、sha256 的来源（CI 写进 release body，manifest 直接引用）、**卸载前会自动停掉 OTel daemon**（`pre_uninstall` 钩子；没有它 daemon 仍占着应用目录 → 卸载不干净）、version↔tag 对照、只提供 windows/amd64，以及不用 scoop 的手动路径（`ccl.cmd` 与 `cc-launcher.exe` 必须在同一目录）

## [0.22.1] - 2026-11-10 — quota-per-vendor-rate-limit

### Fixes
- **Windows 上状态栏偶发显示"原始的限额内容"**：`ccl quota --json` 撞上 `quota.json` 正在被替换的瞬间 → 读到"文件不存在" → 退出码非 0 → 状态栏回落到 Claude Code 自己的 `rate_limits`（不是 ccl 的厂商额度）。根因是 Windows 专属的写文件竞态：Go 的 `os.ReadFile` 打开文件时**不带 `FILE_SHARE_DELETE`** → 状态栏正在读时 `os.Rename` 报 sharing violation → 旧兜底"删掉目标再改名"制造出**目标短暂不存在**的窗口。修法两侧都堵：写入侧 rename 失败**先重试**（占用是瞬时的，不再先删目标），读取侧文件不存在时**短暂重试一次**（5ms，跨过替换窗口）
- **讯飞额度接口持续 429**：Windows 主环境的 `serve.log` 里 429 只发生在讯飞的两个 provider，其余 5 个池 3 小时零 429。日志坐实了三个机制缺口 —— ① 两个讯飞 provider **用不同的 key** 却被同时限流（厂商限的是账号/出口 IP，不是那把 key），而退避只按额度池记 → 一个池退避时同厂商另一个池照打照限；② 轮内最小间隔只有 500ms，管不到**跨轮**的相邻请求（实测两个讯飞池的 429 时刻常只隔 8-20 秒）；③ 退避"成功一次就清零"→ 永远爬不到长退避（13:59 已退避 4m，14:24 又从 1m 重来）。修法：新增**厂商级最小请求间隔**（同一 endpoint 两个池的相邻请求至少隔 10 秒，跨轮也成立，跨厂商不受影响）+ **退避改按厂商记**（同厂商所有池一起暂停）+ **退避降一级而非清零**（4m→2m→1m→无）
- **额度刷新的汇总日志降噪**：ticker 每 8 秒一轮，每轮都打一行汇总 → 实测 Windows 上一小时 450 行里 445 行是"查了 0 / 跳过 7"，真正的限流与失败信息被淹在噪音里。改成**只在真的发了请求（或有失败）时**才打；日志行的格式一字未改

### Compatibility
- **新增可选配置项** `quota.vendorGapMs`（毫秒，默认 10000）：同一厂商两个额度池的最小请求间隔。不配置即用默认值
- **"换 key 不被老退避拦住"的语义反转为"换 key 仍被厂商级退避拦住"**：实测厂商限的是账号/出口 IP（两个不同的 key 被同时限流），换 key 躲不掉；而"换 key 即时可用"与"同厂商一起暂停"在逻辑上不可兼得。代价：换 key 后最多要等一次退避（首次 1 分钟）
- **额度数据文件的退避记录键变了**：从"额度池哈希"改为"厂商哈希"（带 `v:` 前缀）。旧记录读不出即视为无退避（升级后第一次可能多撞一次 429；退避本就是临时状态）
- `ccl stats` / web 看板的**输出口径完全不变**（token / cost / 各维度都取自 `sessions` 表与 `labels.type`）

### OpenSpec
- `quota-per-vendor-rate-limit`：厂商级限速与退避（治讯飞 429）

## [0.22.0] - 2026-11-10 — telemetry-db-compaction + web-home-path-tilde

### Features
- **`telemetry.db` 瘦身**：`~/.cc-launcher/telemetry.db` 只增不减，Windows 主环境已涨到 **29 MB**。实测根因不是"数据多"，而是**每行重复存同一份主机级常量**——parser 把 resource / scope / datapoint 三层 attributes 全量合并进每行的 `labels` JSON，同一会话的 162 行 metrics 里有 11 个 key 逐字相同（`service.*` / `host.*` / `os.*` / `terminal.type` / `query_source` / `effort` / `user.id`），每行 labels 占 ~380 字节（实测平均 373.5）。而真正读 labels 的只有两处：`JSON_EXTRACT(m.labels,'$.type')`（token 分类）与 `providerName()` 兜底读 `ccl.provider`——其余 key **从没被任何代码读过**
  - **写入时按白名单裁剪**：labels 只留 `type` / `model` / `ccl.provider` / `provider`。裁在 store 层（`WriteMetric` 入队前，队列内存也一起降），parser 提取 model 到 `sessions` 表的链路完好。用**白名单**而非黑名单：以后 Claude Code 加新的 resource attribute 不会再撑大每一行
  - **`ccl serve --compact`**（新 flag，进 serve 的互斥组）：停 daemon → `VACUUM` → `wal_checkpoint(TRUNCATE)` → 按原状态拉起 daemon。**最后那步 checkpoint 不能省**：WAL 模式下 VACUUM 把新内容写进 `-wal`，主文件要等 checkpoint 才被覆盖——实测 2.4 MB 的库 VACUUM 后主文件纹丝不动（2437120 字节），checkpoint 后才降到 1224704。少了它整个命令等于空跑
  - **90 天保留策略**：daemon 启动时清一次 + 每 24 小时一次。按 `captured_at` 判年龄（不是 session 开始时刻——否则"91 天前开始但今天仍在跑"的会话今天的 token 会从看板消失，`stats-query` spec 明确不允许）；顺带清掉永远清不掉的孤儿 metric 行。剪枝不做 VACUUM（空闲页被后续写入复用 → 文件不再涨）
  - 实测（17402 行的真实库）：平均 labels **373.5 → 48.3 字节（-87%）**，`ccl serve --compact` 后文件 **9.2 MB → 3.1 MB（-66%）**
- **web 控制台的 Claude 页不再显示用户目录**：两个可编辑文件的路径原样显示成 `/home/zxwang/.claude/settings.json`，这段前缀几乎全是主目录、既占地方又不带信息量。改成 `~/.claude/settings.json`（Windows 上是 `~\.claude\settings.json`，保留原生分隔符）。**脱敏在后端完成**——`/api/claude/files` 是局域网可访问的接口（daemon 监听 `:4318` 全网卡，token 保护），绝对路径会把用户名暴露给同网段拿到 token 的人。读写仍走真实绝对路径，只有返回给前端展示的那一份被替换

### Compatibility
- **存量 `telemetry.db` 会在下次 daemon 启动时被自动迁移**：把历史 metric 行的 labels 重写成白名单形式（17402 行实测 389 ms）。迁移**失败不影响使用**——db 保持旧格式，功能照常，下次启动自动重试
- **迁移前会在 `~/.cc-launcher/backups/` 留一份快照**（`telemetry.db.pre-compact-<时间戳>`）。用 SQLite 的 `VACUUM INTO` 而非复制 db 文件：WAL 模式下最近提交的事务还在 `-wal` 里，复制主文件会**静默丢数据**（实测 5001 行只剩 5000 行，无任何报错）。**回滚步骤**：停 daemon → 用备份替换 `telemetry.db` → **删掉 `telemetry.db-wal` 与 `telemetry.db-shm`** → 重开（漏删旧 WAL 会把回滚内容覆盖掉）
- **超过 90 天的遥测数据会被删除**（session 行与它们的 metric 行，按产生时刻算）。90 天覆盖"回头看上个月用量"这类常见需求
- **`ccl stats --json` 的 `extra_labels` 内容变窄**：该字段装的是整段 labels（14 个 key → 白名单后的 ≤4 个），直接进 JSON 输出。字段本身仍在，token / cost 与各维度（project / model / provider）口径**完全不变**。被剥掉的包括 `user.id`（64 字节主机指纹）与 `ccl.cwd`（完整路径）——正是 `apiResponse` 注释里标为"不该 marshal 到局域网可访问的 API"的那两个
- **`/api/claude/files` 的 `path` 字段值语义变化**：从绝对路径变成 `~` 形式。字段名与接口形状不变，仓库内前端同步改
- **CI 新增 gofmt 检查**：PR / 分支 push 阶段会因格式不对而红。本仓库的 40 个历史文件已在本版一次性格式化（Go 1.25.4 与 1.26.10 的 gofmt 输出实测逐字节相同，两边不会打架）

### Fixes
- **`ccl web --help` 的 flag 断言靠子串巧合通过**：断言对整个 help 输出做 `strings.Contains(out, "--backfill")`，但 web 根本没有 `--backfill` flag（早已挪到 `ccl serve --backfill`）——它命中的只是 help 说明文字里"在 ccl serve --backfill"这句交叉引用。改文案就会毫无预兆地红，而只要文案还留着 `--backfill`，这条断言就一直"绿"却什么都没断言到。改成从"选项:"段里取 flag 名，断言集合含 `--rotate` / `--open`，并把 `--backfill` 变成一条有意的负向断言
- **bump-scoop skill 的 insteadOf 指令方向写反**：照做会把改动推到错误的远端
- **`internal/collector/store.go` 的 `backfillCwdDB` 注释**：gofmt 的 doc comment 智能引号规则会把成对单引号转成右双引号（`''` → `”`），改写成"只处理 cwd 为空的行"——既说清了意思，也不再被 gofmt 改一次

### Refactor
- **全量 gofmt 格式化 40 个文件**（165 增 / 162 删）：这批文件写于 Go 1.19 之前（doc comment 格式化规则变更之前），叠加 struct / map 字面量的行内注释对齐规则，差异一直攒着没人管——`internal/config/ordered.go` 末尾多一个空行就这么躺了很久。改动是**纯格式**：去掉所有空白后逐行相同，唯一的非空白变化是 4 处 doc comment 空行的增删
- **`shortenHomePath` 下沉为 `internal/pathutil.Shorten`**：CLI 的 `ccl serve --status` 早就在把绝对路径缩成 `~/...`，web 页没接上，两边各写各的。现在共用一份实现。顺带修掉一个既有小缺陷：原实现用纯字符串前缀匹配，home 是 `/home/user` 时会把 `/home/userx` 误判成 home 下的路径（显示成 `~x`）

### Tests
- **smoke 层覆盖 `ccl serve --compact`**：`--help` 列出它且用法行含它；`ccl __complete serve ""` 含它；`ccl __complete serve --compact ""` 输出为空（互斥防御）；`--compact --backfill` / `--compact --stop` 报互斥
- **三条 spec scenario 补上真实用例**：备份必须含 WAL 里已提交未 checkpoint 的数据（**变异验证**：把备份换成复制 db 主文件 → 备份里 0 行 → 测试变红）；daemon 在跑时被停掉、压缩、再拉起新的；压缩失败时报错且原数据仍可读
- **白名单漂移防护**：`internal/stats` 的测试断言 stats SQL 里用到的每个 labels key 都在落库白名单里——将来 stats 加 `JSON_EXTRACT(m.labels,'$.xxx')` 而白名单没同步，那个维度会静默变空，这条断言是唯一的编译期保障（变异验证过）
- **`forkDaemon` 的可执行文件路径与就绪探测做成可注入点**：否则在 go test 里 `exec.Command(os.Executable(), "serve")` 会 fork **测试二进制**——子进程把 "serve" 当 `-test.run` 模式 → 跑测试 → 递归

### OpenSpec
- `telemetry-db-compaction`：db 瘦身（labels 白名单 + 保留策略 + 一次性迁移 + `ccl serve --compact`）
- `web-home-path-tilde`：web Claude 页路径脱敏

## [0.21.2] - 2026-11-09 — console-editor-layout

### Features
- **控制台编辑区重排**：编辑框吃掉视口的剩余空间，操作按钮从编辑框下方移到编辑区标题行（**保存排最前**），额度卡的「刷新」按钮推到标题行最右
  - 编辑器高度随窗口自动变化；**窗口不够高时也不会比现在更矮**（下限 = 现状的 340px），此时页面出现竖向滚动条（现状本来就有）
  - 编辑区标题行：左边是类型标题（provider 视图 `JSON`，Claude 视图按文件 `JSON` / `Markdown`）+ 状态提示（保存成功 / JSON 解析失败），右边是操作按钮
- **额度条换成 CSS 进度条**：`█`(U+2588) 填满字框、`░`(U+2591) 只占下半部分 —— 这两个字符在浏览器里**高度不同**，拼出来上下参差，很多字体还把 `░` 渲染成斜线纹理（终端里是点阵等宽字体才整齐）。改成等高连续的 CSS 进度条；**数值口径一个字没动**（阈值 90/75/50、百分比口径、比例分母）
- **额度渲染按维度 kind 对齐终端状态栏**：网页原先**没有按 kind 分派**，一律显示「已用/总量」→ minimax 这类 `window` 维度与状态栏不一致（网页 `6% 6/100 %`、状态栏 `6%`），看着冗余、实则是口径漂了。现在逐条照抄状态栏的口径：`window` 只有百分比 / `balance` 只有数字无条形 / 其余带已用总量；状态栏是真相来源，**不需要改状态栏脚本**

### Fixes
- **切换 provider 时，旧 provider 的迟到响应会灌进新 provider 的编辑器**：模块级的 `editor` / `statusHost` 会被下一轮渲染重新赋值 → 旧响应写进新界面（`state.etag` 也被覆盖 → 用户看着新 provider 的内容，点保存存成旧的）。Claude 视图同样。修法：渲染轮次序号守卫，旧轮次的响应直接丢弃
- **额度刷新失败会把「刷新」按钮一起抹掉**：错误分支整张卡换掉 → `.quota-head`（含刷新按钮）一起消失 → 用户没法重试，只能切 provider 走一圈。现在只换卡片的内容区，标题行（含刷新按钮）保留

### Tests
- 前端单测 +14 条（额度渲染口径：按 kind 分派、百分比口径、条形比例、阈值配色、绝对量格式）
- 真机验证（playwright 驱动真实浏览器）：编辑器高度随视口变化、矮窗口不回退、**用量视图的滚动语义一字未变**（内容区不内部滚、页面滚）、隐藏视图不叠显示、标题行结构与按钮顺序、竞态不串台（**含变异验证**：去掉序号守卫后竞态确实复现）、额度刷新失败仍能重试

## [0.21.1] - 2026-11-09 — backup-name-collision

### Fixes
- **备份文件名撞名会互相覆盖，丢一个中间版本**：备份文件名由时间戳生成（`internal/safefile` 毫秒级、`internal/config` 秒级），写入用的是覆盖语义（`os.WriteFile`）→ **同一时间单位内的两次写算出同一个文件名** → 第二次覆盖第一次 → **丢一份备份**
  - v0.21.0 的 CI 就红在这儿（`safefile` 的轮转测试报"a.json 备份数 = 2，期望 3"）；本地撞不撞**看机器速度**（IO 快慢、调度抖动）→ 典型的 flaky：本地永远绿、CI 偶发红，看起来像"环境问题"而不是代码问题
  - 改：时间戳精度提到微秒 + 撞名时用 `O_EXCL` **原子占位**、加 `_NN` 序号换名，**绝不覆盖**已有备份
  - 顺带修 `internal/config` 的同款问题（秒级精度，撞名概率更高 —— merge-on-rotate 每次切 provider 都触发一次备份，一秒内两次不是不可能）
  - 备份名的字典序仍 == 时间序（序号分隔符用 `_` 而不是 `-`）：`_` 比扩展名前的 `.` 大 → 同一时刻内序号递增 == 时间递增 → 轮转留的是最新的那份

### Tests
- 备份测试注入**固定时钟**：连写 N 次 → 断言份数/顺序的测试原本依赖"每次写落在不同时间单位"这个假设（撞名就红）。现在完全确定，且"同一时刻连写"这个边界**每次**都被覆盖，而不是靠机器速度碰运气
- `internal/config` 的轮转测试断言从 `len(backups) <= 2` 改成 `== 2` + 验证留下的正是最新的两份（原断言在撞名后只剩 1 份时也满足 → 把 bug 放过去了）
- 变异测试验证：把 `O_EXCL` 改回覆盖语义，6 条相关测试**全部**变红（不再只有某一条在 CI 上偶发）

## [0.21.0] - 2026-11-09 — web-config-console

### Features
- **网页控制台：从"看用量"扩到"改配置"** —— `ccl web` 打开的 `/ui` 从单页看板重构成"顶栏 + 左栏对象列表 + 右栏编辑区"的三视图应用
  - **用量视图**：原看板整体搬进新外壳，渲染逻辑一字未改（KPI / 趋势 / 占比 / 明细表四件套都在）
  - **提供商视图**：左栏 provider 列表，右栏**原文 JSON 编辑**（自写语法高亮，零第三方依赖、零构建步骤）；支持新建（选模板起骨架）/ 复制 / 删除
  - **Claude 视图**：在线编辑用户级的 `~/.claude/settings.json` 与 `~/.claude/CLAUDE.md`（只管用户级 —— `~/.claude.json` 被 Claude Code 高频写、且含 OAuth 账号信息与主机指纹；项目级配置网页不知道"当前项目"是哪个）
  - **额度卡**：显示当前 provider 的额度维度（阈值、条形图、数值格式**与状态栏完全一致**），三态分开画 —— 新鲜 / 过期 / **没采到**（"没采到"≠"无限额"），外加**手动刷新**（联网查一次，遵守厂商限流退避）
- **写操作的护栏**（网页能改配置 = 半个远程写文件能力，这几条是底线）：
  - **乐观锁**：读时返回内容 etag，写时必须带 `If-Match`；对不上 → **409 且不写盘**，并把当前文件内容带回 —— 不会静默覆盖 Claude Code / ccl TUI 的改动
  - **路径白名单**：provider 名走 `^[A-Za-z0-9._-]{1,64}$` + 目录内复核；Claude 文件只认 `settings` / `claude-md` 两个固定标识 —— **不接受任何客户端传来的路径**
  - **CSRF 闸**：写接口要求 `Content-Type: application/json` 且 `Origin` 同源
  - **先备份再原子写**：每次写前把旧内容复制进 `~/.cc-launcher/backups/`（每文件保留最近 30 份），写盘用临时文件 + rename
  - **保存前 schema 校验**：已知键类型错会让 Claude Code 丢弃**整个** settings 文件（凭证跟着消失）→ 校验不过直接 400，不写盘
- **provider 写入路径加固**：`internal/provider` 新增 `SaveRaw`（校验 → 备份 → 原子写），并堵上原有的**名字穿越**口子（`Get`/`Delete`/`Exists` 现在都拒绝非法名）

### Tests
- `internal/web`：路径穿越 404、etag 冲突 409、schema 拒绝 400 且不落盘、备份产生、跨源 403、非 JSON content-type 415、额度三态、退避 429、删除连带清额度条目、Claude 文件读写与乐观锁、未鉴权 401
- `internal/web`（补齐评审发现的缺口）：空 provider 目录返回 `[]` 而非 `null`、缺 `note` 返回空串、**不带 `If-Match` 的写入被 409 拦下**、`{name, content}` 形态新建（且 content 优先于 template）、删不存在的 provider → 404 且**不误删别人的额度条目**、**刷新失败保留旧条目**
- `internal/safefile`：原子写、备份内容正确、按文件分别轮转、保留旧文件权限、无临时文件残留
- `internal/web`（前端面）：`/ui` 是三视图结构 + 用量视图的 DOM 与渲染函数一个不少（回归）、六个静态资源都能取到且类型正确、非资源路径 404
- **前端高亮器的 node 单测**（新增 `internal/web/jstest/highlight.test.mjs`，18 条）：HTML 转义（`&` `<` `>` `"`）、凭证里的 `<script>` 不成形、输出里只有自己造的 `span` 标签、**字符串里的花括号/方括号/逗号/转义引号不误切**、未闭合字符串不崩。转义是 provider 编辑器唯一的 XSS 防线，Go 侧只能断言"文件被 embed 了"，碰不到 JS 逻辑——所以用 `node --test` 直接测浏览器里跑的那份代码（**不重写第二份 tokenizer**，两份实现必然漂移）。由 `internal/web/jstest_test.go` 包一层，`go test ./...` 自动跑（机器上没有 node 时跳过）
- 真机验证（playwright 驱动真实浏览器）：三个视图渲染正常；网页改 `CLAUDE.md` 落盘 + 产生备份；**外部同时改文件 → 网页保存被 409 拦下、文件没被覆盖**

### OpenSpec
- `web-config-console`（新增 `web-config-console` capability；修改 `web-usage-stats` 的「the daemon serves the usage dashboard on its existing listener」与「the dashboard page renders the usage overview」—— 页面结构变三视图，用量视图行为不变）

### Compatibility
- **token 的语义变了**：从"只能看用量"扩到"能改本机配置"（provider 配置里有**明文凭证**）。缓解手段现成：`ccl web --rotate` 立刻作废旧 token 与全部 session
- daemon 仍监听 `:4318`（**全网卡**）—— 同一局域网里拿到 token 的人同样能改配置。已知并接受，详见 `docs/web-console.md`
- 前端仍是**零依赖零构建**：资源 `go:embed` 进二进制，发布链路（byte-level 可重现的 zip → scoop manifest hash）一个字没动

## [0.20.6] - 2026-11-08 — quota-freshness-and-pool-consistency

### Fixes
- **同一额度池的多个 provider 显示不同时刻的数据**：额度按 key 分，同一把 key 的多个 provider 引用**同一个额度池** → 它们的额度是同一个事实，必须同源。但 serve 的周期刷新里，"只刷新活跃 provider"的过滤做在 **provider 级** —— 不活跃的 provider 在登记归属池**之前**就被跳过了 → 刷新结果写回时按池匹配，**匹配不上它** → 同池成员永远拿不到新数据
  - 真机实测：`minimax-m3` 与 `minimax-m3.1-flash` 共用同一把 key，改前两者 `fetched_at` 相差 38 分钟；改后**完全一致**
  - 过滤粒度提到**额度池级**：池内任一 provider 活跃 → 整池刷新 → 结果写给池内所有 provider（`fetched_at` 同一个值）
- **daemon 启动后整整 60 秒不查任何额度**：daemon 的 provider 活跃度是**纯内存**状态，刚起来时是空的 → 启动那一轮刷新一个 provider 都不查。而"活跃"的唯一来源是 Claude Code 推来的 OTel metrics → 要等一个 OTel 周期（实测 60 秒）
  - 真机实测（`~/.cc-launcher/serve.log`）：改前首轮 `查了 0 / 不活跃跳过 6`，连续 4 轮如此，第 5 轮（60 秒后）才恢复；改后首轮 `查了 4 / 不活跃跳过 0`
  - daemon 启动时把 `state.json` 里记录的 active provider 标为活跃 → 启动那轮就有池可刷
- **切到此前不活跃的 provider 时，状态栏显示的是几十分钟前的旧数字**：旧条目会一直留着（直到那个 provider 再次活跃），用户看到的是一个**真数字**而不是 `--` → 比没有数据更有欺骗性

### Features
- **ccl → daemon 的 provider 激活通道**：ccl 启动 Claude Code 前就知道这次用哪个 provider —— 这是最权威、也最早可得的信号（原来的"活跃"信号要绕一圈等 Claude Code 起来推 OTel）。ccl 发一个 `POST /ccl/activate?provider=X`，daemon 收到后立刻标记该 provider 活跃并**立即触发一轮刷新**（不等 ticker）
  - **fire-and-forget**：ccl 不等响应、不阻塞启动；daemon 连不上就静默忽略（Claude Code 的 OTel 是兜底路径）
  - **白名单校验**：daemon 只接受 `providers/` 目录里真实存在的 provider 名（否则这个端点就成了"让 daemon 带用户的 key 去访问任意 URL"的放大器）
- **兜底保鲜（10 分钟）**：没有活跃成员的额度池，若记录已旧于 10 分钟也会被刷一次 → 用户切到任何 provider，看到的数字最多旧 10 分钟
  - **限流优先于保鲜**：正在 429 退避的池即使超过 10 分钟也不刷
  - **它不是刷新周期**：`refreshInterval`（默认 60 秒）管"有人在用时多久刷一次"，保鲜管"没人用时数据最多能旧多久"
  - **量级**：每池每 10 分钟 1 次 → 4 个池 ≈ 24 请求/小时（8 个池的机器 ≈ 48 请求/小时，仍远低于厂商限流阈值）
- **刷新轮次的汇总日志改按"额度池"计数**（请求本来就按池发）：`[quota] 额度刷新一轮（池）：查了 1 / 不活跃跳过 3 / 未到期或退避跳过 1 / 失败 0`

### Tests
- `internal/quota`：同池一活跃一不活跃 → 两者记录**同一时刻**；不活跃池超 10 分钟 → 被刷；**未超 10 分钟 → 不被刷**（防止保鲜规则退化成每轮全刷）；活跃池记录陈旧 → 立即被刷；退避中的池即使超保鲜期也不被刷；`RefreshResult` 的计数单位是池
- `internal/collector`：激活端点 —— 合法名 204 + 标记活跃；非法名 400 + **不**标记；未配置回调 → 路径不注册（404）；缺参数 400；非 POST 405
- `cmd/cc-launcher`：白名单拒绝未知 provider、拒绝路径穿越；激活信号触发立即刷新（端到端）；daemon 不可达时声明静默失败且不阻塞；provider 名正确 URL 转义
- `internal/collector`：修 `TestServer_ScenarioA_PerSignalMetrics_EndToEnd` 在 IPv6 机器上的 URL 拼接（`"http://127.0.0.1" + "[::]:port"` 是非法 IP-literal）

### OpenSpec
- `quota-freshness-and-pool-consistency`（归档：修改 `openspec/specs/provider-quota` 的「ccl refreshes the quota periodically in the daemon」（刷新的粒度改为额度池 + 兜底保鲜），新增「ccl declares the provider it selected to the daemon」；修改 `openspec/specs/daemon-lifecycle` 的「ccl serve refreshes the quotas of the configured providers」（启动那轮不得空转），新增「ccl serve accepts a provider activation request」）

### Compatibility
- **daemon 在 :4318 新增一个 HTTP 路径** `POST /ccl/activate?provider=X`（仅接受已配置的 provider 名；响应 204 空，**不回传额度数据**）。该端口本来就裸露着 OTel 数据，风险级别未提升
- **额度请求量小幅上升**：兜底保鲜（每池每 10 分钟 1 次）+ 每次 `ccl` 启动最多多 1 个池
- 不改 `quota.json` / `state.json` 的文件格式；`ccl quota` 输出契约不变；`CCL_PROVIDER` 契约不变；无需用户做任何操作

## [0.20.5] - 2026-11-06 — serve-log-to-file

### Fixes
- **serve 的日志不再无处可查**：daemon 是被 `ccl` 自动拉起的（detached、无终端），`cmd.Stdout/Stderr = nil` → Go 把子进程的输出接到 **os.DevNull** → **日志全部丢弃**。而 serve 恰恰是出问题时最需要日志的地方（额度接口 429、厂商改了字段、刷新失败……），用户遇到这些只能猜
  - 日志现在落到 **`~/.cc-launcher/serve.log`**（UTF-8、0600、超过 2MB 截断）
  - 额度刷新每轮多打一行**汇总**：`查了 N / 不活跃跳过 N / 未到期或退避跳过 N / 失败 N` → **这四个数直接对应"为什么 429"的几种可能**：查了 8（全部）= 活跃判定没生效或都活跃（总量超限）；查了 1~2 = 活跃过滤生效；失败 8 = 全被限流
  - 额度相关的日志行加 **`[quota]` ASCII 标记** → Windows 控制台把 UTF-8 按 GBK 显示成乱码时，仍能用 `findstr quota` / `Select-String` 精确筛出这些行（时间戳、provider 名、HTTP 状态码、数字都是 ASCII）

### Tests
- `internal/quota`：每轮汇总行含四个分类计数（查了 / 不活跃跳过 / 未到期或退避跳过 / 失败）

### OpenSpec
- `serve-log-to-file`（归档：新增 `openspec/specs/daemon-lifecycle` 的「ccl serve records its log to a local file」要求）

### Compatibility
- 新增 `~/.cc-launcher/serve.log`（0600，可能含本机路径与 provider 名）
- 不改任何既有行为；只是把原本被丢弃的日志留下来

## [0.20.4] - 2026-11-06 — quota-on-demand-pool-consistency

### Fixes
- **手动刷新也要写给同池的所有 provider**：额度按 key 分，同一把 key 的多个 provider 引用**同一个额度池** → 它们的额度是同一个事实，必须同源。serve 的周期刷新本来就是一起写的（结果给所有引用该池的 provider），但**手动刷新**（`ccl quota --provider X --refresh`）只写了被点名的那个 → 同池的两个 provider 会显示同一把 key 的不同时刻数据
  - 真机实测（`minimax-m3` 与 `minimax-m3.1-flash` 共用同一把 key）：改前 `--refresh minimax-m3` 后两者 `fetched_at` 相差 2300 秒；改后同时更新
  - 已加回归测试锁住

### Tests
- `internal/quota`：手动刷新一个 provider → 同池的另一个也同时更新（`fetched_at` 与维度都一致）

### OpenSpec
- `quota-on-demand-pool-consistency`（归档：修改 `openspec/specs/provider-quota`——on-demand refresh 也必须让同池的 provider 记录到同一份结果）

### Compatibility
- 不改任何数据文件格式；`ccl quota` 的输出契约不变
- 仅让**同池** provider 的数据一致（不同池之间本来就无关）

## [0.20.3] - 2026-11-06 — quota-active-providers-only

### Fixes
- **serve 只刷新"最近有活动"的 provider，其余的一个请求都不发**：额度数据的唯一消费者是状态栏，而状态栏显示的是**当前会话那个 provider** 的额度 → 其余 provider 的额度数据**当前根本没人看**。但原先 serve 是**全量刷新**的，一轮把 8 个 provider 都查一遍 → **为了没人看的 7 份数据把厂商的额度接口打到 429**（实测，Windows 机器）
  - **活动信号取自 OTel**（零新增状态）：ccl 启动 Claude Code 时把 provider 名注入了 `OTEL_RESOURCE_ATTRIBUTES` 的 `ccl.provider`，Claude Code 的 OTel SDK 把它当 resource attribute 随 metrics 推给 `:4318` → **collector 解析每条 metrics 时就知道是哪个 provider**（`internal/collector/parser.go` 里已经在读这个属性）
  - serve 只查**最近 5 分钟内有 OTel 活动**的 provider。窗口取 5 分钟的依据：实测 Claude Code **每 60 秒**推一次 metrics（本机 telemetry.db：相邻间隔 60000/60001 秒）→ 窗口必须 > 60 秒，否则两次推送之间会被误判成"没人用"；5 分钟 = 4 个周期，容忍 3 次连续丢失
  - **用户离开超过 5 分钟 → 该 provider 停止被刷新 → 数据变旧 → 状态栏标 stale**（可见，不是静默失效）。"没人用就别查"正是这个意思
  - **`ccl quota --provider X --refresh` 不受此限制**：用户显式点名 → 无论 X 最近有没有活动都照查（`--refresh` 是 serve 没跑时的逃生舱）

### Fixes（实现过程中抓到的 bug）
- **"这轮没刷它"被当成"provider 被删了"**：刷新前按活跃度过滤 provider 列表，而 `Prune` 的 live 集合恰好取自这个过滤后的列表 → 不活跃的 provider 的额度条目被当残留清掉 → `ccl quota --provider X` 变成"没有记录"。已把「全部 provider」（Prune 的依据）与「本轮要刷的」（活跃名单）**拆成两个集合**

### Tests
- `internal/collector`：`Activity` 的标记与窗口判定（刚标记的算活跃、超窗口的不算、空 provider 名不记、并发安全）
- `internal/quota`：**不活跃的 provider 本轮不刷，但它的条目必须保留**（"这轮没轮到它" ≠ "provider 被删了"——真机验证时抓到的 bug）；一个都不活跃时零请求且所有条目保留
- `cmd/cc-launcher`：活跃名单的生成（只有活跃的进名单、没人活跃时名单为空、拿不到活动信息时**不过滤**）
- 真机（2026-11-06，本机 8 个 provider、其中仅 1 个有 OTel 活动）：重启 serve 后**只有活跃的那个被刷新**（`fetched_at` 变化），其余 5 个 `fetched_at` 不动（一个请求都没发），且 6 个条目**全部保留**

### OpenSpec
- `quota-active-providers-only`（归档：修改 `openspec/specs/provider-quota` 与 `openspec/specs/daemon-lifecycle`——刷新的对象改为"最近有活动的 provider"）
- `docs/provider-quota.md`：说明"只刷新最近有活动的 provider"（活动信号 = OTel、窗口 5 分钟）

### Compatibility
- **可见的行为变化**：不活跃的 provider（5 分钟无 OTel 活动）不再被刷新 → `ccl quota --provider X` 对它返回**退出码 1、没有输出**（之前有数据）。想立刻拿到它的额度用 `ccl quota --provider X --refresh`
- 不改任何数据文件格式；不改 `state.json`；`ccl quota` 的输出契约不变（维度列表 + 三种 kind + stale 语义都没动）
- **serve 重启后活跃度清空** → 要等下一次 OTel（≤60 秒）才恢复 → 期间不查任何 provider（保守；额度数据文件里的旧条目还在，状态栏显示旧值 + stale）
- Claude Code 启动的前 ~60 秒状态栏可能还没额度数据（要等第一条 OTel + 一个刷新周期）→ 回落 Claude Code 的 `rate_limits`（显示 `--`），**不影响启动**

## [0.20.2] - 2026-11-06 — quota-stale-and-backoff-pool

### Fixes
- **stale 在稳态下不再误报**：stale 的判据是「数据年龄 > 该 provider 的 refreshInterval」，而 `fetched_at` 只存到秒（向下取整）→ 数据年龄最多比真实值大 1 秒。阈值正好等于周期时，**每次刷新前约 1 秒会越过阈值** → 状态栏上的 `(stale)` 偶尔闪一下，而数据其实是新鲜的
  - 实测（2026-11-06，本机 6 个 provider，42 秒亚秒精度采样）：改前各 provider 的 age 峰值 **60.75~61.48 秒**、每分钟越线 4~8 次；改后峰值 **≤ 59.81 秒** → 不再越线
  - 阈值额外给 **1 秒容忍**——正好是取整误差的上界（`frac < 1`），而刷新耗时恒 > 0 → 真实年龄峰值恒 < 周期 + 1 秒 → 这个容忍能**完全**覆盖，不会引入新的误报窗口
- **退避状态改按额度池记录**：退避原先挂在 provider 名对应的条目上，但**限流是厂商针对那把 API key 的**（额度也是按 key 分的）→ 退避期间换了 key（= 换了额度池）时，新 key 也会被老退避拦住，直到退避结束才恢复
  - 现在退避记在数据文件顶层的 `backoffs` 段，key = 额度池哈希（`sha256(端点 + "\0" + API key)`）→ **换 key 自动绕过老退避**
  - 同一个池被多个 provider 引用时**只记一份** → 不会出现「同一个池，一半退避一半没退避」的分裂状态
  - **老数据文件的退避不丢**：v0.20.1 写在条目里的退避在读出时惰性迁移到对应池（写回时自然变成新格式 → 一次性自愈）
  - 刷新成功时**显式清除**退避（退避搬到顶层段后不再随条目重建自动清零）

### Tests
- `internal/quota`：退避按池生效（同一 provider 换 key 后**不受老退避影响**，仍会发出请求）；老数据文件的条目级退避被迁移到对应池（不丢）且条目里的旧字段被清掉；429 → 退避、下一轮跳过、退避时长翻倍并封顶 30 分钟、成功后复位
- `cmd/cc-launcher`：stale 判定——数据年龄 60 秒（周期 60）**不**标 stale、70 秒标 stale；`--refresh` 遇到退避中的 provider → 不发请求 + 提示剩余秒数 + 退出码 1
- 真机（2026-11-06，本机 6 个 provider）：老格式数据文件（v0.20.1 的条目级退避）升级后 → 内存里即被识别为「正在退避中（275 秒后可再试）」、写盘后落盘为顶层 `backoffs` 段且条目旧字段清空；正常刷新的 provider 的 age 峰值从 60.75~61.48 秒降到 ≤ 59.81 秒；处于退避中的 provider 仍正确标 `stale: true`（age 153 秒）

### OpenSpec
- `quota-stale-and-backoff-pool`（归档：修改 `openspec/specs/provider-quota`——stale 判定增加取整误差容忍、退避改按额度池记录）
- `docs/provider-quota.md`：数据文件结构补顶层 `backoffs` 段；stale 语义补「1 秒取整误差容忍」

### Compatibility
- 数据文件新增顶层**可选**段 `backoffs`；老版本 ccl 不认识会忽略（json 忽略未知字段）→ 退避状态失效（无害：会被重新限流并重新记录）
- v0.20.1 写在条目里的 `retry_after` / `backoff_seconds` 仍会被读出并迁移（**不丢退避**）；新写入的数据不再带这两个字段
- `ccl quota` 的输出契约**不变**（维度列表 + 三种 kind + stale 语义都没动）——本次只改判定精度与退避的记录粒度

## [0.20.1] - 2026-11-06 — quota-refresh-stagger

### Fixes
- **多 provider 的额度刷新不再撞厂商限流**：额度是**按 key 分**的——8 个 provider 用 8 把不同的 key 就是 8 个额度池，一轮必然 8 个请求。v0.20.0 里它们**同时打出去**，厂商侧的速率限制直接返回 **429**，而且**每一轮都打** → 8 个 provider 的额度全部变 stale，额度功能实际瘫掉（实测：8 个 iflytek provider，`ccl serve` 起来第一轮就 429）
  - **相位错开**：每个额度池在自己的刷新周期内占一个**固定相位**，相位由"同周期的一批池"均分（8 个 → 周期内每 7.5 秒一个）。**刷新周期长度不变**——刷新时刻 = 周期网格点 + 相位，相邻两次恰好差一个 `refreshInterval`（配 60 秒就是 60 秒，不是 1-2 倍）
  - 相位分配一次后**永久保持**（记在数据文件的 `next_at` 里，用 `next_at += interval` **递推**，不用"now + interval"重算——后者会把刷新耗时累积进周期、相位还会漂）。**serve 重启也保持**：重启后只有"相位已到"的池会被请求，不会一次性打一批
  - **轮内最小间隔**：首轮（还没分配相位）时请求仍密集 → 相邻两个请求之间强制间隔，缺省 500ms，可按 provider 配 `quota.minRequestGapMs`
  - **429 指数退避**：命中限流 → 自动把该 provider 的刷新间隔拉长（1min → 2min → 4min … 封顶 30min）。厂商给了 `Retry-After` 响应头就取它与退避时长的**较大者**
  - 退避状态**写在数据文件里** → serve 与 `ccl quota --refresh` 两个写者都遵守、跨 serve 重启也生效；**退避期间条目保留**（`fetched_at` 变旧 → stale 自动生效，用户看得出"数据不新鲜"而不是"额度没了"）；连续成功一次后复位
  - `ccl quota --refresh` **也遵守退避**（手动刷冲掉退避等于让限流持续），并提示还剩多少秒可再试
- **serve 的刷新 ticker 周期必须细于相位分辨率**：原先 ticker 周期 = 最小 `refreshInterval`（60 秒），而相位都以秒为单位分布在同一个 60 秒窗口里 → ticker 在窗口边界**一次性把所有到期的都叫醒** → 相位错开形同虚设。现在周期 = 最小周期 ÷ 该周期下的额度池数（**向下取整到整秒**，8 个 provider 配 60 秒 → 每 7 秒一次，每轮恰好一个到期）

### Tests
- `internal/quota`：相位分配（8 个同周期 provider → 相位互不相同且均匀分布、相邻间隔 ≤ 8 秒、跨周期边界也满足）；相位保持（`next_at` 递推不漂、错过周期后仍保持、新池落在周期网格上）；轮内间隔（相邻请求间隔 ≥ 配置值）；429 退避（下一轮跳过、退避结束后恢复、连续被限流则时长翻倍并封顶 30min、成功后复位）；被限流时**旧额度数据保留**（`fetched_at` 不变 → stale 生效）；`RateLimitError` 识别与 `Retry-After` 解析；老格式数据文件能被读出（新增字段为零值 → 退化成旧行为）
- `cmd/cc-launcher`：`--refresh` 遇到退避中的 provider → **不发请求** + stderr 提示剩余秒数 + 退出码 1
- 真机（8 个 provider 打到本地 mock 接口，实测请求时间戳）：首轮 8 个请求间隔 **0.502s**（轮内间隔）；之后每轮 **每 7.00s 一个**，各 provider 相位 0/8/15/23/30/38/45/53 秒互不相同；mock 返 429 后 → 被限流的 provider 记录退避（1min→2min 翻倍）、**旧条目保留**、退避期间**零请求**，退避到期的照常请求

### OpenSpec
- `quota-refresh-stagger`（归档：修改 `openspec/specs/provider-quota`——刷新不再"同一时刻打一批"，新增相位错开 / 轮内间隔 / 429 退避三条要求）
- `docs/provider-quota.md` 增补「刷新错开与退避」一节

### Compatibility
- 数据文件 `quota.json` 的条目新增三个**可选**字段（`next_at` / `retry_after` / `backoff_seconds`）——老版本 ccl 不认识会忽略（json 忽略未知字段），新版本读老文件时它们是零值 → 退化成 v0.20.0 的行为
- provider 配置新增可选的 `quota.minRequestGapMs`（不配 = 缺省 500ms）；`quota` 块其余字段与语义不变
- `ccl quota` 的输出契约**不变**（维度列表 + 三种 kind + stale 语义都没动）——本次只改刷新侧

## [0.20.0] - 2026-11-06 — provider-quota

### Features
- **能查到各家 provider 的额度了**：Claude Code 状态栏上那两个额度槽位（`5h` / `7d`）的数据来自 Claude Code 自己维护的 `rate_limits`——那是 **Anthropic 官方**的限流。走第三方模型时它拿不到数据，槽位就一直是 `--`，用户看不到配额还剩多少，只能等 429 报错才发现
  - 新增 **`ccl quota`** 子命令：显示 provider 的额度。**默认只读本地数据文件，一次网络都不发**（数据由 `ccl serve` 周期刷新写进 `~/.cc-launcher/quota.json`）
  - 输出是**额度维度列表**（`dimensions[]`），不是一个固定形状——各家额度形态完全不同：MiniMax 是 5h/7d 窗口、DeepSeek 是只有剩余额的余额（**没有分母，算不出百分比**）、讯飞那种 New API 部署是令牌总额度。固定成"5 小时 + 7 天"两个槽位**表达不了这个多样性**（只有月额度的厂商塞进去就是标签说谎）
  - 三种 `kind`：`window`（有周期 + 有分母，画条形图）、`quota`（无周期 + 有分母，条形图 + 绝对值）、`balance`（无分母，**只显示数字**）
  - **退出码分级**：`0` 读到额度 / `1` 没有记录（serve 没跑、还没刷新过）/ `2` 该 provider 没有额度接口（**纯离线可判**——读 provider 配置就知道）。消费方据此区分"这厂商没额度"和"数据还没准备好"
  - provider 三级回落：显式 `--provider` > 环境变量 `CCL_PROVIDER` > `state.json` 的 active provider
  - **`ccl quota --refresh`**：联网查一次 → 写回数据文件 → 照常输出（**不需要 serve 在跑**——serve 被 `ccl serve --stop` 关掉时的逃生舱）
- **额度刷新由 `ccl serve` 负责**（常驻进程，ccl 自动拉起、永不自动 idle 退出）：默认 **60 秒**周期、per-provider 可配，**启动即刷一轮**（跑完一次 `ccl` 就能读到数据）。**刷新频率与调用频率解耦**——状态栏命令实测生成过程中约每 300ms 调一次，读取侧不能有网络
  - 额度池按 **`(端点, key)` 去重**：额度是按 key 分的不是按 provider 名分的，共用一把 key 的 provider（`minimax-m3` 与 `minimax-m3.1-flash`）**一轮只发一次网络请求**，结果写进所有引用它的条目
  - **刷新失败只进 serve 日志，不写数据文件** → 旧条目保留、`fetched_at` 越来越旧 → **stale 自动生效**。额度不会因为一次网络抖动就变没（状态栏从数字跳回 `--` 会让人以为额度用光了）
  - 周期判定从**数据文件里的 `fetched_at`** 读（不是 daemon 的内存 map）→ `--refresh` 与 serve **天然互斥**，不需要文件锁
- **内置三个 adapter**：`minimax`（5h/7d 窗口）、`deepseek`（余额）、`newapi`（New API / one-api 系部署的令牌额度）。厂商差异（识别规则、端点推导、响应解析、成败判据）全部关在 adapter 里——三家的失败协议零交集（MiniMax 错误也返回 HTTP 200，判据在 body；DeepSeek 看 HTTP 状态码且错误体**可能是纯文本**；New API 看 body 的 `code`）
- **provider 配置新增可选的 `quota` 块**：`source`（选 adapter）/ `endpoint`（覆盖自动推导）/ `quotaPerUnit`（额度点换算）/ `displayUnit`（显示单位）/ `refreshInterval`（刷新周期，秒，缺省 60）。它是 **ccl 自己的元数据键**（与 `note` / `order` 同等），**不交付**给 Claude Code
- **额度查询走 provider 自己的网络路径**：`HTTP_PROXY` / `HTTPS_PROXY` / `NO_PROXY` 从**该 provider 的 `env` 块**取（不是 daemon 进程的环境）——provider 的 env 是经 `--settings` 交付给 Claude Code 的，daemon 从 ccl fork 继承的是用户 shell 的环境。**一个"必须走代理才能访问"的 provider，Claude Code 能用而额度查询会超时** → 两者必须走同一条路

### Fixes
- **明文 base_url 会给警告了**：provider 的 `ANTHROPIC_BASE_URL` 是 `http://` 时提示"API key 会明文传输"（**非阻断**）。ccl **不自动改写**用户的 base_url——那是静默改用户配置语义，ccl 只提示不替用户做主

### Tests
- `internal/quota`：`UsedPct()` 的各种边界（无分母 / 零分母 / 无限额度 / 有分母）与 label 的派生规则；三个 adapter 的端点推导与响应解析（正常 / 失败 / 边界：MiniMax 的 HTTP 200 错误体与 `general` 条目优先、DeepSeek 的纯文本错误体与 `is_available:false`、New API 的 `code:false` 与 401 `error` 对象）；重定向跟随且保留 `Authorization`；尾斜杠规范化；额度池去重（共用 key 只查一次）；周期判定（未到周期跳过、且 `fetched_at` 读的是**文件**不是内存 map）；数据文件的原子写（并发读不到半个文件）/ 0600 / 不含明文 key / 残留条目清理；`NO_PROXY` 命中直连、未命中走代理、小写形式同样生效
- `cmd/cc-launcher`：`quota` 块能被读到且**不出现在透传键里**、没配时为空、`refreshInterval` 缺省 60；明文 base_url 产生 warning 而 https 不产生；`ccl quota` 不带 `--refresh` **一次网络都不发**（strace 实测零 `connect`）、`--refresh` 失败不覆盖旧条目、无额度接口时退出码 2 且**不联网**
- 真机（2026-11-06，本机 6 个 provider）：`minimax-m3` 解析出已用 47% / 窗口 18000s / 周窗口 604800s；`minimax-m3` 与 `minimax-m3.1-flash` 共用 pool（哈希相同、`fetched_at` 相同）→ 一轮 3 次请求而非 6 次；`deepseek-v4` 解析出 CNY 余额且**无分母无百分比**；`iflytek-jlcao3` 的 `total_granted - total_used == total_available` 代数自洽、单位换算 ÷500000、端点无双斜杠；`claude-official` 退出码 2
- 真机 serve：启动即有第一份数据（不等 60 秒）、60 秒后自动再刷一轮（`fetched_at` 变化）；厂商接口故障时旧条目保留 + `stale: true` + 失败原因进日志，其余 provider 不受影响
- 真机端到端：pty 驱动真 Claude Code → 状态栏第二行从 `5h: -- | 7d: --` 变成 `5h: ██████░░░░ 55% -> 18:45 | 7d: ████░░░░░░ 38% -> 11/10 23:12`

### OpenSpec
- `provider-quota`（归档：新增 `openspec/specs/provider-quota`，修改 `daemon-lifecycle` 与 `provider-settings-passthrough`）
- 新增 `docs/provider-quota.md`：`ccl quota` 的用法与输出契约（维度列表 + 三种 kind + stale 语义）、数据文件由 serve 维护、支持的 adapter 与各自的 `source` 名、provider 配置里 `quota` 块的写法、**外部行为实测结论**（厂商改了字段怎么办）
- `provider-settings-passthrough` 的排除清单从 `note` / `order` 扩到 `note` / `order` / `quota`

### Compatibility
- provider 文件格式**不变**：不加新键也能用（MiniMax / DeepSeek 按 base_url 的 host 自动识别），`quota` 块整体可选；回滚 ccl 后 provider 配置里的 `quota` 块只是被忽略（无害，无需清理）
- `ccl quota` 是**新增子命令**，不影响既有子命令；`ccl --help` 与 shell 补全（bash / zsh / powershell）同步补上
- **状态栏侧两条分支不合并**：ccl quota 退出码 0 → 完全用 quota 的维度清单；非 0 → 保持今天 Claude Code 的 `rate_limits` 两个固定槽位（缺就显示 `--`）→ **Anthropic 官方 provider 的输出一个字节都不变**
- 状态栏脚本侧的 `execSync` timeout 设 **250ms**（Claude Code 状态栏有 300ms 去抖窗口且每次执行前 abort 上一次——超时 10 分钟不是瓶颈，300ms 窗口才是），任何失败**静默**回落

## [0.19.0] - 2026-11-05 — provider-name-in-statusline

### Features
- **当前 provider 的名字出现在环境变量 `CCL_PROVIDER` 里**：Claude Code 的状态栏（`statusLine`）拿到的 stdin JSON 里**没有 provider 信息**（只有模型名、目录、上下文用量、额度条），Claude Code 内部也没有"用了哪个 provider"的概念——provider 是 ccl 这一层的概念。于是状态栏上想显示"这个窗口连的是谁、用的哪个账号"只能靠猜
  - ccl 现在把本次选中的 provider 名（provider 配置文件名去掉 `.json`）放进环境变量 **`CCL_PROVIDER`**，值形如 `claude-official`、`minimax-m3-stliu14`
  - **两条通道**：`--settings` 交付对象的 `env` 块（主通道——命令行层压过用户 `settings.json` 的 env 块，也压过进程环境）+ 进程环境（冗余第二通道）
  - **变量不存在 = 这个会话不是 ccl 起的**（用户直接跑了 `claude`）；ccl 永远不会交付空值，"缺席"与"空串"可区分
  - 值是**原值**：不是 provider 的 `note`（个人备忘，实际样本里是人名），也不是 endpoint（多个 provider 可以连同一个 endpoint 但用不同账号——名字能区分，endpoint 不能）
  - **ccl 不接管你的 `statusLine` 配置、不分发状态栏脚本**——渲染成什么样是你自己的事。消费方渲染前记得剥掉 ANSI 转义序列并限长（provider 名来自文件名，理论上可含控制字符）
  - 完整契约见 `docs/provider-name-env.md`——`CCL_PROVIDER` 是**对外契约**，改名 = breaking change

### Tests
- `cmd/cc-launcher`：交付的 env 块含 `CCL_PROVIDER` 且值 == provider 名；provider 自己的 env 块写了同名键时 ccl 的值覆盖它；进程环境里有冗余一份；没有 provider 时**不交付这个键**（不是空串）；同一 provider 连续两次构建产出逐字节相同
- **契约守卫测试**：变量名固定为 `CCL_PROVIDER`，且**不能带凭证特征**（`TOKEN` / `KEY` / `SECRET` / `PASSWORD`）——Claude Code 的 `CLAUDE_CODE_SUBPROCESS_ENV_SCRUB` 会把凭证类变量从子进程环境里删掉，带凭证特征的名字会被误伤、特性静默失效
- 真机（真 ccl + pty 驱动 TUI → 产出交付文件 → 真 claude 消费该文件 → 探针 statusLine 读自己的 env）：statusLine 子进程读得到 `CCL_PROVIDER=test-prov`；对照组（交付里没有 env 块）读不到；`CLAUDE_CODE_SUBPROCESS_ENV_SCRUB=0/1` 两种配置下都读得到（`=1` 时凭证确实被剥离）

### OpenSpec
- `provider-name-in-statusline`（归档：新增 `openspec/specs/provider-name-in-statusline`）
- 新增 `docs/provider-name-env.md`：`CCL_PROVIDER` 的完整对外契约（变量名、值的语义、两条通道、缺席语义、消费方的清洗责任、改名的代价）
- `docs/claude-code-settings-merge-semantics.md` 增补「子进程的环境」一节：**statusLine / hooks / MCP 到底能看到哪些环境变量**的实测结论——settings `env` 块可见、父进程环境可见、**`OTEL_` 前缀的变量被剥离**（前缀规则，且与 scrub 开关无关）、scrub 会剥凭证类变量、statusLine 用 `/bin/sh -c` 执行、每次刷新新起进程。这一节也是"为什么不能复用 `OTEL_RESOURCE_ATTRIBUTES` 里的 `ccl.provider` 来显示 provider 名"的答案

### Compatibility
- provider 文件格式不变：不加新键、不改老配置；回滚 ccl 后 `CCL_PROVIDER` 只是不再被注入（消费方读到 `undefined`，无害，无需清理）
- 用户在 `~/.claude/settings.json` 的 `env` 块里手写同名 `CCL_PROVIDER` 会被 ccl 的值覆盖（`--settings` 层优先级最高）——**这是有意的**：避免用户手写的陈旧值冒充当前 provider
- 消费方需要注意：`statusLine` 每次刷新都是新进程，`process.env` 现读现用——不要把这个值缓存到会话级

## [0.18.0] - 2026-10-30 — provider-settings-passthrough

### Features
- **provider 文件的顶层键现在会跟着 provider 一起生效**：此前**只有 `env` 块**被交付，写在顶层的 `model` / `permissions` / `hooks` / `outputStyle` 等键被**静默丢弃**——没有报错、没有警告，Claude Code 照常按默认跑。按 `requirement.md` 里"提供商配置要和 claude code 的本身的配置结构一样"去写这些键的用户，会得到一个"配了但永远不生效"的陷阱
  - 顶层键（除 ccl 自己的 `note` / `order` 元数据）按 Claude Code 的 settings 结构**原样**进 `--settings`，与 env 块、OTel 环境、launch 上下文在同一个 settings 对象里
  - **列表类键取并集**（`permissions.allow` 等）：provider 的规则与用户 `settings.json` 里的规则**并存**，不是替换（Claude Code 的官方语义，实测确认）
  - **`model` 键额外作为 `ANTHROPIC_MODEL` 放进交付的 env 块**——真机实测：`ANTHROPIC_MODEL` 环境变量压过任何文件里的 `model` 键，而用户 `settings.json` 的 env 块又压过进程环境，**只 setenv 进程环境是不够的**（用户 settings.json 里一个同名键就能压掉它），env 块是唯一同时压过两者的通道
- **`ccl provider validate <name>`**：手改 provider 文件后自查配置能不能被 Claude Code 接受（列出 env 键数、顶层透传键、逐条报错）
- **`ccl provider --list` 的标注**：配置有误的 provider 显示 `⚠️ 配置有误: <哪个键> <期望什么类型>`；带顶层透传键的显示 `（N 个透传键）`
- **TUI 里选之前就能看到配置问题**：provider 列表直接标 `⚠️ 配置有误`，不用选完走到启动那一步才发现

### Fixes
- **交付前校验 provider 配置，把"静默失效"变成"启动前报错"**：Claude Code 的 settings 校验粒度是**整个文件**——一个已知键的类型写错（如 `"model": {...}`），Claude Code 会**丢弃整个 settings 文件**（`These settings files did not load…`），**provider 的凭证跟着一起消失**，Claude Code 静默退回用户自己的 provider，而 ccl 一个字都不说
  - 现在 ccl 在**启动前**校验并拒绝启动，指出是哪个键、期望什么类型
  - **未知顶层键不拦**（Claude Code 自己也是静默忽略）——Claude Code 升级新增的键不会导致 ccl 突然拒绝启动
  - 校验在 **ccl 侧**完成：Unix 上 launcher 用 `syscall.Exec` 替换进程，之后没有观察 Claude Code 输出的时机
  - 已知键类型表来自官方 settings-reference（Claude Code CLI 2.1.308）
- **Claude Code 不支持 `--settings` 时明确报错**，而不是让 provider 静默失效：启动前探测一次（结果按可执行文件的路径 + 大小 + mtime 缓存，命中即跳过）

### Refactor
- 交付逻辑从 TUI 里抽成 `buildLaunchOptions`——TUI 是交互式的，"选完 provider 到底交付了什么"原本没法测；抽出来之后整条交付链路都有测试覆盖
- 新增 `internal/settingsschema`：Claude Code settings 顶层键 → 类型白名单 + 校验器（未知键放行、已知键类型错阻断、数组坏元素剔除 + 警告）
- **进程环境里的 provider 副本重新定位**：它是给 daemon 转发用的（forwarder 读进程环境的代理变量），**不是** provider 生效的保障——用户 `settings.json` 的 env 块压过进程环境，这份副本压不住用户的同名键。provider 生效靠的是 `--settings` 这条通道

### Tests
- `internal/settingsschema`：已知键类型错 → 报错；未知键 → 放行；数组坏元素 → 剔除 + 警告；`env` 里的非字符串值 → 不阻断（实测 Claude Code 自己会转成字符串）；白名单自检
- `cmd/cc-launcher`：交付内容端到端（交付文件含 env 与顶层透传键、不含 `note`/`order`、argv 无明文凭证、文件 0600）；`model` 键进 env 块；配置类型错 → 不产出 `--settings` 参数；`--settings` 支持性探测（支持 / 不支持 / 缓存命中 / claude 换了重新探测）
- `internal/cli`：`ccl provider validate`（合法 / 类型错 / 不存在）与 `provider --list` 的透传键标注
- 真机（真 claude + 假 API 服务器）：provider 的凭证**赢过**用户 settings.json 里的同名键（请求 auth 头是 provider 的 token）；`model` 经 env 块交付后**赢过**用户 settings.json 的 `env.ANTHROPIC_MODEL`（请求里的 model 是 provider 的值）；只 setenv 进程环境时**输**给用户 settings.json 的 env 块
- 真机：`ccl provider validate` 对类型错的配置报错并以退出码 1 退出；`ccl provider --list` 提前标出 `⚠️ 配置有误`

### OpenSpec
- `provider-settings-passthrough`（归档：`openspec/specs/provider-settings-passthrough`、`provider-settings-load-guard` 新增；`claude-settings-delivery`、`provider-settings-injection` 修改）
- 新增 `docs/claude-code-settings-merge-semantics.md`：Claude Code `--settings` 的合并语义、优先级与校验粒度的**实测结论**（外部行为的事实基础，Claude Code 升级后要重验）

### Compatibility
- provider 文件格式**向后兼容**：只有 `env` 的老 provider 文件行为不变；回滚 ccl 后新增的顶层键只是被忽略（无害，无需清理）
- `ccl provider --list` 输出多了标注（`⚠️ 配置有误` / `（N 个透传键）`）；若脚本解析该输出需注意
- 新增 `ccl provider validate <name>` 子命令（不影响既有子命令；名字叫 `validate` 的 provider 仍可用 `ccl provider validate` 切换）

## [0.17.0] - 2026-10-29 — provider-env-via-settings

### Fixes
- **选的 provider 现在一定生效**：provider 的 env 此前走 **setenv（进程环境）** 注入——而进程环境是 Claude Code 优先级**最低**的通道（`~/.claude/settings.json` 的 `env` 块会压住它）→ 用户在 settings.json 里手写过任何 `ANTHROPIC_*`（公司模板 / 脚本 / 教程留下的），**在 ccl 里选的 provider 就完全不生效**。这与"配一个独立提供商"的目的直接冲突：**配了等于没选**
  - **provider 配置的主通道改成 `--settings`**（与 OTel 配置、launch 上下文**同一个 settings 对象**）：Claude Code 的优先级是 `--settings` > `settings.json` > 进程环境 → **ccl 配置的键赢**
  - **进程环境里也保留一份**（低优先级）：daemon 的 forwarder 用 `http.Client` 默认 Transport → `ProxyFromEnvironment` → 读进程环境的代理变量；daemon 是 fork 出来的（继承 ccl 的环境）→ provider 配了代理时，转发到远程 collector 才走得通
  - **ccl 没配的键不碰**：provider 里没有的 `ANTHROPIC_MODEL` 之类，settings.json 的手写值继续生效（settings.json 里也没写才轮到进程环境）
  - 用户手写的 `ANTHROPIC_*` 会被当前 provider 覆盖——**这是本程序的目的**（不提示）
  - 真机验证：settings.json 里手写 `ANTHROPIC_BASE_URL=stale` + `ANTHROPIC_AUTH_TOKEN=sk-stale` → 实际请求打到 provider 的端点、auth 头是 provider 的 token

### Security
- **provider 的 token 不再出现在进程命令行里**：Unix 上 `--settings <JSON>` 是命令行参数，而 `/proc/<pid>/cmdline` 权限是 **0444（同机任何用户可读）** → 明文凭证暴露。改用文件载体后，argv 里只有一个路径（真机验证：argv 里明文 token 出现次数 = 0）

### Refactor
- **`--settings` 的载体改成「可复用的常驻文件」**（两个平台统一）：
  - 位置 `~/.cc-launcher/cache/`，目录 0700、文件 0600
  - 命名 `settings-<sha256(内容)[:16]>.json` —— **内容哈希**：
    - 同样内容 → 同一个文件（**复用**，不是每次启动留一个）
    - 不同内容 → 不同文件（**并发启动各读各的**——固定名实测会串：A 写到 B 的 provider = 用错账号）
    - 同名即同内容 → **写入幂等**（已存在且内容一致就直接复用、不重写；Windows 上也就不会撞上"文件被 claude 占用 → 覆盖失败"）
  - **常驻不删**，启动时清掉 mtime 超过 **1 年**的 `settings-*.json`
  - Unix 的 launcher **不用改**：不需要"退出时删文件"——`syscall.Exec` 替换进程本来就没有"退出"那一刻（旧的 `opts.Cleanup` 在 Unix 上一直是 no-op）
  - Windows 不再删文件、不再用 pid 唯一名 → 与 Unix 同一套策略

### Tests
- `cmd/cc-launcher`：载体（哈希命名 / 复用幂等 / 目录 0700 + 文件 0600 / 内容完整 / 1 年清理阈值 / argv 无明文）、provider env 读取（异常输入不炸）、交付语义（**ccl 配了的赢、没配的不出现**）
- 真机（pty 驱动真 TUI + 假 claude）：交付内容含 provider 的 `ANTHROPIC_BASE_URL` / `ANTHROPIC_AUTH_TOKEN` / `HTTP_PROXY` + OTel key + launch 上下文，**全在一个 env 块**；argv 只有路径
- 真机（真 claude + 假代理服务器）：`--settings` 里的端点 / 凭证 / 代理**三者全部生效**（此前只有 OTel 键验证过）

### Compatibility
- **`--settings` 参数的值从内联 JSON 变成文件路径**——若有脚本解析 ccl 传给 claude 的命令行，需注意
- **provider 配置的优先级反转**：settings.json 里手写的 `ANTHROPIC_*` 不再压住 ccl 选的 provider
- 新增 `~/.cc-launcher/cache/` 目录（含 provider 凭证，0600）；可以整个删掉，ccl 会重建
- `launcher.Options.Cleanup` 字段删除（唯一用途是删临时文件，现在文件常驻不删）
- db schema / 看板 / 鉴权 / 顶层子命令 / daemon 转发链路全部不变

### OpenSpec
- archive `provider-env-via-settings` (2026-10-29)

## [0.16.1] - 2026-10-29 — otel-metrics-only-takeover

### Fixes
- **logs / traces 不再被 ccl 意外拦截**：v0.16.0 把 OTel 接管搬进 `--settings` 时**接管了两个端点**——per-signal metrics 端点 + **兜底端点** `OTEL_EXPORTER_OTLP_ENDPOINT`。兜底端点是"总配置"：**logs / traces 在没有 per-signal 端点时也走它**。而 daemon 是 metrics-only 的（`/v1/logs` `/v1/traces` 只回 200，不解析也不转发）→ 接管兜底端点 = 把用户的 logs / traces 一起劫持进 daemon **静默丢弃**。ccl 的用量统计只涉及 metrics 一个信号 → **只接管 metrics**，兜底端点键不再交付
  - **metrics 拦截不受影响**：per-signal metrics 端点**总是**被交付，而 OTel 规范规定 per-signal 端点**优先于**兜底端点 → metrics 一律到本地 daemon（哪怕用户配了远程兜底端点）
  - **logs / traces 回到用户自己的配置**：配了 per-signal logs/traces 端点 → 直达那个端点；只配了兜底端点 → 走兜底端点直达远程 collector，**不再经 daemon**
  - ⚠️ **更正 v0.16.0 的设计说法**：把"接管兜底端点"称作 metrics 拦截的兜底是错的——metrics 拦截从头到尾只靠 per-signal 端点，接管兜底端点**没有收益、只有一个副作用**。这个错误在 v0.16.0 的 design D2 与本文档里都写了，本次一并纠正
  - 真机验证（假远程 collector + 真 daemon + 真 claude）：collector 收到 `POST /v1/logs`（Claude Code **直发**，不经 daemon）+ `POST /v1/metrics`（**daemon 转发**）；daemon 落库仍带 provider / cwd

### Tests
- `cmd/cc-launcher`：`buildChildOtelEnv` 新增专项用例——**兜底端点永不交付**（无论用户配没配）；既有交付策略 / 转发目标 / 遗留清理用例同步
- 真机：交付给 Claude Code 的 `--settings` env 块里确认**没有**兜底端点键

### Compatibility
- **行为变化**：如果你在 v0.16.0 上配了兜底端点指远程 collector 且开着 `OTEL_LOGS_EXPORTER`，那些 logs 之前是被 ccl 的 daemon **吞掉**的；现在恢复为直达你的 collector
- 交付给 Claude Code 的 `--settings` env 块里不再有 `OTEL_EXPORTER_OTLP_ENDPOINT` 键（其余 4 个 OTel 键 + `OTEL_RESOURCE_ATTRIBUTES` 不变）
- 转发目标解析（仍读你的兜底 / per-signal 原值作为转发目的地）、daemon 侧代码、遗留清理规则、db schema / 看板 / 鉴权 / 顶层子命令全部不变

### OpenSpec
- archive `otel-metrics-only-takeover` (2026-10-29)

## [0.16.0] - 2026-10-28 — otel-endpoints-via-settings

### Refactor
- **OTel 端点接管从"改写 `~/.claude/settings.json`"改为"走 `--settings` 参数"**：v0.15.3 只把 launch 上下文（provider / cwd / 端点 host）搬进了 `--settings`，OTel 端点接管仍然靠改写用户的配置文件。两个通道语义不一致，而"改文件"是**机器全局**的副作用：
  - **裸 `claude` 被劫持**：settings.json 的 `env` 块对本机**所有** Claude Code 进程生效 → 直接敲 `claude`（不走 ccl）的会话也往 ccl 的 daemon 推 → 统计里留下一堆 provider / cwd 全空的"未知"会话
  - **用户文件里长期躺着两份历史**：live 值 + `CC_ORIG_*` 备份键，得靠 `ccl serve --restore` 手工收拾
  - **Windows 用户反馈的"settings.json 覆盖进程环境"问题**，根因正是"改文件 vs 传参"——同一个解法（`--settings`）已经用于 launch 上下文，端点接管现在也用上
- **6 个 OTel key 全部通过 `--settings` 的 `env` 块交付**（与 launch 上下文**同一个** settings 对象）：
  - 两个端点键（`OTEL_EXPORTER_OTLP_ENDPOINT` / `OTEL_EXPORTER_OTLP_METRICS_ENDPOINT`）**接管**成本地 daemon 地址——`--settings` 优先级高于 settings.json，所以你的原值不用动也能被接管
  - `OTEL_METRICS_EXPORTER` / `OTEL_EXPORTER_OTLP_PROTOCOL` / `CLAUDE_CODE_ENABLE_TELEMETRY`：你自己写过就**尊重**（= 不交付这个键 → settings.json 的值继续生效），没写才由 ccl 补默认值
  - `OTEL_LOGS_EXPORTER` **永不交付**（daemon 不解析 logs，隐私靠 daemon 架构保证）
- **转发目标改由进程环境投递**：ccl 从 settings.json 读出**用户自己配的**端点，写进自己的进程环境 `CC_ORIG_OTEL_EXPORTER_OTLP_ENDPOINT` / `FORWORD_OTEL_EXPORTER_OTLP_METRICS_ENDPOINT`（fork daemon 时被继承）→ **daemon 侧代码与 otel-receiver spec 一个字没改**。没有对应端点时变量**不设置**（不留占位值）
- **删掉"控制权交接备份"整套机制**（`isUnderCclControl` + 交接边界的 `Manager.Backup()`）：它只因为要改文件才存在——不写文件就没有交接这回事

### Features
- **一次性清理旧版遗留**：升级后第一次跑 ccl，自动把旧版 ccl 留在 settings.json 里的痕迹收拾干净——备份值还原回原 key、删掉 ccl 注入的默认值、删掉 `CC_ORIG_*` / `FORWORD_*` 备份键；**用户自己写的键一律不动**。清理前备份到 `~/.cc-launcher/backups/`，失败只警告不阻断启动；**只跑一次**（标志记在 `~/.cc-launcher/state.json`）
- **`ccl serve --restore` 语义收敛**：从"撤销 ccl 当前的接管"改成"清理**旧版 ccl** 留下的痕迹"（幂等）。新版 ccl 不写 settings.json → 没有"当前接管"可撤销

### Fixes
- **转发到远程 collector 的目标不会退化成 localhost**：万一清理没跑成（settings.json 不可写等），读取转发目标时**备份键优先于被改写的 live 键** → 转发目标仍是用户的真原值，而不是旧版改写后的 `localhost:4318`（后者会让用户的公司 collector 静默收不到数据）

### Tests
- `cmd/cc-launcher`：交付策略（接管 / 尊重 / 永不交付 logs）、转发目标解析（per-signal 优先、遗留备份键优先、缺失时不设值）、遗留清理三条规则（还原 / 自我备份删除 / 无备份默认值删除）、幂等、用户自有键与非 string 值不动、**settings.json 不被改写**（字节级对比）、清理只跑一次
- `cmd/cc-launcher`（launchctx）：OTel 端点与 launch 上下文**合并进同一个 `--settings` 对象**（只含 env 块）
- smoke 测试同步：首跑不改用户文件、旧版痕迹清理一次、restore 语义

### Compatibility
- ⚠️ **行为变化：裸 `claude`（不走 ccl）的会话不再被 ccl 记录**。因为 ccl 不再往 settings.json 写全局端点，Claude Code 没有端点就根本不导出。**你自己配了 `OTEL_EXPORTER_OTLP_ENDPOINT` 的话，裸 claude 照旧发给你自己的 collector，只是不再经过 ccl 的 daemon**。历史数据里已有的"未知"会话仍在（不会回填）
- ⚠️ **行为变化：老版本 ccl 留在 `~/.claude/settings.json` 里的 OTel 痕迹会被自动清理**（升级后第一次跑 ccl）。你自己的端点会被**还原**（不是删除）；ccl 注入的默认值与备份键被删掉。**如果你的 `OTEL_METRICS_EXPORTER` / `OTEL_EXPORTER_OTLP_PROTOCOL` 恰好等于 ccl 的默认值**（`otlp` / `http/protobuf`，也是 OTel SDK 自己的默认值），它们也会被删——功能上无差别（SDK 默认值相同），但你的文件会变
- `ccl serve --restore` 不再撤销"当前接管"（当前接管不再落盘）；它只清理旧版遗留，幂等
- **转发到远程 collector 的链路不变**：daemon 仍读 `CC_ORIG_OTEL_EXPORTER_OTLP_ENDPOINT` / `FORWORD_OTEL_EXPORTER_OTLP_METRICS_ENDPOINT` 两个进程环境变量，优先级与 loopback 防环行为都不变
- db schema / 看板 / 鉴权 / `ccl stats` 的 flag 与输出格式 / 顶层子命令列表全部不变

### OpenSpec
- archive `otel-endpoints-via-settings` (2026-10-28)

## [0.15.3] - 2026-10-28 — launch-context-settings-injection

### Fixes
- **Windows 上 `ccl stats` 的 PROVIDER 列恒空**：Claude Code 的 `~/.claude/settings.json` 里若已设 `OTEL_RESOURCE_ATTRIBUTES`（公司模板 / 旧脚本 / 别的教程），settings.json 的 `env` 块优先级**高于进程环境** → ccl 注入的 launch 上下文被**整体顶掉** → provider 维度恒空。2026-10-28 实测复验：settings.json 写 `X=2` + 进程环境写 `X=1` → Claude Code 实际拿到 `2`。**修复**：launch 上下文的注入通道从**进程环境**改为 Claude Code 官方参数 **`--settings`**（优先级实测：`--settings` > settings.json > 进程环境），绕开被覆盖的那一层
  - **用户的 settings.json 里有没有那个 key 都不再影响 ccl 的注入** → 之前"检测到就降级 + 警告"的行为**删除**（那条警告说的是"provider / 项目维度将为空"，实际只有 provider 维度真空——project 维度还有 jsonl 兜底，文案本身也是错的）
  - **用户原有的属性值不丢**：注入值 = 「settings.json 里的原值」+ 「ccl 的三个上下文属性」，合并而非替换；ccl 的同名 key 以 ccl 为准
  - **不改用户的 `~/.claude/settings.json`**：`--settings` 只作用于本次启动的进程 → 直接 `claude` 启动的会话**不受影响**（继续靠 jsonl 兜底拿 cwd，provider 显示"未知"）
  - 进程环境那条注入**保留**为冗余第二通道（settings.json 没设该 key 时仍然生效；万一某个 Claude Code 版本不认 `--settings` 还有一道防线）
- **转发给远程 collector 的 payload 里不再含 ccl 的三个属性**：`ccl.provider` / `ccl.cwd` / `ccl.provider_endpoint` 是本地记账（描述"这次 ccl 启动用了什么"），对远程 collector 没价值，还可能泄露本机工作目录 → daemon 转发前剥掉它们，远程收到的资源属性与你没装 ccl 时一致。**本地 `telemetry.db` 仍保留这三个键**（CLI 的 provider 列兜底要用）
  - ⚠️ **实测踩坑**：Claude Code 的 OTel SDK 把 `OTEL_RESOURCE_ATTRIBUTES` 的内容**同时**放进 Resource 的 attributes **和每个 data point 的 attributes** → 只剥 resource 那一处，datapoint 里那份会原样转发出去。两处都剥才是完整的（单测只覆盖了 resource 那一处，是端到端验证抓出来的）

### Features
- **`ccl` 启动 Claude Code 时会带一个 `--settings` 参数**（内容形如 `{"env":{"OTEL_RESOURCE_ATTRIBUTES":"<合并值>"}}`，只含 `env` 一个字段，不影响 settings.json 的其它设置）
  - **Unix**：内联 JSON 字符串（`syscall.Exec` 直传 argv，不经 shell → 双引号安全，且不产生临时文件）
  - **Windows**：写临时文件（`os.TempDir()`，权限 0600）→ `--settings <path>`。**必须用文件**：`launcher_windows.go` 走 `cmd /c claude ...`，cmd.exe 会把 JSON 的双引号当参数分隔符剥掉 → 内联 JSON 会被拆坏。文件在 claude 退出后由 ccl 删除
- `ccl stats` 的 PROJECT / PROVIDER 列在上述场景下**恢复有真值**（真机验证：settings.json 故意设冲突值 `team=platform` → daemon 仍收到 `ccl.provider` / `ccl.cwd` / `ccl.provider_endpoint`，且用户的 `team=platform` 也在）

### Tests
- `internal/launcher`：`Options.ExtraArgs` 被正确拼进 argv
- `cmd/cc-launcher`：注入值合并逻辑（用户原值保留 + ccl 同名 key 覆盖）、additional settings 的 JSON 形状（只含 env 块）、settings.json 不被改动
- `internal/collector`：转发前剥除——resource attrs 与 datapoint attrs **两处**都剥、用户的键保留、metric 本身（名 / 值 / session.id）不受影响、畸形 payload 不 panic 且按原样转发

### Compatibility
- **`ccl` 启动 Claude Code 的命令行多了一个 `--settings` 参数**——若有脚本解析 `ccl` 的输出或包裹 claude 调用，需注意
- **转发给远程 collector 的 payload 内容变了**：不再含 `ccl.provider` / `ccl.cwd` / `ccl.provider_endpoint`（语义上更接近"没装 ccl"的状态）。若你的远程 collector 依赖这三个键做聚合，需要另找来源
- **`~/.claude/settings.json` 里已设 `OTEL_RESOURCE_ATTRIBUTES` 的用户**：不再有任何警告或降级——注入照常生效，provider / 项目维度有真值
- db schema / 看板 / 鉴权 / `ccl stats` 的 flag 与输出格式全部不变

### OpenSpec
- archive `launch-context-settings-injection` (2026-10-28)

## [0.15.2] - 2026-10-27 — web-backfill-to-serve

### Refactor
- **`ccl web --backfill` 挪到 `ccl serve --backfill`**：`ccl web` 的 flag 此前是 `--rotate`（吊销 token）/ `--backfill`（回填历史 cwd）/ `--open`（开浏览器）——三个动作里**只有前两个跟看板有关**（`--backfill` 修的是 `sessions.cwd`，是 daemon 的数据维护动作，与看板页面无关，只是恰好共用同一个 `telemetry.db`）。用户想补历史数据却要先想到"web"这个看板入口，名字与动作对不上。现在 `ccl web` 只剩**关于看板本身**的三个动作（打印 URL / 吊销 / 打开），回填归位到 `ccl serve`
  - `ccl serve` 现有 4 个 flag（`--stop` / `--restore` / `--status` / `--restart`）**全部是"一次性动作后立即返回"的 daemon 生命周期 / 维护动作**——`--backfill` 正好是同一类，进同一个互斥组语义一致，不引入新类别
  - 为什么不是新增顶层 `ccl backfill`：那会让顶层命令从 5 个变成 6 个，与本次要解决的问题（顶层命令别 proliferate）背道而驰
  - 为什么不是 `ccl stats --backfill`：`ccl stats` 是**只读**的查询面，回填是**写**动作；往只读命令里塞写操作会破坏"ccl stats 不写任何东西"的心智模型
  - **顶层子命令数不变**（仍是 `serve / stats / web / provider / mode` 五个），看板的挂载方式、db schema、HTTP 契约全部不变

### Tests
- 新增 `cmd/cc-launcher/backfill_test.go`（常规测试，非 smoke）：`ccl serve --backfill --stop` / `--status` 报互斥错误（exit 非 0 + stderr 说明）；`ccl web --backfill` 报 unknown flag
- smoke 测试同步：web 的补全候选断言改为 `--rotate / --open`（不再含 `--backfill`）；新增"web 补全不含 `--backfill`"、"serve 补全含 `--backfill`"两条
- 真机验证：`ccl serve --backfill` 真跑两次，resolved / failed 计数一致（幂等）；`ccl web --backfill` exit 1 + "flag provided but not defined: -backfill"；`ccl web` / `ccl web --help` 不受影响

### OpenSpec
- archive `web-backfill-to-serve` (2026-10-27)

### Compatibility
- **破坏性变更**：`ccl web --backfill` 不再被识别（报 `flag provided but not defined: -backfill`，exit 1）。**不做别名兼容**——两个位置并存会让"到底哪个是对的"变成新的困惑源。新位置是 `ccl serve --backfill`（行为完全不变：不限量、幂等、不改 schema、打印 resolved / failed 计数）
- `ccl serve` 的互斥 flag 组从 4 个变成 5 个（`--stop / --restore / --status / --restart / --backfill`）；`ccl serve --backfill --status` 现在报互斥错误（一个写数据一个读状态，确实不该同时给）
- `ccl web --help` 与 `ccl __complete web ""` 的 flag 列表少一条 `--backfill`；`ccl serve --help` 与 `ccl __complete serve ""` 多一条 `--backfill`
- db schema / 顶层子命令列表 / 看板的 URL 与鉴权方式全部不变

## [0.15.1] - 2026-10-27 — web-stats-group-fixes

### Fixes
- **看板的「会话数」在分组查询下报的是分组数，不是会话数**：`/api/stats` 的 `totals.sessions` 直接用了 `len(主查询行数)`——`group=provider` 时那是 provider 个数（实测 2），不是窗口内活动的会话数（实测 6）。`group=session`（默认）时两者恰好相同，所以这个 bug 只在用户主动切分组时暴露。修复：新增 `stats.CountSessionsInWindow`（按**消费时刻** `metrics.captured_at` 计数，与 detail 行的口径一致；窗口起点与主查询对齐），单独数一次
- **看板的 provider 占比在 `group=project` / `group=model` 时归因错误**：占比原本复用主查询行里的 provider 列——这两种分组下每行是**一个分组**（一个 project / 一个 model），行的 provider 列只是该分组里**任意一个** provider，于是整个分组的用量被错误归到其中一个 provider 上（实测：`group=project` 时 provider 只剩 2 项、其中一项占比 100%）。修复：`group=project` / `group=model` 时单独跑一次按 provider 的聚合查询；`group=session`（每行一个 session，内存里按 provider 分组 == 真聚合）与 `group=provider`（主查询本身就是 provider 聚合）仍复用主查询，**不多查一次**
  - 修复后四种分组下 provider 占比完全一致（口径与 CLI 的 `--by-provider` 一致）

### Tests
- 补两条 web 单测锁死上述两个 bug：`group=provider` 时 `totals.sessions` 必须是会话数（4）而不是分组数（3）；`group=project` 时 provider 占比必须有 3 项且份额之和为 1
- 修测试库的样本：新增一条与 s1 同 project 但**不同 provider** 的 session，让"project 分组里的 provider 不唯一"这个前提成立（否则测试数据碰巧掩盖了 bug）

### Compatibility
- **db schema / CLI flag / JSON 字段名全部不变**；只改 `/api/stats` 的两个**数值口径**（`totals.sessions` 与 `providers[]` 的份额）——v0.15.0 的看板在这两项上是错的

## [0.15.0] - 2026-10-27 — web-usage-stats-ui

### Features
- **用量看板：浏览器里看 token / cost（`ccl web`）**。看板挂在 daemon **已监听的 :4318** 上（`/ui` + `/ui/<asset>` + `/api/stats`），**不新开端口、不新增进程**——页面随 daemon 生死，`ccl web` 负责把 daemon 拉起来。页面内容：KPI 卡片（各类 token / 总 cost / 会话数）、按时间桶的 token 堆叠柱 + cost 折线（**两个独立面板、两个独立 y 轴**，不做双轴图）、按项目 / 提供商 / 模型的 token 与 cost 占比、会话明细表（列与终端表一一对应）；支持窗口切换（24h / 7d / 30d / 90d）、三个维度的筛选、手动刷新、30s 自动刷新（可关）。前端资源用 `go:embed` 内嵌进二进制：**零新依赖**（无前端框架、无 CDN 图表库，图表是手写 inline SVG），离线可用。配色取自 dataviz 参考调色板并跑过 `validate_palette.js`（浅色 4 槽全项通过，aqua/yellow 对浅色底对比度 < 3:1 → 按 relief 规则配了「表格视图」切换与条形末端直接标数值）；浅色 / 深色两套**各自选定**（不是自动反色），系统偏好与页面内主题按钮都支持
- **`ccl web` 子命令**：打印带 token 的看板 URL（本机 LAN IP + 127.0.0.1 两个，daemon 没跑会先 fork 并等就绪，daemon 起不来也照样打印 URL 并报告失败）；`--rotate` 轮换 token（旧 URL 与旧 session 立即失效）；`--backfill` 触发**不限量**的历史 cwd 回填；`--open` 用系统默认浏览器打开（`xdg-open` / `open` / `cmd start` 分平台）
- **看板鉴权**：token 是 32 字节随机 hex（64 字符），存 `~/.cc-launcher/web-token`（权限 `0600`，原子写 tmp+rename，首次启动生成、已存在则原样保留）。访问 `/ui?token=<tok>` → 常量时间比对 → 种 HttpOnly + SameSite=Lax 的 session cookie → **302 重定向到不带 token 的 `/ui`**（token 不留在地址栏 / 浏览器历史 / Referer 里）。cookie 值是 `<签发时间>.<hex(HMAC-SHA256(key=token))>`，**不含 token 明文**，7 天有效；因为签名 key 就是 token，**轮换 token 即吊销全部旧 cookie**（daemon 每次请求重读 token 文件 → 轮换无需重启 daemon）
- **`ccl stats` 新增 model 维度**：`--by-model`（按模型聚合）、`--model <子串>`（按模型过滤）、`--provider <子串>`（按提供商过滤）。三个过滤都在 **SQL 层**（`AND s.model LIKE ?` / `AND s.provider LIKE ?`），保证 totals == Σ rows（事后过滤聚合行做不到这点）。`--provider` / `--model` / `--project` 可任意组合
- **provider / 项目维度从"恒空"变成"有真值"**（本次最底层的变化）。Claude Code 的 OTel payload 里**没有** cwd 也没有 provider，所以 ccl 走两条路补：
  - **launch 上下文（主路径）**：`ccl` 启动 Claude Code 时把当次的 provider 名 / 工作目录 / provider 端点 host 写进**子进程环境**的 `OTEL_RESOURCE_ATTRIBUTES`（`ccl.provider` / `ccl.cwd` / `ccl.provider_endpoint`），Claude Code 的 OTel SDK 随 metrics 推送为 **resource attributes**，daemon 直接取。这是**逐次 launch 的真值**——provider 是"这次启动用的哪个 provider"的快照，不是"当前配置的 provider"。**刻意不写 `~/.claude/settings.json`**：那里的 `env` 会被所有 `claude` 进程继承，直接 `claude` 启动的会话会继承"上一次 ccl 的 cwd"，反而造出假数据
  - **jsonl 兜底**：payload 无 `ccl.cwd` 时（直接 `claude` 启动的会话、上下文机制出现之前的历史行），用 `session.id` 反查 `~/.claude/projects/*/<session-id>.jsonl`，**只取第一条带顶层 `cwd` 的记录**（prompt 内容不读、不存、不进日志），取到即停。查不到 → 留空（正常状态，不是错误）
  - **历史回填**：daemon 启动时后台回填 `cwd = ''` 的行（每次启动最多 500 行，**不阻塞**端口监听），`ccl serve --backfill` 可显式不限量补齐（v0.15.0 时该命令是 `ccl web --backfill`，v0.15.2 挪到 serve）。回填是**数据驱动幂等**的（只处理空行，不用 `PRAGMA user_version` 一次性标记），跑两次结果一致，之后新建的空行仍可被后续回填补上

### Fixes
- **`ccl stats --by-provider --by-project`（组合）此前必然失败**：`buildSessionStatsSQL` 的 `groupExpr` 在多维分组时展开成**逗号分隔的两列**，`SELECT %s AS session_id` 因此多出一列，与 `rows.Scan` 的 11 个目标列对不上 → 扫描报错。改为**单列表达式**（`cwd × provider` 拼接）+ `GROUP BY s.cwd, s.provider`，组合分组现在真的能出多行
- **`ccl stats --help` / `ccl web --help` 此前会以 exit 1 收场并打印 Go flag 的 usage 列表**：`flag.ErrHelp` 被当成普通错误 return 出去了（`ccl stats --help` 一直如此）。现在自己接管 help：打印本命令的用法说明并 exit 0；flag package 的 usage 噪音改为丢弃（真解析错误仍原样返回）
- **`sessions` 表新增 `provider_endpoint` 列**走**显式幂等迁移**：`PRAGMA user_version` 1 → 2，`ALTER TABLE ADD COLUMN`（先查列是否存在，存在则跳过）——只加列，不动其它列、不删行、不丢数据
- **session 行的 `provider` / `cwd` / `provider_endpoint` 改成"空值不覆盖非空"**（`CASE WHEN excluded.<col> <> '' THEN excluded.<col> ELSE sessions.<col> END`）：后续不带 `ccl.*` 的 export 不会再把已知维度抹掉；后到的非空值能补上先前的空字段
- **`providerName()` 的兜底先看 label `ccl.provider`**：resource attrs 已自动合进 metric 的 labels，历史数据（provider 还没写进 sessions 表时）也能显示 provider 名

### Tests
- 新增 `internal/launchctx`（percent-encode / 合并 / 端点 host 提取）+ 单测：空格 / 逗号 / 中文 / 超长四种路径，断言输出只含 unreserved 字符与合法 `%XX`、超长属性被省略、decode 后与原值逐字节一致、用户已有属性值保留且 ccl 同名 key 以 ccl 为准
- 新增 `internal/sessiondir`（session id → cwd 反查）+ 单测：命中 cwd / 文件缺失 / 无 cwd 字段 / 损坏文件 / 路径穿越拒绝 / **断言 prompt 内容不进结果**；实现用 `json.Decoder` 的 token 流逐个跳过非 cwd 的值，不把整条记录反序列化进 map
- 新增 `internal/web`（token / session cookie / API）+ 单测：token 文件首次生成（64 位 hex + 0600 权限）、已存在则原样保留、错 token → 401 且不种 cookie、正确 token → 302 + `Location` 不含 token、cookie 可访问 API、**轮换后旧 cookie 失效**、未知 window / group → 400、provider 过滤生效、`group=provider` 生效、**响应里不出现 labels 的值**（主机指纹 / arch / os 版本）
- 新增 collector 单测：带 `ccl.*` 的 payload → session 行三字段落库；不带 `ccl.*` → 三字段为空且**不报错**；空值不覆盖非空；后到的非空值补上空字段；老库启动后新列存在、旧行不丢、重复启动不重复加列；resolver 解析成功才写 cwd、解析失败不影响写行、payload 带 `ccl.cwd` 时 resolver 结果不生效；回填只补空行、幂等、不改 schema
- 新增 stats 单测：按 model 分组 / 按 model 过滤 / 过滤后 totals == 行和 / `--by-model` 与 `--model` 可组合 / 按 provider 过滤 / `--provider` 与 `--project` 可组合 / **`--by-provider --by-project` 组合可用**
- 新增 cmd 层单测：注入 launch 上下文后 **settings.json 的 `env` 里不含 `ccl.*` 也不含 ccl 追加的 `OTEL_RESOURCE_ATTRIBUTES`**（用户的 key 原样保留）；settings.json 已设 `OTEL_RESOURCE_ATTRIBUTES` 时不注入并降级
- 新增 smoke 测试：`ccl --help` 列出 `web`、`ccl web --help` 打印三个 flag、`ccl __complete ""` 含 `web`、`ccl __complete web ""` 输出 web 的 flag、`ccl __complete stats --` 含 `--provider`
- **前端资源守卫**：`internal/web` 加两条测试——三个资源必须内嵌且非空；`app.js` 用 `node --check` 过语法检查（环境无 node 时跳过）。意义：看板完全由 JS 驱动，`app.js` 一旦有语法错误，页面会**静默空白**（HTML 正常返回、JS 不执行），没有任何 Go 单测能发现这类故障——本次就是靠这个守卫抓到了首个版本的语法错误
- 真机端到端：注入上下文的真实 Claude Code 会话 → daemon 收到带 `ccl.provider` / `ccl.cwd` / `ccl.provider_endpoint` 的 payload → `telemetry.db` 里该 session 三个字段都是真值（percent-encode 正确解码回明文）
- 浏览器实测（Playwright）：桌面 / 380px 窄屏均渲染正常，**窄屏页面不产生横向滚动**（宽表在自己的容器里滚）、浅色 / 深色主题均可读、30s 自动刷新实测生效（40s 内发出 2 次请求）、快速连切窗口时**迟到的旧响应不会覆盖当前视图**（AbortController）、`24h` 窗口给 24 个 hourly 桶、`--day` 语义的 daily 桶一致

### OpenSpec
- archive `web-usage-stats-ui` (2026-10-27)

### Compatibility
- **`ccl stats` 的 `PROJECT` / `PROVIDER` 列从"恒空"变为"有值"**（修复，非破坏）。变化来源：新会话来自 launch 上下文，旧会话来自 jsonl 兜底回填。**实测本机 48 条 session 里 31 条回填出了真实 cwd**（其余是 Claude Code 已清理的旧会话，按"未知项目"处理）。依赖旧输出（空 PROJECT 列）做对照的脚本需重算
- **`ccl stats` 新增三个 flag**（`--by-model` / `--model` / `--provider`）；既有 flag 的语义与输出格式不变
- **`ccl stats`（不带 `--day`）的 JSON 形状不变**：`ByModel` / `Model` / `Provider` 只进查询层，不进 JSON 输出
- **db schema 变更**：`sessions` 表新增 `provider_endpoint TEXT NOT NULL DEFAULT ''`（`PRAGMA user_version` 1 → 2，幂等 `ALTER TABLE ADD COLUMN`）。旧 binary 读新库会忽略该列，新 binary 读旧库会自动补列——**不丢数据、不动其它列**
- **新增文件 `~/.cc-launcher/web-token`**（权限 `0600`）：旧 binary 不认识它，留着无害
- **新增顶层子命令 `ccl web`** + 顶层 `--help` 的子命令列表多一行；`ccl __complete` 的顶层候选多 `web`
- **`ccl stats --help` / `ccl web --help` 现在 exit 0 并打印本命令的用法说明**（此前打印 Go flag 的 usage 列表并 exit 1）
- ⚠️ **已知风险（既存，非本次引入）**：同一个 `:4318` 上的 **OTel ingest 端点（`/v1/metrics`）仍无鉴权**——daemon 绑 `0.0.0.0`，同局域网的任何设备都能往里灌伪造 metrics。本次只给 UI 路由加了 token 保护，ingest 端点保持原样
- ⚠️ **provider 是"启动时的快照"**：provider 文件改名后，历史 session 仍显示旧名（标签语义，不是 bug）；**直接 `claude` 启动的会话 provider 恒空、显示「未知」**——ccl 不会拿"当前配置的 provider"去回填历史会话

## [0.14.1] - 2026-10-21 — windows-release-tooling

### Features
- **scoop 更新不再报"有进程在运行"**（改的是 `wzx-xle/scoop-bucket` 的 manifest）：scoop 卸载时用 `test_running_process` 检查**路径在 `scoop\apps\cc-launcher\` 下**的进程，有就直接报 `The following instances of "cc-launcher" are still running. Close them and try again.` —— 而 OTel daemon（`cc-launcher.exe serve`）是**常驻**的， exe 就在那个目录里 → 所以"每次更新都提示"。manifest 加 `pre_uninstall` hook（在 scoop 的进程检查**之前**执行）：先 `ccl serve --stop` 优雅停 daemon（顺带清 pid 文件），再强杀 app 目录里残留的 cc-launcher 进程（Windows 上 launcher 是父进程、`cmd.Run()` 等 claude 子进程 → 会话期间也在），最后 sleep 让文件句柄释放。⚠️ scoop 的 `pre_uninstall` 用的是**安装目录里存的 manifest 副本**（`installed_manifest`），不是 bucket 的当前 manifest → **v0.14.0 这一次更新仍需手动 `ccl serve --stop` 一次**，装上 v0.14.0 之后所有更新自动生效
- **Windows 上也能完成发布流程的最后一步**（`bin/bump-scoop.ps1`，与 `bin/bump-version.ps1` 对称）：scoop 用户就是 Windows 用户，但发布流程的"更新 scoop manifest"这步只有 bash 版（`build.sh bump-scoop`），而它依赖两个 Windows 上默认没有的东西——`zip` 命令（Git Bash 不带）和 `python3`（Windows 自带的 `python3.exe` 是 Microsoft Store 的 App Execution Alias，会弹商店）。新增 PowerShell 版，**只用内置能力**（`Invoke-RestMethod`），不需要 Git Bash / python3 / gh；hash 同样取自 release body 的 `sha256` marker（不打本地 zip——它是 verify-only，且本地 zip 的 hash 物理上不可能等于 release 的）。**刻意不用 `gh`**：gh 没有官方 Windows 版，Windows 用户得靠 scoop/choco 装；python 更通用
  - Windows 实机（用户 2026-10-21 反馈）另修两个 PS 5.1 专属的坑：① **.ps1 必须带 UTF-8 BOM**——PS 5.1 读无 BOM 的 .ps1 按 Windows-1252 解码 → 中文注释乱码 → 语法错误（PS 7 默认 UTF-8 无 BOM，**在 PS 7 上测测不出来**）；② **PS 5.1 的 `>` 重定向产出 UTF-16LE**（`Out-File` 默认编码 Unicode）→ 写出来的不是 UTF-8 JSON → 新增 `-OutFile` 参数，由脚本自己按 UTF-8 无 BOM + LF 落盘
  - 配 `internal/release/psscript_test.go` 守卫 BOM / CRLF：`.ps1` 行尾由 `.gitattributes`（`*.ps1 text eol=crlf`）固定，但**任何在 Linux 上用普通工具编辑 .ps1 的动作都可能悄悄破坏 BOM/CRLF**（Python 通用换行转换会把 CRLF 变 LF）→ CI 变红
- **`build.sh bump-scoop` 的 stdout 之前不是纯 JSON**：`cross_build` 的"==> 交叉编译 …"日志走 stdout，混进了 manifest 输出 → `> cc-launcher.json` 写出来的不是合法 JSON（以前靠人工裁剪）。现在两脚本统一契约：**stdout 只出 manifest JSON，进度/警告/错误全走 stderr**；两平台 stdout **字节完全一致**（同一 md5）
- **README 补 Windows 开发章节 + 澄清"打包"的三层含义**（本地编译产物 ✅ / 发到 GitHub Release 的 zip 只有 CI 能做且本地复现不了 / 更新 scoop manifest）：Windows 用户按需求选工具（写代码直接用 `go build`/`go test`，不必装 Git Bash；打 tag 用 `bin/bump-version.ps1`；bump scoop 用 `bin/bump-scoop.ps1`）
- **release 流程有了可测试的分层验证手段**（`docs/release-smoke-test.md`）：此前 release 逻辑全部埋在 `.github/workflows/release.yml` 的 inline python/shell 里**零测试覆盖**，且仓库**PR 阶段零 CI**——2026-10-21 一次发版连续踩三个 workflow bug，每个都要"推 tag → 现场炸 → 手工修 release"。现在：
  - `internal/release`（新包）：CHANGELOG 版本段提取 + SHA256 marker 解析，带单测覆盖 2026-10-21 实际踩到的每个坑（版本号 `v` 前缀 / 正则缺行首锚点误匹配正文 / CHANGELOG 写法与提取器漂移 / marker 新旧两种格式）；`cmd/release-notes` 是给 workflow 与 `build.sh` 共用的 CLI，**消除两处解析逻辑各自漂移**
  - `.github/workflows/ci.yml`（新）：push main / 提 PR 自动跑 `go build` / `go vet` / `go test ./...` / **多时区 `go test`** / `go test -tags smoke ./...` + `actionlint` + **用仓库真实 `CHANGELOG.md` 跑一遍提取器**（CHANGELOG 写法漂移的哨兵）
  - `release.yml` 的 `workflow_dispatch` 从**半残**改成真能用的 dry-run：新增 `dry_run`（默认 true）/ `version` 两个 input，dry-run 完整构建 + 打包 + 算 hash + 提取 CHANGELOG 段并全部打印，**不创建 release、不上传资产、不改 release body**（此前 dispatch 时 `ref_name` = 分支名 → `gh release create main --verify-tag` 必挂，"手动触发测试"这条路是断的）
  - `docs/release-smoke-test.md` 补**执行环境矩阵**：本机（+08 时区 / 装了 claude / 真实 HOME / API 限流）与 CI runner（UTC / 无 claude / 干净 HOME / 有 token）的差异表 + 四条硬规则（测试不依赖本机程序、不依赖真实 HOME、时区敏感逻辑多时区验证、调 API 带 token）

### Fixes
- **Windows zip 里的 `ccl.cmd` 改用 CRLF 行尾，并收敛成单一来源**：`.cmd` 是 cmd.exe 读的批处理文件，Windows 惯例（也是 cmd.exe 自己写出来的）是 **CRLF**；而 v0.14.0 及之前的 zip 里是 **LF**——那是 bash heredoc 的默认行为，且**这个 shim 从未在真 Windows 上执行过**（CI 只构建、不运行产物；`launcher_windows_test.go` 因 build tag 在 CI 上永远编译不到）。cmd.exe 的行解析在 label / goto / 块结构（`(` `)`）上有已知的 LF 坑，改成显式 CRLF 更稳。同时把 shim 的**两份实现**（release workflow 的 heredoc + build.sh 的 `ccl_cmd_shim` 函数）合并成一份：字节统一放在 `internal/release/shim.go`，release workflow 与 `build.sh` 都通过 `cmd/release-notes windows-shim` 取——避免再出现"两处各写各的、必然漂移"（与本次修掉的 marker 解析漂移同源）。改动会改变 zip 内容 → **下一个版本的 zip hash 会变**（scoop manifest 的 hash 一律取 release body 的 marker，不受影响）。**注意：v0.14.0 已发布的 zip 里 ccl.cmd 仍是 LF**（该修复在下一版生效；LF 版大概率能跑——就 2 行、无 label/goto/块结构，但确实从未在真 Windows 上执行过）
- **release workflow 的 job 间竞态导致 Windows zip 挂不上 release**：`windows-amd64` job 的两个 body 注入步骤（inject CHANGELOG / append SHA256 marker）跑在 `upload release assets` **之前**，却假设 release 已存在——而 release 是由 5 个 matrix job 里**谁先跑完谁创建**（`softprops/action-gh-release` 在各 job 末尾）。v0.14.0 实测踩中：windows job 抢在其它 job 之前跑 → `gh api /releases/tags/v0.14.0` 404 → job 失败 → `upload release assets` 步骤**根本没执行** → release 上只有 4 个 tar.gz、**缺 `cc-launcher-windows-amd64.zip`**，body 为空。修复：
  - 新增 `ensure release exists` 步骤（body 注入前显式保证 release 存在，`--verify-tag` 防建错 tag），body 注入不再依赖 job 间执行顺序
  - `upload release assets` 步骤**前移到** body 注入之前——资产是核心产出，body 只是展示层；body 注入再失败也不影响资产上传
  - 顺带确认 `softprops/action-gh-release` 更新已有 release 时 body 取 `workflowBody || existingReleaseBody`（未传 body 输入 → 保留已有 body）→ 其它 matrix job 后续 update 不会冲掉已注入的 CHANGELOG 段 / hash marker
- **`build.sh bump-scoop` 的取 hash 链路在本机必失败**：`fetch_release_zip_hash_gh_api` 未认证调 GitHub REST API，而未认证限流是 **60 req/hr**、本机出口 IP 是共享的 → 额度经常被打满，返回 `API rate limit exceeded` → 3 次重试全失败 → 拿不到 marker → bump-scoop 直接退出。修复：自动取 token（`GITHUB_TOKEN`/`GH_TOKEN` 环境变量 → `gh auth token` → 匿名兜底）并带上 `Authorization` + 显式 `User-Agent`，认证额度 5000/hr；顺带把 marker 提取从 `grep -oP`（GNU 专有，macOS 自带 BSD grep 不支持 → 在 macOS 上恒失败）换成可移植的 `grep -o` + BRE 区间 `\{64\}`
- **release body 的 CHANGELOG 段注入从来就没生效过**：`VERSION` 取自 `github.ref_name`（`v0.14.0`，**带 v**），提取正则是 `## \[v?` + version + `\]` → 只能匹配 `## [v0.14.0]`，而本仓 CHANGELOG 标题格式是 `## [0.14.0]` → **永远匹配不上** → v0.12.0 ~ v0.14.0 的注入全部静默 skip（用户打开 release 页面只看到一个 HTML 注释，看不到任何内容）。修复：先剥掉 version 的前导 `v`，`v?` 保留 → `## [0.14.0]` 与 `## [v0.14.0]` 两种写法都命中；且"文件在但段落找不到"从静默 skip 改为**直接 fail**（静默 skip 正是这个 bug 藏了三个版本的原因；`CHANGELOG.md` 文件本身不存在时仍 warning + skip）。正则另加**行首锚点**（`^## \[...` + 标题后必须行尾/空格）——否则 CHANGELOG 正文里出现的字面量（例：本文档自己描述这个 bug 时写的 `## [v0.14.0]`）会被当成标题，抽出半段散文写进 release body

### Compatibility
- **Windows zip 的内容变了**（`ccl.cmd` 从 LF 改成 CRLF）→ **zip 的 SHA256 与 v0.14.0 不同**。scoop manifest 的 hash 一律取 release body 的 `sha256` marker → 更新 manifest 时自动带上新 hash，无需人工干预；但**任何按 v0.14.0 的 hash 做校验的地方（缓存、镜像源）都会失配**
- **`build.sh bump-scoop` 的 stdout 契约变了**：之前 stdout 里混着 `==> 交叉编译 …` 的进度日志，manifest JSON 只能靠人工裁剪才能用；现在 **stdout 只有 manifest JSON**，进度/警告/错误全走 stderr。解析旧 stdout 输出的脚本需要改成只取 stdout
- **`ccl` 本身的 CLI flag / 输出格式 / db schema 全部未变**；本版本只影响**发布产物内容**与**发布工具链**，不影响 ccl 的运行时行为

## [0.14.0] - 2026-10-20 — stats-session-start-time-fix

### Fixes
- **`sessions.started_at` 记的不是 session 起始时刻，而是"最后一次 OTLP export 到达 daemon 的时刻"**：`internal/collector/parser.go` 建 session 行时用 `time.Now()`（= batch 处理时刻），`internal/collector/store.go::insertSession` 用 `INSERT OR REPLACE` 每次 export 整行覆盖 → 最终 `started_at` = 该 session 最后一次 export 的时刻。实测本机 43/43 session 的 `MAX(metrics.captured_at) == sessions.started_at`（误差 < 1s），以 `claude_code.session.count` 的时间戳为真值时 **25/41（61%）** 的 session 偏晚，最大 **64,479 秒 ≈ 18 小时**。后果：① 跨天 session 的 token 在 daily 桶里全堆到最后活跃那天；② `WHERE s.started_at >= since` 按"最后 export 时刻"划窗 → 数天前开始、今天仍在跑的 session 把**全生命周期** token 一次性计入。与 Anthropic 侧逐日对账偏差**双向且巨大**（实测 0.07x ~ 4.76x，非系统性倍数）。修复：
  - `parser.go`：`Session.StartedAt` 改取真实 session 起始时刻——优先 `claude_code.session.count` metric 的 `captured_at`（session 创建时刻的权威观测），无它时回退同 batch 内该 session 最早的 `captured_at`；**不再用 `time.Now()`**
  - `store.go::insertSession`：`INSERT OR REPLACE` → `INSERT ... ON CONFLICT(id) DO UPDATE`，其中 `started_at = MIN(sessions.started_at, excluded.started_at)`（只降不升，后续 batch 永远推不前），其余列（`ended_at` / `provider` / `cwd` / `model`）保持"后续 batch 覆盖"语义
  - `store.go`：新增 `backfillSessionStartTimes` + `PRAGMA user_version` 驱动的一次性历史回填（`COALESCE(session.count 的 MIN(captured_at), metrics 的 MIN(captured_at))`），修正**全部历史** db 的 `started_at`；没有任何 metric 的 session 行原样保留（不写 NULL、不删行）；回填幂等，每个 db 只执行一次
- **daily 桶的归桶键从 `s.started_at` 改为 `m.captured_at`**（按**消费时刻**归集，与 hourly 统一）：跨天 session 的 token 按实际消费日分布到各天，不再全堆在开始那天——这是逐日偏差的主因。桶表 `SESSIONS` 列**仍按 `s.started_at` 归桶**（"该时段开始了多少个 session"），与 token / cost 列（"该时段消耗了多少"）是两个独立的量，语义各正、不可混为一谈
- **detail 视图的窗口过滤从 `s.started_at >= since` 改为 `m.captured_at >= since`**：按用量发生时刻划窗，与 OTel 侧"按 API 调用发生时刻归集"口径一致；窗口外没有活动的 session 不再出现
- **`--day N` 时 detail 的 `since` 对齐到最旧桶那天的本地 00:00**：原实现 detail 覆盖 `[now-Nd, now]`、桶覆盖 `[todayStart-(N-1)d, todayStart]`，两者错开约一天 → detail totals ≠ Σbucket rows。对齐后两者完全重合（`--day 7` 恰好 7 个 daily 桶）
- **`bucketSkeleton` 的天数计算改四舍五入**：`(todayStartMs-sinceMs)/24h` 的向下取整在**有夏令时的本地时区**（春季调时）会少算一天、少一桶；四舍五入保证 `--day N` 恒定 N 个桶

### Compatibility
- **`ccl stats`（不带 `--day`）的 session 行语义变更：从"session 全生命周期用量"改为"窗口内用量"**——一行只累加 `captured_at` 落在窗口内的 metric。窗口前开始、窗口内仍在消耗的 session 仍会出现（`STARTED` 列仍显示真实起始时刻，可能早于窗口），但只显示窗口内消耗的 token；窗口外活动的 session 不再出现。理由：统计工具的默认视图应当是"这段时间用了多少"，而不是"这些 session 一辈子用了多少"；后者可由不带时间窗的独立查询提供（本次不做）。依赖旧口径做对照的脚本 / 手工数字需重算
- **`--json` 的 `since` 字段值会变早**：`--day N` 时从"7 天前的同一时刻"改为"最旧桶那天的本地 00:00"（最多早 1 天）；不带 `--day` 时不变（仍是 7 天前，不做午夜对齐）
- **db 列结构 / CLI flag / JSON 字段名 / 表格格式全部不变**；无 schema 迁移，只用 `PRAGMA user_version` 从 0 → 1 标记一次性回填已执行
- **历史数据立即生效**：桶视图按 `metrics.captured_at` 归集，对**全部历史**立即正确；`sessions.started_at` 经 daemon 启动时的一次性回填修正（`STARTED` 列随之修正）

### OpenSpec
- archive `stats-session-start-time-fix` (2026-10-20)

## [0.13.3] - 2026-10-18 — release-notes-changelog-injection

### Features
- **GitHub release 页面用户视觉上能看到 CHANGELOG 段**：`softprops/action-gh-release` create release 时 body 是空的，windows-amd64 job 末尾只 append `<!-- sha256:auto-hash:HEX -->` 一个 HTML 注释——用户打开 release 页面看不到任何内容。修复：windows-amd64 job 内新增独立 step `inject CHANGELOG [v0.X.Y] section to release body`（跑在 append-hash step 之前），用 python 从仓库根 `CHANGELOG.md` 提取 `## [v0.X.Y]` 段（H2 + 后续内容到下一个 `## [` 之前，含 H3 子段 Refactor / Fixes / Features / OpenSpec 等），`gh release edit --notes-file` 写入。CHANGELOG 段找不到时 stderr warn + skip（不 fail workflow），append-hash step 仍跑。最终 release body = `<CHANGELOG 段>\n\n<!-- sha256:cc-launcher-windows-amd64.zip:HEX -->`。

### Refactor
- **hash marker 改带文件名**：`<!-- sha256:auto-hash:HEX -->` → `<!-- sha256:cc-launcher-windows-amd64.zip:HEX -->`（`auto-hash` token 替换为真实 zip 文件名），build.sh `fetch_release_zip_hash_gh_api` regex 同步改通用格式 `sha256:[^:]+:\K[a-f0-9]{64}(?=\s*-->)` 向前兼容 v0.12.0 ~ v0.13.2 旧 marker。

### OpenSpec
- archive `release-notes-changelog-injection` (2026-10-18)

## [0.13.2] - 2026-10-18 — stats-day-no-detail-table

### Fixes
- **`ccl stats --day N` 砍 detail 表，只输出桶视图**：`--day` 路径原本在桶聚合表前还打一份 session 明细（`FormatTable`） + `Window since: ... Group by: ...` 头，是 v0.12.0 加 `--day` 时遗留的 UX bug——用户传 `--day` 的语义是"看 hourly/daily 趋势"，不关心每个 session 明细（要明细用 `ccl stats` 不传 `--day` 即可），detail 把桶表顶到屏幕底部看不见。本次：
  - `cmd/cc-launcher/statscmd.go::runStatsWithQuery` `--day != -1` 分支：删 detail 头 + `FormatTable` 调用 + 空行；只剩 `(no data in window ...)` hint（detail 空时）+ 桶聚合表
  - `smoke_test.go` sub-test `a` / `b` 加"无 `Window since:` / `Group by:` / `STARTED`" 断言
  - `--day` 缺省路径（detail-only）**不动**；`--json` 输出 shape **完全不动**（`sessions` + `totals` + `bucket_rows` + `bucket_totals` 全保留）
  - base spec `time-buckets` Requirement 1 改文字：明确"`--day N` MUST print ONLY the bucket table, NOT a preceding detail table"；Scenario 加"stdout does NOT contain `STARTED` / `Window since:` / `Group by:`"

### OpenSpec
- archive `stats-day-no-detail-table` (2026-10-18)

## [0.13.1] - 2026-10-18 — stats-clock-injection

### Fixes
- **`ccl stats` smoke test 跨日期边界稳定**：`internal/stats` 包对时钟不可控（`QueryStats` / `QueryBucketSummary` / `DefaultSince` 硬编码 `time.Now()`），smoke test `TestStatsTimeBuckets` 顶层 `collector.OpenStore.WithClock` 注入 2026-09-30 17:30 mock today 但 stats 路径走真实 today，expected dates `09-24..09-30` 在真实 today 跨过 9 月底后必然 fail（v0.12.0 起 pre-existing bug）。修复：
  - `stats.Query` struct 新增 `Clock func() time.Time` 字段（nil = fallback `time.Now`，向后兼容）
  - `QueryBucketSummary` 签名加 `nowFn func() time.Time` 第 4 参数（nil = fallback `time.Now`）
  - `QueryStats` 内部 `time.Now()` 全部走 `q.now()` / `q.Clock` 注入
  - `cmd/cc-launcher/statscmd.go` 抽 `runStatsWithQuery(base stats.Query, args)` 内部函数，`runStats` 改为 thin wrapper（main.go 调用不变）
  - smoke test 10 个 sub-test 全部走 `runStatsWithQuery(stats.Query{Clock: nowFn}, args)`，与 collector store 共享 mock today

### OpenSpec
- archive `stats-clock-injection` (2026-10-18)

## [0.13.0] - 2026-10-16 — stats-bucket-tokens-column-numeric

### Refactor
- **`ccl stats --day N` 桶聚合表 `TOTAL_TOKENS` 列改数字合计**：原用 20 字符 Unicode 柱（`▏▎▍▌▋▊▉█`，最右 8 半块字符集 + 零值 `·` 占位 + partial `⏳` 后缀 + TOTAL 行 `─── (total)` 横线）展示每桶 token 合计。改为 `humanizeTokens(IN+OUT+CACHE_CRE+CACHE_READ)` 数字列（`2.50K` / `150` / `0`），与 IN/OUT/CACHE 列同形态；零值桶天然 = `"0"`，partial ⏳ / 横线 separator 全删。hourly 模式的 `BUCKET` 列末尾 `*` partial marker 保留（与柱无关）。spec `time-buckets` Requirement 1 / 4 与对应 Scenario 同步改文字；archive 合并到 base spec。

### Compatibility
- `--json --day N` 输出**字节级不变**（`bucket_rows` / `bucket_totals` 仍是原始 int64 + 4 位 cost），JSON 消费者零影响。文本消费者：原正则 grep `TOTAL_TOKENS` 列的 `█` / `⏳` 等柱字符的脚本需更新；该列文本 shape 已变、文本本就是 human-readable、不可作 stable API。

### OpenSpec
- archive `stats-bucket-tokens-column-numeric` (2026-10-16)

## [0.12.0] - 2026-10-14 — tui-mode-default-marker + windows-ccl-detach-rollback

### Features
- **TUI 权限模式页默认项视觉变更**：默认项行首 dim `[*]` 标识（原行尾 "默认" tag 移除），与提供商选择页对齐。`renderModeView` marker 三态逻辑（`[ ]` / dim `[*]` / 亮 `[*]`）跟 `renderProviderView` 同构；cursor 行依然用 `cursorStyle` 整行高亮，dim `[*]` 仅在默认项不在 cursor 行时可见。无 state.json schema / CLI / launcher 改动。

### Fixes
- **Windows 上 Claude Code 收不到任何键盘事件（含 Ctrl+C）**：v0.11.1 (`9f9c110`) 引入的 detach 设计让 ccl 启动 Claude Code 后立即 `os.Exit(0)`，但 Windows console 的 input 是 kernel-managed 结构化事件流（不是 Unix 那种 generic byte stream），由 kernel 在 foreground process 持有该 console 时把 keystroke 投递到 console input queue。ccl 立即退 0 后 PowerShell prompt 立即抢回 interactive read 状态，在 Claude Code 完成 Ink TUI 初始化（几百毫秒到几秒）之前从 console input queue 截走所有 keystroke —— Claude Code 进入 read state 时 input queue 永远为空，连 Ctrl+C 也无效（Ctrl+C 是 console event 走同一路径）。撤回 detach 设计，恢复 v0.11.0 之前的 `cmd.Run()` 同步 wait + `os.Exit(exitErr.ExitCode())` 透传 exit code 行为。任务管理器中 `cc-launcher.exe` 会重新出现于 Claude Code 整个生命周期（v0.11.0 已知状态），作为 v0.11.1 detach 的反向 trade-off。
- **`build.sh <subcmd>` 失败 → 无限递归**：commit `2a8d1a5` 把 `build.sh` 函数 `local_install()` 重命名为 `local()`，与 bash builtin/reserved word `local` 同名（动态作用域下函数阴影 builtin）。`version_ldflags` 第 41 行 `local version commit` 命中函数 `local`（而不是 builtin）→ 函数 `local` → `build` → `$(version_ldflags)` 命令替换 → 再次进入递归。所有走 `build()` 的子命令（`build` / `install` / `local` / `run` / `windows` / `release` / `bump-scoop`）全坏，只有 `clean` / `test` / `contract` 不受影响。修复：函数名改回 `local_install()`，case dispatch 同步更新；对外子命令名 `local` 不变。
- `.github/workflows/release.yml` 注释里残留的旧子命令名 `scoop-bump`（v0.11.2 已 rename 为 `bump-scoop`）同步更新为 `bump-scoop`。

## [0.11.2] - 2026-10-13 — release-assets-tar-gz

### Breaking Changes
- **release 资产结构调整**：
  - 去掉 `windows/arm64`（matrix 减到 5 target：windows/amd64 + linux/{amd64,arm64} + darwin/{amd64,arm64}）
  - Windows 资产只 `cc-launcher-windows-amd64.zip`（不再单独传 `.exe`）
  - Linux/Darwin 资产改为 `cc-launcher-{os}-{arch}.tar.gz`（内含 `cc-launcher` 已 `chmod +x` + `README.md` + `LICENSE`，不再单独传裸 binary）

### Fixes
- `go build -trimpath` 移到命令行（不是 ldflags 的一部分；Go 1.21+ link 器拒绝作为 ldflags flag）。`build.sh build/cross_build` 与 `.github/workflows/release.yml build step` 同步加 `-trimpath`。v0.11.0 / v0.11.1 release workflow 因 ldflags 错误可能失败；v0.11.2+ 用新命令行为正确。

## [0.11.1] - 2026-10-13 — windows-detach-build-reproducible

### Breaking Changes
- **Windows ccl 启动 Claude Code 后立即退 0**：之前是 `cmd.Run()` wait 子进程退出后透传 exit code，现在改为 `cmd.Start()` 启动后立即 `os.Exit(0)`。ccl 进程不再在任务管理器里持续存在（与 Unix `syscall.Exec` 进程 image 替换的用户感知一致），但 **claude 退出 code 不再传给 ccl 调用者**。Claude 退出 code 由 `cmd.exe → node.exe → claude.exe` 进程链传递给 PowerShell 的 `$LASTEXITCODE`。写 `ccl && echo OK` 类脚本在 claude 失败时误判成功——这是预期 trade-off。

### Refactor
- `cmd/cc-launcher/version.go`：移除 `BuildTime` 字段与 `ccl --version` 输出中的 "Built" 行。`BuildTime` 每次 build 注入当前时间让 Go 二进制 byte-level 不可重现（同 commit + 同 source 下两次 build 也不同），导致 zip hash 跨环境无法对齐。`git log` + `Commit` 字段已足够追溯具体 build 时间。

### Build
- `build.sh version_ldflags` 加 `-trimpath`：剥离 GOMODCACHE 等 build 机器路径，让二进制在跨 build 目录（同 source code）下 byte-level 一致。
- `.github/workflows/release.yml`：go build 命令同步加 `-trimpath`，并删除 `-X main.BuildTime=`（与 version.go 字段移除对齐）。

### Compatibility
- `ccl --version` 输出从 5 行（Version / Commit / Built / Go / OS-Arch）变为 4 行（删 Built）。如脚本解析 `Built:` 行需更新。
- **v0.11.0 GitHub release zip 的 hash 不变**（v0.11.0 release workflow 跑在旧代码上），但**v0.11.0 之后**用新流程的 zip hash 在跨环境（CI runner vs 本机）byte-level 一致。
- 用户场景：
  - 已用 v0.11.0 release 安装的用户：升级 scoop manifest 用新流程后必须 `scoop update cc-launcher` 重新下载（hash 不同）
  - v0.11.1+ 发布：本机 `./build.sh scoop-bump v0.X.Y` 算的 hash byte-level = release workflow 出的 hash，**不**需要再从 GitHub download zip 算 hash

## [0.11.0] - 2026-10-13 — provider-list-display-improvements

### Features
- **Provider list 视觉变更**：TUI 选择 provider 时默认项用左侧灰色 `[*]` 标识（原行尾"默认" tag 移除）。非默认项仍为 `[ ]`；cursor 行整行高亮。
- **Provider 配置新增 `note` / `order` 字段**：
  - `note` (string)：一行备注，渲染在 provider 名后、空格分隔、灰色显示
  - `order` (number)：排序权重，越小越靠前；缺省 0；同 order 时回退到文件名字典序
  - 旧 provider JSON 文件（无 `note` / `order`）继续工作
- **`ccl provider --new` 写盘后追加可选 `note` 询问与 `order` 建议值提示**：
  - 写盘成功后 `note (可选备注，回车跳过):` 让用户填 note（非空时通过 ReadFile + JSON patch 写回顶层 `note` 字段，不动 `env` 块）
  - 写盘成功后打印 `排序值: <max+10> (现有 max=<M>, 建议 max+10；手改 JSON order 字段覆盖)`（只显示不读输入）
  - note 阶段 EOF / 空字符串 = 跳过；template prompts 阶段 EOF = 取消（沿用现有语义）

### Tests
- `internal/provider/provider_test.go`：加 6 个新单元测试覆盖 `note` / `order` 解析、排序、容错、非数字 `order` 标 Error、errored 仍排序
- `internal/tui/tui_test.go`：加 5 个新单元测试覆盖 dim `[*]` 预选、note 渲染、note 在 errored 状态被压制、无预选时所有 marker 为 `[ ]`、行尾"默认" tag 移除
- `internal/cli/cli_test.go`：加 6 个新单元测试覆盖 `--new` 写盘后 note 询问（空跳过 / 非空写入）、order 提示（max+10 / 零 baseline / 排除新文件）、`ccl provider --list` 排序软测试

### OpenSpec
- 归档 change `provider-list-display-improvements` → `2026-10-13-provider-list-display-improvements`
- 新增 capability `provider-list-rendering`（5 个 ADDED Requirements + 13 个 Scenario）
- Modified capability `provider-new-guided-flow`（1 个 MODIFIED + 1 个 ADDED Requirement；锁定"template field prompts"边界，EOF 取消语义在 template 阶段保留）

## [0.10.0] - 2026-10-10 — template-driven-preask

### Refactor
- `cli.newProvider` 160 行混合职责拆开，模板自描述 + cli 数据驱动
- `templates.Template` 加 `PreAsks []PreAsk` 字段（模板声明字段收集前的额外问答）
- `templates.Template` 加 `PostOverrides []FieldOverride` 字段（模板声明字段收集后的字段值覆盖）
- `templates.TemplateField` 加 `SkipPrompt bool` 字段（模板声明此字段跳过 prompt 直接写入）
- `cli.newProvider` 拆成 `collectPreAsks` / `collectFields` / `applyPostOverrides` 三阶段函数
- cli 端去除所有 `tpl.Name == "aliyun-pay"` / `"minimax"` 硬编码（3 处），改为模板元数据驱动

### Templates
- `minimaxTpl` 加 `PreAsk (region)` + `PostOverride (BASE_URL)` + `ANTHROPIC_BASE_URL.SkipPrompt = true`
- `aliyunPayTpl` `ANTHROPIC_BASE_URL.SkipPrompt = true`（其它字段零修改）

### Tests
- `internal/templates`：加 4 个新单元测试（`TestMinimax_PreAskRegion` / `TestMinimax_PostOverride_BaseURL` / `TestAliyunPay_NoPreAsk` / `TestAliyunPay_BaseURL_SkipPrompt` / `TestMinimax_BaseURL_SkipPrompt`）
- `internal/cli/cli_test.go`：零修改（行为不变——5 个 guided-flow 测试原样通过）

### OpenSpec
- 归档 change `template-driven-preask` → `2026-10-10-template-driven-preask`
- 新增 capability `template-preask`（4 个 ADDED Requirements + 4 个 Scenario 合并到 `openspec/specs/template-preask/spec.md`）

### Compatibility
- 行为完全不变：`ccl provider --template minimax` / `--template aliyun-pay` 输出 JSON 与 v0.9.0 一致
- 现有 user 配置（`~/.cc-launcher/providers/*.json`）不受影响（只动创建流程，不动读取）
- 跨平台编译验证：linux / darwin / windows 三平台 build 通过

## [0.9.0] - 2026-10-09 — provider-setenv-cwd-binding

### Features
- **provider setenv 注入取代 settings.json 字段**：`runTUI` 通过子进程环境注入 provider 配置；
  `settings.json` 不再保留 `provider` 字段（架构约束 #6 落地）
- state 层加 `dir_bindings` 字段 + `Get/SetProviderForDir` 方法
- `launcher.Options.Env` 字段 + 跨平台 env 透传 + `envutil.Upsert` helper
- TUI 末尾 `stageRemember` + cwd binding 预选 + `runTUI` wiring
- `ccl provider --list` 显示 cwd binding `*` 标记，CLI 切换同步写 binding
- `__init` PowerShell 脚本 + `topHelp` 加 PowerShell 行

### Migration
- `migrateSettingsJSON` 一次性清理老 ccl 注入到 settings.json 的 `ANTHROPIC_*` 字段
  （首次启动自动触发，无需手动介入）

### Chore
- 删除 `internal/config/ordered.go` 死代码 + 修正 `completion.go` 错误信息
- §7 跨平台编译验证 checkbox 标 done
- `TestE2E_OldUserFirstRunTUI_BackupRhythm` 覆盖 §8.6

### Docs
- provider-setenv-cwd-binding §9 文档同步（README + CLAUDE.md）

## [0.8.0] - 2026-10-01 — stats-time-buckets

### Features
- `ccl stats --day N` 时间桶聚合（hourly / daily）

### Fix
- `bump-version` 保守默认：默认本地打 tag，`--push` opt-in 才推

### Docs
- README 用量监控 + tab completion 加 `--day`

### Test
- stats 时间桶 smoke + main 同步 completion 候选

## [0.7.0] - 2026-09-30 — cli-shell-completion + 版本号机制

### Features
- shell tab completion（`ccl __complete` + `ccl __init`）
- 引入版本号注入机制：`-V` 显示 + ldflags 注入 + `bump-version` 脚本
- `bump-version` 加 `auto` 子命令——按 conventional commit 自动推断 bump 类型
- `bump-version` 脚本语义化子命令 + 跨 OS + slash command

### Refactor
- bump 类型推断迁到 slash command（Claude 分析 commits）

### Fix
- `Version` 字段简化——只用 tag + dirty 标记，ahead 信息去 `Commit` 字段
- 恢复 `git describe --tags` 原样输出 + 保留 ahead 信息

### Chore
- 跟踪 `.claude/commands/opsx` + skills 配置
- 从 `changes/` 移除已归档的 `cli-shell-completion`

## [0.6.0] - 2026-09-30 — provider-flag-migration

### ⚠️ Breaking（潜在）
- `ccl provider` 子命令迁到 `flag.NewFlagSet`：
  - 接受 `-x` / `--x` 短形式
  - 互斥锁收紧（`--new` / `--template` 互斥显式化）
  - 保留 `--new` / `--template` 约定

### Features
- `ccl serve --restart` flag：热重启 daemon
- status 输出 session 数拆成「总数 + 今日新增」两统计

### Style
- status label 右对齐

## [0.5.0] - 2026-09-30 — flatten-stop-restore-into-serve

### Features
- 把 `stop` / `restore` 子命令整合为 `ccl serve` 上的 flag
- 新增 `ccl serve --status`
- 备份轮转阈值从 10 提高到 30（merge-on-rotate）

## [0.4.0] - 2026-09-29 — backup-on-control-handover + FORWORD_ namespace

### Features
- **FORWORD_ 命名空间**：OTel per-signal metrics endpoint 接管
  - `launcher.injectOTelEnv` 传播 `FORWORD_*` 到子进程环境
  - `envconfig`：backup + rewrite `OTEL_EXPORTER_OTLP_METRICS_ENDPOINT` under `FORWORD_` namespace
  - `collector` forwarder triggers on `FORWORD_`；`/v1/logs` / `/v1/traces` 返回 200 only
- `main` 加 `isUnderCclControl` + `injectOTelEnv` 条件 Backup 触发
- 加 `dbinspect` CLI：用于 `telemetry.db` 排查与清理

### Fix
- stats `TOTAL` 行起始时间零值显示 + JSON omitempty

### Test
- 控制权交接 backup 全 Scenario + 边界 case 覆盖
- `envconfig` / `collector` per-signal metrics E2E 覆盖
- §7.3–§7.6 backup 触发场景 sandbox E2E
- §7.7 归档任务完成

### Docs
- 文档化自动控制权交接 Backup 语义
- README 文档化 `FORWORD_` 命名空间 + per-signal metrics endpoint 接管
- 补 5 个 main spec 的 `Purpose` + `Requirements` headers

## [0.3.0] - 2026-09-29 — usage-monitoring-via-otel + daemon-lifecycle

### Features
- **OTel metrics 采集**：HTTP `:4318` receiver + parser + WAL store + forwarder
- **用量查询**：`ccl stats` 直读 SQLite + 表格 / JSON 输出
- **daemon 生命周期**：`ccl serve` + `Setpgid` fork + `ccl stop` + graceful SIGTERM
- `ccl stats` / `stop` / `restore` 子命令 + 5 个 OTEL env 键备份注入
- 9.3–9.8 manual smoke tests 标 done

### Fix
- 对齐真实 Claude Code v2.1.x OTel payload
- `--help` 输出末尾补换行

### Docs
- README 用量监控小节

## [0.2.0] - 2026-09-27 — improve-help-and-provider-templates

### Features
- `internal/templates` 包：7 个已验证模板
- `--help`、`--template` / `-T`、向导式 `--new` flow + `provider.Create` 重写

### Docs
- README 用法表 + 「用模板配置」章节 + 7-type reference

## [0.1.0] - 2026-09-26 — cross-platform-launcher-and-mode-contract（基线）

### Features
- 初始 Go 模块 + 项目脚手架
- state / provider / config / launcher 模块
- CLI 子命令、TUI、主入口
- TUI provider / mode 选择 + 默认 marker
- TUI 会话恢复步骤（`new` / `continue` / `resume-by-id`）
- session 选择默认 new，第三个选项打开内置 session list

### Fix
- 新 provider 使用 `ANTHROPIC_AUTH_TOKEN`（替代 `ANTHROPIC_API_KEY`）
- TUI 简化：用 `[*]` / `[ ]` 选择器替代 bubbletea list
- `settings.json` 有序读写，保留 key 顺序
- 自动清理冲突的 `ANTHROPIC_AUTH_TOKEN` 与 `ANTHROPIC_API_KEY`
- 命令从 `cc` 改为 `ccl`（避免与 C compiler 冲突）
- 使用 persistent `bufio.Reader` 处理交互输入

### Refactor
- 提取 `internal/modes` 包作为单一事实来源
- 提取 `resolveClaude` + Windows 平台支持

### Test
- 通过探查 Claude CLI 行为代替解析 `--help`
- 锁定 permission mode 列表到 claude CLI（保证 TUI/CLI 一致）
- 导出 `ValidModes` + 明确 permission mode 语义

### Docs
- 添加 README + 构建脚本 + 需求文档

[Unreleased]: https://example.com/compare/v0.9.0...HEAD
[0.9.0]: https://example.com/compare/v0.8.0...v0.9.0
[0.8.0]: https://example.com/compare/v0.7.0...v0.8.0
[0.7.0]: https://example.com/compare/v0.6.0...v0.7.0
[0.6.0]: https://example.com/compare/v0.5.0...v0.6.0
[0.5.0]: https://example.com/compare/v0.4.0...v0.5.0
[0.4.0]: https://example.com/compare/v0.3.0...v0.4.0
[0.3.0]: https://example.com/compare/v0.2.0...v0.3.0
[0.2.0]: https://example.com/compare/v0.1.0...v0.2.0
[0.1.0]: https://example.com/compare/initial...v0.1.0