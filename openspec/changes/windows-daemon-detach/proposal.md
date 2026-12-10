## Why

Windows 上 daemon 挂在用户的终端控制台上，导致两件事同时坏掉：

1. **shell `exit` 之后窗口不关**。Windows 控制台要等所有**附着在它上面**的进程都退出才关闭。daemon 是 `ccl` fork 出来的、`ccl` 又跑在用户的终端里 → daemon 附着在这个控制台上 → shell 退出后窗口吊着不走。用户看到的是"exit 卡住了"（其实 `exit` 早就执行完，窗口只是没人关）。

2. **用户强行关窗口 → daemon 被误杀**。conhost 关闭时向所有附着进程发 `CTRL_CLOSE_EVENT`；Go 运行时把 `CTRL_CLOSE_EVENT` / `CTRL_LOGOFF_EVENT` / `CTRL_SHUTDOWN_EVENT` 三个控制台事件映射成 SIGTERM（`runtime/os_windows.go` 的 `ctrlHandler`）→ daemon 收到 SIGTERM → 优雅退出 → 遥测采集断、额度刷新停、看板 `:4318` 不可达。而且这跟用户的主观意图完全无关：用户只是想关个终端。

Unix 上这两件事都不会发生：`SysProcAttr.Setpgid=true` 让 daemon 独立成进程组，关终端时内核只给**前台进程组**发 SIGHUP，daemon 既不受影响、也不吊着窗口。Windows 上 `configureSetpgid` 是 no-op → **平台不对称**：daemon 的生命周期 = 终端窗口的生命周期。

## What Changes

- Windows 上 fork daemon 时让子进程**不继承父进程的控制台**（`DETACHED_PROCESS`）→ daemon 收不到任何控制台控制事件 → **关掉终端窗口不再杀它**
  - 边界：注销 / 关机照样会结束所有进程（操作系统行为，与控制台无关），本 change 不管这一层
- daemon 的生命周期不再绑在终端窗口上（与 Unix 的 `Setpgid` 语义对齐）
- 主 spec 的「daemon is forked into a new process group」补上 Windows 的等价语义与场景（现在只写了 Unix）
- 补一个 Windows 验证脚本：CI 跑不了 Windows，这个行为变化只能靠脚本 + 人工确认

**明确不改的**（划界）：

- Unix 的 fork 行为一字不改
- `ccl serve --stop` 的停止路径不改（Windows 上本来就是 `TerminateProcess` 硬杀，从来就没有过优雅停止）—— Windows 上真正的 graceful stop 是**独立议题**，本 change 不碰
- daemon 内部的信号处理、HTTP 服务、db 逻辑全不改

## Capabilities

### New Capabilities

（无）

### Modified Capabilities

- `daemon-lifecycle`: 整条替换「daemon is forked into a new process group」—— 补上 Windows 的等价语义（脱离控制台、不受控制台控制事件影响）与相应场景

## Impact

- `cmd/cc-launcher/probe_windows.go`: `configureSetpgid` 从 no-op 改成设置 `SysProcAttr`（`CreationFlags` + `HideWindow`）
- `golang.org/x/sys`: **不引入**。`DETACHED_PROCESS` 标准库 `syscall` 没有，按仓库既有取舍（见 `compact_windows.go:10-11`）在本地定义常量；`CREATE_NEW_PROCESS_GROUP` 用标准库 `syscall` 已有的那个 → go.mod 零变动（design D3）
- `openspec/specs/daemon-lifecycle/spec.md`: 「daemon is forked into a new process group」整条替换（MODIFIED 是**整条替换**，归档后要逐条核对场景数）
- 新增 `bin/verify-windows-daemon-detach.ps1`: Windows 上验证「exit 后窗口能关」+「关窗口后 daemon 仍活着」
- **已知后果**: detach 之后 Windows 上 daemon 不再收到 SIGTERM → `serve.go` 里的 SIGTERM graceful shutdown 路径在 Windows 上变成不可达（Unix 不变）。Windows 上 `ccl serve --stop` 仍是硬杀，与今天一致 —— 但今天的"优雅退出"其实是被误杀顺带触发的，属于巧合而非设计。
