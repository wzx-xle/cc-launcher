<#
.SYNOPSIS
    验证 Windows 上 ccl daemon 已脱离启动它的控制台（windows-daemon-detach）。

.DESCRIPTION
    背景：Windows 上 daemon 若继承了启动它的控制台，会同时坏掉两件事——
      1. shell `exit` 之后终端窗口不关（控制台要等所有附着进程退出）；
      2. 用户强行关窗口 → CTRL_CLOSE_EVENT → Go 运行时映射成 SIGTERM → daemon 被误杀。

    本脚本用**机制断言**代替肉眼判断：daemon 是否还挂在启动它的那个控制台上。
    Windows 的 GetConsoleProcessList 能列出「附着在调用方控制台上的所有进程」——
    daemon 的 PID 在不在这个列表里，直接决定上面两个症状会不会发生。

    两阶段用法：

      阶段 1（机制断言 + 写检查点）：
          .\bin\verify-windows-daemon-detach.ps1

      —— 然后**用鼠标点 X 关掉那个终端窗口**（或在新窗口里跑 exit）——

      阶段 2（断言「关窗口后 daemon 仍活着，且日志里没有误杀」）：
          .\bin\verify-windows-daemon-detach.ps1 -Phase2

    脚本必须**在一个真正的终端窗口里**跑（需要有控制台）。
    在 ISE / VS Code 内置终端以外的地方跑，GetConsoleProcessList 会失败。

.PARAMETER Phase2
    阶段 2：读阶段 1 留下的检查点，断言 daemon 仍存活、serve.log 里没有新增
    「收到信号 terminated」。

.PARAMETER CclPath
    ccl 可执行文件路径。默认从 PATH 找，找不到再试 scoop 的常见位置。

.EXAMPLE
    .\bin\verify-windows-daemon-detach.ps1
    .\bin\verify-windows-daemon-detach.ps1 -Phase2
#>

[CmdletBinding()]
param(
    [switch]$Phase2,
    [string]$CclPath
)

$ErrorActionPreference = 'Stop'

# ---------------------------------------------------------------- 基础设施

$script:Failures = 0
$script:Checks   = 0

function Write-Head($text) {
    Write-Host ''
    Write-Host "=== $text ===" -ForegroundColor Cyan
}

function Assert-That {
    param(
        [Parameter(Mandatory)][string]$Name,
        [Parameter(Mandatory)][bool]$Condition,
        [string]$Detail = ''
    )
    $script:Checks++
    if ($Condition) {
        Write-Host ("  [PASS] {0}" -f $Name) -ForegroundColor Green
        if ($Detail) { Write-Host ("         {0}" -f $Detail) -ForegroundColor DarkGray }
    } else {
        $script:Failures++
        Write-Host ("  [FAIL] {0}" -f $Name) -ForegroundColor Red
        if ($Detail) { Write-Host ("         {0}" -f $Detail) -ForegroundColor Red }
    }
}

function Write-Info($text) {
    Write-Host ("  [INFO] {0}" -f $text) -ForegroundColor DarkGray
}

# ---------------------------------------------------------------- 常量与路径

$StateDir   = Join-Path $env:USERPROFILE '.cc-launcher'
$PidFile    = Join-Path $StateDir 'daemon.pid'
$LogFile    = Join-Path $StateDir 'serve.log'
$Checkpoint = Join-Path $StateDir 'verify-detach-checkpoint.json'

# Go 运行时把 CTRL_CLOSE/LOGOFF/SHUTDOWN 三个控制台事件映射成 SIGTERM，
# Windows 上 SIGTERM 的名字就叫 "terminated"（syscall/types_windows.go）。
# serve.go 收到它就打这行日志——它是「daemon 被控制台事件误杀」的指纹。
$MisKillMarker = '收到信号 terminated'

# ---------------------------------------------------------------- P/Invoke

if (-not ('CclConsoleApi' -as [type])) {
    Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;

public static class CclConsoleApi
{
    [DllImport("kernel32.dll", SetLastError = true)]
    public static extern uint GetConsoleProcessList(uint[] processList, uint processCount);
}
'@
}

function Get-ConsolePids {
    <#
      返回附着在**本进程控制台**上的所有进程 PID。
      调用方必须自己有控制台，否则返回空数组。
    #>
    $buf = New-Object 'uint32[]' 512
    $n = [CclConsoleApi]::GetConsoleProcessList($buf, [uint32]$buf.Length)
    if ($n -eq 0) { return @() }
    return @($buf[0..($n - 1)])
}

function Test-HasConsole {
    return (@(Get-ConsolePids).Count -gt 0)
}

function Get-DaemonPid {
    if (-not (Test-Path $PidFile)) { return 0 }
    # -Encoding UTF8：pid 文件是纯 ASCII，但显式指定编码可避免
    # PS 5.1 按 ANSI 解码时踩到同类坑（见 Get-ServeLogLines 的说明）。
    $raw = Get-Content $PidFile -Raw -Encoding UTF8 -ErrorAction SilentlyContinue
    if (-not $raw) { return 0 }
    $parsed = 0
    if ([int]::TryParse($raw.Trim(), [ref]$parsed)) { return $parsed }
    return 0
}

function Test-ProcessAlive {
    param([int]$TargetPid)
    if ($TargetPid -le 0) { return $false }
    return [bool](Get-Process -Id $TargetPid -ErrorAction SilentlyContinue)
}

function Test-PortReachable {
    param([string]$Address = '127.0.0.1', [int]$Port = 4318, [int]$TimeoutMs = 500)
    $client = New-Object System.Net.Sockets.TcpClient
    try {
        $async = $client.BeginConnect($Address, $Port, $null, $null)
        if (-not $async.AsyncWaitHandle.WaitOne($TimeoutMs, $false)) { return $false }
        $client.EndConnect($async)
        return $true
    } catch {
        return $false
    } finally {
        $client.Close()
    }
}

function Get-ServeLogLines {
    <#
      读 serve.log 的全部行；文件不存在或读不出来就返回空数组。

      **必须显式 -Encoding UTF8**：serve.log 是 Go 写的 UTF-8 无 BOM，而
      Windows PowerShell 5.1 的 Get-Content 默认按系统 ANSI(GBK) 解码 →
      「监听 :4318」「收到信号 terminated」这些中文全部变乱码 →
      下面的 `-like` 匹配全部落空。
      后果不是"报红"，是**报绿**：阶段 2 的「关窗口没有触发 SIGTERM」断言
      会恒真，daemon 真被误杀了也看不出来（恒绿比误报红危险得多）。
      PS 5.1 / 7+ 的 -Encoding UTF8 语义一致（按 UTF-8 读），两边都对。
    #>
    if (-not (Test-Path $LogFile)) { return @() }
    try {
        return @(Get-Content $LogFile -Encoding UTF8 -ErrorAction SilentlyContinue)
    } catch {
        return @()
    }
}

function Resolve-Ccl {
    param([string]$Explicit)
    if ($Explicit) {
        if (-not (Test-Path $Explicit)) { throw "指定的 ccl 路径不存在: $Explicit" }
        return (Resolve-Path $Explicit).Path
    }
    $cmd = Get-Command 'ccl' -ErrorAction SilentlyContinue
    if ($cmd) { return $cmd.Source }
    foreach ($candidate in @(
            (Join-Path $env:USERPROFILE 'scoop\shims\ccl.exe'),
            (Join-Path $env:LOCALAPPDATA 'Microsoft\WinGet\Links\ccl.exe'),
            (Join-Path $env:ProgramFiles 'cc-launcher\ccl.exe'))) {
        if (Test-Path $candidate) { return $candidate }
    }
    throw '找不到 ccl 可执行文件。用 -CclPath 指定，或把 ccl 放进 PATH。'
}

function Invoke-Ccl {
    param([string]$Exe, [string[]]$Arguments)
    # 注意：不要用 2>&1。PowerShell 5.1 会把 native 命令的 stderr 转成 ErrorRecord，
    # 碰上 $ErrorActionPreference='Stop' 会抛 NativeCommandError 把脚本打断。
    # 这里直接丢掉 stderr（我们要看的输出都在 stdout）。
    $prev = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    try {
        $out = & $Exe @Arguments 2>$null | Out-String
        $exit = $LASTEXITCODE
    } finally {
        $ErrorActionPreference = $prev
    }
    return [pscustomobject]@{ ExitCode = $exit; Output = $out }
}

# ---------------------------------------------------------------- 阶段 2

function Invoke-Phase2 {
    Write-Head '阶段 2：关掉终端窗口之后'

    if (-not (Test-Path $Checkpoint)) {
        Write-Host "  [FAIL] 找不到阶段 1 的检查点: $Checkpoint" -ForegroundColor Red
        Write-Host '         先跑阶段 1（不带 -Phase2），再关窗口，最后跑本阶段。' -ForegroundColor Red
        $script:Failures++
        return
    }

    $cp = Get-Content $Checkpoint -Raw | ConvertFrom-Json
    Write-Info ("检查点时间: {0}   daemon pid: {1}   检查点时日志行数: {2}" -f `
        $cp.Time, $cp.DaemonPid, $cp.LogLines)

    # 1. daemon 还在吗
    $alive = Test-ProcessAlive -TargetPid $cp.DaemonPid
    Assert-That 'daemon 进程仍然存活' $alive `
        $(if ($alive) { "pid={0} 仍在进程表里" -f $cp.DaemonPid }
          else { "pid={0} 已从进程表里消失 —— 它跟着控制台一起死了" -f $cp.DaemonPid })

    # 2. 端口还在服务吗
    Assert-That 'daemon 仍在服务 :4318' (Test-PortReachable) `
        '关窗口后遥测 / 额度 / 看板应当照常可用'

    # 3. 日志里有没有新增「被控制台事件误杀」的指纹
    #    按**行数**定位，不用字节偏移——按字节切会切碎 UTF-8 多字节字符。
    $all = @(Get-ServeLogLines)
    $from = [int]$cp.LogLines
    if ($from -gt $all.Count) { $from = 0 }
    $newLines = @()
    if ($all.Count -gt $from) { $newLines = @($all[$from..($all.Count - 1)]) }
    $hitCount = 0
    foreach ($line in $newLines) {
        if ($line -like "*$MisKillMarker*") { $hitCount++ }
    }
    Assert-That '关窗口没有触发 SIGTERM（daemon 未被误杀）' ($hitCount -eq 0) `
        ("检查点之后 serve.log 新增 {0} 行；「{1}」出现 {2} 次" -f $newLines.Count, $MisKillMarker, $hitCount)

    if ($hitCount -gt 0) {
        Write-Host ''
        Write-Host '  → 出现这行说明 daemon 仍然挂在终端控制台上：Windows 上' -ForegroundColor Yellow
        Write-Host '    关闭控制台窗口会向所有附着进程发 CTRL_CLOSE_EVENT，' -ForegroundColor Yellow
        Write-Host '    Go 运行时把它映射成 SIGTERM，daemon 于是被「误杀」。' -ForegroundColor Yellow
    }

    Write-Head '阶段 2 汇总'
    if ($script:Failures -eq 0) {
        Write-Host "  全部 $script:Checks 条断言通过。" -ForegroundColor Green
    } else {
        Write-Host "  $script:Failures / $script:Checks 条断言失败。" -ForegroundColor Red
    }
}

# ---------------------------------------------------------------- 阶段 1

function Invoke-Phase1 {
    Write-Head '阶段 1：机制断言（daemon 是否挂在启动它的控制台上）'

    if (-not (Test-HasConsole)) {
        Write-Host '  [FAIL] 当前进程没有附着控制台，GetConsoleProcessList 不可用。' -ForegroundColor Red
        Write-Host '         请在一个真正的终端窗口（Windows Terminal / cmd / PowerShell）里重跑本脚本。' -ForegroundColor Red
        $script:Failures++
        return
    }
    Write-Info '当前进程有控制台，可以查询附着进程列表。'

    $ccl = Resolve-Ccl -Explicit $CclPath
    Write-Info "ccl: $ccl"

    # 干净起点：先停掉可能存在的 daemon
    Write-Info '停掉可能已存在的 daemon ...'
    Invoke-Ccl -Exe $ccl -Arguments @('serve', '--stop') | Out-Null
    Start-Sleep -Milliseconds 500

    $consoleBefore = @(Get-ConsolePids)
    Write-Info ("启动前，本控制台附着 {0} 个进程" -f $consoleBefore.Count)

    # ccl serve --restart 会 fork 出 daemon；daemon 是这个进程的子进程，
    # 修复前会继承本控制台，修复后不会。
    Write-Info '跑 ccl serve --restart（fork daemon） ...'
    $r = Invoke-Ccl -Exe $ccl -Arguments @('serve', '--restart')
    Write-Info ("restart 输出: " + (($r.Output -replace "`r?`n", ' | ').Trim()))

    # 等 daemon 就绪
    $daemonPid = 0
    for ($i = 0; $i -lt 30; $i++) {
        Start-Sleep -Milliseconds 200
        $daemonPid = Get-DaemonPid
        if ($daemonPid -gt 0 -and (Test-PortReachable)) { break }
    }

    Assert-That 'daemon 起来了' ($daemonPid -gt 0 -and (Test-ProcessAlive -TargetPid $daemonPid)) `
        ("daemon pid={0}" -f $daemonPid)
    Assert-That 'daemon 在服务 :4318' (Test-PortReachable)

    if ($daemonPid -le 0) {
        Write-Host '  daemon 没起来，后面的断言没有意义。' -ForegroundColor Red
        $script:Failures++
        return
    }

    # ---- 决定性断言 ----
    $consoleAfter = @(Get-ConsolePids)
    $attached = $consoleAfter -contains [uint32]$daemonPid
    Assert-That 'daemon 不在启动它的控制台的进程列表里' (-not $attached) `
        ("本控制台当前附着 {0} 个进程；daemon pid={1} {2}" -f `
            $consoleAfter.Count, $daemonPid, $(if ($attached) { '在里面 → 仍被控制台绑住' } else { '不在里面 → 已脱离' }))

    if ($attached) {
        Write-Host ''
        Write-Host '  → daemon 仍挂在控制台上，两个症状都会复现：' -ForegroundColor Yellow
        Write-Host '    1. shell exit 之后窗口不关（控制台要等所有附着进程退出）' -ForegroundColor Yellow
        Write-Host '    2. 强关窗口 → CTRL_CLOSE_EVENT → SIGTERM → daemon 被误杀' -ForegroundColor Yellow
    } else {
        Write-Host ''
        Write-Host '  → daemon 已脱离控制台。' -ForegroundColor Green
        Write-Host '    1. shell exit 之后窗口能正常关' -ForegroundColor Green
        Write-Host '    2. 强关窗口不会再杀 daemon' -ForegroundColor Green
    }

    # ---- 日志没丢 ----
    $logLines = @(Get-ServeLogLines)
    $startupHit = $false
    foreach ($line in $logLines) {
        if ($line -like "*监听 :4318*" -and $line -like "*pid=$daemonPid*") { $startupHit = $true }
    }
    Assert-That 'daemon 的日志仍然写进 serve.log（脱离控制台没有把日志弄丢）' $startupHit `
        ("serve.log 共 {0} 行；含 daemon 自己的启动行 = {1}" -f $logLines.Count, $startupHit)

    # ---- 写阶段 2 的检查点 ----
    @{
        Time      = (Get-Date).ToString('o')
        DaemonPid = $daemonPid
        LogLines  = $logLines.Count
    } | ConvertTo-Json | Set-Content -Path $Checkpoint -Encoding ASCII
    Write-Info ("检查点已写: {0}（daemon pid={1}, 日志 {2} 行）" -f $Checkpoint, $daemonPid, $logLines.Count)

    Write-Head '接下来（人工一步）'
    Write-Host '  1. **用鼠标点 X 关掉你跑 ccl 的那个终端窗口**' -ForegroundColor White
    Write-Host '     （或者在新终端里跑 exit，看看窗口能不能正常关掉）' -ForegroundColor White
    Write-Host '  2. 重新开一个终端，跑：' -ForegroundColor White
    Write-Host '       .\bin\verify-windows-daemon-detach.ps1 -Phase2' -ForegroundColor White
    Write-Host ''

    Write-Head '阶段 1 汇总'
    if ($script:Failures -eq 0) {
        Write-Host "  全部 $script:Checks 条断言通过。" -ForegroundColor Green
    } else {
        Write-Host "  $script:Failures / $script:Checks 条断言失败。" -ForegroundColor Red
    }
}

# ---------------------------------------------------------------- 入口

Write-Host 'ccl daemon 控制台脱离验证（windows-daemon-detach）' -ForegroundColor White

if ($Phase2) {
    Invoke-Phase2
} else {
    Invoke-Phase1
}

if ($script:Failures -gt 0) { exit 1 }
exit 0
