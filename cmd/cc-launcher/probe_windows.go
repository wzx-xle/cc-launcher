//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

// detachedProcess 是 Win32 `CreateProcess` 的 DETACHED_PROCESS 创建标志（0x8）。
//
// 标准库 `syscall` 只导出了 `CREATE_NEW_PROCESS_GROUP`，没有这个；而
// `golang.org/x/sys/windows` 会给本仓库加一个直接依赖 —— 按 `compact_windows.go`
// 的既有取舍（那里为了不引 x/sys 宁可自己用 `syscall.NewLazyDLL` 调 Win32 API），
// 这里本地定义。Win32 的创建标志自 WinNT 3.1 起就是冻结的常量，不会变。
//
// MSDN 原文：
//
//	"For console processes, the new process does not inherit its parent's
//	 console (the default). The new process does not have access to the
//	 console handles of its parent."
const detachedProcess = 0x00000008

// configureSetpgid 在 Windows 上把 daemon 从父进程的控制台里摘出去。
//
// Unix 上靠 `Setpgid=true` 让 daemon 独立成进程组，关终端时内核只给**前台进程组**
// 发 SIGHUP，daemon 既不受影响、也不吊着窗口。Windows 没有等价机制 —— 不做这一步
// 会同时坏掉两件事，且都跟用户的主观意图无关：
//
//  1. **shell `exit` 之后窗口不关**。Windows 控制台要等所有**附着在它上面**的进程
//     都退出才关闭。daemon 附着在用户终端上 → shell 退了窗口还吊着 → 用户看到
//     "exit 卡住了"（其实 exit 早就执行完，窗口只是没人关）。
//
//  2. **用户强关窗口 → daemon 被误杀**。conhost 关闭时向所有附着进程发
//     `CTRL_CLOSE_EVENT`，Go 运行时把它映射成 SIGTERM（`runtime/os_windows.go` 的
//     `ctrlHandler`：`CTRL_CLOSE_EVENT` / `CTRL_LOGOFF_EVENT` / `CTRL_SHUTDOWN_EVENT`
//     → SIGTERM）→ daemon 收到 SIGTERM 优雅退出 → 遥测采集断、额度刷新停、看板
//     `:4318` 不可达。用户只是关了个终端，却把 daemon 杀了。
//
// Windows 上 SIGTERM 的**唯一**来源就是这些控制台事件：`os.Process.Signal(SIGTERM)`
// 直接返回 `EWINDOWS`（`os/exec_windows.go`），外部程序没法给另一个进程发 SIGTERM；
// `ccl serve --stop` 走的是 `p.Kill()` → `TerminateProcess`，不可捕获、不跑 signal
// handler → **永远不会**打出「收到信号 terminated」那行日志。
//
// **为什么 `CREATE_NEW_PROCESS_GROUP` 不够**（别把它当成 Setpgid 的 Windows 对应物）：
// 它只影响 **Ctrl+C 的投递**（新进程组默认屏蔽 `CTRL_C_EVENT`），**挡不住
// `CTRL_CLOSE_EVENT`** —— 后者发给所有附着在控制台上的进程，不管进程组归属。
// 单用它的话：关窗口时 daemon 照样被杀，窗口也照样关不掉，两个症状一个都修不了。
// MSDN 明说 DETACHED_PROCESS 下 CREATE_NEW_PROCESS_GROUP 会被忽略，这里留着只是
// 冗余保险 —— 万一将来有人去掉 DETACHED_PROCESS，Ctrl+C 至少不会波及 daemon。
//
// **日志不受影响**：stdout/stderr 走的是**文件句柄**（`probe.go` 把它们重定向到
// `~/.cc-launcher/serve.log`，`serve.go` 里再用 `log.SetOutput` 兜一层）。Go 的
// `syscall/exec_windows.go` 无条件设 `STARTF_USESTDHANDLES` —— **标准句柄的传递与
// 控制台附着是两件独立的事**，`DETACHED_PROCESS` 不影响句柄继承。daemon 的日志
// 一条不丢。
func configureSetpgid(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: detachedProcess | syscall.CREATE_NEW_PROCESS_GROUP,
		HideWindow:    true,
	}
}
