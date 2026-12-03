## Context

一个复制出来的火山方舟 provider（属于别人的账号、没有 AK/SK）报"额度统计没有分开"。实测把整条链走了一遍，结论是**池划分没有错，是根本没有数据可比**，而链上每一环都在说含糊的话：

| 环节 | 现状 |
|---|---|
| `refFromConfig`（`internal/quota/refresh.go:513`） | 没有 `quota` 块 → 靠 base URL 识别 → 方舟的 `Match` 只看域名与路径 → **判定为"有额度接口"** |
| `Resolve` | 认出方舟 adapter → provider **进入刷新池**（池数 7 = 6+1，实测） |
| `PoolKey` | 没有 access key → 回退推理 key → **独立池**（划分正确） |
| `Fetch` | AK/SK 全空 → 报错"方舟额度查询需要 Access Key" |
| 刷新循环 | 该池**不活跃**（没有活动信号）→ 这一轮直接跳过 → **连失败都不报** |
| 界面 | `ccl quota` 说"还没有额度记录"；web 说 `HasQuota: true` + `Found: false`；状态栏 404 回落 |

三个界面没有一个说清"因为缺凭证，查不了"。真实原因只在 daemon 日志里，而 daemon 的日志实际写在 **`/tmp/ccl-daemon.log`**（靠启动时 stdout 重定向）—— 这与 `daemon-lifecycle` 里**既有**的 "ccl serve records its log to a local file"（要求写在启动器的状态目录、仅用户可读、不无界增长）不符：实现里 `openServeLog` 只被 `probe.go` 调用，serve 自己从不写 `~/.cc-launcher/serve.log`。

还有一处文档与实现的矛盾：provider 配置注释写"不想明文落盘就删掉 AK/SK 两行，改用环境变量"，而 `Config.Credentials()`（`internal/quota/refresh.go:254`）第一行就是 `if c == nil { return "", "" }` —— **整个 `quota` 块不存在时，它根本不去读环境变量**。按注释只删两行是有效的，但把整块删掉（"对方没给我 sk/ak"时的自然做法）就静默失效，而错误提示不会提这一点。

## Goals / Non-Goals

**Goals:**

- **G1** 拿不到必需凭证的 provider **按"没有额度接口"处理**：不参与刷新（不占厂商配额、不刷失败计数），命令与只读端点按**既有的"没有额度接口"契约**报（退出码 2 / HTTP 422），并说清缺哪一项。
- **G2** 判据是"**adapter 必需的凭证拿不拿得到**"，不是"有没有 `quota` 块" —— MiniMax / DeepSeek / New API 没有 `quota` 块也有额度，一刀切会让它们的额度消失。
- **G3** 刷新失败的真实原因（限流、厂商报错、认证失败）能从 `ccl quota --json`、daemon 只读端点、web 控制台看到，而不再只存在于 daemon 日志里。
- **G4** daemon 把日志写进状态目录，补齐 `daemon-lifecycle` 里**既有但未实现**的那条 requirement。
- **G5** 消除"环境变量兜底的前提"在注释、错误文案与文档里的矛盾。

**Non-Goals:**

- **NG1** 不改额度接口的请求形状（端点、签名、请求体一律不动）。
- **NG2** 不改"额度按账号计"这一既有语义 —— 方舟的池键仍只含 access key（理由见 D7）。
- **NG3** 不改 Claude Code 的启动链路与 provider 的交付（`--settings`）。
- **NG4** 不为"属于别人的账号"的 provider 自动寻找凭证 —— 查别人的账号必须用那个账号的 AK/SK 签名，物理上做不到。

## Decisions

### D1 —— 凭证需求由 adapter 用**可选接口**声明，不改 `Adapter` 主接口

新增 `internal/quota/adapter.go` 里的可选接口：

```go
// Credentialer 是**可选**接口：厂商的额度接口需要 provider 之外的凭证时实现它。
type Credentialer interface {
    // RequiredCredentials 返回查询额度所必需的凭证项；空列表表示不需要额外凭证。
    RequiredCredentials(p ProviderInfo) []Credential
}
```

**为什么不改 `Adapter` 主接口**：改主接口会让全部 adapter 都必须实现（破坏性），而实际只有方舟需要 —— 这与 `PoolKeyer` 当初不并进主接口是同一个理由，代码里也已经写下了这条教训。

**为什么不用类型开关硬编码**：把"方舟需要 AK/SK"写进刷新层会让厂商知识散到调用方，违背"每个 adapter 自带自己的外部行为"这条既有边界。

### D2 —— 判定点放在**解析阶段**（`Resolve` 与 `hasQuota`），`Fetch` 保留兜底

`ErrNoQuotaInterface` 的语义正是"这个 provider 没有额度接口"，而 `Resolve` 就是产出它的地方。所以：

- `Resolve` 在认出 adapter 之后、算出池键之前，**检查该 adapter 声明的必需凭证拿不拿得到**；拿不到 → 返回带原因的"没有额度接口"。
- `refFromConfig` 的 `hasQuota` 判定同步使用同一套检查 —— 否则 web 控制台（用 `hasQuota`）与 `ccl quota`（用 `Resolve`）会对同一个 provider 给出不同说法，这正是要消灭的现象。
- `Fetch` 里现有的检查**保留**作兜底：防止有路径绕过 `Resolve` 直接调用 adapter。

### D3 —— 缺凭证时**不参与刷新**，命令按"没有额度接口"报（退出码 2）

- 认得出厂商但拿不到必需凭证 → 这个 provider **永远查不出额度** → 每轮白查一次（且必然失败）→ 不参与刷新，命令与只读端点按**既有的"没有额度接口"契约**报（退出码 2 / HTTP 422），并说清缺哪一项。
- **数据文件里的旧条目不删**（既有 requirement "MUST keep the entry of a provider whose latest refresh failed" 要求保留失败者的条目）→ 补上凭证后下一次刷新自动恢复。
- **为什么"有旧数据也报退出码 2"、而不是继续报那份旧数据**：报旧数据会让人以为"那份额度还是准的"，而实际上这个 provider 的**账号可能已经变了**（比如换成了一把属于别人账号的推理 key）。明确失败并说清缺什么，比给一个**来源存疑**的数字更安全。旧数据仍在数据文件里，补上凭证就回来了。
- **实现落点**：`LoadProviderRef` 的 `hasQuota` 判定与 `Resolve` 用**同一套**检查（否则 web 控制台与 `ccl quota` 会对同一个 provider 给出不同说法 —— 那正是要消灭的现象）。

### D4 —— 失败原因写在**数据文件条目**里，不另开文件

条目增加 `last_error`（字符串）与 `last_error_at`（时间戳）：

- **为什么不另开一个错误文件**：读取侧必须**一次网络都不发**（状态栏约每 300ms 调一次），多一次文件读就多一次开销；且条目与原因分开写会失去原子性。
- **只增不删**：旧数据文件没有这两个字段即视为"没有失败记录"，不需要迁移。
- **截断到 500 字符**：厂商的报错可能带上完整响应体；过长会让数据文件膨胀。写入前不包含本机任何凭证（access key / secret key / API key 都不会出现在厂商报错里，但仍不在此处做二次脱敏 —— 见 Risks）。

### D5 —— 输出与只读端点**同源**，字段名清单是双向契约

失败原因经 `quota.BuildOutput` 组装，命令与 daemon 端点复用同一份组装逻辑 → 天然同构。字段名清单写进 spec，并让测试断言**键集恰好相等**（多一个少一个都红）—— 这条来自会话接口那次漏账的教训：单向"包含"断言抓不住"多报了一个字段"。

### D6 —— daemon 自己写 `~/.cc-launcher/serve.log`，stdout 保留

复用 `cmd/cc-launcher/probe.go` 里已有的 `openServeLog()`（追加、0600、超限截断到 2MB），把它接到 serve 的日志路径上。

- **stdout 保留**：启动脚本若把 stdout 重定向到别处，那份仍是 stdout 副本；`serve.log` 是权威位置。
- **为什么不反过来要求启动脚本重定向**：日志落在哪是 daemon 自己的责任，依赖"谁启动谁重定向"就是这次诊断不可见的根因。

### D7 —— **不改**方舟的池键（仍然只含 access key）

有人会想"把 secret key 也塞进池键，AK 同而 SK 异时就不会共用一份数据"。**不做**，理由是既有 spec 已经写死：

> #### Scenario: providers sharing an account are queried once
> - **WHEN** two providers resolve to the same quota endpoint and the same access key, but carry different API keys
> - **THEN** ccl queries the quota interface once for that cycle and records the result for both providers

access key 即账号；secret key 只是**签名用的那把密钥**，轮换不改变账号，额度也就没变。把 secret key 塞进池键会让密钥轮换后的两个 provider 被拆成两个池、**多查一次、拿回同一份数据**，白白多消耗一次管控面配额（管控面配额本身是稀缺资源）。池键保持"账号级"才是对的。

### D8 —— **不改**"没有 `quota` 块就不读环境变量"的实现，只改文案与文档

让 `Credentials()` 在 `c == nil` 时也读环境变量，看似更符合直觉，实则**制造静默串数据**：用户的进程环境里若配的是**自己账号**的 AK/SK，而 provider 属于**别人的账号**，那么查出来的是自己账号的额度，却挂在别人的 provider 名下显示 —— 那正是"额度没分开"最隐蔽的一种形态。

**宁可明确失败，不可静默串数据。** 因此：实现保持"没有 `quota` 块 → 不读环境变量"，但**把这条前提写清楚**（配置注释、错误文案、`docs/provider-quota.md`）：想用环境变量兜底，**必须保留 `quota` 块**（写成 `"quota": {"source": "ark"}`），只把 access key 与 secret key 留空。

## Risks / Trade-offs

- **[把"缺凭证"判成"没有额度接口"，会让曾有数据的 provider 突然从"有额度"变成"没有额度接口"]** → 缓解：旧条目不删（D3），命令优先报条目并标 stale；用户补上凭证后自动恢复。
- **[数据文件新增字段，旧版 ccl 读新文件]** → 缓解：JSON 忽略未知字段，旧版读新文件只多两个无用字段；反向（新版读旧文件）已由"字段缺失即没有失败记录"覆盖。
- **[daemon 出现两份日志（`serve.log` 与 stdout 重定向的副本）]** → 缓解：`serve.log` 是权威位置；stdout 那份由启动方决定，不强求消除。
- **[失败原因可能带上厂商返回体里的敏感内容]** → 缓解：截断到 500 字符；不在此处做凭证脱敏（厂商报错不含本机凭证），但写入前会剔除 access key 与 secret key 的明文（若出现在错误文本中）。
- **[改动落在额度主链路上]** → 缓解：既有 provider-quota / quota-read-endpoint / daemon-lifecycle 的 spec 全绿作为回归底线，新增场景各自对应一个用例。
- **["没有额度接口"的退出码 2 会被状态栏当作"这厂商没额度"处理]** → 这是既有契约（422 → 没有额度接口），状态栏据此不显示额度条 —— 与用户期望的"没配 quota 块就不显示额度"一致。

## Migration Plan

- **无数据迁移**：`quota.json` 里的新字段只增不删，旧文件直接可用。
- **回滚**：代码回退即可 —— 新字段被旧代码忽略，日志文件多一个也无害。
- **验证顺序**：先单测（凭证判定、失败原因落盘与输出、字段名双向契约），再在容器/本机跑一次真实刷新，确认"缺凭证的 provider 不进池、其余 provider 照常刷新"。

## Open Questions

- **状态栏要不要显示失败原因**：状态栏脚本是用户个人的 `~/.claude/statusline.js`，**不在本仓库内**。数据文件与端点已经带上原因，脚本要不要显示由用户自己决定；本次不改该脚本。
- **`last_error` 的保留期**：失败原因会一直留在条目里，直到下一次成功刷新覆盖它。若希望"成功即清空"，按现有写入路径（成功时整条重写）自然满足，无需额外设计。
