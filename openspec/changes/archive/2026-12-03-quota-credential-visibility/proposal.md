## Why

一个复制出来的火山方舟 provider（属于别人的账号、没有 AK/SK）让用户看到"额度统计没有分开"。查下来的结论不是池算错了，而是**根本没有数据可比**，而三个界面没有一个说清原因：

- `ccl quota` 说"还没有额度记录"（暗示"再等等就有"）
- web 控制台说 `HasQuota: true` 但 `Found: false`（暗示"接口有了但数据没刷新"）
- 状态栏 404 回落（什么都不说）

而 `ccl provider` 之外的**真实原因只在 daemon 日志里**，日志却写在 `/tmp/ccl-daemon.log`（靠启动时 stdout 重定向），`/tmp` 里的东西迟早被清 —— 这与 `daemon-lifecycle` 里"ccl serve records its log to a local file"这条**既有 requirement** 要求的"写在启动器的状态目录"不符，实现没做到。

同时，用户按 provider 配置注释里的指引（"不想明文落盘就删掉 AK/SK 两行，改用环境变量"）操作时，只要把整个 `quota` 块删掉，环境变量兜底就**永不生效**（`Config.Credentials()` 在没有 quota 块时直接返回空），而错误提示不会说明这一点。

## What Changes

- **R1 —— 缺凭证的 provider 不再被当成"有额度接口"**：adapter 声明自己需要的额外凭证（当前只有火山方舟需要 AK/SK），在解析阶段就判定"拿不拿得到"。拿不到时该 provider **不参与刷新**（不占厂商配额、不刷失败计数），命令与端点按**既有的"没有额度接口"契约**报（退出码 2 / HTTP 422），并说清缺哪一项。
  - 判据是"**adapter 必需的凭证拿不拿得到**"，**不是**"有没有 quota 块" —— MiniMax / DeepSeek / New API 没有 quota 块也有额度（它们只需推理 key），一刀切会让它们的额度消失。
- **R2 —— 消除文档与实现的矛盾**：把"环境变量兜底的前提"（必须保留 quota 块，只把 AK/SK 留空）与"没有 quota 块时环境变量不生效"写进配置注释、代码注释与 `docs/provider-quota.md`。
- **R3 —— 错误文案区分两种缺凭证的情况**（"没有 quota 块"与"有 quota 块但缺 AK/SK"），不再给出无效建议。
- **R4 —— 刷新失败的原因写进本地数据文件**，让 `ccl quota --json`、daemon 只读端点与 web 控制台都能看到真实失败原因（限流、厂商报错、认证失败…），而不再只存在于 daemon 日志里。
- **R5 —— daemon 把自己的日志写进状态目录**（`~/.cc-launcher/serve.log`），不再依赖启动时的 stdout 重定向 —— 补齐 `daemon-lifecycle` 里**既有但未实现**的那条 requirement。

不涉及 breaking change：已有 provider 的额度数据格式向后兼容（失败原因字段缺失即视为没有）。

## Capabilities

### New Capabilities
（无）

### Modified Capabilities
- `provider-quota`：
  - 补一条 requirement —— adapter 声明必需凭证、解析阶段判定拿不到时按"没有额度接口"处理（新增场景）
  - 改写 "ccl authenticates a Volcengine Ark quota request with an access key" —— 缺 AK/SK 不再是一次"查询失败"，而是解析阶段的判定（补场景）
  - 改写 "ccl stores the quota in a local data file" —— 条目除额度外还记录最近一次刷新失败的原因
  - 改写 "ccl reports the quota through a command that reads the local data file" —— 输出带上失败原因
- `quota-read-endpoint`：
  - 改写 "the endpoint reports the quota in the same document as the quota command" —— 端点文档与命令文档同源同构（都带失败原因）

`daemon-lifecycle` **不改** —— R5 是实现补齐它已有的 requirement。

## Impact

- 代码：`internal/quota/`（`adapter.go` 新增可选接口、`adapter_ark.go` 声明凭证需求与文案、`refresh.go` 解析阶段判定与失败原因落盘、`store.go` 条目加字段、`output.go` 输出加字段）、`internal/web/quota.go`（响应加字段）、`cmd/cc-launcher/serve.go`（daemon 自写日志文件）、`cmd/cc-launcher/quotacmd.go`（缺凭证时的退出码与文案）
- 数据文件：`~/.cc-launcher/quota.json` 的条目增加失败原因字段（**只增不删**，旧文件照读）
- 外部行为：daemon 只读端点的响应文档新增一个字段；`ccl quota --json` 的文档新增一个字段（**均为新增，不改既有字段语义**）
- 文档：`docs/provider-quota.md`
- 不影响：Claude Code 的启动链路、provider 的交付（`--settings`）、额度接口的请求形状
