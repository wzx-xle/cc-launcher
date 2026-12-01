## Why

**阈值删除是这个控制台上唯一一个「一个 POST 就能抹掉 N 天历史」的接口，而它是唯一没有护栏、也没有预演的删除入口。**

两个具体缺陷，都不是"预览数字不准"这种小事。

### 一、`days` 没有上限，换算成时间时**运行期溢出** —— 一个 POST 删光全部历史

`POST /api/sessions/prune` 只校验 `days ≥ 1`（`internal/web/sessions.go:418`），**没有上限**。换算成 cutoff 时写的是：

```go
cutoff := time.Now().Add(-time.Duration(body.Days) * 24 * time.Hour)
```

`body.Days` 是**变量** —— 常量表达式溢出会编译报错，这里不会，所以**编译期不拦、运行期静默绕回**。本机实测（只算数值，未发任何请求）：

| days | cutoff | 结果 |
|---|---|---|
| 30 | 2026-11-01 | 只删老会话 |
| **100000** | **1753-02-15** | **★★ 删光全部会话** |
| 10000000 | 2121-11-20 | ★ 溢出到未来 → 什么都不删 |
| **2147483647** | **1861-01-07** | **★★ 删光全部会话** |

即 `{"days": 100000}` = **一个 POST 抹掉磁盘上全部历史会话**。走 API 路径（curl / 脚本 / 局域网里拿到 token 的人）**没有任何预览、没有任何确认**。

（换成 `time.AddDate` 也一样不可靠：days=int64max 时它同样绕回未来、days=1e9 时给出「删光」—— **唯一可靠的护栏是显式上限校验**，不是换一种算术写法。）

### 二、前端的「预览」是**另一套计算**，对服务端行为零约束力

```
前端：算出 hit（12 个）→ confirm 说"将删除 12 个会话（45.2 MB）"
                    ↓ POST {days: 30}          ← body 里只有天数，没有会话列表
                    ↓
服务端：Index(true) 重扫磁盘 → 自己算出要删的集合（15 个）→ 删 15 个
                            ↑ 跟前端那个 12 没有任何绑定
```

对比同一批接口：

| 接口 | 客户端指定了什么 | 服务端删谁 |
|---|---|---|
| `DELETE /api/sessions/p/{pid}/{id}` | **具体会话** | 就是它 |
| `DELETE /api/sessions/p/{pid}` | **具体项目** | 该项目下全部 |
| `POST /api/sessions/prune` | **只有天数** | **服务端自己算** |

前端那个 confirm 框看起来像「我告诉你会删哪些、你确认一下」，但它对服务端行为**零约束力**。错位窗口 = **用户在 confirm 框上停留的时间**（前端**没有轮询**，`state.sessions` 冻结在点击那一刻）：

- 服务端比预览**多删**（恶劣）：期间有会话被创建或改动且 mtime 够老（别的 Claude Code 进程、手动 `touch -d '2 months ago'`）→ 用户看到「12 个」，实际删 15 个
- 服务端比预览少删（无害）：期间有会话被删或改新

## What Changes

- **`days` 加范围校验**：`1 ≤ days ≤ 3650`（10 年），越界 → **400，什么都不删**
  - 选**拒绝**而不是静默钳制 —— 静默改语义比报错更危险（用户以为删 100000 天、实际只删 10 年，且他不知道被改过）
  - 「删掉全部历史」这条路**故意堵死**：真要清空，逐个项目走「删除整个项目」——那条路有确认框、会报 memory 文件数、每一步都可见
- **`POST /api/sessions/prune` 支持 `dry_run`**：服务端用**同一套计算**算出待删集合并返回（数量 / 字节数 / 会话清单），**不删任何东西**
- **前端改成先预演再确认**：删掉客户端那份「拿缓存索引算 hit」的预览，改用服务端预演结果；确认框里的数字来自服务端
- **把「算集合」与「执行删除」拆开**：现在 `handleAPISessionsPrune` 是一边遍历一边 `MoveSession`，dry_run 必须复用**同一套**计算 → 必须先拆

## Capabilities

### New Capabilities

（无 —— dry_run 是既有能力的一个新模式，不新建 capability）

### Modified Capabilities

- `web-session-console`:
  - **MODIFIED** `sessions older than a threshold can be deleted in bulk` —— 加 `days` 的取值范围与越界行为
  - **ADDED** `the bulk deletion can be previewed without deleting anything` —— dry_run 的语义

## Impact

**改动的代码**

| 文件 | 改什么 |
|---|---|
| `internal/web/sessions.go` | 拆出 `planPrune`（纯计算）/ `executePrune`（执行）；`days` 范围校验；`dry_run` 分支 |
| `internal/web/assets/sessions.js` | `doPrune`（802-831）改成先 `dry_run` 再确认；删掉客户端那份 hit 计算 |
| `internal/trash/trash.go` | **导出** `DirSize`（现为私有的 `dirSize`，879 行）—— dry_run 要用**同一套**字节数算法，不能另写一份 |

**改动的契约**

- `openspec/specs/web-session-console/spec.md` —— 1 条 MODIFIED + 1 条 ADDED

**改动的测试**

- `internal/web/sessions_test.go` —— 现有 `TestAPISessionsPrune_DeletesOldOnly`（360）/ `TestAPISessionsPrune_RejectsZeroDays`（392）；新增 `days` 上限、dry_run 不删任何东西、dry_run 与实际删除**同一批**三类用例
- `internal/web/e2e/console.test.mjs` —— prune 目前**只有一条**用例（270 行）且**只测了按钮文案跟着天数变，没测删除行为本身**；补一条完整的「预演 → 确认 → 删除 → 回收站里出现的就是预演的那批」

**不改的模块**

- `internal/sessionindex` —— 只提供索引与 mtime，不管删不删
- `internal/sessiondir`、`internal/jsonlscan` —— 无关
- `cmd/cc-launcher/serve.go` —— 路由已在（`Mount`），不新增端点
- `internal/web/paths.go` —— `withinDir` 路径校验已就位

**验收纪律**

- `dry_run` 是**只读**的 → 可以直接在真实 daemon 上验收
- **真正的删除仍然一律在 Docker 里跑**（`bin/verify-sessions-docker.sh`）—— `~/.claude/projects/` 下的会话转录不可再生
