# Proposal

## Why

Web 控制台 Claude 视图的 Markdown 编辑器（`CLAUDE.md`）用「透明 textarea 叠在高亮 `<pre>` 上」实现：textarea 负责输入、选区与滚动，`<pre>` 负责显示带颜色的文本。两者靠 scroll 事件同步 `scrollTop` / `scrollLeft`。

当内容同时超出编辑器的宽度和高度、横向与竖向滚动条一起出现时，textarea 的滚动条会**占空间**（`clientWidth` / `clientHeight` 各少一个滚动条宽/高），而 `<pre>` 是 `overflow: hidden` 不占空间。两者的最大可滚动距离因此差了滚动条的高度/宽度：滚到最下方（或最右方）时，`<pre>` 被浏览器截断在更小的 `scrollTop` / `scrollLeft` 上，高亮文字与 textarea 的文本、选区错位一个滚动条的距离（实测 15px）。

只出现单向滚动条时，另一个方向不滚动，不会暴露；**双向滚动条同时出现**时才会明显错位。

## What Changes

- `editor.js` 在渲染与容器尺寸变化时读取 textarea 的滚动条占位（`offsetWidth - clientWidth`、`offsetHeight - clientHeight`），写入 `<pre>` 的 CSS 变量。
- `style.css` 把这两个占位补到 `.editor pre.hl` 的右/下 padding 上，使高亮层的最大滚动距离与 textarea 一致。
- 浏览器 e2e 增加用例：写入又宽又长的 `CLAUDE.md`，滚到最右下，断言高亮层与 textarea 的 `scrollTop` / `scrollLeft` 完全一致；同时让 e2e 关闭 Playwright 默认的 `--hide-scrollbars`，让滚动条真实占位（否则这类用例会空转）。

## Capabilities

### New Capabilities

无。

### Modified Capabilities

- `web-config-console`: 新增一条需求 —— 编辑器滚动时高亮层与文本层必须保持对齐（滚动条占位不得造成两层最大滚动距离不一致）。

## Impact

- 前端资源：`internal/web/assets/editor.js`、`internal/web/assets/style.css`
- 浏览器 e2e：`internal/web/e2e/console.test.mjs`
- 不改后端 API、数据格式与存储
