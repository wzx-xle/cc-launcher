# Design

## Context

见 proposal.md。

- `internal/web/server.go` 的 `protect` 中间件：`?token=<tok>` 常量时间比对命中 → 种 session cookie + 302 到无 query 的路径；否则校验 cookie；都不通过 → `unauthorized(w, jsonMode)`。页面侧（`jsonMode=false`）返回 401 + `unauthorizedHTML` 常量。
- `cmd/cc-launcher/web.go` 的 `printWebURLs(urls []dashURL)` 打印 URL 列表 + 一行说明；`--rotate` 与正常流程都调用它。

## Goals / Non-Goals

**Goals:**
- 401 页面上直接输入 token 并提交即可恢复访问，无需回终端复制 URL。
- 错误 token 有明确提示，且不留在地址栏/历史。
- `ccl web` 输出里有一行纯 token，方便复制。

**Non-Goals:**
- 不新增 POST 鉴权端点，不改变 `GET /ui?token=` 的既有契约与 cookie 格式。
- 不改 API 的 401 JSON 响应。
- 不改前端 app.js 的 API 401 处理（页面内 fetch 收到 401 时保持现状）。

## Decisions

### D1: 纯 HTML 表单提交到既有 `GET /ui?token=`

401 页面是服务端直接返回的静态 HTML（不加载 app.js）。表单用 `<form method="get" action="/ui">` + `<input name="token">` + `<button type="submit">`，提交即浏览器导航到 `/ui?token=<输入>`，由 `protect` 走既有流程：正确 → 种 cookie + 302 到 `/ui`；错误 → 401 页面。

备选：新增 `POST /ui/token` 端点，把 token 放请求体避免进 URL —— 需要新增端点、CSRF/同源守卫与对应 spec 变更；而既有 `ccl web` 入口本来就是 `GET /ui?token=`，表单沿用同一入口改动最小、行为一致。

### D2: 错误提示由服务端渲染，并清理地址栏 query

`protect` 里能区分「没有 token 访问」（首次打开/过期）与「提交了错误的 token」（`tok != ""` 且不匹配）：后者渲染的页面多一行错误提示（token 不正确）。`unauthorizedHTML` 改为函数 `unauthorizedHTML(wrongToken bool) string`。

错误页带一段内联脚本：`if (location.search) history.replaceState(null, '', location.pathname);` —— 把错误的 `?token=...` 从地址栏和历史条目里抹掉，避免刷新重复提交、避免 token 留在浏览器历史里。成功路径本来就由 302 去掉 query。

### D3: 表单控件属性

- `input name="token"`：`type="text"`、`autocomplete="off"`、`autocapitalize="off"`、`spellcheck="false"`、`autofocus`；token 是 64 位 hex，明文显示便于核对粘贴是否完整。
- 样式沿用页面的卡片风格（含深色模式），输入框与按钮同一行（窄屏换行）。

### D4: `ccl web` 的纯 token 行

`printWebURLs` 增加 `token string` 参数（`--rotate` 与正常流程都传当前 token），在 URL 列表之后打印：

```
访问 token（页面要求时粘贴）：
  <token>
```

token 单独占一行（行内除缩进空白外只有 token 值），双击/三击即可整行选中复制。`ccl serve --status` 的 web 行保持现状（只打印 URL），不在本次范围。

## Risks / Trade-offs

- [token 短暂进入 URL] 表单 GET 会让 token 出现在地址栏一瞬；成功由 302 去掉，失败由 replaceState 清掉。与既有 `ccl web` URL 入口的风险面一致，无新增暴露面。
- [提示文案变化] 401 页面的 HTML 变化可能影响依赖旧文案的断言 → 已搜索现有测试，只有 `TestAuth_NoToken`/`TestAuth_WrongToken` 检查状态码与 cookie，不断言正文。
