## Context

**一次契约漏账，以及它暴露的三道防线失效。**

`web-session-console` change 归档时，主 spec 的 `the session index reports the stored sessions` requirement 写着：

> Each entry MUST report the session id, the working directory it records, its title when one is available, its size in bytes, **its last modification time and its start time**.
>
> The response MUST use the field names `id`, `cwd`, `title`, `size`, `mod_time` and `project` …

**同一段里，正文要求报 start time，字段名清单里没有 `start_time`。** 实现（`internal/web/sessions.go:50`）照着"正文"做了，返回了 `start_time`；前端（`internal/web/assets/sessions.js:576`）照着实现渲染了「开始时间」列；**spec 的字段名清单没跟上**。

### 三道防线为什么同时失灵

```
 spec 的字段清单（6 个）
 │  ← 人工抄写
        ▼
   TestAPISessions_FieldNames 的断言（6 个，**只查 "含"**）
        │                          （internal/web/sessions_test.go:90-103）
        │  ← 实现阶段加了 start_time
        ▼
实际响应（7 个字段）── 测试照样绿 ── 断言单向：只查该有的有，多报不报
```

1. **spec 是人读的** —— 漏了没人知道
2. **测试抄的是 spec** —— 抄写保真度 = 漏账保真度（`TestAPISessions_FieldNames` 的注释直接引了 spec 那一行）
3. **断言是单向的** —— 实现**多报**字段也不报

第 3 条是关键：**即使 spec 与实现完全一致，测试也抓不到"多了一个字段"**。清单在测试里只是"下限检查"，不是"契约检查"。

### spec 内部还有一道断缝

`start_time` 并非完全没被提到，而是**提在了两个 requirement 里、中间没接上**：

| requirement | 内容 | 覆盖的是 |
|---|---|---|
| `session metadata is extracted under a field allowlist` | allowlist = `cwd` / `aiTitle` / **`timestamp`**（第一条带 timestamp 的记录） | **提取侧**（索引器内部） |
| `the session index reports the stored sessions` | 字段名 = `id`/`cwd`/`title`/`size`/`mod_time`/`project` | **响应侧**（对外契约） |

提取侧知道怎么取，响应侧不知道该怎么报 —— **中间没有接缝**。所以响应侧也没说 `start_time` 从哪来、什么格式、没有时怎么办。

### 归档 change 里的推导缺口

已归档的 `openspec/changes/archive/2026-11-30-web-session-console/` 里：

- `design.md` D1 的字段白名单只列了 `cwd` 与 `aiTitle`；D2 还写着「唯一的消费方 `startTime` 用户没要求」
- `tasks.md` 62 项里**没有一项**是取 `start_time`

即：**`start_time` 是实现阶段后加的功能，spec 记了、design 与 tasks 没记。** 本 change 补上这块推导（归档目录本身不动 —— 见 D4）。

## Goals / Non-Goals

**Goals**

- 主 spec 的字段名清单与实现**逐字对齐**（含 `start_time`）
- 响应侧写清 `start_time` 的**来源、格式、空值约定**
- 把字段名清单从「描述」升级成「**约束**」：响应不得携带清单以外的字段
- **补上那道缺失的防线**：断言从「含这 N 个」改成「键集恰好等于白名单」
- 补齐归档 change 缺失的决策推导（`timestamp` 为什么进白名单、为什么只取第一条、为什么仍然不要 `cost-state`）

**Non-Goals**

- **不改任何运行时行为** —— 实现已经是对的
- 不动已归档的 change 目录
- 不把 trash 端点的字段清单写进 spec（D5）
- 不碰 `prune` 的服务端预演（`?dry_run=1`）—— 另一个 change
- 不给 spec 加机器可读标记让测试直接解析 spec（D3 的替代方案）

## Decisions

### D1. `start_time` 的语义：来源、格式、空值

**决策**：写进 requirement ——

- **来源**：会话**第一条带 `timestamp` 字段的记录**的时间戳（不是文件 mtime，不是最后一条记录的时间）
- **格式**：RFC 3339
- **空值**：会话没有任何带 `timestamp` 的记录时，报**空串**，**字段不省略**

**为什么是「第一条」而不是「最后一条」**：第一条带 timestamp 的记录就是会话的**开始**；后续记录的时间是**活动**时间。用户看「开始时间」是要知道"这个会话什么时候开的"，不是"最后一次发言"。而且取第一条可以**早停**（找到就停），比"读完所有记录取最早"少一个数量级的解析量。

**为什么不是文件 mtime**：mtime 是「最后修改」，已经在 `mod_time` 里了；再报一遍没有新信息，而且 `mod_time` 会随文件被 touch / 被恢复操作改写（D3 修复过跨设备恢复后 mtime 变"刚刚"的问题）—— **拿 mtime 当"开始时间"会被恢复操作污染**。

**为什么空串而不是省略字段**：**键集恒定是「清单即契约」的一部分**（D2）。客户端可以无脑读 `s.start_time`，拿到空串表示"不知道"，不必先判断键在不在。若这里允许省略，那清单就不是一个稳定的契约形状了。

**替代方案**：报 `null`（`*string`）—— 更显式，但把"没有"和"空"混成两种表示，且前端多一层判空。空串更简单，且与 `title` 的既有处理一致（`title` 无值时报空串，见 requirement 里 "a session without a title is reported without one"）。

### D2. 字段名清单升级为契约

**决策**：requirement 里加一句 ——

> The response MUST NOT carry any field outside that list.

**为什么**：清单现在的作用是"描述响应长什么样"，但**没有任何东西强制它**。加上这句之后，"清单"从文档里的举例变成**可判定的约束**：

```
   spec 说「只能有这 7 个字段」
              │
              ▼
   测试断言「键集恰好等于这 7 个」
              │
              ▼
   实现多报一个字段 → 测试红 → 逼着人回补 spec  ← 这就是缺失的那道防线
```

**为什么放在 requirement 而不是只放测试里**：只改测试的话，防线在**代码**里，spec 仍然是软的；写进 requirement 之后，spec 本身就是约束，测试只是它的执行。

### D3. 双向断言怎么实现 —— 必须走原始 JSON，不能走 struct

**决策**：`TestAPISessions_FieldNames` 改成把**原始响应**解析成 `map[string]any`，收集每个 session 条目的**键集**，与白名单比对（**恰好相等**，多一个少一个都红）。

**关键实现约束**：**不能靠 `sessionsResponse` 这个 Go struct 来断言**。那个 struct 会把未知字段**静默丢掉**（`encoding/json` 默认行为）—— 用它断言的话，实现多报一个字段，struct 看不见，断言照样绿。**这正是当前测试用 `strings.Contains` 查原始 body 而不是反序列化 struct 的原因**，改的时候不能退回去。

```go
// 键集断言（示意）：解析原始 body，不用 struct
var out struct {
    Sessions []map[string]any `json:"sessions"`
}
json.Unmarshal(body, &out)
want := map[string]bool{"id": true, "cwd": true, "title": true,
    "size": true, "mod_time": true, "start_time": true, "project": true}
for _, s := range out.Sessions {
    for k := range s {
        if !want[k] { t.Errorf("响应出现清单外的字段 %q", k) }
        delete(want, k)  // 注意：每个条目都要有一份独立的 want
    }
}
```

**断言的范围**：**每个 session 条目**的键集，不是顶层响应。顶层还有 `sessions` / `projects` / `projects_dir_available` 三个键，那是另一个形状（且 `projects` 条目的字段集与 session 不同 —— `distinct_cwds` / `session_count` / `total_size` / `memory_files`），本 change **不扩到 projects 与 trash**（D5）。

**替代方案（不选）**：给 spec 加一段机器可读的字段清单（如 ```json 代码块），让测试**直接解析 spec 文件**——抄写保真度问题根除。但 openspec 的 spec 格式是它自己的语法，擅自加标记可能破坏 `archive` / `validate`；这仓库刚被「MODIFIED 必须是完整新版本」坑过，不该在 spec 格式上再冒险。记为将来的想法。

### D4. 已归档的 change 目录不动

**决策**：`openspec/changes/archive/2026-11-30-web-session-console/` **一个字节都不改**。

**为什么**：归档是**历史快照** —— 它记录的是"当时是怎么想的、当时的任务清单长什么样"。回头改它等于**篡改历史**：将来有人查"为什么 spec 里有 timestamp 而 design 里没有"，改过的归档会给出错误答案（看起来像当初就想过），而保持原样才能让这个缺口**可见**。

**那缺失的推导怎么办**：由**本 change 的 design** 补上（D6）。本 change 归档后，仓库里就有了这份推导的正确版本，且推导过程本身带着"当时漏了、现在补上"的上下文。

### D5. trash 端点的字段清单不写进 spec

**决策**：不碰。

**为什么**：trash 条目实际报 11 个字段（`id` / `kind` / `cwd` / `title` / `session_id` / `project_id` / `mod_time` / `start_time` / `size` / `created_at` / `valid`），但 `the trash retains deleted sessions and can restore them` requirement 用的是**开放表述**（"reporting what each entry holds and how much space it occupies"）—— **不构成矛盾**，只是没穷举。

**代价**：trash 端点将来同样可能与 spec 脱节（而它的 `TestAPISessionsTrash_*` 测试也没有键集断言）。**已知，不在本次范围** —— 扩进来会让这个 change 从"修一个漏账"变成"给整个 web 会话 API 补契约测试"，体量翻倍且与发版节奏冲突。

### D6. 补上归档 change 缺失的推导

**决策**：在本 design 里写清三件事（归档目录按 D4 不动）：

1. **`timestamp` 为什么进字段白名单** —— 因为「开始时间」是用户要的信息，而它在**文件头部**就能拿到（实测第一条带 timestamp 的记录在第 5 条，前几条是 `last-prompt` / `mode` / `permission-mode` 这类没有时间戳的元信息记录）→ 成本接近零
2. **为什么只取第一条** —— 见 D1；且要早停（否则每条带时间戳的记录都要解析，慢一个数量级）
3. **为什么仍然不要 `cost-state`** —— 它在**文件末尾**，读它要扫完整个 159 MB；而且它是**成本**不是时间，`cost-state` 里那个 `startTime` 与本 change 的 `start_time` **不是同一个东西**（前者是成本统计的起始时刻，后者是会话第一条记录的时间戳）—— 归档 design D2 里「唯一的消费方 `startTime` 用户没要求」说的是**前者**，不构成对本 change 的否定

**第 3 点特别重要**：不改归档目录的前提下，必须在这里说清 `cost-state.startTime` 与 `timestamp` 的区别，否则将来有人看到归档 design 里那句"startTime 用户没要求"，会以为 `start_time` 也不该有。

### D7. `start_time` 的空值约定两端点不一致（已知差异）

**现状**：

| 端点 | 声明 | 无 timestamp 时 |
|---|---|---|
| `GET /api/sessions` | `json:"start_time"` | 键存在，值为 `""` |
| `GET /api/sessions/trash` | `json:"start_time,omitempty"` | **整个键消失** |

**决策**：spec **只对 sessions 端点**写明确语义（"报空串，字段不省略"）；trash 端点按 D5 不动。**记为已知差异**。

**为什么不在本次统一**：统一要么改实现（去掉 trash 的 `omitempty` → 改代码 + 改测试 + 动一个已发布的响应形状），要么改 spec 去迁就实现（"键可能缺失" → 与 D2 的"清单即契约、键集恒定"打架，且 trash 端点本来就没有清单）。两条路都比"记下来"贵，且不属于这次漏账的范畴。

**为什么差异本身不算错**：trash 条目是**可选字段的列表**（`title` / `session_id` / `project_id` / `mod_time` / `start_time` / `created_at` 全是 `omitempty`），条目类型不同（session / project）时有意义的字段本就不同 —— 键集**按条目类型恒定**，而不是全局恒定。sessions 端点则是"每个 session 条目形状相同"，所以键集恒定。

## Risks / Trade-offs

**[双向断言会误伤"合法地加字段"]** → **这是有意的**。将来要加一个对外字段，正确流程是：改 spec（MODIFIED delta）→ 归档 → 测试的白名单跟着加。测试红 = 在提醒"spec 该改了"。但要在测试的错误信息里写清这一点，否则下一个人会以为测试坏了而删断言

**[双向断言依赖"恰好相等"，将来合法地加内部字段也会红]** → 只对**响应里的 session 条目**断言，索引器内部的字段（`sessionindex.Session` 有 8 个字段，响应只报 7 个）不进断言范围

**[spec 加了 "MUST NOT carry any field outside that list" 之后，将来加字段的成本变高了]** → 这正是意图。代价是"加字段"从"改实现"变成"改 spec + 改实现 + 改测试"三步。**对一个对外契约来说，三步是划算的** —— 字段名改动对消费方是 breaking change

**[trash 端点将来同样会脱节]** → 已知差异（D5）。本 change 不扩范围，但这个洞是**记下来了的**，不是漏掉的

**[`start_time` 无值时报空串，前端要自己判空]** → 前端已经这么做了（`s.start_time ? fmtDateTime(s.start_time) : '—'`），且 `fmtDateTime` 本身对空串返回 `'--'`。**双保险**，不改

**[`start_time` 与 `mod_time` 可能倒挂]** → 物理上不可能（开始时间晚于最后修改 = 会话还没开始就被改了）。`sessionindex` 已有断言（`!s.StartTime.After(s.ModTime)`），本 change 补 web 层的同一断言

**[`timestamp` 找不到时，索引器会扫完整个会话文件]** → **本 change 实施时新发现**。`readMetadata` 的"早停"是**条件早停**：找到 `timestamp` 就停、找到 `ai-title` 也停，但**两者都找不到时会**读完整个文件**（最大 44.9 MB）。实测真实数据里 67/67 个会话的第一条带 timestamp 的记录都在**前 5 条**（那条 `attachment`），所以早停实际总生效 —— 但这是**数据碰巧如此**，不是实现保证。归档 design D2 的「读取量 ≈ 9 MB」估算隐含假设了"每个文件都能早停"，这个前提要写清楚。**本 change 不改实现**（读全文件不会错，只是慢），记在这里备查

## Migration Plan

无运行时变更 —— **不改任何 Go 生产代码**。

- 只有两处改动：主 spec 的一条 requirement（MODIFIED，完整新版本）+ `internal/web/sessions_test.go` 的一个测试
- 回滚：`git revert` 即可，不涉及数据迁移、不涉及接口形状变化
- **归档后必须 diff 一遍主 spec**：逐条 requirement 比对场景数，少了的就是被吞的（MODIFIED 是整条替换，不是合并）

## Open Questions

无。D1 的空值约定、D5 的范围边界、D3 的断言形态均已确认。
