## 1. 凭证需求的声明（design D1）

- [x] 1.1 在 `internal/quota/adapter.go` 定义 `Credential`（名称 + 用途）与可选接口 `Credentialer`（`RequiredCredentials(ProviderInfo) []Credential`），接口注释写明"不改 Adapter 主接口"的理由（与 `PoolKeyer` 同一教训）
- [x] 1.2 `internal/quota/adapter_ark.go` 实现 `RequiredCredentials`：返回 access key 与 secret key 两项，并注明"没有 quota 块时不得读环境变量"（design D8）
- [x] 1.3 单测：方舟 adapter 声明两项凭证；MiniMax / DeepSeek / New API / codex2api 不声明（类型断言取不到即视为不需要）
- [x] 1.4 单测：`RequiredCredentials` 返回的凭证名称里不含任何密钥材料（只有"access key""secret key"这类**名称**）

## 2. 解析阶段判定「拿不到必需凭证」（design D2 / D3 / 规格 G1、G2）

- [x] 2.1 在 `internal/quota/refresh.go` 加判定函数：给定 adapter 与 provider，算出必需凭证拿不拿得到，并给出**缺哪一项**；凭据来源 = quota 块优先、环境变量兜底，**quota 块不存在时不读环境变量**（`Config.Credentials()` 现有语义保持不变）
- [x] 2.2 `ProviderRef.Resolve` 在认出 adapter 之后、算池键之前做判定：拿不到 → 返回带原因的"没有额度接口"（复用 `ErrNoQuotaInterface` 的语义，附原因文本）
- [x] 2.3 `refFromConfig` 的 `hasQuota` 判定改用同一套检查 —— 否则 web 控制台与 `ccl quota` 会对同一个 provider 给出不同说法（这正是要消灭的现象）
- [x] 2.4 `adapter_ark.go` 的 `Fetch` 保留凭证检查作兜底，并把文案改成区分两种情况："没有 quota 块"与"有 quota 块但只配了一半"
- [x] 2.5 单测：缺 access key → 判定为没有额度接口，**不发请求、不进池**；只配一半 → 同样，且点名缺哪一半
- [x] 2.6 单测：MiniMax / DeepSeek 的 provider **没有 quota 块**时依然判定为有额度接口（防止一刀切）
- [x] 2.7 单测：provider **没有 quota 块**且环境变量带着别人的 AK/SK → 判定为没有额度接口（不静默用环境变量的账号串数据，design D8）
- [x] 2.8 单测：`refFromConfig` 的 `hasQuota` 与 `Resolve` 的结论对同一 provider 一致

## 3. 失败原因落盘与透出（design D4 / D5 / 规格 G3）

- [x] 3.1 用 LSP `findReferences` 确认 `quota.Entry` 的全部引用点，再给条目加 `LastError`（字符串）与 `LastErrorAt`（时间戳）—— 只增不删，旧数据文件照读
- [x] 3.2 刷新失败时把原因写进该池成员的条目；刷新成功时清空原因；原因**截断到 500 字符**，且写入前剔除 access key 与 secret key 的明文
- [x] 3.3 `quota.BuildOutput` 的输出文档带上失败原因（无失败原因时该字段缺省），命令与 daemon 端点复用同一份组装逻辑 → 天然同源
- [x] 3.4 `cmd/cc-launcher/quotacmd.go`：provider 因为**缺凭证**而没有额度接口时 → 退出码 2，并在消息里点名缺哪个凭证；因"没有额度记录"而退出时仍是退出码 1（既有契约不变）
- [x] 3.5 `internal/web/quota.go` 的 `/api/providers/{name}/quota` 响应带上失败原因
- [x] 3.6 单测：字段名清单做成**双向契约** —— 键集恰好相等（多一个字段、少一个字段都红）。会话接口那次漏账的教训：单向"包含"断言抓不住"多报了一个字段"
- [x] 3.7 单测：刷新失败后条目仍在（既有 requirement"刷新失败者的条目 MUST 保留"）、原因可读；下一次成功刷新后原因消失

## 4. 文档与注释（design D8 / 规格 G5）

- [x] 4.1 `docs/provider-quota.md` 写清：**要用环境变量兜底必须保留 `quota` 块**（写成 `"quota": {"source": "ark"}`、把 access key 与 secret key 留空）；整个块删掉时环境变量**不生效**
- [x] 4.2 `internal/quota/refresh.go` 的 `Credentials()` 注释写明"没有 quota 块时不读环境变量"的理由（避免静默串账号的额度）
- [x] 4.3 `internal/quota/adapter_ark.go` 的类型注释修正那句容易误导的"实测印证"（用同一对凭证查两次当然同一个结果，区分不了"额度共享"与"查的是同一个账号"），并写明"额度查询只用 AK/SK，推理 key 不参与"
- [x] 4.4 仓库里**没有**方舟模板（方舟是用户手写的配置，模板只有 anthropic/deepseek/minimax/glm/aliyun-* 七种）→ 改为把**带注释的完整方舟配置示例**写进 `docs/provider-quota.md`，换机器也能照抄

## 5. daemon 把日志写进状态目录（design D6 / 规格 G4）

- [x] 5.1 `cmd/cc-launcher/serve.go`：serve 启动时用 `cmd/cc-launcher/probe.go` 里已有的 `openServeLog()` 打开 `~/.cc-launcher/serve.log`（追加、0600、超限截断到 2MB），stdout 保留
- [x] 5.2 单测：daemon 的日志写在状态目录里、权限 0600、超限被截断（`daemon-lifecycle` 里那条**既有但未实现**的 requirement）

## 6. 验证与收尾

- [x] 6.1 `go build ./...` 与 `go test ./...` 全绿；既有 provider-quota / quota-read-endpoint / daemon-lifecycle 的 spec 场景对应的测试一个都不红
- [x] 6.2 本机实测（命令层已实测；web 层由 internal/web 的 handler 级测试覆盖真实 HTTP 响应；
      「本机真实 daemon」端到端要装新版 + 重启 daemon，属发版后的验证）：缺凭证的 provider 不进刷新池、不发请求；其余 provider 照常刷新；`ccl quota --provider <缺凭证的>` 退出码 2 并点名缺 access key；web 控制台显示一致的说法
- [x] 6.3 本机实测：某 provider 刷新失败后，`ccl quota --json` 与 web 控制台都能看到失败原因（限流 / 厂商报错）
- [x] 6.4 `CHANGELOG.md` 的 `[Unreleased]` 段记下这五项（与代码同一个 commit）
- [x] 6.5 `openspec archive quota-credential-visibility` —— 归档后**逐条 diff 主 spec**：比对本 change 的 MODIFIED requirement 场景数，少的被吞的要补回主 spec 与归档 delta 两处
