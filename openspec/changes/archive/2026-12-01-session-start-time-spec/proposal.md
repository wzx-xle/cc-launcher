## Why

**会话的「开始时间」在实现里有，在 spec 里没有 —— 契约与实现脱节，而且脱节时没有任何防线拦住。**

`GET /api/sessions` 的响应实际带 `start_time` 字段（会话**第一条带 timestamp 的记录**的时间），前端也用它渲染「开始时间」列。但主 spec `web-session-console` 的 `the session index reports the stored sessions` requirement **正文写着**「MUST report … its start time」，**紧接着的字段名清单却是** `id` / `cwd` / `title` / `size` / `mod_time` / `project` —— **没有 `start_time`**。同一条 requirement 自己跟自己打架。

**根因不是「忘了写一个字段」，是三道防线同时失灵：**

```
 spec 的字段清单（6 个）
 │  ← 人工抄写
        ▼
   TestAPISessions_FieldNames 的断言（6 个，**只查 "含"**）
        │
        │  ← 实现阶段加了 start_time（前端也加了「开始时间」列）
        ▼
实际响应（7 个字段）── 测试照样绿 ── 断言单向，多报不报
```

1. **spec 是人读的** —— 漏了没人知道
2. **测试抄的是 spec** —— 抄写保真度 = 漏账保真度
3. **断言是单向的** —— 只查「该有的有」，实现**多报**字段也不报

所以这不是偶然漏了一个字段，是**防线本身没有约束力**：spec 的字段清单既拦不住实现多报，也拦不住实现改名。后果双向——读 spec 的人以为 `start_time` 不存在，接口形状记错了；将来谁动字段名，spec 拦不住（清单里根本没这个字段）。

**而且响应侧的语义是空的**：spec 没说 `start_time` 从哪来、什么格式、没有时怎么办。名字可以照实现抄，**语义得有人想清楚**——这才是漏账真正的代价。

## What Changes

- **MODIFIED `web-session-console` 的 `the session index reports the stored sessions`**：
  - 字段名清单补上 `start_time`
  - 写清 `start_time` 的**完整语义**：来源 = 会话**第一条带 timestamp 的记录**；格式 = RFC 3339；**没有则报空串，字段不省略**
  - **并把「清单即契约」写进 requirement**：响应 MUST NOT 携带清单以外的字段 —— 让清单从「描述」升级成「约束」
  - **加一个场景**钉住「没有 timestamp 的会话，`start_time` 报空串而不是省略字段」
- **同步 `TestAPISessions_FieldNames`**：断言清单与注释跟着新 spec 走（它们抄的就是 spec 原句）
- **让字段名清单成为双向契约**：断言从「含这 6 个」改成「**键集恰好等于**白名单」—— 既查该有的有、也查不该有的没有。**这是这次事故真正缺的那道防线**
- **补一条钉住 `start_time` 语义的用例**：有 timestamp → 合法 RFC 3339 且**不晚于** `mod_time`；没有 → 空串
- **补上 `design.md` / `tasks.md` 缺失的决策推导**（在本 change 的 design 里写清）：`timestamp` 为什么进字段白名单、为什么**只取第一条**、为什么仍然**不要** `cost-state`

**不改运行时行为** —— 实现已经是对的（`start_time` 已经返回、已经是 RFC 3339、没有时是空串）。本 change 只让**契约与测试**跟上实现。

## Capabilities

### New Capabilities

（无 —— 本 change 不引入任何新能力）

### Modified Capabilities

- `web-session-console`: `the session index reports the stored sessions` —— 字段名清单补 `start_time`、写清其来源/格式/空值约定，并确立「响应不得携带清单以外的字段」这条约束

## Impact

**文档契约**

- `openspec/specs/web-session-console/spec.md` —— 一条 requirement（MODIFIED，**完整新版本**，不是改动的那几行）

**测试**

- `internal/web/sessions_test.go` —— 改 `TestAPISessions_FieldNames`：从单向包含改成**键集恰好等于**白名单（新的双向防线）；补一条 `start_time` 语义用例
- `internal/sessionindex/sessionindex_test.go` —— **已覆盖**（`TestIndex_StartTimeComesFromFirstTimestampedRecord`），不动

**代码**

- **零改动**。`internal/web/sessions.go` 与 `internal/sessionindex/` 的实现已经符合要写进 spec 的语义

**明确不做**

- 不动已归档的 change 目录（`openspec/changes/archive/2026-11-30-web-session-console/` 是**历史快照**，改它等于篡改历史）—— 缺失的推导改由本 change 的 design 补上
- 不改 `cost-state` / 不动会话内容白名单的其他部分
- **不把 trash 端点的字段清单写进 spec** —— 它现在报 11 个字段而 spec 一个都没列，但那条 requirement 用的是开放表述（"reporting what each entry holds"），不构成矛盾。超范围，且会把这个 change 撑大。记进 design 当已知差异
- 不碰 `prune` 的服务端预演（`?dry_run=1`）—— 那是另一个 change 的事
