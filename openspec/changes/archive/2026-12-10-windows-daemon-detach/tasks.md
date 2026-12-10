## 1. spec

- [x] 1.1 整条替换主 spec 里「daemon is forked into a new process group」这条 requirement（design D1/D6）：保留 Unix 的 `Setpgid` 段，补上 Windows 的等价语义 —— daemon **不继承**启动它的控制台，因此不受 `CTRL_CLOSE_EVENT` / `CTRL_LOGOFF_EVENT` / `CTRL_SHUTDOWN_EVENT` 影响；并写明「标准输出/错误仍须到达日志文件」
- [x] 1.2 场景从 2 条加到 5 条：新增「exit 后窗口能关（Windows）」「关窗口 daemon 仍活（Windows）」「无控制台时日志仍落盘（Windows）」。**归档后逐条核对场景数**（MODIFIED 是整条替换，少了就是被吞的）

## 2. 实现

- [x] 2.1 `cmd/cc-launcher/probe_windows.go`：`configureSetpgid` 从 no-op 改成设置 `cmd.SysProcAttr`（`CreationFlags = DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP`，`HideWindow: true`）（design D1/D2）
- [x] 2.2 常量：`CREATE_NEW_PROCESS_GROUP` 用标准库 `syscall` 已有的；`DETACHED_PROCESS` 本地定义（**不引 `golang.org/x/sys/windows`** —— 遵循 `compact_windows.go:10-11` 的既有取舍）→ go.mod 零变动（design D3）
- [x] 2.3 注释里写死**「为什么 `CREATE_NEW_PROCESS_GROUP` 不够」**（它只挡 Ctrl+C，挡不住 `CTRL_CLOSE_EVENT`，两个症状都修不了）—— 防止后人"简化"成只留它（design D1）
- [x] 2.4 注释里写明**日志不依赖控制台**的理由（stdout/stderr 是文件句柄，`STARTF_USESTDHANDLES` 与控制台附着无关）（design D4）
- [x] 2.5 **新增** `cmd/cc-launcher/probe_windows_test.go`（`//go:build windows`）：断言 `CreationFlags` 含 `DETACHED_PROCESS` + `CREATE_NEW_PROCESS_GROUP`、`HideWindow` 为真 —— 这个 bug 不报错不崩溃、只是"东西悄悄没了"，光靠注释钉不住

## 3. 验证

- [x] 3.1 **先在未修复的 binary 上跑 `bin/verify-windows-daemon-detach.ps1` 阶段 1** → 决定性断言（daemon 在控制台进程列表里）必须 FAIL —— 证明脚本真能抓到 bug，不是恒绿
- [x] 3.2 修复后跑阶段 1 → 全部 PASS
- [x] 3.3 用鼠标关掉终端窗口 → 跑 `-Phase2` → 全部 PASS（daemon 仍存活 + `serve.log` 没有新增「收到信号 terminated」）
- [x] 3.4 `go build ./...` + `GOOS=windows GOARCH=amd64 go build ./...` 通过；`go test -tags smoke ./... -count=1` 通过（**必须带 `-tags smoke`**，不带会静默跳过 smoke 那一支）
- [x] 3.5 Unix 回归：Unix 路径一行未改（`git diff` 只有 `probe_windows.go`）；线上真实 daemon 的 `PGID == PID`（自成进程组 → 不会吃终端的 SIGHUP）；pty 挂断对照实验：同前台组 → 被 SIGHUP 杀掉，自成进程组 → 存活

## 4. 收尾

- [x] 4.1 `CHANGELOG.md` 的 `[Unreleased]` 段记一句（Windows 上 daemon 脱离终端控制台；关窗口不再误杀 daemon）
- [x] 4.2 `openspec archive` 归档；归档后**逐条比对主 spec 里那条 requirement 的场景数**（MODIFIED 是整条替换）
- [x] 4.3 归档后把 `openspec/specs/daemon-lifecycle/spec.md` 的该条 requirement 单独读一遍，确认 Windows 段落和 5 条场景都在

## 附录：验证记录（2026-12-10 实机）

两个受控 binary：`c84c401`（修复前，git worktree 单独构建）与 HEAD（修复后）。

| | 阶段 1 决定性断言 | 阶段 2（关窗口后） |
|---|---|---|
| 修复前 | **FAIL** —— daemon PID 在控制台进程列表里 | **3/3 FAIL** —— daemon 死、`:4318` 不通、`serve.log` 出现「收到信号 terminated」 |
| 修复后 | **4/4 PASS** —— daemon 已脱离控制台 | **3/3 PASS** —— daemon 存活、端口通、日志无新增误杀指纹 |

- **窗口是用真实鼠标事件点的关闭按钮**（`SetCursorPos` + `mouse_event`）—— `Stop-Process` 那种关法绕过控制台事件，测不到 `CTRL_CLOSE_EVENT` 这条路径
- 本机终端是 **Windows Terminal**（ConPTY），关的是**标签页**（`wt -w new` 开的独立窗口，不碰用户自己的会话窗口）；标签页销毁同样销毁伪控制台、同样向附着进程发 `CTRL_CLOSE_EVENT` —— 未修复版确实打出了「收到信号 terminated」，证明这条路径被真实触达
- **验证中发现并修掉脚本自己的两个编码缺陷**：① 脚本缺 UTF-8 BOM → PS 5.1 直接语法错误（仓库 `.gitattributes` 早就要求 .ps1 带 BOM）；② 读 `serve.log` 没指定编码 → PS 5.1 按 ANSI 解码 → 阶段 2 的「没有触发 SIGTERM」断言**恒真**（恒绿比误报红危险）
