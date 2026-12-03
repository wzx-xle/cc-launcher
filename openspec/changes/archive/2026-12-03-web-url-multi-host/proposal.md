## Why

`ccl web` 现在只打印 **2 条**看板 URL：一个 LAN IPv4（`lanIPv4()` 返回**第一个**非 loopback 地址）+ `127.0.0.1`。

两个问题：

1. **多网卡机器上"第一个"完全靠不住** —— 它取决于 `net.Interfaces()` 的接口索引顺序。有线 + 无线 + VPN 隧道的机器上，用户从另一块网卡所在网段访问时只能自己手拼 URL（`http://<ip>:4318/ui?token=<tok>`，token 得从别处复制）。
2. **那个"第一个"经常是容器网桥** —— 本机实测 7 个非 loopback IPv4 里 4 个是 `docker0` / `br-*` / `virbr0`，这些地址在别的机器上根本不通（`172.17.0.1` 是容器内部网关）。

同时，走自建域名 / 反向代理访问看板时，用户没有任何入口 —— `ccl web` 只会打 `127.0.0.1` 和一块网卡地址。

## What Changes

- **自动发现的链接从 2 条变成最多 5 条**（真实网卡 ≤4 + `127.0.0.1`）。loopback **永远保留**，不会被真实网卡挤掉。
- **跳过容器 / 虚拟网桥接口**：按接口名模式匹配（`docker*` / `br-*` / `br<数字>` / `veth*` / `cni*` / `flannel*` / `virbr*` / `vmnet*` / `vboxnet*` / `bridge*` / `vEthernet*` / 含 `WSL` / `Hyper-V`），保留物理网卡与 VPN 隧道（`wg*` / `tun*` / `tap*` / `utun*` / `tailscale*` / `zt*`）。
- **新增 `--host`（可重复）**：只接受**纯主机名或 IPv4**（不含端口 / scheme / 路径），追加在自动发现的链接之后，**不受 5 条限制**（硬顶 20 条防手滑）；与自动发现重复的 host 跳过，不打两行一样的。
- **`--open` 打开 `--host` 的第一条**（没给 `--host` 时仍回退 `127.0.0.1`）。
- **spec 补齐**：`web-usage-stats` 的 "ccl web is the entry point to the dashboard" 改写 —— 新链接语义 + `--host` 场景。

**顺带修正一处 spec 漂移**：该 requirement 里的 `ccl web --backfill`（bullet 与场景两条）早在 `web-backfill-to-serve` 就挪到 `ccl serve --backfill` 了，但那次只改了 `cli-help` / `daemon-lifecycle` / `cli-shell-completion` 三个 spec，**漏了 `web-usage-stats`** —— 实际 `ccl web --backfill` 现在报 unknown flag（`backfill_test.go::TestWebBackfill_Removed` 守着）。这次因 MODIFIED 必须写**完整新版本**，把这两条**移除**：backfill 的完整契约（unbounded / 幂等 / 计数上报 / 与其它 serve 动作互斥）本来就由 `daemon-lifecycle` 的 "ccl serve --backfill runs the historical cwd backfill" 覆盖，而"ccl web 是看板入口"这条 requirement 不该管 daemon 的数据维护动作（`cli-help` spec 也明说这类动作 MUST NOT 出现在 web 子命令下）。

不是 breaking change：自动发现的链接集合是**超集**（原来那两条仍在其中），`--host` 是新增可选 flag，默认不传时行为只是"多打几行"。

## Capabilities

### New Capabilities
（无）

### Modified Capabilities
- `web-usage-stats`：改写 "ccl web is the entry point to the dashboard" —— 链接数量上限与虚拟网卡过滤、`--host` 追加与其校验、`--open` 目标；顺带移除漂移的 `--backfill` 两条
- `cli-help`：改写 "ccl recognizes the web subcommand and its --help" —— flag 清单由 `(--rotate, --open)` 补上 `--host`；"web 的 flag 必须都是关于看板本身的"那句补上"选 URL 用哪个 host"
- `cli-shell-completion`：改写 "completion covers the ccl web flags" —— flag 清单里补上 `--host`；"flag 清单与运行时自动同步"那条补上 `fs.Var(...)` 这一种注册方式（`--host` 是可重复 flag，用自定义 `flag.Value`）

## Impact

- **代码**：`cmd/cc-launcher/web.go`（`printWebURLs` 拆成"组装 URL"+"打印"、`lanIPv4` 换成 `lanIPv4s`、新增 `--host` flag 与校验）、`cmd/cc-launcher/web_smoke_test.go`（help 断言 2 → 3 个 flag）、新增 `cmd/cc-launcher/web_host_test.go`
- **文档**：`docs/web-console.md`、`ccl web --help` 文案
- **spec**：`openspec/specs/web-usage-stats/spec.md`
- **外部行为**：`ccl web` 的 stdout 多几行 URL；`ccl web --host` 新增；给了 `--host` 时 `--open` 的目标改变
- **不动**：daemon 监听（`:4318` 全网卡）、`ccl serve --status` 的 web 行、`ccl stats` 的 web 提示行、IPv6（link-local 需带 zone id，跨网段不可达）
- **安全面**：URL 里带 token，链接变多 = token 留痕变多；`--host` 指向公网域名 = token 暴露公网（拿到 token 等于能改本机 provider 明文凭证与 `CLAUDE.md`）
