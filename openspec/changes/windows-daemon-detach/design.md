## Context

当前状态：

- `cmd/cc-launcher/probe.go:83-85` fork daemon：`exec.Command(exe, "serve")` + `configureSetpgid(cmd)`
- Unix（`probe_unix.go`）：设 `SysProcAttr.Setpgid = true` → daemon 独立进程组
- Windows（`probe_windows.go`）：**no-op** → daemon 继承父进程的控制台

Windows 上"谁能让 daemon 收到 SIGTERM"这件事，Go 运行时（1.26 源码实测）给出的答案是唯一的：

- `runtime/os_windows.go` 的 `ctrlHandler`：`CTRL_C_EVENT` / `CTRL_BREAK_EVENT` → SIGINT；`CTRL_CLOSE_EVENT` / `CTRL_LOGOFF_EVENT` / `CTRL_SHUTDOWN_EVENT` → **SIGTERM**
- `syscall/types_windows.go` 的信号名表 → `15: "terminated"`（所以日志里看到 `terminated` 就是 SIGTERM）
- `os/exec_windows.go` 的 `Process.signal`：非 `Kill` 的信号一律返回 `EWINDOWS` → **外部程序无法给另一个进程发 SIGTERM**；`Kill` 走 `TerminateProcess`，不可捕获、不跑 signal handler
- 结论：Windows 上 SIGTERM 的**唯一**来源是控制台控制事件。`ccl serve --stop` / `--restart` 走的是 `p.Kill()`，永远不会产生"收到信号"那行日志

约束：

- daemon 必须继续**把日志写进文件**（`~/.cc-launcher/serve.log`）—— 它是"出事时唯一能看的东西"，不能因为 detach 就变成哑巴
- CI 跑不了 Windows，跨平台编译检查只能保证"能编过"，保证不了"运行时行为对"
- 主 spec 的「daemon is forked into a new process group」只写了 Unix

## Goals / Non-Goals

**Goals:**

- Windows 上 daemon 不再受**控制台控制事件**影响
- Windows 上 `exit` 之后终端窗口能正常关闭
- 与 Unix 的 `Setpgid` 语义对齐：daemon 的生命周期不绑在启动它的终端上
- daemon 的日志一条不丢

**Non-Goals:**

- 不给 Windows 做 graceful stop 通道（`ccl serve --stop` 仍是硬杀）—— 独立议题
- 不改 Unix 的 fork 行为
- 不改 daemon 内部（信号处理 / HTTP / db / 额度刷新）
- 不做 daemon 的看门狗 / 自恢复（另一个独立议题：daemon 死掉后没有自动重启）
- 不管注销 / 关机 —— 那些是操作系统结束所有进程，与控制台无关

## Decisions

### D1: 用 `DETACHED_PROCESS`，不是 `CREATE_NEW_PROCESS_GROUP`

`CREATE_NEW_PROCESS_GROUP`（0x200）看着像 `Setpgid` 的 Windows 对应物，但它**只影响 Ctrl+C 的投递**（新进程组默认屏蔽 `CTRL_C_EVENT`），**不影响 `CTRL_CLOSE_EVENT`** —— 后者发给所有附着在控制台上的进程，不管进程组。所以单用它：

- 关窗口时 daemon **照样**被杀（症状 2 没修）
- daemon **照样**吊着控制台不让它关（症状 1 没修）

`DETACHED_PROCESS`（0x8）才是对症的药：MSDN 明确 "For console processes, the new process does not inherit its parent's console" → 子进程**没有控制台** → `SetConsoleCtrlHandler` 注册不上 → 任何控制台控制事件都收不到。

最终 flags：`DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP`。

- `DETACHED_PROCESS` 是起作用的那个
- `CREATE_NEW_PROCESS_GROUP` 在 `DETACHED_PROCESS` 下会被系统忽略（MSDN："This restriction does not apply to processes that are created with the DETACHED_PROCESS flag"），属冗余保险 —— 万一将来有人去掉 `DETACHED_PROCESS`，Ctrl+C 至少不会波及 daemon

**被否掉的替代方案：**

- **`CREATE_NO_WINDOW`（0x08000000）**：也是"没有控制台"，效果接近。区别在语义：它是"运行但不显示控制台窗口"，进程仍被视为 console application；`DETACHED_PROCESS` 明确表达"不继承父进程的控制台"这个意图。两者对本场景等价，选后者。
- **Windows 服务 / 计划任务 / Job Object**：能给出更强的保证（开机自启、崩溃重启），但引入安装、权限、卸载一整套运维面，远超本 change 范围，且与 `ccl`"零安装、随用随起"的定位冲突。
- **只在 `ccl serve --stop` 里处理**：治不了本 —— daemon 依然吊着控制台、依然会被误杀。

### D2: 顺带设 `HideWindow: true`

Go 的 `syscall.SysProcAttr.HideWindow` 会加上 `STARTF_USESHOWWINDOW` + `SW_HIDE`。对 console 进程本身无影响，但能挡住"将来某个改动让 daemon 变成 GUI 进程"时突然弹窗。零成本，保留。

### D3: 常量来源 —— 跟仓库既有取舍一致，不为常量引入 x/sys

`syscall` 包只导出了 `CREATE_NEW_PROCESS_GROUP`（`syscall/types_windows.go:195`），**没有 `DETACHED_PROCESS`**。两个选择：

1. `golang.org/x/sys/windows` —— 已有 `DETACHED_PROCESS = 0x00000008`（`types_windows.go:253`）。x/sys 目前是 indirect 依赖（v0.47.0），import 后 `go mod tidy` 把它挪到直接 require —— 一行 go.mod 变动，无新增下载。
2. 本地写 `const detachedProcess = 0x8` —— go.mod 零变动。

**选 2**：仓库里已有明确先例 —— `cmd/cc-launcher/compact_windows.go:10-11` 为了不引 `x/sys/windows` 宁愿用 `syscall.NewLazyDLL` 自己调 Win32 API，注释里写得很清楚"那会给本仓库加一个新依赖"。同一个取舍不该在同一个仓库里出现两套答案。

（初稿这里选的是 1，理由是"抄常量会忘了同步"。实施时否掉了：Win32 的 `CreateProcess` 创建标志是 WinNT 3.1 起就冻结的常量，不会变；而 `CREATE_NEW_PROCESS_GROUP` 用标准库 `syscall` 已有的那个，**只有一个**值需要手写，忘了同步的风险不存在。）

顺带说明：`CREATE_NEW_PROCESS_GROUP` 直接用标准库 `syscall` 的，**不**从 x/sys 取 —— 同一个文件里两个常量分属两个来源更难看。

### D4: 日志不依赖控制台

detach 之后 daemon 没有任何控制台 —— 但它的日志本来就不走控制台：

- `probe.go:95-102`：stdout / stderr 直接重定向到 `~/.cc-launcher/serve.log` 的文件句柄
- `serve.go:132-135`：daemon 自己再 `log.SetOutput(logFile)` 兜一层（手动启动的 daemon 也走这条）

Go 的 `syscall/exec_windows.go:392` 无条件设 `STARTF_USESTDHANDLES` —— **标准句柄的传递与控制台附着是两件独立的事**，`DETACHED_PROCESS` 不影响句柄继承。所以日志一条不丢。

### D5: 已知后果 —— Windows 上 daemon 不再收到 SIGTERM

detach 之后，Windows 上 daemon 永远收不到 SIGTERM（唯一的来源就是控制台事件）→ `serve.go:239-246` 的 SIGTERM graceful shutdown 路径在 Windows 上**变成不可达**。

这是**回归到 Unix 的语义**，不是新问题：

- 今天 Windows 上的 graceful shutdown 是"关窗口"这个**误杀**顺带触发的 —— 巧合，不是设计
- `ccl serve --stop` 在 Windows 上一直是 `p.Kill()` → `TerminateProcess`（`stop_windows.go:35`）→ 硬杀，从来没有优雅路径

所以本 change **不引入**任何新的停止语义变化。真正该做的是给 Windows 补一个真正的 graceful stop 通道（daemon 起一个受控的 shutdown 端点，`--stop` 去调它），那是独立 change。

### D6: 验证靠脚本 + 人工，CI 覆盖不到

仓库 CI 跑不了 Windows，Go 的跨平台编译检查只能保证"能编过"。所以要写 `bin/verify-windows-daemon-detach.ps1`：在 Windows 上起终端 → 跑 `ccl` 拉起 daemon → 验证 daemon 活着 → 关终端 → 验证 daemon 仍活着。

本仓库已有"目标 OS 上跑脚本"的先例（`bin/verify-sessions-docker.sh` / `bin/verify-console-e2e.sh`），沿用同一思路：脚本负责断言，输出贴回来人工核对。

## Risks / Trade-offs

- **[detach 后 Windows 上没有优雅停止路径]** → 与今天等价（今天也没有）；真正的 graceful stop 单开 change
- **[daemon 死掉后没有自动重启]** → 现状不变；但 detach 之后 daemon 不会再被误杀，**这个风险实际上变小了**（今天的误杀是"每次关终端就断一次"）
- **[对 `DETACHED_PROCESS` 语义的理解有偏差]** → 用 PowerShell 脚本在真机上验证（D6），不靠推理下结论
- **[x/sys 从 indirect 变 direct]** → **已规避**（D3 改为本地定义常量）→ go.mod 零变动，无新增依赖
- **[daemon 变成"无终端的孤儿进程"]** → 这正是 Unix 上的现状（`Setpgid` + disown），Windows 上是对齐它
- **[手动前台启动的 daemon（`ccl serve`）不受影响]** → detach 只作用于 `forkDaemon` 这条自动拉起路径；手动启动本来就是前台，行为不变
- **[注销 / 关机仍会结束 daemon]** → 操作系统的行为，与控制台无关；不在本 change 的承诺范围内

## Migration Plan

不需要数据迁移。行为变化发生在 daemon 启动的那一刻：

- 已经跑着的旧 daemon 仍附着在控制台上 → 换 binary 后需要 `ccl serve --restart`（或重启一次终端）才会换成新行为
- 回滚：还原 `probe_windows.go` 即可 —— 无数据格式变化、无配置变化、无对外契约变化

## Open Questions

- Windows 上长期没有终端的 daemon，会不会被某些"孤儿进程清理"工具（Windows 空会话清理、第三方优化软件）当成泄漏进程杀掉？—— 未验证，交给脚本在真机上观察一段时间
- 是否要顺手给 Windows 补 graceful stop？—— 本 change 不做，已记为独立议题
