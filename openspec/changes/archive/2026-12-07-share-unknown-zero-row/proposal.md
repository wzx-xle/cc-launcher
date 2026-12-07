## Why

用量看板的「按模型占比」里会出现一行**「未知」且词元数为 0**（实测 7 天窗口：`未知  tokens=0  share=0.000%`）。

**它不是脏数据，是"归因不出来"的占位符撞上了"没有用量"的会话**：

- 库里所有 `model` 为空的 session，指标只有 `claude_code.session.count`（58 条）与 `claude_code.active_time.total`（8 条），**一条 `claude_code.token.usage` 都没有** —— 这些会话启动了但没产生任何词元消耗（秒退 / 空跑）
- model 属性是跟着 `token.usage` 一起上报的 → 没有 token 就永远没有 model → 「未知」是**诚实的标签**

真正的问题是**把它当成一个占比项画了出来**：0 词元的分组对占比的分子分母都贡献 0，在"占比"这个语境下信息量为零，却占掉一行版面 + 一个前 8 名的名额。

**为什么不能按名字隐藏「未知」**（本次的关键判断）：

实测 90 天窗口的 **provider** 维度：

```
minimax-m3      56.40%
未知            25.88%   ← 7.4 亿词元！全是没归因到 provider 的用量
```

「未知」**可以携带大量真实词元** —— 没走 ccl 启动的会话 provider / cwd 为空，它们的用量全部落进「未知」桶（实测 54 个 session 的 provider 为空，其中多数带几十万到上亿词元）。按名字隐藏 → 可见占比之和从 100% 掉到 74% → 用户以为数据丢了。

同理，**也不能过滤掉所有 0 词元的项**：实测 90 天窗口里 `test-prov`（provider）、`minimax-m3-stliu14`（provider）都是 0 词元但**具名**的 —— 语义是"这个 provider 确实在窗口内出现过，只是没消耗词元"，是真信息。

**因此规则是：只去掉「未知」且词元数为 0 的那一类。**

| 情况 | 语义 | 处理 |
|---|---|---|
| 「未知」+ 0 词元 | 占位符 + 没有可归因的用量 = 双重无信息 | **去掉** |
| 「未知」+ >0 词元 | 存在未归因的用量（provider 维度实测占 25.88%） | **保留** |
| 具名 + 0 词元 | 这个维度值出现过、只是没消耗词元 | **保留** |

## What Changes

- **服务端 `sharesFrom` 丢掉「未知」且词元数为 0 的占比项** —— 三个维度（project / provider / model）统一，因为 `sharesFrom` 是共用实现，且「未知」在三个维度都可能出现（没走 ccl 启动的会话 provider / cwd / model 全空）
- **丢的是聚合之后的一项**：多个空名 session 会聚成同一个「未知」桶；只要桶里有任何一个 session 带词元，它就不是零词元，必须留着
- **前端不改**：占比项由服务端裁掉，`renderShare` 拿到的数组里已经没有那一行
- **补测试**：
  - 「未知」+ 0 词元 → 三个占比数组里都没有「未知」
  - 「未知」+ >0 词元 → 仍然出现（防后来的人改回按名字过滤）
  - 具名 + 0 词元 → 仍然出现
- **spec 变更**：`web-usage-stats` 的 "the dashboard exposes a JSON stats endpoint" 改写，补上占位符的裁剪规则与三个场景
- **不影响**：
  - **会话明细表里的 0 词元 session 仍然显示**（那是真实会话，session 数与明细行数一一对应的契约不受影响）
  - **`group=model` 的分组行仍然包含那个空模型桶**（spec 说"one row per distinct model"，分组行与占比分解是两回事）

## Capabilities

### New Capabilities

（无）

### Modified Capabilities

- `web-usage-stats`: 改写 "the dashboard exposes a JSON stats endpoint" —— 占比分解 MUST NOT 携带「未知」且词元数为 0 的项；「未知」有词元时 MUST 仍然报告；具名的零词元项 MUST 仍然报告

## Impact

**查询层（`internal/web/`）**

- `server.go`：`sharesFrom` 在输出循环里丢掉「未知」+ 零词元的项（一处改动，三个维度同时生效）

**spec**

- `openspec/specs/web-usage-stats/spec.md`：改写 1 条 requirement（"the dashboard exposes a JSON stats endpoint"），补 3 个场景

**测试（`internal/web/`）**

- `server_test.go`：新增"「未知」零词元被丢掉"的用例；给既有的"「未知」带词元"补一条显式断言

**文档**

- `CHANGELOG.md` 的 `[Unreleased]` 段补记（与代码同一个 commit）
