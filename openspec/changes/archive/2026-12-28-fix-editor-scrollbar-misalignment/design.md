# Design

## Context

见 proposal.md。编辑器由 `internal/web/assets/editor.js` 的 `createEditor` 构建：`wrap.editor` 里放 `<pre class="hl">`（绝对定位铺满、`overflow: hidden`、`pointer-events: none`）和透明 `<textarea>`（绝对定位铺满、`overflow: auto`）。scroll 事件里把 `ta.scrollTop/scrollLeft` 复制给 `pre`。

根因：textarea 出现占位滚动条后 `clientWidth/clientHeight` 变小，`maxScroll = scrollHeight - clientHeight` 变大；`pre` 没有滚动条，`clientHeight` 保持完整高度，`maxScroll` 更小。滚到底时 `pre.scrollTop` 被浏览器 clamp 在更小的值上，比 textarea 少一个滚动条高度；横向同理。

## Goals / Non-Goals

**Goals:**
- 双向滚动条同时出现、滚到最右下时，高亮层与 textarea 的滚动位置完全一致。
- 单向/无滚动条时行为不变（占位补偿为 0）。
- 窗口缩放、内容增删导致滚动条出现/消失时自动重算。

**Non-Goals:**
- 不改编辑器结构（仍是透明 textarea + 高亮层），不换实现方案。
- 不处理滚动条样式美化。
- 不改编辑器高度分配与标题行布局。

## Decisions

### D1: 用 padding 补偿高亮层的最大滚动距离

`pre` 的 `scrollWidth/scrollHeight` 由内容 + padding 决定。把 textarea 的滚动条占位补到 `pre` 的 `padding-right` / `padding-bottom` 上，`pre` 的最大 `scrollLeft/scrollTop` 就与 textarea 相等；`padding-left/top` 不变，文本绘制起点不受影响。

备选：把 `pre` 也设 `overflow: auto` 并隐藏滚动条槽 —— `scrollbar-width: none` / `::-webkit-scrollbar { display: none }` 会让滚动条不占位，抵消补偿目的；保留占位又要处理"pre 始终占位而 textarea 按需占位"的不一致，复杂度更高。

备选：JS 里对同步值做 clamp 偏移 —— 需要知道滚动条尺寸并区分单向/双向滚动条组合，逻辑分散且易漏。

### D2: 滚动条尺寸运行时读取，不写死

`offsetWidth - clientWidth` 得到竖向滚动条宽，`offsetHeight - clientHeight` 得到横向滚动条高（textarea 无 border）。overlay 滚动条（macOS）下为 0，自然退化为不补偿。写入 `pre` 的 `--editor-gutter-w` / `--editor-gutter-h`，CSS 用 `calc(14px + var(...))` 与共用 padding 规则（右 14、下 12）相加。

### D3: 更新时机

- `render()`（内容变化、`setValue`）末尾同步调用。
- `ResizeObserver` 观察 `wrap`（窗口缩放/布局变化），不支持时退回 `window.resize`。

scroll 事件里不重复计算（滚动不改变滚动条占位，避免每帧强制 reflow）。

### D4: e2e 关闭 `--hide-scrollbars`

Playwright 默认给 chromium 传 `--hide-scrollbars`，滚动条宽高为 0 → 该缺陷在 e2e 里根本复现不了。`before()` 的 `chromium.launch` 加 `ignoreDefaultArgs: ['--hide-scrollbars']`，让所有用例在真实占位滚动条下跑；新用例额外断言 `offsetWidth > clientWidth && offsetHeight > clientHeight` 作为前置条件，防止将来环境变化后用例空转。

## Risks / Trade-offs

- [滚动条宽度随平台变化] 运行时读取实际值，不写死 15/17px → 无平台假设。
- [e2e 全量在占位滚动条下运行] 可能影响既有布局断言 → 已跑全量 47 条用例确认全绿。
- [padding 基准值 14px/12px 在 CSS 两处出现] 共用规则与补偿 calc 各写一次，注释已标注来源；若改 padding 需同步改两处。
