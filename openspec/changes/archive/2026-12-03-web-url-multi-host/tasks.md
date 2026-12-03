## 1. 网卡枚举（design D1 / D2）

- [x] 1.1 `cmd/cc-launcher/web.go`：`lanIPv4()` 拆成两层 —— `collectIfaces()` 读系统 → `realIPv4s([]ifaceAddr)` 纯逻辑（可测）；`ifaceAddr` 是 `net.Interface` 的可测试替身（name / up / loopback / v4 列表）
- [x] 1.2 新增 `isVirtualBridge(name string) bool`：接口名小写化后按模式表匹配 —— Docker（`docker` 前缀 / `br-` 前缀）、Linux bridge（`br` + 全数字）、容器 veth（`veth` 前缀）、CNI / flannel、libvirt / VMware / VirtualBox、macOS Docker（`bridge` 前缀）、Windows 虚拟（`vEthernet` 前缀 / 名字含 `wsl` / `hyper-v`）；**保留**物理网卡与 VPN 隧道（`wg` / `tun` / `tap` / `utun` / `tailscale` / `zt` 前缀）
- [x] 1.3 上限语义：真实网卡地址截断到 **4** 条（接口顺序）+ `127.0.0.1` 1 条 → 自动发现合计 **≤5 条**，loopback 永不丢
- [x] 1.4 用 LSP `findReferences` 确认 `lanIPv4` 的影响面（旧函数只有 `printWebURLs` 一个调用点）

## 2. URL 组装（design D6）

- [x] 2.1 新增 `dashURL{url string; extra bool}` 与纯函数 `dashboardURLs(tok string, realIPs []string, extraHosts []string) []dashURL`
- [x] 2.2 去重：`extraHosts` 里与自动部分同 host 的跳过（不打两行一样的）
- [x] 2.3 `printWebURLs` 改成打印组装结果；`extra` 的行尾标 `(--host 指定)`，让用户分得出哪些是自己点的
- [x] 2.4 打印顺序：真实网卡（接口顺序）→ `127.0.0.1` → `--host` 追加的

## 3. `--host` flag（design D3 / D4）

- [x] 3.1 `hostList` 实现 `flag.Value`（`String()` / `Set()`）→ 可重复；`fs.Var(&hostList{}, "host", ...)` 注册
- [x] 3.2 `validateHost(v string) error`：只收 `[A-Za-z0-9._-]`、长度 ≤253；含 `://` / `:` / `/` / `@` / 空格 / 空串 → 报错（**顺带拒掉 IPv6 字面量**，`:` 在字符集外）
- [x] 3.3 校验失败 → `Set` 返回 error → `fs.Parse` 返回 error → `runWeb` 返回 error → exit 1，**在拼 URL 之前退出**，不留半截输出
- [x] 3.4 `--host` 条数硬顶 20（防手滑），超出报错
- [x] 3.5 `registerWebFlags` 返回 `hostList` 指针（打印与 `--open` 共用同一份，避免两套状态）
- [x] 3.6 `--open` 目标：`--host` 的第一条；没给 `--host` 则 `127.0.0.1`（**不是**第一个真实网卡地址 —— 那块网卡用户当前未必连着）
- [x] 3.7 `--rotate --host x` 可组合（轮换后打印的 URL 用新 token）

## 4. 文案与文档

- [x] 4.1 `webHelp` 加 `--host` 的选项说明；更新"URL 形如"那段（现在是多条 + 可指定 host）
- [x] 4.2 `webHelp` 说明段补一句 `--host` 的可达性责任（DNS / 端口要用户自己保证，ccl 不探活）与 token 泄漏提示
- [x] 4.3 `docs/web-console.md`：更新"ccl web 打印什么"那一节

## 5. 测试

- [x] 5.1 新增 `cmd/cc-launcher/web_host_test.go`：`isVirtualBridge` 表驱动（docker0 / br-1e7ae… / br0 / veth80d… / cni0 / flannel.1 / virbr0 / vmnet8 / vboxnet0 / bridge0 / "vEthernet (WSL)" / "Hyper-V" 判 true；enp0s31f6 / wlp3s0 / "Ethernet 2" / wg0 / utun3 / tailscale0 判 false）
- [x] 5.2 同文件：`validateHost` 表驱动（合法 `ccl.example.com` / `192.168.1.5` / `my_host.lan` / `localhost`；非法 `""` / `https://x` / `x:4318` / `a/b` / `a b` / `a@b` / `::1` / `x?y`）
- [x] 5.3 同文件：`dashboardURLs` —— 上限 5 条（含 loopback）、`--host` 不受上限、去重、`--host` 条数上限 20
- [x] 5.4 同文件：`hostList.Set` 重复追加、非法值报错且**不追加**
- [x] 5.5 `cmd/cc-launcher/web_smoke_test.go`：`TestSmoke_WebHelp` 的 flag 断言加 `--host`；`TestSmoke_CompletionWebFlags` 的候选断言加 `--host`
- [x] 5.6 **变异测试验证测试本身有效**：把 `isVirtualBridge` 改成恒 false（模拟不做过滤）→ 5.1 相关断言必须红；把 `dashboardURLs` 的上限改成不截断 → 5.3 必须红；还原后全绿 —— 不是"跑通了"就算数

## 6. spec 与收尾

- [x] 6.1 `openspec validate --strict` 通过
- [x] 6.2 `CHANGELOG.md` 的 `[Unreleased]` 段记下这次改动（含 spec 漂移修正）
- [x] 6.3 本机实测：`ccl web` 打出 4 条（3 真实网卡 + loopback，**没有** docker 网桥地址）；`ccl web --host x.example.com` 追加一条；`ccl web --host https://x` 报错退出；`ccl __complete web ""` 含 `--host`
- [x] 6.4 `openspec archive web-url-multi-host` —— 归档后**逐条 diff 主 spec**：比对本 change 的三个 MODIFIED requirement 场景数，少的被吞的要补回主 spec 与归档 delta 两处
