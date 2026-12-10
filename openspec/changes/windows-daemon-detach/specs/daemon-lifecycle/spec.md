## MODIFIED Requirements

### Requirement: daemon is forked into a new process group
`ccl serve` MUST be launched detached from the process that started it, so that the daemon's lifetime depends on neither `ccl`'s PID nor the terminal the launcher ran in.

**On Unix**, the daemon MUST be launched with `SysProcAttr.Setpgid: true` so that it has its own PGID, independent of ccl's PID and Claude Code's forked children. This prevents `ccl serve --stop` from accidentally signaling Claude Code or its child processes.

**On Windows**, the daemon MUST be launched so that it does NOT inherit the console of the process that started it. A daemon that inherits that console stays a member of it, and Windows delivers console control events — `CTRL_CLOSE_EVENT`, `CTRL_LOGOFF_EVENT`, `CTRL_SHUTDOWN_EVENT` — to every process attached to the console, which the Go runtime maps to SIGTERM. An inherited console therefore ties the daemon's lifetime to the terminal window in both directions: the window cannot close while the daemon is attached to it, and closing the window terminates the daemon. The daemon MUST instead be launched with no console of its own, so that it receives no console control event.

The daemon's standard output and standard error MUST keep reaching the log file the launcher records, whether or not the daemon has a console of its own.

#### Scenario: daemon survives ccl's syscall.Exec
- **WHEN** ccl forks `ccl serve` (new PGID) and then `syscall.Exec`s Claude Code (inherits ccl's original PGID)
- **THEN** the daemon's PID and PGID are different from Claude Code's; killing one does not affect the other

#### Scenario: ccl serve --stop SIGTERM does not affect Claude Code
- **WHEN** Claude Code is running (started by previous `ccl`) and user runs `ccl serve --stop`
- **THEN** the SIGTERM goes only to the daemon PGID (not Claude Code's); Claude Code keeps running

#### Scenario: the terminal window closes when the shell exits (Windows)
- **WHEN** the user runs `ccl` in a terminal on Windows and then exits that shell, and the daemon was started by that `ccl`
- **THEN** the terminal window closes as it would without the daemon, and the daemon keeps running

#### Scenario: closing the terminal window does not stop the daemon (Windows)
- **WHEN** the user closes the terminal window on Windows while the daemon is running
- **THEN** the daemon keeps running, keeps serving the metrics endpoint, and keeps refreshing the quotas

#### Scenario: the daemon records its log without a console (Windows)
- **WHEN** the daemon is running on Windows with no console of its own
- **THEN** its log lines still reach the log file in the launcher's state directory
