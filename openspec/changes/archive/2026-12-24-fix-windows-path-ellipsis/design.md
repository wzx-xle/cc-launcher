# Design

## Context

见 proposal.md。相关代码是 `internal/web/assets/sessions.js` 里的两个纯函数 `ellipsisPath`（按字符数上限）和 `ellipsisPathToWidth`（按像素宽度上限），两者都通过 `p.split('/')` 切段，且省略前缀硬编码为 `'.../'`。对话列表和侧栏共用它们（`projectCell` 和侧栏项目条目）。

## Goals / Non-Goals

**Goals:**
- 两种路径分隔符（`/`、`\`）都能正确切段和省略。
- 输出保持原路径风格：反斜杠路径用 `...\` 与 `\`，正斜杠路径保持 `.../` 与 `/`。
- 两个函数共用同一套切段/拼接规则，避免行为漂移。

**Non-Goals:**
- 不改后端路径脱敏（`pathutil.Shorten`）与 API 字段。
- 不处理 UNC 路径的展示特殊性（`\\server\share\...` 省略后按普通段处理即可）。
- 不改 CSS 列宽与侧栏宽度。

## Decisions

### D1: 路径风格按是否含反斜杠判断

检测 `p.indexOf('\\') >= 0` → 分隔符取 `\`，否则取 `/`。切段用 `/[\\/]+/` 并过滤空段（保留 `C:` 这类盘符段），拼接与前缀都用选定的分隔符。

备选：按最后一个分隔符判断混合路径的风格——Windows 路径偶有混合写法，但主流是纯反斜杠；"含反斜杠即 Windows 风格"语义更简单稳定。

### D2: 抽共用 helper，不改函数签名

新增内部 helper（如 `pathSep` / `splitPathSegs`），`ellipsisPath` 与 `ellipsisPathToWidth` 各自保留现有签名与保留策略（最后一段永远保留、`'...'` + sep 占 4 字符），只替换切段与拼接来源。

### D3: 三处展示点全部走同一套省略规则

左栏项目列表与右表「项目」列都调 `ellipsisPathToWidth`，天然覆盖；右栏筛选后的标题行（`.page-head .sub`）此前直接拼接原始 cwd，改为 `ellipsisPath(proj.cwd, 60)` 并把完整路径放进 `title`。这样左右两侧不会一边省略一边裸露完整路径。

验证层补一条浏览器 e2e（`console.test.mjs`）：自造 Windows cwd 会话，分别断言左栏、右表项目列、筛选后标题行三处输出都以 `...\` 开头、不含 `/`、保留最后一段，且 `title` 是完整路径。

## Risks / Trade-offs

- [行为变化仅限 Windows 路径] 原先被错误显示为 `.../D:\...` 的长路径现在会正确缩短；依赖旧错误输出的测试或截图需同步更新 → 搜索现有测试，仅 `jstest/sessions.test.mjs` 涉及。
- [UNC 路径前导 `\\` 会被折叠] 省略后展示为 `...\share\...`，丢失服务器名；这是展示层省略的预期，且完整路径仍在 hover title 里 → 可接受，不在本次范围。
