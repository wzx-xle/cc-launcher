## Context

`ccl web` 的输出只有两行 URL，来源是 `cmd/cc-launcher/web.go`：

```go
func printWebURLs(tok string) {
    fmt.Println("用量看板：")
    if ip := lanIPv4(); ip != "" {          // ← 第一个非 loopback IPv4
        fmt.Printf("  http://%s:4318/ui?token=%s\n", ip, tok)
    }
    fmt.Printf("  http://127.0.0.1:4318/ui?token=%s\n", tok)
    ...
}
```

`lanIPv4()` 遍历 `net.Interfaces()`，遇到**第一个**满足「UP + 非 loopback + 有 IPv4」的接口就 `return`。本机实测：

```
enp0s31f6  192.168.1.20   有线      ← lanIPv4() 现在返回的就是它
wlp3s0     10.40.219.203  无线
wg0        192.168.77.2   WireGuard
br-1e7ae0147615  172.19.0.1   docker 网桥
docker0    172.17.0.1   docker 网桥
br-e360371092ab  172.18.0.1   docker 网桥
virbr0     192.168.122.1  libvirt 网桥
```

**约束**：

- daemon 监听 `:4318` 是**全网卡**的（`serve.go`：`Addr: ":4318"`）→ 任何本机地址都可达，不需要为每个网卡单独开端口。
- URL 里**必须带 token**（`/ui?token=<tok>`）→ token 是唯一的访问凭据。
- spec `web-usage-stats` 现有措辞："The printed URL MUST include a LAN-reachable address and a loopback address." —— 只规定了「至少有 LAN + loopback」，没有规定条数上限，所以「最多 5 条」不与现有 spec 冲突，但 `--host` 是新行为，需要新增场景。
- 跨平台：Linux / macOS / Windows 都得能用（`net.Interfaces()` 在三平台都可用，接口名规则不同）。

## Goals / Non-Goals

**Goals:**

- **G1** 自动发现的链接覆盖**多块真实网卡**（有线 + 无线 + VPN 隧道），上限 5 条，loopback 永不丢失。
- **G2** 容器 / 虚拟网桥地址**不进列表** —— 打出去的链接要条条能开。
- **G3** `--host` 让用户能追加自建域名 / 反代入口，且**不被 5 条上限卡住**。
- **G4** `--host` 的输入**可校验**：拼出坏 URL 之前就报错退出。
- **G5** spec 把新语义写成契约（不靠人记）。

**Non-Goals:**

- **NG1** 不做 IPv6。本机 IPv6 只有 `fe80::` 链路本地地址（需带 `%网卡` zone id，且仅同链路可达）—— 打进 URL 只会产生一条死链。
- **NG2** 不改 daemon 监听（仍 `:4318` 全网卡），不引入多端口。
- **NG3** 不动 `ccl serve --status` 的 web 行（状态摘要要紧凑，仍一条 loopback）与 `ccl stats` 的 web 提示行。
- **NG4** **不验证 `--host` 的域名是否真的可达**（DNS 解析 / 端口连通性）—— 那需要发网络请求，`ccl web` 的契约是「打印 URL」，不是「探活」。
- **NG5** 不改 token 的生成、存储与轮换机制。

## Decisions

### D1 —— 枚举「真实网卡」靠**接口名模式匹配**，不靠路由表

**做法**：把接口名（小写化后）按模式匹配，命中即视为容器 / 虚拟网桥并跳过：

| 类别 | 模式 | 例子 |
|---|---|---|
| Docker | `docker` 前缀、`br-` 前缀 | `docker0`、`br-1e7ae0147615` |
| Linux bridge | `br` + 全数字 | `br0` |
| 容器 veth | `veth` 前缀 | `veth80d35ab` |
| CNI / flannel | `cni` 前缀、`flannel` 前缀 | `cni0`、`flannel.1` |
| libvirt / VMware / VBox | `virbr` / `vmnet` / `vboxnet` 前缀 | `virbr0`、`vmnet8` |
| macOS Docker | `bridge` 前缀 | `bridge0` |
| Windows 虚拟 | `vEthernet` 前缀、名字含 `wsl` / `hyper-v` | `vEthernet (WSL)` |
| **保留** | 其余 | `enp0s31f6`、`wlp3s0`、`Ethernet 2`、`Wi-Fi` |
| **保留**（VPN / 隧道） | `wg` / `tun` / `tap` / `utun` / `tailscale` / `zt` 前缀 | `wg0`、`utun3` |

**替代方案 1：看路由表**（某地址是不是默认路由的源）。更"正确"，但 Go 标准库拿不到路由表，`golang.org/x/net` 也没有跨平台的路由查询；要读 `/proc/net/route` 是 Linux 专有，Windows 得走 `GetAdaptersAddresses` 的 IP_ADAPTER_ADDRESSES + 手工算前缀。跨平台代价高，不值。

**替代方案 2：按 RFC1918 私有段过滤**。**挡不住** —— `docker0` 的 `172.17.0.1` 正好落在私有段里。这条方案等于没过滤。

**替代方案 3：只取"全局单播 + 有广播"**。docker0 也有广播，挡不住。

**代价**：这是**启发式**，会误判（某个真实网卡恰好叫 `bridgeX`）也会漏判（某种容器运行时用了别的名字）。两种误判的代价相同 —— **多一行打不开的链接**，不影响功能。本机实测：过滤后剩 3 条真实地址（有线 / 无线 / WireGuard），恰好是用户真正需要的三条。

### D2 —— 上限语义：**总数 5（含 loopback）**，真实网卡最多 4 条

```
真实网卡地址（按接口顺序）      ≤ 4 条
127.0.0.1                      1 条（永远保留）
─────────────────────────────────
自动发现合计                    ≤ 5 条
```

**为什么 loopback 单独算**：spec 现有措辞要求「必须含 LAN 地址**和** loopback 地址」，且 loopback 是「同一台机器上打开看板」唯一稳的入口 —— 不能因为网卡多就被挤掉。真实网卡超出 4 条时按接口顺序截断（`net.Interfaces()` 的接口索引顺序 = 系统枚举顺序，稳定可预期）。

**为什么不是"5 条真实网卡 + loopback = 6 条"**：用户确认过上限是**总数**（本机 3 真实 + loopback = 4，"未达上限 5"）。

### D3 —— `--host` 用**自定义 `flag.Value`** 实现可重复

标准库没有"可重复 flag"，只能自己实现：

```go
type hostList struct{ hosts []string }
func (h *hostList) String() string { return strings.Join(h.hosts, ",") }
func (h *hostList) Set(v string) error { /* 校验 → 追加 */ }
```

`fs.Var(&hostList{}, "host", "...")` 注册。

**为什么不用 `fs.Func`**：Go 1.21+ 的 `flag.Func` 也能实现，但 `String()` 返回空串、无法回读当前值；`hostList` 能把已收集的 host 交出去，两处（打印 + `--open` 取目标）都从同一个实例读，避免两套状态。

**校验失败怎么落地**：`Set` 返回 error → `fs.Parse` 返回 error → `runWeb` 返回 error → `main` 打 `错误: …` 并 exit 1。**在拼 URL 之前就退出**，不留半截输出。

**为什么 flag 名是 `--host` 而不是 `--url` / `--domain`**：`--host` 直接对应 URL 的 host 部分，语义最短。

### D4 —— `--host` 只收**纯主机名 / IPv4**，其余一律报错

**接受**：`[A-Za-z0-9._-]`，长度 ≤ 253（DNS 名字上限）—— 覆盖 `ccl.example.com`、`my_host.lan`、`192.168.1.5`、`localhost`。

**拒绝**（报错退出，不静默纠正）：
- 含 `://` → 那是 scheme，不是主机名
- 含 `:` → 那是端口（**也顺带拒掉 IPv6 字面量** `::1`）
- 含 `/` → 那是路径
- 含 `@` → 那是 userinfo
- 含空格 / 控制字符
- 空串

**为什么不"聪明地"接受 scheme 和端口**：用户明确选了「只收纯主机名」。好处是**语义单一**：一条 `--host` 永远表示「一个主机名」，端口恒为 4318 —— 用户不需要记"什么时候会加端口、什么时候不加"。代价是走 HTTPS 反代（`https://dash.example.com`）要靠反向代理在 443 上收，转到 4318 —— 这是**部署侧**的事，ccl 不掺和。

**IPv6 为什么不特殊支持**：URL 里要写成 `http://[::1]:4318/...`（带方括号），与"纯主机名"的语义冲突；且本机 IPv6 只有 link-local（需 zone id），跨网段不可达。

### D5 —— `--open` 打开 **`--host` 的第一条**（没给才回退 `127.0.0.1`）

**为什么不是"自动发现的第一条"**：自动发现的第一条是"按接口顺序的第一个真实网卡" —— 在多网卡机器上，这个地址对应的网络**用户当前未必连着**（比如人在 WiFi 覆盖范围外，笔记本还插着网线）。`127.0.0.1` 是唯一保证能开的。

**为什么给了 `--host` 就开它**：用户显式点名了域名，那就是他现在要看的入口。

**与 D4 的交互**：`--host` 只收主机名 → 拼出来的 URL 一定是 `http://<host>:4318/ui?token=<tok>`，不会有奇形怪状的 URL。

### D6 —— 输出**组装**与**打印**拆开，组装结果可测

```go
type dashURL struct {
    url   string
    extra bool   // 是否由 --host 指定
}

// dashboardURLs 组装要打印的看板 URL（顺序即打印顺序）。
func dashboardURLs(tok string, realIPs []string, extraHosts []string) []dashURL
```

- 自动部分：`realIPs` 截断到 4 条 + `127.0.0.1`
- 额外部分：`extraHosts` 全部（上限 20），**去重**（与自动部分同 host 的跳过 —— 不打两行一样的）
- 每条 URL 形如 `http://<host>:4318/ui?token=<tok>`

**为什么拆开**：不拆的话，"上限 5 条"、"追加不受限"、"去重"这三条规则只能靠**捕获 stdout** 来测（还得能注入假的网卡列表）；拆开后 `dashboardURLs` 是纯函数，直接断言返回值。网卡枚举也照此拆：`lanIPv4s()`（读系统）+ `realIPv4s([]ifaceAddr)`（纯逻辑，可测）。

**打印格式**：`--host` 追加的那几条在行尾标 `(--host 指定)`，让用户一眼分出哪些是自动发现的、哪些是自己点的。

### D7 —— `serve --status` 与 `stats` 的 web 行**不动**

`ccl serve --status` 是**状态摘要**（pid / 端口 / db 大小 / quota），一行 `web: http://127.0.0.1:4318/ui?token=…` 足够；塞 5 行 URL 会把摘要撑爆。`ccl stats` 同理（它只给一个"想看更多就跑 ccl web"的提示）。

**但 spec 怎么说**：现有 spec 有 "serve --status reports the dashboard URL" 场景，只要求"包含看板 URL"，没要求条数 —— 保持一条不违反。

## Risks / Trade-offs

- **[虚拟网卡识别是启发式，会误判/漏判]** → 误判多一行死链，漏判也多一行死链；都**不影响功能**。已把判定收敛成一张可测的表（`isVirtualBridge`），改一行就能调。
- **[`--host` 的域名可能根本不通]** → ccl 不探活（NG4），死链由用户自己保证。`--host` 的帮助文案里点明"要保证 DNS 与端口可达"。
- **[token 出现在更多链接里 = 泄漏面变大]** → 链接多 = 终端历史 / 截图 / 工单里 token 的副本变多。`--host` 指向公网域名时 token 等于暴露公网（拿到它就能改本机 provider 明文凭证与 `CLAUDE.md`）。缓解：`--host` 是显式 opt-in，默认不传；帮助文案里给出警告；`ccl web --rotate` 随时可作废。
- **[上限 5 条是拍脑袋的]** → 但它是"上限"不是"目标"：真实网卡 ≤3 的机器（本机）只会打 4 条，不会被凑数。
- **[`--host` 上限 20 是拍的]** → 防手滑而已；真要 21 条的场景不存在。
- **[改了 spec 里 `--backfill` 的措辞，属于顺带修正]** → 不是本次功能的一部分，但不改的话新 spec 就继续说谎（`ccl web --backfill` 实际报 unknown flag）。已在 proposal 与 tasks 里显式标出，不是静默改动。

## Migration Plan

无数据迁移。改动全在 `ccl web` 的 stdout 与新增 flag 上：

- **回滚**：revert 即可，没有持久化状态被改写（token 机制不动）。
- **兼容**：不传 `--host` 时，自动发现的链接集合是原来的**超集**（原来那两条仍在）；任何依赖旧输出的脚本需要改成取第一行（原来也是取第一行 —— 第一条仍是第一个真实网卡地址）。

## Open Questions

（无 —— `--host` 的接受范围、`--open` 的目标、枚举策略已由用户确认）
